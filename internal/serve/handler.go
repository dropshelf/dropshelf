package serve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/diskcache"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
)

// errNoPrincipal is what the visitor branch reports when a VisitorAuth answers with neither a
// principal nor an error. It is deliberately not auth.ErrUnauthenticated: no credential was
// rejected, the implementation broke its contract, and a boundary that turns a refusal into a login
// challenge must not be told this was one. It mirrors auth.Require's guard on the control plane.
var errNoPrincipal = errors.New("serve: visitor authenticator returned no principal and no error")

// VisitorAuth authenticates a site visitor; Challenge answers when Authenticate fails. Authenticate
// must return a principal or an error, never neither. It may write a renewed cookie to w and must
// write nothing else.
type VisitorAuth interface {
	Authenticate(w http.ResponseWriter, r *http.Request) (*auth.Principal, error)
	Challenge(w http.ResponseWriter, r *http.Request)
}

// OpenVisitor adapts an always-succeeding Authenticator. Challenge is never reached but answers 401 for safety.
type OpenVisitor struct{ Auth auth.Authenticator }

func (o OpenVisitor) Authenticate(_ http.ResponseWriter, r *http.Request) (*auth.Principal, error) {
	return o.Auth.Authenticate(r)
}

// Challenge answers as a page rather than a browser error string, like every other answer a site
// host gives: whoever met it would be a person who followed a link. It offers no dashboard link and
// no login URL, because OpenVisitor is built only for auth.provider none, which has neither: it is
// handed an authenticator and nothing else.
func (o OpenVisitor) Challenge(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Referrer-Policy", referrerPolicy)
	RenderError(w, ErrorData{Status: http.StatusUnauthorized, Title: "Sign-in required",
		Detail: "This site is private, and this server has no sign-in page to send you to."})
}

// Config is what the site host is told about itself. MaxObjectBytes is the threshold above which an
// object streams from the bucket on every request rather than being cached; the cache's own bound is
// the cache's, set where it is built.
type Config struct {
	DashboardURL   string
	MaxObjectBytes int64
	// Secure is whether the instance is served over https, which decides the preview cookie's prefix
	// and Secure flag, the same rule auth.CookieName applies.
	Secure bool
}

// SiteReader is the store access a site host needs beyond its slug cache: one site's row, read by
// id, and that site's newest deploy. Both answers come from the store and neither is cached, because
// the only branch that reads them is the branch where a cached row is what put the truth out of
// reach. See siteAtOneMoment for the rule they are read under.
//
// Site answers for a soft-deleted row rather than hiding it, since a site deleted since this replica
// cached its row is an answer and not an absence, and returns store.ErrNotFound only when the row is
// gone. NewestDeploy returns store.ErrNotFound when the site has no deploy at all. Neither may
// return a nil value with a nil error.
type SiteReader interface {
	Site(ctx context.Context, siteID string) (*store.Site, error)
	NewestDeploy(ctx context.Context, siteID string) (*store.Deploy, error)
	// Deploy reads one deploy by id, for the preview cookie's check. store.ErrNotFound when missing.
	Deploy(ctx context.Context, id string) (*store.Deploy, error)
}

// StoreSiteReader is the one implementation of SiteReader, over the metadata store. internal/server
// wires it and this package's own tests use it, so there is no second copy of the newest-deploy
// selection able to drift away from the one that decides which page a visitor sees.
type StoreSiteReader struct {
	sites   store.SiteRepo
	deploys store.DeployRepo
}

// NewStoreSiteReader is the only way to build one, so no two callers can wire two behaviours.
func NewStoreSiteReader(st store.Store) StoreSiteReader {
	return StoreSiteReader{sites: st.Sites(), deploys: st.Deploys()}
}

// Site reads the row by primary key. Sites().Get answers for a soft-deleted row, which the lookup
// behind the slug cache does too, so the two see the same lifecycle states.
func (s StoreSiteReader) Site(ctx context.Context, siteID string) (*store.Site, error) {
	return s.sites.Get(ctx, siteID)
}

// NewestDeploy answers with the site's newest deploy. ListBySite is ordered newest first over the
// deploys(site_id, created_at) index and carries no LIMIT, so this reads and decodes every deploy of
// the site and keeps the first. That is affordable because of what a site is on this branch, one or
// two deploys, and not because of the query: a site with a long redeploy history would want a
// newest-only lookup in the store rather than this loop over its whole history.
func (s StoreSiteReader) NewestDeploy(ctx context.Context, siteID string) (*store.Deploy, error) {
	deps, err := s.deploys.ListBySite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if len(deps) == 0 {
		return nil, store.ErrNotFound
	}
	return &deps[0], nil
}

