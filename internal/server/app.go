package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dropshelf/dropshelf/internal/api"
	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob"
	blobfs "github.com/dropshelf/dropshelf/internal/blob/fs"
	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/reaper"
	"github.com/dropshelf/dropshelf/internal/retention"
	"github.com/dropshelf/dropshelf/internal/serve"
	"github.com/dropshelf/dropshelf/internal/slug"
	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/sqlite"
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
	// metricsReadHeaderTimeout and metricsIdleTimeout apply to the metrics listener only. It never
	// carries an upload or a long poll, so it does not share the main listener's configured values.
	metricsReadHeaderTimeout = 10 * time.Second
	metricsIdleTimeout       = 60 * time.Second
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
		return nil, errors.New("database.driver postgres arrives in Plan 2; use sqlite")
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

func openBlob(cfg *config.Config) (blob.Store, error) {
	switch cfg.Storage.Driver {
	case "fs":
		return blobfs.New(cfg.Storage.FS.Root)
	case "s3":
		return nil, errors.New("storage.driver s3 arrives in Plan 2; use fs")
	default:
		return nil, fmt.Errorf("unknown storage.driver %q", cfg.Storage.Driver)
	}
}

// Build constructs the application. It runs migrations when database.autoMigrate is true.
func Build(ctx context.Context, cfg *config.Config, log *slog.Logger) (*App, error) {
	if cfg.Auth.Provider != "none" {
		return nil, errors.New("auth.provider oidc arrives in Plan 2; use none")
	}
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
	bl, err := openBlob(cfg)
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
	none, err := auth.NewNone(ctx, st, now())
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	log.Warn("auth.provider is none: every request is the local admin; the dashboard and every site are open")

	metrics := obs.NewMetrics(nil)
	checker := slug.NewChecker(cfg.Slugs.Reserved)
	rules := retention.RulesFrom(cfg.Retention)
	limits := deploy.Limits{
		MaxFiles:      cfg.Deploy.MaxFiles,
		MaxFileBytes:  int64(cfg.Deploy.MaxFileBytes),
		MaxTotalBytes: int64(cfg.Deploy.MaxTotalBytes),
	}

	slugCache := serve.NewSlugCache(func(ctx context.Context, s string) (*store.Site, error) {
		return st.Sites().GetBySlug(ctx, s)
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
		LeaseTTL:    reaperLeaseTTL,
		Now:         now,
		Log:         log.With("component", "reaper"),
		Metrics:     metrics,
		OnChange:    slugCache.Invalidate,
	}

	siteHandler := serve.New(
		serve.Config{
			DashboardURL:     cfg.Server.PublicOrigin(),
			MaxObjectBytes:   int64(cfg.Cache.MaxObjectBytes),
			ObjectCacheBytes: int64(cfg.Cache.MaxBytes),
		},
		slugCache, manifests, bl, serve.OpenVisitor{Auth: none}, now, metrics, log.With("component", "serve"))

	draining := make(chan struct{})
	apiHandler := api.New(api.Deps{
		Store:         st,
		Deploys:       svc,
		Auth:          none,
		Slugs:         checker,
		Retention:     rules,
		SiteURL:       cfg.Server.SiteURL,
		PublicOrigin:  cfg.Server.PublicOrigin(),
		MaxZipBytes:   int64(cfg.Deploy.MaxZipBytes),
		LongPollMax:   cfg.Server.Timeouts.LongPollMax.D(),
		UploadTimeout: cfg.Server.Timeouts.Upload.D(),
		Now:           now,
		Log:           log.With("component", "api"),
		OnChange:      slugCache.Invalidate,
		Draining:      draining,
	})

	control := http.NewServeMux()
	control.Handle("/api/v1/", apiHandler)
	control.Handle("GET /{$}", api.SecurityHeaders(http.HandlerFunc(placeholderDashboard)))
	// The API router registers nothing at /, so without this fallback every other control-plane
	// path would answer with net/http's plain-text 404 instead of a problem document.
	control.Handle("/", api.SecurityHeaders(http.HandlerFunc(notFoundProblem)))

	health := obs.NewHealth(func(ctx context.Context) error {
		if err := st.Ping(ctx); err != nil {
			return fmt.Errorf("store: %w", err)
		}
		// A missing key is a healthy answer from a reachable store, which is all this probes.
		if _, err := bl.Head(ctx, "_dropshelf/readyz"); err != nil && !errors.Is(err, blob.ErrNotFound) {
			return fmt.Errorf("blob: %w", err)
		}
		return nil
	}, readyCacheTTL)
	ops := http.NewServeMux()
	ops.HandleFunc("GET /healthz", health.Healthz)
	ops.HandleFunc("GET /readyz", health.Readyz)

	// One metrics middleware per host class, each directly around its own mux: the route label comes
	// from r.Pattern, which the mux sets on the request pointer it is handed, and every r.WithContext
	// in between makes a shallow copy the mux would write into instead.
	controlTree := hostTree(metrics, log, "control", patternRoute, control)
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

func notFoundProblem(w http.ResponseWriter, r *http.Request) {
	api.WriteProblem(w, r, http.StatusNotFound, "Not found", "")
}

func placeholderDashboard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>dropshelf</title>
<style>body{font-family:system-ui,sans-serif;max-width:40rem;margin:4rem auto;padding:0 1rem;color:#1f2328}</style>
<h1>dropshelf</h1><p>The dashboard arrives with Plan 3. The API is live at <code>/api/v1</code>; see <code>GET /api/v1/me</code>.</p>`))
}

// Handler is the main listener's handler: ops, control plane and site hosts.
func (a *App) Handler() http.Handler { return a.handler }

// MetricsHandler is the metrics listener's handler. It is never mounted on the main listener.
func (a *App) MetricsHandler() http.Handler { return a.metrics.Handler() }

// Run serves the main and metrics listeners and runs the reaper until ctx is cancelled, then drains.
func (a *App) Run(ctx context.Context) error {
	main := NewHTTPServer(a.cfg.Server.Listen, a.handler, a.cfg.Server.Timeouts.ReadHeader.D(), a.cfg.Server.Timeouts.Idle.D())
	metricsMux := http.NewServeMux()
	metricsMux.Handle("GET /metrics", a.metrics.Handler())
	metricsSrv := NewHTTPServer(a.cfg.Server.MetricsListen, metricsMux, metricsReadHeaderTimeout, metricsIdleTimeout)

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
	// both have finished, and Close runs after that.
	a.log.Info("draining", "listeners", a.cfg.Server.Timeouts.Default.D(), "deploys", a.cfg.Server.Timeouts.Shutdown.D())
	a.health.SetShuttingDown()
	close(a.draining)
	cancelReaper()

	var drains sync.WaitGroup
	drains.Add(2)
	go func() {
		defer drains.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), a.cfg.Server.Timeouts.Default.D())
		defer cancel()
		_ = main.Shutdown(shutdownCtx)
		_ = metricsSrv.Shutdown(shutdownCtx)
	}()
	go func() {
		defer drains.Done()
		deployCtx, cancel := context.WithTimeout(context.Background(), a.cfg.Server.Timeouts.Shutdown.D())
		defer cancel()
		a.deploys.Shutdown(deployCtx)
	}()
	drains.Wait()
	// A request that was still in flight during the parallel phase could have launched a deploy
	// after Shutdown had already swept, so the last runs are joined once the listeners are down and
	// no further request can arrive. Shutdown left the service cancelled, so any such run gives up
	// on its first blocking call rather than holding the process for its whole budget.
	a.deploys.Wait()
	<-reaperDone
	return runErr
}

// Close releases the store. It must not be called before Run has returned.
func (a *App) Close() error { return a.store.Close() }
