package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dropshelf/dropshelf/internal/api"
	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob"
	blobfs "github.com/dropshelf/dropshelf/internal/blob/fs"
	blobs3 "github.com/dropshelf/dropshelf/internal/blob/s3"
	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/diskcache"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/reaper"
	"github.com/dropshelf/dropshelf/internal/retention"
	"github.com/dropshelf/dropshelf/internal/serve"
	"github.com/dropshelf/dropshelf/internal/slug"
	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/postgres"
	"github.com/dropshelf/dropshelf/internal/store/sqlite"
	"github.com/dropshelf/dropshelf/internal/version"
	"github.com/dropshelf/dropshelf/internal/web"
)

const (
	// slugCacheTTL is the five seconds of spec section 5.2. The replica that handles a change
	// invalidates its own entry at once, so this bounds only how stale the other replicas are.
	slugCacheTTL = 5 * time.Second
	// readyCacheTTL bounds how often /readyz actually probes its dependencies, so a busy load
	// balancer cannot turn the probe into traffic of its own.
	readyCacheTTL = 5 * time.Second
	// reaperLeaseTTL is the 5 minutes of spec section 9.4: how long a failed reaper step waits
	// before another replica retries it.
	reaperLeaseTTL = 5 * time.Minute
	// cacheLogInterval is how often one operation of the object cache may write a log line about
	// failing. The counter behind it sees every failure; the log sees one line per window with the
	// count of what it dropped, so a broken volume is visible at once and readable afterwards.
	cacheLogInterval = 5 * time.Second
	// metricsReadHeaderTimeout and metricsIdleTimeout apply to the metrics listener only. It never
	// carries an upload or a long poll, so it does not share the main listener's configured values.
	metricsReadHeaderTimeout = 10 * time.Second
	metricsIdleTimeout       = 60 * time.Second
	// forcedJoinBudget bounds the wait for handler goroutines after a drain that ran out of time had
	// their connections closed and their request contexts cancelled. A handler that has not returned
	// by then is stuck somewhere neither reaches, and holding the process open no longer helps.
	forcedJoinBudget = 5 * time.Second
	// forcedJoinPoll is how often that wait re-reads the handler count.
	forcedJoinPoll = 5 * time.Millisecond
)

// App wires every component from a Config.
type App struct {
	cfg     *config.Config
	log     *slog.Logger
	store   store.Store
	metrics *obs.Metrics
	deploys *deploy.Service
	reaper  *reaper.Reaper
	handler http.Handler
	health  *obs.Health
	// draining is closed by Run at the start of the drain. Handlers watch it to answer a long poll
	// early rather than holding a connection open into the listener's drain window.
	draining chan struct{}
	// addr holds the address the main listener bound, which is what a configured port of 0 resolves
	// to. Run stores it as net/http hands over the listener.
	addr atomic.Value
}

// OpenStore returns the configured metadata store. Exported for the migrate subcommand.
func OpenStore(cfg *config.Config) (store.Store, error) {
	switch cfg.Database.Driver {
	case "sqlite":
		// sqlite.Open does not create the directory its URL points into, so a fresh clone or a fresh
		// volume fails on the first open. Making it here rather than in the Makefile's run target is
		// what gives the same behaviour to anyone who starts the binary.
		if err := ensureDBDir(cfg.Database.URL); err != nil {
			return nil, err
		}
		return sqlite.Open(cfg.Database.URL)
	case "postgres":
		// Open pings, so an unreachable database fails here rather than on the first request.
		return postgres.Open(cfg.Database.URL)
	default:
		return nil, fmt.Errorf("unknown database.driver %q", cfg.Database.Driver)
	}
}

// ensureDBDir creates the parent directory of a file: database URL. Anything else is left alone: a
// URL with another scheme, an in-memory database, and a bare filename with no directory of its own.
// The URL is parsed rather than trimmed, because a relative one such as file:.dropshelf-dev/o.db
// carries its path in Opaque while an absolute one carries it in Path.
func ensureDBDir(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "file" {
		return nil
	}
	p := u.Path
	if u.Opaque != "" {
		p = u.Opaque
		if unescaped, err := url.PathUnescape(p); err == nil {
			p = unescaped
		}
	}
	// ":memory:" and mode=memory name a database with no file behind it at all.
	if p == "" || strings.HasPrefix(p, ":memory:") || u.Query().Get("mode") == "memory" {
		return nil
	}
	dir := filepath.Dir(p)
	if dir == "." || dir == string(filepath.Separator) {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("database dir: %w", err)
	}
	return nil
}