// Deploy reads one deploy row by primary key, which is what the preview cookie is checked against.
// It is never cached: the check has to see a purge or a status change the moment it lands, and it
// runs only on requests that carry the cookie, which is owner traffic.
func (s StoreSiteReader) Deploy(ctx context.Context, id string) (*store.Deploy, error) {
	return s.deploys.Get(ctx, id)
}

// Handler serves site hosts.
type Handler struct {
	cfg       Config
	sites     *SlugCache
	manifests *ManifestCache
	rows      SiteReader
	access    Access
	cache     *diskcache.Cache
	blob      blob.Store
	visitor   VisitorAuth
	now       func() time.Time
	metrics   *obs.Metrics
	log       *slog.Logger
}

// New builds the site host. Every argument is required, rows included: without it the holding page
// would be back to guessing which state a site with nothing serving is in. The cache is built by the
// caller because its directory is a deployment concern, and because a cache that cannot be created is
// a startup failure the caller has to report.
func New(cfg Config, sites *SlugCache, manifests *ManifestCache, rows SiteReader, access Access, cache *diskcache.Cache, b blob.Store, visitor VisitorAuth, now func() time.Time, m *obs.Metrics, log *slog.Logger) *Handler {
	return &Handler{cfg: cfg, sites: sites, manifests: manifests, rows: rows, access: access, cache: cache, blob: b, visitor: visitor, now: now, metrics: m, log: log}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.Header().Set("Referrer-Policy", referrerPolicy)
		RenderError(w, ErrorData{Status: http.StatusMethodNotAllowed, Title: "Method not allowed",
			Detail: "This site answers GET and HEAD requests only.", DashboardURL: h.cfg.DashboardURL})
		return
	}
	// Step 1: authenticate before anything reveals whether the slug exists. Only a refused credential
	// is answered with the challenge. Anything else is the authenticator failing to reach its store,
	// and sending an already signed-in visitor to the identity provider over a database blip is a
	// round trip that ends back here; a site host says 503 for its other dependency failures and says
	// it here too.
	p, err := h.visitor.Authenticate(w, r)
	if err == nil && p == nil {
		// A nil principal with a nil error breaks the contract above. Treating it as authenticated
		// would serve the site to nobody, so it takes the failure path rather than the challenge.
		err = errNoPrincipal
	}
	if err != nil {
		if !errors.Is(err, auth.ErrUnauthenticated) {
			// This boundary owns the line, and it is the only one: a VisitorAuth reports its failure by
			// returning it, not by logging it as well, or an outage would be two entries per request at
			// two different levels. The level is auth.LogLevelFor's, because an ordinary visitor
			// hanging up mid-request arrives here through this very branch, and an error per disconnect
			// buries the failures an operator has to act on. Every VisitorAuth is covered by putting it
			// here, including the bearer path underneath CookieVisitor.
			h.log.Log(r.Context(), auth.LogLevelFor(err), "visitor authentication failed", "host", r.Host, "error", err)
			h.unavailable(w)
			return
		}
		h.visitor.Challenge(w, r)
		return
	}
	slug := SlugFromContext(r.Context())
	now := h.now()

	// Step 2: resolve the site.
	site, err := h.sites.Get(r.Context(), slug)
	if errors.Is(err, store.ErrNotFound) {
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "unknown", DashboardURL: h.cfg.DashboardURL})
		return
	}
	if err != nil {
		h.log.Error("site lookup failed", "slug", slug, "error", err)
		h.unavailable(w)
		return
	}

	// Visibility (design 2026-09-14 section 5.4). A visitor who may not see the site is refused by
	// refuseView, which names the owner to a member and tells a principal with no user id what an
	// unknown name is told, so nothing about which names exist can leak that way (D22). This runs on
	// the cached row, which a visibility change invalidates through OnChange; grants are never cached.
	//
	// It sits ahead of answerFromRow rather than behind it, which is where the brief put it: the
	// pages that branch writes are about a site that exists, they name a deletion and the day it
	// happened, and giving one of them to a stranger would say a private name is taken. Everything
	// below it, the holding page, the manifest, the object cache and every header drawn from the
	// deploy, is out of reach for the same reason. Nothing above it reads the site: the authenticator
	// runs on the request alone and the slug lookup answers the same 404 for an unknown name.
	visible, err := h.access.CanView(r.Context(), p.UserID, site)
	if err != nil {
		h.log.Error("site access could not be decided", "slug", slug, "user", p.UserID, "error", err)
		h.unavailable(w)
		return
	}
	if !visible {
		h.refuseView(r.Context(), w, slug, p.UserID, site)
		return
	}

	if h.answerFromRow(w, slug, site, now) {
		return
	}

	// The two reserved preview paths, handled before anything static (design 2026-09-14 section 6.4).
	// They sit behind the visibility check above so that a stranger learns nothing from them, and
	// ahead of everything else because no upload may hold a path under _dropshelf/, so nothing a site
	// serves can be shadowed by putting them here.
	if isPreviewPath(r.URL.Path) {
		h.preview(w, r, p.UserID, slug, site)
		return
	}
	// The deploy this request serves is the live one unless a manager's preview cookie names another
	// (design 2026-09-14 section 6.4). The preview is decided before the nothing-serving branch so
	// that a draft on a site that has never published can be looked at.
	//
	// It does not weaken either visibility check. Only a manager previews, and CanManage is a subset
	// of CanView: internal/access.CanView answers yes to a manager before it looks at anything else,
	// so nobody sees through this cookie what they would be refused without it. The row the manager
	// is judged on is the cached one, which is the row ServeHTTP's own check used; the deploy it
	// names is re-read from the store on every request, so a purge or a foreign deploy is caught at
	// once. When a preview is running the nothing-serving branch is skipped and with it the re-read
	// row's own check, which is sound for the same reason: managing a site does not depend on the
	// fields that branch re-reads, and nothing but a manager gets past previewedDeploy.
	deployID, err := h.previewedDeploy(w, r, p.UserID, site)
	if err != nil {
		h.log.Error("preview cookie could not be checked", "slug", slug, "error", err)
		h.unavailable(w)
		return
	}
	previewing := deployID != ""
	if !previewing {
		if site.CurrentDeployID == nil {
			// The one state a row does not settle on its own. nothingServing establishes it from two
			// observations of its own and answers, or hands back the row it read when that row is further
			// along than the cached one. What comes back has a deploy serving and is neither deleted nor
			// expired, which is why the steps below can read it the way they read any other live row.
			site = h.nothingServing(w, r, slug, site.ID, p.UserID, now)
			if site == nil {
				return
			}
		}
		deployID = *site.CurrentDeployID
	}

	// Step 3: manifest.
	m, err := h.manifests.Get(r.Context(), site.ID, deployID)
	if err != nil {
		h.log.Error("manifest fetch failed", "slug", slug, "deploy", deployID, "error", err)
		h.unavailable(w)
		return
	}

	// Step 4: resolve the path. Resolve needs both forms, the decoded one to match the manifest and
	// the raw one to spot an encoded slash, which decoding would erase.
	res := Resolve(m, r.URL.Path, r.URL.RawPath)
	if res.Redirect != "" {
		// Redirect is a decoded manifest path, and an entry name may legally hold a "?", a "#", a
		// space or a "%". Written raw into Location, "/a?b/" would reach the browser as the path
		// "/a" with the query "b/", so the path is escaped before the real query is appended.
		loc := (&url.URL{Path: res.Redirect}).EscapedPath()
		if r.URL.RawQuery != "" {
			loc += "?" + r.URL.RawQuery
		}
		w.Header().Set("Cache-Control", "private, no-cache")
		// http.Redirect writes a short HTML body of its own, so the redirect is a site-host response
		// like any other and carries the same ban on sniffing.
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// A redirect is drawn from the previewed manifest like any other answer, so it carries the
		// preview's headers too: another version may not redirect this path at all.
		if previewing {
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Set("X-Dropshelf-Preview", deployID)
		}
		http.Redirect(w, r, loc, http.StatusFound)
		return
	}
	if res.Path == "" {
		// The page says only that this site has no such path, so there is no version-specific content
		// on it and RenderNotFound's private, no-cache is what it keeps. The preview header is still
		// set, because which paths exist is the previewed version's answer and not the live one's.
		if previewing {
			w.Header().Set("X-Dropshelf-Preview", deployID)
		}
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "path", DashboardURL: h.cfg.DashboardURL})
		return
	}

	// Steps 5 and 6: headers, preconditions, body.
	key := deploy.ObjectKey(site.ID, deployID, res.Path)
	etag := `"` + res.Entry.SHA256 + `"`
	hdr := w.Header()
	// Setting the type from the manifest is what keeps ServeContent from sniffing, and a sniff would
	// cost an extra Get through the range reader.
	hdr.Set("Content-Type", res.Entry.ContentType)
	hdr.Set("ETag", etag)
	hdr.Set("Cache-Control", "private, no-cache")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Referrer-Policy", referrerPolicy)
	// A previewed body is one person's view of a version nobody else is being shown, so it is never
	// stored, not even by that person's own browser, and it names the version it came from. These
	// lines are here rather than in each branch below because every answer that follows, the 304, the
	// custom 404 and the object itself, is drawn from the previewed manifest and needs both.
	if previewing {
		hdr.Set("Cache-Control", "private, no-store")
		hdr.Set("X-Dropshelf-Preview", deployID)
	}

	if res.Custom404 {
		h.serveCustom404(w, r, key, res.Entry)
		return
	}
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	modTime := site.UpdatedAt
	if res.Entry.Size <= h.cfg.MaxObjectBytes {
		f, err := h.cachedFile(r.Context(), key, res.Entry)
		if err == nil {
			// A read-only file out of the cache; its close reports nothing about the bytes sent.
			defer func() { _ = f.Close() }()
			http.ServeContent(w, r, "", modTime, f)
			return
		}
		if !errors.Is(err, diskcache.ErrCache) {
			h.objectError(w, key, err)
			return
		}
		// The cache failed and said so. The bytes are still in the bucket, and the streaming branch
		// below reads them from there: a broken cache volume makes this replica slower, not wrong.
	}
	// The manifest is the authority for size, so the reader never needs a Head to learn it.
	rd := blob.NewRangeReader(r.Context(), h.blob, key, res.Entry.Size)
	// RangeReader.Close only releases the read-only body it holds and always reports nil.
	defer func() { _ = rd.Close() }()
	http.ServeContent(w, r, "", modTime, rd)
}

