package serve

import (
	"bytes"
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

	"golang.org/x/sync/singleflight"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/deploy"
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

type Config struct {
	DashboardURL     string
	MaxObjectBytes   int64
	ObjectCacheBytes int64
}

type cachedObject struct {
	data []byte
}

// LatestDeploy reports the site's newest deploy, or store.ErrNotFound when the site has none. It is
// read on one branch only, the site that resolves with nothing serving, so it is never on the path
// of a request a live site answers.
type LatestDeploy func(ctx context.Context, siteID string) (*store.Deploy, error)

// Handler serves site hosts.
type Handler struct {
	cfg       Config
	sites     *SlugCache
	manifests *ManifestCache
	latest    LatestDeploy
	objects   *LRU[*cachedObject]
	blob      blob.Store
	visitor   VisitorAuth
	now       func() time.Time
	metrics   *obs.Metrics
	log       *slog.Logger
	sf        singleflight.Group
}

// New builds the site host. Every argument is required, latest included: without it the holding page
// would be back to guessing which state a site with nothing serving is in.
func New(cfg Config, sites *SlugCache, manifests *ManifestCache, latest LatestDeploy, b blob.Store, visitor VisitorAuth, now func() time.Time, m *obs.Metrics, log *slog.Logger) *Handler {
	return &Handler{
		cfg: cfg, sites: sites, manifests: manifests, latest: latest, blob: b, visitor: visitor, now: now, metrics: m, log: log,
		objects: NewLRU(cfg.ObjectCacheBytes, func(o *cachedObject) int64 { return int64(len(o.data)) }),
	}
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
	if site.DeletedAt != nil {
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: reasonOf(site.DeletedReason), When: site.DeletedAt.Format(time.RFC1123), DashboardURL: h.cfg.DashboardURL})
		return
	}
	if site.ExpiresAt != nil && !now.Before(*site.ExpiresAt) {
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "expired", When: site.ExpiresAt.Format(time.RFC1123), DashboardURL: h.cfg.DashboardURL})
		return
	}
	if site.CurrentDeployID == nil {
		h.nothingServing(w, r, slug, site.ID)
		return
	}

	// Step 3: manifest.
	m, err := h.manifests.Get(r.Context(), site.ID, *site.CurrentDeployID)
	if err != nil {
		h.log.Error("manifest fetch failed", "slug", slug, "deploy", *site.CurrentDeployID, "error", err)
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
		http.Redirect(w, r, loc, http.StatusFound)
		return
	}
	if res.Path == "" {
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "path", DashboardURL: h.cfg.DashboardURL})
		return
	}

	// Steps 5 and 6: headers, preconditions, body.
	key := deploy.ObjectKey(site.ID, *site.CurrentDeployID, res.Path)
	etag := `"` + res.Entry.SHA256 + `"`
	hdr := w.Header()
	// Setting the type from the manifest is what keeps ServeContent from sniffing, and a sniff would
	// cost an extra Get through the range reader.
	hdr.Set("Content-Type", res.Entry.ContentType)
	hdr.Set("ETag", etag)
	hdr.Set("Cache-Control", "private, no-cache")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Referrer-Policy", referrerPolicy)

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
		data, err := h.cachedBytes(r.Context(), key, res.Entry)
		if err != nil {
			h.objectError(w, key, err)
			return
		}
		http.ServeContent(w, r, "", modTime, bytes.NewReader(data))
		return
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

func (h *Handler) publishingPage(w http.ResponseWriter, d PublishingData) {
	w.Header().Set("Referrer-Policy", referrerPolicy)
	RenderPublishing(w, d)
}