// openBlob builds the configured object store. ctx is the SDK's configuration context for the s3
// driver, which resolves region and credentials but contacts no bucket, so a wrong bucket name is
// found by the readiness probe rather than here.
func openBlob(ctx context.Context, cfg *config.Config) (blob.Store, error) {
	switch cfg.Storage.Driver {
	case "fs":
		return blobfs.New(cfg.Storage.FS.Root)
	case "s3":
		s3 := cfg.Storage.S3
		return blobs3.New(ctx, blobs3.Config{Bucket: s3.Bucket, Region: s3.Region, Endpoint: s3.Endpoint,
			Prefix: s3.Prefix, ForcePathStyle: s3.ForcePathStyle, Checksums: s3.Checksums})
	default:
		return nil, fmt.Errorf("unknown storage.driver %q", cfg.Storage.Driver)
	}
}

// publicBaseURL is the configured URL with any trailing slash removed, which is the form every
// absolute URL the server builds is concatenated onto.
func publicBaseURL(cfg *config.Config) string {
	return strings.TrimRight(cfg.Server.PublicBaseURL, "/")
}

// authWiring is what the auth.provider switch decides. Exactly three things differ between the two
// modes: who a control-plane request is, who a site visitor is, and whether cookies exist at all.
// Everything downstream sees the same interfaces, so no mode flag is threaded through the wiring.
type authWiring struct {
	// control authenticates the control plane: a bearer token when one is presented, otherwise the
	// session cookie in oidc mode or the local admin in none mode.
	control auth.Authenticator
	// visitor authenticates a site host and answers the challenge when it refuses.
	visitor serve.VisitorAuth
	// login serves /auth/login, /auth/callback and /auth/logout in both modes; in none mode the
	// provider needs no round trip and no cookie is issued.
	login *auth.Login
	// sessions is nil in none mode. A non-nil one is what mounts cookie renewal over the routes that
	// use the session, the API subtree and the dashboard, and what an admin change or a login
	// invalidates.
	sessions *auth.SessionAuth
	// onUserChange is nil in none mode: with no session cache there is nothing to invalidate. Both
	// paths that write a user row are handed it, the admin endpoint and the login.
	onUserChange func(userID string)
}