// referrerPolicy is sent on every site-host response that has a body of its own.
const referrerPolicy = "strict-origin-when-cross-origin"

// notFoundPage and publishingPage render the branded pages with the one header pages.go does not set.
// The policy belongs to the site host rather than to the templates, so it is applied here and
// pages.go stays a renderer that any caller can use.
func (h *Handler) notFoundPage(w http.ResponseWriter, d NotFoundData) {
	w.Header().Set("Referrer-Policy", referrerPolicy)
	RenderNotFound(w, http.StatusNotFound, d)
}

// refuseView writes the page a visitor who may not view the site is owed, and it is the only place
// that decides which one, so the two checks that call it cannot drift apart.
//
// A principal carrying no user id is told exactly what an unknown name is told, byte for byte, which
// is D22 as it was written. That branch is defence in depth rather than the visitor a person meets:
// ServeHTTP authenticates before the slug is resolved, so CookieVisitor challenges a visitor with no
// credential long before this, and the none provider authenticates everyone as the local admin. What
// can still arrive here is an authenticator that admits a principal with no id, which internal/access
// calls nobody, and nobody must not be able to learn from this page that a name is taken.
//
// A signed-in visitor is told that the site exists, that they may not open it, and who owns it. That
// is not a leak of anything they could not already establish: every API route sits behind
// auth.Require, the availability check included, so a member can already learn from the dashboard
// that a private site's name is taken (design 2026-09-14, 5.1 and D22). What it buys is the way out
// of the dead end, a name to ask. The owner's name alone goes on the page: an address is a fact
// about a person rather than about the site, and an id is of no use to a reader.
//
// A store that cannot answer for the owner is not allowed to cost the visitor their answer. The page
// is rendered without a name, which still says the site exists and is restricted, and the failure is
// logged where an operator will see it.
func (h *Handler) refuseView(ctx context.Context, w http.ResponseWriter, slug, userID string, site *store.Site) {
	if userID == "" {
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "unknown", DashboardURL: h.cfg.DashboardURL})
		return
	}
	owner, err := h.access.OwnerName(ctx, site)
	if err != nil {
		h.log.Error("site owner could not be read", "slug", slug, "site", site.ID, "error", err)
		owner = ""
	}
	h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "restricted", Owner: owner, DashboardURL: h.cfg.DashboardURL})
}