// nothingServing answers a site whose slug resolves to a row with no deploy serving. The row alone
// cannot tell a first deploy that is running from one that failed: both leave exactly this row, and
// they owe a visitor opposite answers, since one is worth waiting for and the other never resolves.
// The site's newest deploy is what separates them, so it is read here rather than assumed.
//
// This is the one branch that reads it, and no request a live site answers reaches this branch: the
// states that do are a first deploy in flight, the slug cache's TTL after that deploy went live, and
// a failed first deploy whose soft-delete did not land. So the cost is one indexed row read on a
// path that serves no files, which is why it needs no cache of its own.
func (h *Handler) nothingServing(w http.ResponseWriter, r *http.Request, slug, siteID string) {
	dep, err := h.latest(r.Context(), siteID)
	if err == nil && dep == nil {
		// A nil deploy with a nil error breaks LatestDeploy's contract: a site with no deploy is
		// store.ErrNotFound. Reading a status off the nil would panic and assuming one is what this
		// branch exists to stop, so it takes the failure path below, where it is logged as the fault it
		// is. It mirrors errNoPrincipal's guard on the authenticator.
		err = fmt.Errorf("serve: latest deploy lookup returned no deploy and no error for site %s", siteID)
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		// No deploy row at all. The deploy path cannot produce this, since a site and its first deploy
		// are written in one transaction, so it is named rather than explained away, and logged for
		// whoever has to explain it: the page carries no refresh, so this is a line per visit.
		h.log.Warn("site has no deploy on record and nothing serving", "slug", slug, "site", siteID)
		h.publishingPage(w, PublishingData{Slug: slug, State: UnknownDeploy})
		return
	case err != nil:
		// The store did not answer, which is a dependency failure like any other on this host and gets
		// the same 503 rather than a page that guesses at the site's state.
		h.log.Error("latest deploy lookup failed", "slug", slug, "site", siteID, "error", err)
		h.unavailable(w)
		return
	}
	switch dep.Status {
	case store.DeployPending, store.DeployLive:
		// Pending is a deploy in flight. Live with no current deploy on the row is the flip this
		// replica's cached row predates, which its TTL resolves. Both are worth waiting for.
		h.publishingPage(w, PublishingData{Slug: slug, State: Deploying})
	case store.DeployFailed:
		// Nothing was published and nothing is on its way, so this is a 404 with the reason on it
		// rather than a 503 that invites a retry no deploy will answer.
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "failed", DashboardURL: h.cfg.DashboardURL})
	default:
		// Superseded is the only status left, and a site with one and nothing serving is a shape the
		// deploy path does not write. The page says the server cannot tell, which is the truth.
		h.log.Warn("site has no deploy serving and its newest deploy explains neither", "slug", slug,
			"site", siteID, "deploy", dep.ID, "status", dep.Status)
		h.publishingPage(w, PublishingData{Slug: slug, State: UnknownDeploy})
	}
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

// cachedBytes returns the object bytes from the LRU or fetches once for all concurrent callers.
func (h *Handler) cachedBytes(ctx context.Context, key string, e deploy.FileEntry) ([]byte, error) {
	if o, ok := h.objects.Get(key); ok {
		h.cacheHit()
		return o.data, nil
	}
	h.cacheMiss()
	v, err, _ := h.sf.Do(key, func() (any, error) {
		// The cache is read a second time here, inside the flight, and the read above is not enough on
		// its own. A caller that misses above can be descheduled before it reaches Do; by the time it
		// arrives an earlier flight may have finished and cached the object, and singleflight collapses
		// only the callers that overlap one flight, so this one would start a fresh flight and refetch a
		// value the earlier flight already retained. Reading here avoids that: it is not a promise of at
		// most one fetch per key overall, since eviction or a value the byte budget declines to keep
		// still sends a later caller back to the store. The miss counted above stands, since the caller
		// did miss the cache when it looked.
		if o, ok := h.objects.Get(key); ok {
			return o.data, nil
		}
		fctx, cancel := flightContext(ctx)
		defer cancel()
		start := time.Now()
		obj, err := h.blob.Get(fctx, key, blob.GetOptions{})
		if h.metrics != nil {
			h.metrics.ObserveBlob("get", time.Since(start), err)
		}
		if err != nil {
			return nil, err
		}
		// A read-only body, closed once its bytes are in hand; its close says nothing about them.
		defer func() { _ = obj.Body.Close() }()
		data, err := io.ReadAll(io.LimitReader(obj.Body, e.Size+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) != e.Size {
			return nil, fmt.Errorf("object %s is %d bytes, manifest says %d", key, len(data), e.Size)
		}
		h.objects.Add(key, &cachedObject{data: data})
		if h.metrics != nil {
			b, n := h.objects.Stats()
			h.metrics.SetCacheSize("object", b, n)
		}
		return data, nil
	})
	if err != nil {
		return nil, err
	}
	return v.([]byte), nil
}

// serveCustom404 sends the deploy's own 404.html. The page is an object like any other, so it obeys
// the same cache threshold: a page over MaxObjectBytes is read whole into the LRU on every cold miss
// otherwise, evicting the hot objects it lands among, and one larger than the cache bound is dropped
// by Add and re-read on every 404 that site serves. Only the route the body takes differs between the
// two branches; the status and the headers are the same either way.
func (h *Handler) serveCustom404(w http.ResponseWriter, r *http.Request, key string, e deploy.FileEntry) {
	if e.Size > h.cfg.MaxObjectBytes {
		h.streamCustom404(w, r, key, e)
		return
	}
	data, err := h.cachedBytes(r.Context(), key, e)
	if err != nil {
		h.objectError(w, key, err)
		return
	}
	// Content-Length is set after the fetch, because a failure above answers 503 with a body of its
	// own length.
	w.Header().Set("Content-Length", strconv.FormatInt(e.Size, 10))
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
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