// buildAuth constructs everything the configured auth.provider needs. It returns an error rather
// than degrading: a replica that starts without the identity provider it was configured with would
// serve an open dashboard, so an issuer that cannot be discovered has to fail the process.
func buildAuth(ctx context.Context, cfg *config.Config, st store.Store, base string, now func() time.Time, log *slog.Logger) (*authWiring, error) {
	authLog := log.With("component", "auth")
	// A bearer token authenticates both host classes in both modes: a script or an agent presents one
	// to the control plane and to a private site alike.
	tokens := &auth.TokenAuth{Store: st, Now: now, Log: authLog}

	var (
		w        authWiring
		provider auth.Provider
		codec    *auth.Codec
	)
	switch cfg.Auth.Provider {
	case "none":
		none, err := auth.NewNone(ctx, st, now())
		if err != nil {
			return nil, err
		}
		log.Warn("auth.provider is none: every request is the local admin; the dashboard and every site are open")
		provider = auth.NoneProvider{}
		w.control = auth.BearerFirst{Bearer: tokens, Fallback: none}
		w.visitor = serve.OpenVisitor{Auth: none}
	case "oidc":
		// The codec's secure flag and the cookie name the OpenAPI document publishes both come from
		// publicBaseURL's scheme through auth.CookieName, so a generated client is never told to send
		// a cookie name this server does not set.
		c, err := auth.NewCodec(cfg.Auth.Session.Secrets, !cfg.IsDev(), cfg.Server.BaseDomain)
		if err != nil {
			return nil, fmt.Errorf("session cookies: %w", err)
		}
		codec = c
		p, err := auth.NewOIDC(ctx, cfg.Auth.OIDC, base+"/auth/callback")
		if err != nil {
			return nil, fmt.Errorf("oidc: %w", err)
		}
		provider = p
		w.sessions = &auth.SessionAuth{Codec: codec, Store: st, TTL: cfg.Auth.Session.TTL.D(), Now: now, Log: authLog}
		w.onUserChange = w.sessions.Invalidate
		w.control = auth.BearerFirst{Bearer: tokens, Fallback: w.sessions}
		w.visitor = &serve.CookieVisitor{Codec: codec, Bearer: tokens, Users: st.Users(),
			TTL: cfg.Auth.Session.TTL.D(), PublicBaseURL: base, Now: now}
		if cfg.IsDev() {
			log.Warn("publicBaseURL is http: cookies are sent without Secure and without the __Host-/__Secure- prefixes")
		}
	default:
		return nil, fmt.Errorf("unknown auth.provider %q", cfg.Auth.Provider)
	}
	// The login gets the same invalidation the admin endpoint gets. It is the only path that rewrites
	// is_admin, so without it a demotion this replica itself wrote at the user's own login would sit
	// behind a stale cached row for the rest of the 30 second window.
	w.login = &auth.Login{Provider: provider, Codec: codec, Store: st, Admins: cfg.Auth.Admins,
		AllowedEmailDomains: cfg.Auth.OIDC.AllowedEmailDomains, RequireVerifiedEmail: cfg.Auth.OIDC.RequireVerifiedEmail,
		PublicBaseURL: base, BaseDomain: cfg.Server.BaseDomain, SessionTTL: cfg.Auth.Session.TTL.D(),
		Now: now, Log: authLog, OnUserChange: w.onUserChange}
	return &w, nil
}