func (h *Handler) publishingPage(w http.ResponseWriter, d PublishingData) {
	w.Header().Set("Referrer-Policy", referrerPolicy)
	RenderPublishing(w, d)
}

// expired reports whether the row's retention window has closed as of now.
func expired(site *store.Site, now time.Time) bool {
	return site.ExpiresAt != nil && !now.Before(*site.ExpiresAt)
}

// rowSettles reports whether a site row decides a request without the deploys being consulted: it is
// soft-deleted or expired, which answerFromRow writes, or it has a deploy serving, which is served.
// A live row with nothing serving is the only row that needs a second observation, and it is what
// sends a request into nothingServing.
func rowSettles(site *store.Site, now time.Time) bool {
	return site.DeletedAt != nil || expired(site, now) || site.CurrentDeployID != nil
}

// answerFromRow writes the answer a site row gives on its own and reports whether it gave one. A
// soft-deleted row and an expired one each say everything a visitor is owed, and neither claim
// depends on anything outside the row.
//
// Both rows a request can be decided by go through it: the one the slug cache answered with, and the
// one nothingServing re-read from the store. A row is judged by its own state that way, never by
// another row's, which is the same rule the pairing below is built on.
func (h *Handler) answerFromRow(w http.ResponseWriter, slug string, site *store.Site, now time.Time) bool {
	switch {
	case site.DeletedAt != nil:
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: reasonOf(site.DeletedReason),
			When: site.DeletedAt.Format(time.RFC1123), DashboardURL: h.cfg.DashboardURL})
		return true
	case expired(site, now):
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "expired",
			When: site.ExpiresAt.Format(time.RFC1123), DashboardURL: h.cfg.DashboardURL})
		return true
	}
	return false
}

// siteMoment is the pair of observations every answer below is drawn from: one site's row and that
// site's newest deploy, read so that both were true at the same moment. newest is nil when the site
// has no deploy at all, which is an answer rather than a failure.
type siteMoment struct {
	row    *store.Site
	newest *store.Deploy
}

// siteAtOneMoment reads that pair, and it is the whole rule this branch exists to keep:
//
//	an answer about a site may only combine observations that were true at the same moment.
//
// Two observations decide what a visitor of a site with nothing serving is owed, and the row a
// request arrives here with is not one of them: it comes from the slug cache and may be up to that
// cache's TTL behind the store. Pair that row with a deploy read now and the pair describes a
// moment that never existed. A first deploy goes live on another replica, a redeploy fails behind
// it, and this replica pairs a stale "nothing is serving" with a fresh "the newest deploy failed" and
// tells the visitor of a live site that nothing was ever published, on a page that carries no
// refresh and so never corrects itself.
//
// So both observations are re-read here, past the cache, and the order of the two reads is what
// makes them agree. It is not interchangeable:
//
//   - The newest deploy is read first and the row second, which is sound because
//     sites.current_deploy_id goes from null to a deploy id once and is never written back to null
//     while the row lives. What holds that up is the store's API rather than the deploy path's own
//     care: store.SiteRepo.SetCurrentDeploy is the only method that writes the column, it names that
//     column and updated_at and carries nothing else, and its one caller is the swap in
//     internal/deploy, which two paths reach: the flip at the end of an upload, and the publish of a
//     kept version. Both pass the id of a deploy they have just made live, so the column moves from
//     one version's id to another's, an older version's included, and never back to null. A site has
//     at most one pending deploy at a time, so one flip is serialised against the next. Every other write to a
//     site row is field-scoped too and does not carry the column: retention goes through
//     SetRetention, and the lifecycle columns belong to SoftDelete, SoftDeleteUnpublished,
//     ClaimExpired and ClaimForPurge. So a row that says nothing is serving when it is read said the
//     same at every earlier moment, the deploy read above included. Read the other way round the
//     pair guarantees nothing, because a first deploy can go live and a redeploy fail in the gap
//     between the two reads, which is exactly the race above.
//
//     This was not always true, and the earlier version of this comment claimed it from the deploy
//     path alone. The retention change in internal/api read a site row, decoded a request body off
//     the network and wrote the row back whole, so a flip inside that window was reverted and the
//     column did go back to null on a published site. The flip itself then wrote the row whole from
//     a copy it re-read inside its own transaction, which on Postgres takes no row lock, so it
//     reverted a concurrent retention change the same way. Both are why every writer of the column
//     is a statement that names it, which is what this names in turn.
//
//   - The row is read by site id rather than by slug. A purged slug can be taken by a new site, and a
//     row fetched by name would then answer for a different site than the deploy did.
//
// store.ErrNotFound can only come from the row read: NewestDeploy's is the site with no deploy, which
// is reported as a nil newest instead. The cost is two indexed row reads on a path that serves no
// files, which is why neither needs a cache of its own. A request for a site that is live reaches it
// only while this replica holds a row from before the flip, and such a request drops that row, so the
// pair is read once per stale entry rather than once per request.
func (h *Handler) siteAtOneMoment(ctx context.Context, siteID string) (siteMoment, error) {
	newest, err := h.rows.NewestDeploy(ctx, siteID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		newest = nil
	case err != nil:
		return siteMoment{}, fmt.Errorf("newest deploy of site %s: %w", siteID, err)
	case newest == nil:
		// A nil deploy with a nil error breaks SiteReader's contract: a site with no deploy is
		// store.ErrNotFound. Reading a status off the nil would panic and assuming one is what this
		// branch exists to stop, so it is a failure the caller logs as the fault it is. It mirrors
		// errNoPrincipal's guard on the authenticator.
		return siteMoment{}, fmt.Errorf("newest deploy of site %s: reader answered with no deploy and no error", siteID)
	}
	row, err := h.rows.Site(ctx, siteID)
	if err != nil {
		return siteMoment{}, fmt.Errorf("row of site %s: %w", siteID, err)
	}
	if row == nil {
		return siteMoment{}, fmt.Errorf("row of site %s: reader answered with no site and no error", siteID)
	}
	return siteMoment{row: row, newest: newest}, nil
}