// Build constructs the application. It runs migrations when database.autoMigrate is true.
func Build(ctx context.Context, cfg *config.Config, log *slog.Logger) (*App, error) {
	st, err := OpenStore(cfg)
	if err != nil {
		return nil, err
	}
	if cfg.Database.AutoMigrate {
		if err := st.Migrate(ctx); err != nil {
			_ = st.Close()
			return nil, fmt.Errorf("migrate: %w", err)
		}
	}
	bl, err := openBlob(ctx, cfg)
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	if err := os.MkdirAll(cfg.Server.SpoolDir, 0o755); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("spool dir: %w", err)
	}
	// Anything left in the spool belongs to a deploy this process cannot finish, since a run's
	// scratch directory dies with the replica that made it.
	if err := clearDir(cfg.Server.SpoolDir); err != nil {
		log.Warn("could not clear spool dir", "dir", cfg.Server.SpoolDir, "error", err)
	}

	now := time.Now
	base := publicBaseURL(cfg)
	authn, err := buildAuth(ctx, cfg, st, base, now, log)
	if err != nil {
		_ = st.Close()
		return nil, err
	}

	metrics := obs.NewMetrics(nil)
	// The cache directory is a deployment concern. An unusable directory stops startup; failures
	// after startup are observed here and fall through to the bucket without affecting readiness.
	// The hook owns the log and counter even when Open recovers a missing file or an eviction fails.
	//
	// The counter sees every failure. The log sees one line per operation per five seconds, carrying
	// the count of what was dropped in between: a volume that fails on every request must not turn
	// the load gate's 5,000 requests per second into 5,000 warn lines per second. A digest mismatch
	// is keyed by its own message, which names the object and both digests, so distinct corrupt
	// objects are each reported and repeats of one are not.
	cacheLogs := obs.NewLogLimiter(cacheLogInterval)
	objects, err := diskcache.New(cfg.Cache.Dir, int64(cfg.Cache.MaxBytes),
		diskcache.OnError(func(op string, err error) {
			metrics.CacheError("object", op)
			level, key := slog.LevelWarn, op
			if errors.Is(err, diskcache.ErrMismatch) {
				level, key = slog.LevelError, err.Error()
			}
			ok, suppressed := cacheLogs.Allow(key)
			if !ok {
				return
			}
			log.Log(context.Background(), level, "object cache failed", "op", op, "error", err, "suppressed", suppressed)
		}))
	if err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("cache dir: %w", err)
	}
	checker := slug.NewChecker(cfg.Slugs.Reserved)
	rules := retention.RulesFrom(cfg.Retention)
	limits := deploy.Limits{
		MaxFiles:      cfg.Deploy.MaxFiles,
		MaxFileBytes:  int64(cfg.Deploy.MaxFileBytes),
		MaxTotalBytes: int64(cfg.Deploy.MaxTotalBytes),
	}

	// The site host's lookup, which is the one that sees deleted rows: a visitor who followed a link
	// to a site that has since been deleted is told that, rather than that the name was never used
	// (spec 5.2). The control plane keeps GetBySlug, where a deleted row is invisible and the name is
	// free again. The visitor is authenticated before this runs, so the deletion is named only to a
	// member, and spec 12 already lets any member read any site.
	slugCache := serve.NewSlugCache(func(ctx context.Context, s string) (*store.Site, error) {
		return st.Sites().GetBySlugIncludingDeleted(ctx, s)
	}, slugCacheTTL, now)
	manifests := serve.NewManifestCache(bl, int64(cfg.Cache.ManifestMaxBytes), metrics)

	// The uploader writes objects through the same blob store the service cleans up with. Two
	// stores here would leave a failed deploy's objects behind, deleted from somewhere they never
	// were.
	svc := &deploy.Service{
		Store:           st,
		Blob:            bl,
		Uploader:        &deploy.Uploader{Blob: bl, Concurrency: cfg.Deploy.UploadConcurrency, SpoolDir: cfg.Server.SpoolDir, Metrics: metrics},
		Limits:          limits,
		MaxZipBytes:     int64(cfg.Deploy.MaxZipBytes),
		MaxConcurrent:   cfg.Deploy.MaxConcurrentDeploys,
		LeaseTTL:        cfg.Deploy.LeaseTTL.D(),
		RunTimeout:      cfg.Server.Timeouts.Upload.D(),
		Retention:       rules,
		Slugs:           checker,
		MaxSitesPerUser: cfg.Limits.MaxSitesPerUser,
		SpoolDir:        cfg.Server.SpoolDir,
		Now:             now,
		Log:             log.With("component", "deploy"),
		Metrics:         metrics,
		OnChange:        slugCache.Invalidate,
	}
	svc.Init()

	// GracePeriod has no zero-value guard, unlike the reaper's other fields, and a zero grace period
	// purges a superseded deploy's objects on the first tick after the flip, underneath requests
	// that are still serving it. OnChange is the slug cache, or an expiry or delete stays invisible
	// on this replica until the entry's TTL lapses.
	rp := &reaper.Reaper{
		Store:       st,
		Blob:        bl,
		Interval:    cfg.Reaper.Interval.D(),
		GracePeriod: cfg.Deploy.SupersededGracePeriod.D(),
		KeepHistory: cfg.Deploy.KeepHistory,
		// PurgeGrace is twice the slug cache TTL: every replica's cache entry has lapsed and is
		// answering 404 for the site before its objects are purged, rather than 503 from whichever
		// replica still has the old entry cached.
		PurgeGrace: 2 * slugCacheTTL,
		LeaseTTL:   reaperLeaseTTL,
		Now:        now,
		Log:        log.With("component", "reaper"),
		Metrics:    metrics,
		OnChange:   slugCache.Invalidate,
	}

	siteHandler := serve.New(
		serve.Config{
			DashboardURL:   cfg.Server.PublicOrigin(),
			MaxObjectBytes: int64(cfg.Cache.MaxObjectBytes),
		},
		// What the site host reads past its slug cache when a slug resolves to a row with no deploy
		// serving: the row again, by id, and the site's newest deploy, which is what tells a first
		// deploy that is running from one that failed. The reader is the serve package's own, rather
		// than a lookup assembled here, so the selection that decides which page a visitor sees has
		// one implementation and its tests exercise that one.
		// And who a site may be shown to. The visitor principal on a site host carries a user id and
		// nothing else, so the admin flag is the store's to say rather than the cookie's, which is
		// what this reader is for.
		slugCache, manifests, serve.NewStoreSiteReader(st), serve.NewStoreAccess(st, now), objects, bl,
		authn.visitor, now, metrics, log.With("component", "serve"))

	draining := make(chan struct{})
	apiHandler := api.New(api.Deps{
		Store:           st,
		Deploys:         svc,
		Auth:            authn.control,
		Blob:            bl,
		Slugs:           checker,
		Retention:       rules,
		SiteURL:         cfg.Server.SiteURL,
		PreviewURL:      cfg.Server.PreviewURL,
		PublicOrigin:    cfg.Server.PublicOrigin(),
		MaxZipBytes:     int64(cfg.Deploy.MaxZipBytes),
		LongPollMax:     cfg.Server.Timeouts.LongPollMax.D(),
		UploadTimeout:   cfg.Server.Timeouts.Upload.D(),
		Now:             now,
		Log:             log.With("component", "api"),
		OnChange:        slugCache.Invalidate,
		MaxCommentBytes: cfg.Social.MaxCommentBytes,
		MaxAvatarBytes:  int64(cfg.Profiles.MaxAvatarBytes),
		MaxBioBytes:     cfg.Profiles.MaxBioBytes,
		TokenDefaultTTL: cfg.Tokens.DefaultTTL.D(),
		TokenMaxTTL:     cfg.Tokens.MaxTTL.D(),
		OnUserChange:    authn.onUserChange,
		Draining:        draining,
		Instance:        api.InstanceFromConfig(cfg, version.Version),
	})

	// The discovery document is built once, from the same base URL the cookie codec's scheme is read
	// from, so what it tells a client to send is what this server sets.
	docs, err := api.Docs(base)
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	// renewing mounts cookie renewal over one route's handler. It is scoped to the routes that use the
	// session, the API subtree and the dashboard, rather than wrapping the whole mux: the discovery
	// routes answer Cache-Control: public, RFC 9111 section 7.3 lets a shared cache store a response
	// carrying Set-Cookie, and a renewal there would put one caller's session and visitor cookies in
	// a body a cache may hand to the next caller. Keeping the auth routes out of it also means a
	// logout past half the TTL no longer re-issues the pair it is about to clear. In none mode there
	// is no session authenticator and nothing is wrapped. Each wrapper sits inside the mux and hands
	// the request on unchanged, so the per-endpoint route label the mux sets on that same request
	// pointer still reaches the metrics middleware above.
	renewing := func(h http.Handler) http.Handler {
		if authn.sessions == nil {
			return h
		}
		return authn.sessions.Renew(h)
	}
	controlMux := http.NewServeMux()
	controlMux.Handle("/api/v1/", renewing(apiHandler))
	// The auth routes and the four discovery routes are public (spec section 10): they mount outside
	// the authentication middleware, which lives inside api.New. The API subtree is what requires a
	// session or a token; the dashboard and the fallback below are deliberately public too, the first
	// because the page itself decides what to show a signed-out visitor and the second because a 404
	// reveals nothing.
	authn.login.Routes(controlMux)
	for _, p := range []string{"GET /docs", "GET /docs/agents.md", "GET /openapi.json", "GET /llms.txt"} {
		controlMux.Handle(p, docs)
	}
	// The dashboard owns every control-plane path the API, auth and discovery routes do not: it serves
	// the single-page app for a route and problem+json for a file name it does not have. The problem
	// writer is passed in rather than copied, so internal/web keeps no RFC 9457 writer of its own.
	dashboard := web.Handler(api.WriteProblem)
	// The dashboard's own document is inside the renewal wrapper: a page load is exactly the request
	// that should keep a live tab's session alive. The site hosts renew their own inside
	// serve.CookieVisitor.
	controlMux.Handle("GET /{$}", renewing(api.SecurityHeaders(dashboard)))
	// The fallback is deliberately outside the renewal wrapper. The API router registers nothing at /,
	// and only the four exact discovery paths are mounted above, so without it every other
	// control-plane path, /docs/anything-else included, would answer with net/http's plain-text 404
	// instead of a problem document; and every hashed asset is served through here. An immutable,
	// publicly cacheable asset response carrying Set-Cookie is exactly what RFC 9111 section 7.3 lets
	// a shared cache hand to the next caller, which is why only the exact root above renews.
	controlMux.Handle("/", api.SecurityHeaders(dashboard))

	// The three dependencies a request needs: the metadata store, the object store and the spool
	// directory every deploy stages its upload in. The answer is cached for readyCacheTTL, so a busy
	// load balancer cannot turn the probe into traffic of its own, and the spool check belongs inside
	// that cache with the other two rather than beside it: one probe per five seconds per replica is
	// what makes a filesystem call affordable here.
	health := obs.NewHealth(func(ctx context.Context) error {
		if err := st.Ping(ctx); err != nil {
			return fmt.Errorf("store: %w", err)
		}
		// blob.Store.Health and not a Head of a probe key. A key-level Head could not answer this:
		// a missing object is the ordinary case, so it has to be treated as healthy, and on S3 a
		// bucket that does not exist and an endpoint that is not the bucket's answer the same bare
		// 404 as a missing object. So readiness answered 200 for a nonexistent bucket while every
		// deploy would have failed. Health requires a positive answer about the container itself.
		if err := bl.Health(ctx); err != nil {
			return fmt.Errorf("blob: %w", err)
		}
		if err := spoolWritable(cfg.Server.SpoolDir); err != nil {
			return fmt.Errorf("spool: %w", err)
		}
		return nil
	}, readyCacheTTL)
	ops := http.NewServeMux()
	ops.HandleFunc("GET /healthz", health.Healthz)
	ops.HandleFunc("GET /readyz", health.Readyz)

	// One metrics middleware per host class, each directly around its own mux: the route label comes
	// from r.Pattern, which the mux sets on the request pointer it is handed, and every r.WithContext
	// in between makes a shallow copy the mux would write into instead.
	controlTree := hostTree(metrics, log, "control", patternRoute, controlMux)
	siteTree := hostTree(metrics, log, "site", constantRoute("site"), siteHandler)
	// The ops mux carries the kubelet's probes, which are not request traffic and would only add a
	// series per probe, so it is recovered but not counted.
	opsTree := obs.Recover(log)(ops)

	handler := obs.RequestID(NewRouter(cfg.Server.BaseDomain, opsTree, controlTree, siteTree))

	return &App{cfg: cfg, log: log, store: st, metrics: metrics, deploys: svc, reaper: rp, handler: handler,
		health: health, draining: draining}, nil
}