// nothingServing answers a site whose cached row has no deploy serving. The row alone cannot tell a
// first deploy that is running from one that failed: both leave exactly this row, and they owe a
// visitor opposite answers, since one is worth waiting for and the other never resolves. The site's
// newest deploy is what separates them, so it is read here rather than assumed, under the rule on
// siteAtOneMoment.
//
// It returns nil when it has written the answer, and a row when that row still has to be served: the
// re-read found a deploy serving, so the cached row was simply behind. Whatever it returns, no answer
// it gives is drawn from the cached row.
//
// Which is exactly why the visitor is judged again here, against the row this function read. The
// check in ServeHTTP ran on the cached row, and a cached row is only invalidated on the replica that
// handled the write: another replica can hold a row that says public with nothing serving while the
// store holds the same site made private with a deploy live. Serving what comes back from here on the
// strength of the cached row's visibility would hand someone with no access the content, and the
// answers written below would tell them when it was deleted or that a deploy is coming. So the
// re-read row is asked about before anything is drawn from it, and a denial goes through refuseView,
// the one helper the first check uses too, so the two write the same page for the same visitor.
func (h *Handler) nothingServing(w http.ResponseWriter, r *http.Request, slug, siteID, userID string, now time.Time) *store.Site {
	m, err := h.siteAtOneMoment(r.Context(), siteID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		// The row itself is gone: the site was purged between the lookup that filled this replica's
		// cache and now. The reaper's PurgeGrace is twice the slug cache's TTL so that this does not
		// happen, so it is logged, and the visitor is told what is true of the name now.
		h.log.Warn("site row is gone while its slug is still cached", "slug", slug, "site", siteID)
		h.sites.Invalidate(slug)
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "unknown", DashboardURL: h.cfg.DashboardURL})
		return nil
	case err != nil:
		// The store did not answer, which is a dependency failure like any other on this host and gets
		// the same 503 rather than a page that guesses at the site's state.
		h.log.Error("site state could not be established", "slug", slug, "site", siteID, "error", err)
		h.unavailable(w)
		return nil
	}
	// The row this function read is the one every answer below is about, so it is the one the visitor
	// is judged against. It runs before rowSettles, so the deletion and expiry pages are covered too,
	// and before the deploy is read for the holding pages: each of those says the name is taken.
	visible, err := h.access.CanView(r.Context(), userID, m.row)
	if err != nil {
		h.log.Error("site access could not be decided", "slug", slug, "user", userID, "error", err)
		h.unavailable(w)
		return nil
	}
	if !visible {
		// The cached row is behind the store on the one field this turned on, so it is dropped: the
		// next request for this name is decided by the row that is current, in ServeHTTP's own check,
		// rather than repeating this pair of reads until the entry lapses.
		h.sites.Invalidate(slug)
		// The refusal is written by the same helper the first check uses, on the row this function
		// read. Two refusals of one visitor for one site must read the same, or which row a request
		// happened to be decided by would show through as a different page.
		h.refuseView(r.Context(), w, slug, userID, m.row)
		return nil
	}
	if rowSettles(m.row, now) {
		// The cached row was behind: this one has a deploy serving, or the site has been deleted or has
		// expired since. The stale entry is dropped, so the next request for this slug resolves with
		// the row that is current rather than repeating this pair of reads, and the answer is this
		// row's own.
		h.sites.Invalidate(slug)
		if h.answerFromRow(w, slug, m.row, now) {
			return nil
		}
		return m.row
	}
	// Nothing is serving as of the row read, and the deploy was read before it, so the two describe
	// one moment and the deploy can be judged.
	switch {
	case m.newest == nil:
		// No deploy row at all. The deploy path cannot produce this, since a site and its first deploy
		// are written in one transaction, so it is named rather than explained away, and logged for
		// whoever has to explain it: the page carries no refresh, so this is a line per visit.
		h.log.Warn("site has no deploy on record and nothing serving", "slug", slug, "site", siteID)
		h.publishingPage(w, PublishingData{Slug: slug, State: UnknownDeploy})
	case m.newest.Status == store.DeployPending, m.newest.Status == store.DeployLive:
		// Pending is a deploy in flight, which is what this state almost always is. Live with nothing
		// serving is a deploy that succeeded and a row that does not point at it, which is worth
		// waiting for in the same way: the page says a deploy is not serving yet, which is exactly
		// what such a pair says, and it refreshes into whichever answer the row settles on.
		h.publishingPage(w, PublishingData{Slug: slug, State: Deploying})
	case m.newest.Status == store.DeployFailed:
		// The one terminal claim on this branch, and the pair above is what makes it sound: the row was
		// read after this deploy and still had nothing serving, so nothing was published and nothing is
		// on its way. It is a 404 with the reason on it rather than a 503 that invites a retry no
		// deploy will answer.
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "failed", DashboardURL: h.cfg.DashboardURL})
	case m.newest.Status == store.DeployReady:
		// A draft and nothing published: the author uploaded with publish=false and has not chosen a
		// version yet. It is a 404 with the reason on it, because there is nothing to wait for, and
		// the author previews it through the reserved path rather than through this page.
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "unpublished", DashboardURL: h.cfg.DashboardURL})
	default:
		// Superseded is the only status left, and nothing this server knows explains it: a deploy is
		// superseded by a newer one, so a superseded deploy being the newest is a contradiction. The
		// page says the server cannot tell, which is the truth, rather than guessing at which side of
		// the contradiction to believe.
		h.log.Warn("site has no deploy serving and its newest deploy explains neither", "slug", slug,
			"site", siteID, "deploy", m.newest.ID, "status", m.newest.Status)
		h.publishingPage(w, PublishingData{Slug: slug, State: UnknownDeploy})
	}
	return nil
}

// unavailable is every 503 a site host gives: the authenticator, the store or the bucket did not
// answer. Retry-After is short because these are transient by nature and the browser is a person
// waiting. Each caller logs the cause, and none of it reaches the page: a driver's error names what
// this server is made of and tells a visitor nothing they can act on.
func (h *Handler) unavailable(w http.ResponseWriter) {
	w.Header().Set("Referrer-Policy", referrerPolicy)
	w.Header().Set("Retry-After", "5")
	RenderError(w, ErrorData{Status: http.StatusServiceUnavailable, Title: "Temporarily unavailable",
		Detail: "The site could not be read right now. Try again in a moment.", DashboardURL: h.cfg.DashboardURL})
}

// reasonOf turns a soft-deleted row's reason into the page's. failed_first_deploy is its own answer
// rather than a deletion: the row is removed by the deploy service or the janitor after a first
// deploy failed, nobody deleted the site, and telling a visitor it was deleted on that timestamp
// reports an act no one performed.
func reasonOf(deletedReason string) string {
	switch deletedReason {
	case store.ReasonExpired:
		return "expired"
	case store.ReasonFailedFirstDeploy:
		return "failed"
	default:
		return "deleted"
	}
}

// etagMatches implements the If-None-Match list comparison, including the * wildcard.
func etagMatches(header, etag string) bool {
	if header == "" {
		return false
	}
	if strings.TrimSpace(header) == "*" {
		return true
	}
	for _, part := range strings.Split(header, ",") {
		if strings.TrimPrefix(strings.TrimSpace(part), "W/") == etag {
			return true
		}
	}
	return false
}