// hostTree wraps one host class's handler. Recover is mounted inside the metrics middleware because
// Metrics.HTTP records after next.ServeHTTP with no defer, so a panic escaping it goes uncounted.
// Neither wrapper replaces the request, so the mux below still sets r.Pattern where metrics reads it.
func hostTree(m *obs.Metrics, log *slog.Logger, hostClass string, route func(*http.Request) string, h http.Handler) http.Handler {
	return m.HTTP(hostClass, route)(obs.Recover(log)(h))
}

// patternRoute labels a request with the mux pattern it matched, which is bounded by the routing
// table. An unmatched request is folded into one series rather than labelled with its path.
func patternRoute(r *http.Request) string {
	if r.Pattern != "" {
		return r.Pattern
	}
	return "unmatched"
}

// constantRoute labels every request of a host class the same. Site hosts serve arbitrary paths, so
// anything derived from the URL would grow a histogram per file and never shrink.
func constantRoute(name string) func(*http.Request) string {
	return func(*http.Request) string { return name }
}

// spoolWritable establishes that the spool directory can still take a file, which is what every
// deploy does first: internal/deploy spools the upload there before it reads a byte of the zip. It
// is the readiness probe's third dependency, and it earned its place. Docker remounts a tmpfs mode
// 755 on start where it was 1777 on create, so a stopped and started stack comes back with a spool
// its unprivileged user cannot write in; the MkdirAll in Build still succeeds, because the directory
// is there, and without this check readiness answers 200 while every deploy answers 500.
//
// The probe runs at the kubelet's interval on every replica, so it is the cheapest thing that
// actually establishes the property: one create of an empty file and one unlink, no bytes written
// and no fsync. Asking the kernel for the permission bits instead would answer a different question,
// since a read-only mount, a full filesystem and a directory that has gone missing all refuse a
// create while the mode says write. Nothing is left behind, which matters as much: the spool is an
// emptyDir a 500MB deploy needs the room in.
//
// It takes no context deliberately. A create that is merely slow returns and reports the truth, so a
// loaded disk cannot make this a false negative; a filesystem wedged for longer than the kubelet's
// own probe timeout fails that probe from the outside, which is the same answer this would have
// given and the correct one, because a spool that cannot be written in that time cannot serve a
// deploy either.
func spoolWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".readyz-*")
	if err != nil {
		return err
	}
	name := f.Name()
	err = f.Close()
	// A directory that takes a create and refuses the unlink is not one a deploy can use: the spool
	// would grow by a file per probe and by every file a deploy spools. So it is reported rather than
	// logged and passed over, and the file it names is the evidence.
	if rmErr := os.Remove(name); rmErr != nil && err == nil {
		err = rmErr
	}
	return err
}