// cachedFile opens the object from the disk cache, filling it from the bucket once for every
// concurrent caller on a miss. The fill runs on the flight context, detached from the visitor who
// happened to arrive first and bounded by fetchTimeout, for the reason flightContext gives; that
// context is released only after Open returns, because the fill reads the body inside it.
//
// The cache's OnError hook owns cache error logs and counters, including failures Open recovers
// from before returning. ErrCache tells the caller to fall through to the bucket; source errors
// retain their identity and follow the handler's existing unavailable response path.
func (h *Handler) cachedFile(ctx context.Context, key string, e deploy.FileEntry) (io.ReadSeekCloser, error) {
	fctx, cancel := flightContext(ctx)
	defer cancel()
	f, hit, err := h.cache.Open(fctx, key, e.Size, e.SHA256, func(ctx context.Context) (io.ReadCloser, error) {
		start := time.Now()
		obj, err := h.blob.Get(ctx, key, blob.GetOptions{})
		if h.metrics != nil {
			h.metrics.ObserveBlob("get", time.Since(start), err)
		}
		if err != nil {
			return nil, err
		}
		return obj.Body, nil
	})
	if hit {
		h.cacheHit()
	} else {
		h.cacheMiss()
		// Failed opens can remove stale entries or roll back an eviction, so their new index size
		// matters even when this request falls through to the bucket.
		if h.metrics != nil {
			b, n := h.cache.Stats()
			h.metrics.SetCacheSize("object", b, n)
		}
	}
	if err != nil {
		return nil, err
	}
	return &cachedReader{local: f, source: blob.NewRangeReader(ctx, h.blob, key, e.Size), size: e.Size}, nil
}

// serveCustom404 sends the deploy's own 404.html. The page is an object like any other, so it obeys
// the same threshold: under it the page comes from the cache, over it or after a cache failure it
// streams. Only the route the body takes differs between the two branches; the status and the headers
// are the same either way, and the tests compare them header for header.
func (h *Handler) serveCustom404(w http.ResponseWriter, r *http.Request, key string, e deploy.FileEntry) {
	if e.Size <= h.cfg.MaxObjectBytes {
		f, err := h.cachedFile(r.Context(), key, e)
		if err == nil {
			defer func() { _ = f.Close() }()
			// Content-Length is set after the open, because a failure above answers 503 with a body of
			// its own length.
			w.Header().Set("Content-Length", strconv.FormatInt(e.Size, 10))
			w.WriteHeader(http.StatusNotFound)
			if r.Method != http.MethodHead {
				// The reader recovers local faults. A source failure after the status is sent can only
				// be logged, as on the streaming branch.
				if _, err := io.Copy(w, f); err != nil {
					h.log.Error("custom 404 copy failed", "key", key, "error", err)
				}
			}
			return
		}
		if !errors.Is(err, diskcache.ErrCache) {
			h.objectError(w, key, err)
			return
		}
	}
	h.streamCustom404(w, r, key, e)
}

// streamCustom404 copies a large 404 page straight through. Unlike the served-object path there is no
// ServeContent here: a 404 answers no Range request, so the whole body goes out and the status stays
// 404. A HEAD needs no bucket call at all, since the manifest already knows the size.
func (h *Handler) streamCustom404(w http.ResponseWriter, r *http.Request, key string, e deploy.FileEntry) {
	w.Header().Set("Content-Length", strconv.FormatInt(e.Size, 10))
	w.WriteHeader(http.StatusNotFound)
	if r.Method == http.MethodHead {
		return
	}
	rd := blob.NewRangeReader(r.Context(), h.blob, key, e.Size)
	defer func() { _ = rd.Close() }()
	// The status is already out, so a read that fails here can only be logged. The response is short
	// of its Content-Length, which is what tells the client it was truncated.
	if _, err := io.Copy(w, rd); err != nil {
		h.log.Error("custom 404 stream failed", "key", key, "error", err)
	}
}

func (h *Handler) objectError(w http.ResponseWriter, key string, err error) {
	h.log.Error("object fetch failed", "key", key, "error", err)
	h.unavailable(w)
}

func (h *Handler) cacheHit() {
	if h.metrics != nil {
		h.metrics.CacheHit("object")
	}
}

func (h *Handler) cacheMiss() {
	if h.metrics != nil {
		h.metrics.CacheMiss("object")
	}
}