// clearDir removes the contents of dir but not dir itself.
func clearDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Handler is the main listener's handler: ops, control plane and site hosts.
func (a *App) Handler() http.Handler { return a.handler }

// MetricsHandler is the metrics listener's handler. It is never mounted on the main listener.
func (a *App) MetricsHandler() http.Handler { return a.metrics.Handler() }

// Addr is the address the main listener bound, empty until Run has begun serving. A configured port
// of 0 is resolved by the kernel, and this is where it becomes visible.
func (a *App) Addr() string {
	s, _ := a.addr.Load().(string)
	return s
}

// Run serves the main and metrics listeners and runs the reaper until ctx is cancelled, then drains.
func (a *App) Run(ctx context.Context) error {
	// Request contexts hang off reqCtx, not off ctx: Plan 2's decision 9 leaves an upload that can
	// still finish inside its own budget alone when SIGTERM arrives, so cancelling them is the
	// drain's last resort rather than its first move.
	reqCtx, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()
	// handlers counts the goroutines inside the application handler. Forcing a listener closed does
	// not join them, and a handler still running can reach the store that Close is about to release.
	var handlers inflight

	main := NewHTTPServer(reqCtx, a.cfg.Server.Listen, handlers.track(a.handler), a.cfg.Server.Timeouts.ReadHeader.D(), a.cfg.Server.Timeouts.Idle.D())
	// BaseContext is handed the listener net/http is about to serve, which is the only place the
	// bound address can be read. The context it returns is the one NewHTTPServer set; this only
	// observes on the way past.
	base := main.BaseContext
	main.BaseContext = func(ln net.Listener) context.Context {
		a.addr.Store(ln.Addr().String())
		return base(ln)
	}
	metricsMux := http.NewServeMux()
	metricsMux.Handle("GET /metrics", a.metrics.Handler())
	metricsSrv := NewHTTPServer(reqCtx, a.cfg.Server.MetricsListen, metricsMux, metricsReadHeaderTimeout, metricsIdleTimeout)

	errCh := make(chan error, 2)
	go func() { errCh <- main.ListenAndServe() }()
	go func() { errCh <- metricsSrv.ListenAndServe() }()

	rctx, cancelReaper := context.WithCancel(ctx)
	reaperDone := make(chan struct{})
	go func() {
		defer close(reaperDone)
		a.reaper.Run(rctx)
	}()
	a.log.Info("dropshelf listening", "addr", a.cfg.Server.Listen, "metrics", a.cfg.Server.MetricsListen, "base_domain", a.cfg.Server.BaseDomain)

	var runErr error
	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			runErr = err
		}
	case <-ctx.Done():
	}

	// Spec 10.2: readiness fails first so the load balancer stops sending traffic, long polls are
	// told to answer, the reaper stops, and then two drains run side by side: the listeners get
	// timeouts.default for in-flight requests, and background deploys get timeouts.shutdown before
	// the ones still running are cancelled and recorded as failed. Nothing touches the store after
	// both have finished, and Close runs after that. The listener drain is the one written out here
	// rather than in a goroutine of its own, because what happens when it runs out of time, below,
	// is what makes the deploy join underneath it mean anything.
	a.log.Info("draining", "listeners", a.cfg.Server.Timeouts.Default.D(), "deploys", a.cfg.Server.Timeouts.Shutdown.D())
	a.health.SetShuttingDown()
	close(a.draining)
	cancelReaper()

	// The deploy drain runs alongside the listener drain, on its own budget.
	var drains sync.WaitGroup
	drains.Add(1)
	go func() {
		defer drains.Done()
		deployCtx, cancel := context.WithTimeout(context.Background(), a.cfg.Server.Timeouts.Shutdown.D())
		defer cancel()
		a.deploys.Shutdown(deployCtx)
	}()

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), a.cfg.Server.Timeouts.Default.D())
	mainErr := main.Shutdown(shutdownCtx)
	metricsErr := metricsSrv.Shutdown(shutdownCtx)
	cancelShutdown()
	if mainErr != nil || metricsErr != nil {
		a.log.Warn("listener shutdown reported an error", "main", mainErr, "metrics", metricsErr)
	}
	// A Shutdown that reports its deadline left the connections open and their handlers running, and
	// an upload handler's own deadline is far longer than this budget, so it can still be reading a
	// body or calling into the deploy service and the store. The requests are cancelled first, which
	// is decision 9's one exception: the budget that decision was protecting is already gone. Then the
	// listeners are forced closed, because a cancelled context does not reach a handler blocked on a
	// socket read and only a closed connection ends that. Then the handlers are joined, because
	// closing a connection does not wait for the goroutine serving it. Only after all three does
	// joining the deploy service mean anything, and only then may Close release the store.
	forced := errors.Is(mainErr, context.DeadlineExceeded) || errors.Is(metricsErr, context.DeadlineExceeded)
	if forced {
		cancelRequests()
		if err := main.Close(); err != nil {
			a.log.Warn("forcing the main listener closed", "error", err)
		}
		if err := metricsSrv.Close(); err != nil {
			a.log.Warn("forcing the metrics listener closed", "error", err)
		}
		joinCtx, cancelJoin := context.WithTimeout(context.Background(), forcedJoinBudget)
		joined := handlers.join(joinCtx)
		cancelJoin()
		if !joined {
			// Nothing below can wait for what is stuck. The deploy joins hold the store open only for a
			// handler that holds a deploy admission; a handler wedged anywhere else is not counted by
			// them, so Close may run underneath it and that handler's next store call fails. This log
			// line is the whole remedy: the pod's termination grace period is the outer bound either
			// way, and refusing to exit would only trade a failed call for a SIGKILL.
			a.log.Error("handlers still running after the forced close", "handlers", handlers.count(), "budget", forcedJoinBudget)
		}
	}
	// Both deploy joins land here. The first is the drain on its own budget; the second covers a
	// request that had been admitted but had not launched its run when the drain began, which the
	// listeners above are what ended. Nothing can start a deploy any more, because Shutdown left the
	// service refusing them, so once these return the store has no users left and Close may run.
	drains.Wait()
	a.deploys.Wait()
	<-reaperDone
	a.log.Info("drain complete", "forced", forced)
	return runErr
}

// inflight counts the handler goroutines a server is running, so a drain that had to force its
// listeners closed can wait for them: closing a connection does not join the goroutine serving it,
// and that goroutine can still reach the store.
//
// It is a mutex and a counter rather than a sync.WaitGroup deliberately. The join runs while
// connections are being closed under handlers that may still be dispatching a request read from a
// connection's buffer, and sync.WaitGroup forbids an Add that takes the counter off zero while a
// Wait is in progress. A counter has no such rule, and net/http's own Shutdown polls for the same
// reason.
type inflight struct {
	mu sync.Mutex
	n  int
}

// track wraps h so that every request in it is counted for as long as the handler runs.
func (i *inflight) track(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i.mu.Lock()
		i.n++
		i.mu.Unlock()
		defer func() {
			i.mu.Lock()
			i.n--
			i.mu.Unlock()
		}()
		h.ServeHTTP(w, r)
	})
}

func (i *inflight) count() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.n
}

// join waits until no handler is running or ctx is done, and reports whether the handlers are gone.
func (i *inflight) join(ctx context.Context) bool {
	for {
		if i.count() == 0 {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(forcedJoinPoll):
		}
	}
}

// Close releases the store. It must not be called before Run has returned.
func (a *App) Close() error { return a.store.Close() }
