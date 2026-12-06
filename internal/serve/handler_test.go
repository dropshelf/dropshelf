package serve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/blob/fs"
	"github.com/dropshelf/dropshelf/internal/bus"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/diskcache"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
)

type denyVisitor struct{}

func (denyVisitor) Authenticate(http.ResponseWriter, *http.Request) (*auth.Principal, error) {
	return nil, auth.ErrUnauthenticated
}
func (denyVisitor) Challenge(w http.ResponseWriter, r *http.Request) { w.WriteHeader(418) }
func (denyVisitor) StreamCheck(context.Context, *http.Request, *auth.Principal, time.Time) StreamVerdict {
	return StreamRefuse
}

type fixture struct {
	t        *testing.T
	cacheDir string
	h        *Handler
	st       store.Store
	blob     *countingBlob
	now      time.Time
	drop     *store.Drop
	// live is the deploy publish made, kept because the store assigns its version number and a test
	// that needs the address of the live version has to read that number back rather than assume it.
	live *store.Deploy

	// The pieces New was given, so a test can rebuild the handler over a different blob store.
	drops   *SlugCache
	rows    DropReader
	access  Access
	visitor VisitorAuth
	nowFn   func() time.Time
	log     *slog.Logger
	// plat is the platform withPlatform attached, nil for a fixture that serves no platform route;
	// bus, draining and srv are what withRealtime and the stream helpers add to it.
	plat     *Platform
	bus      *bus.Bus
	draining chan struct{}
	srv      *httptest.Server
}

// newCache gives each handler an isolated disk cache with the production error logging policy.
func newCache(t *testing.T, log *slog.Logger) (*diskcache.Cache, string) {
	t.Helper()
	dir := t.TempDir()
	c, err := diskcache.New(dir, 1<<20, diskcache.OnError(func(op string, err error) {
		level := slog.LevelWarn
		if errors.Is(err, diskcache.ErrMismatch) {
			level = slog.LevelError
		}
		log.Log(context.Background(), level, "object cache failed", "op", op, "error", err)
	}))
	require.NoError(t, err)
	return c, dir
}

func newFixture(t *testing.T, visitor VisitorAuth, maxObject int64) *fixture {
	db := lifecycletest.Postgres(t)
	ctx := context.Background()
	inner, err := fs.New(t.TempDir())
	require.NoError(t, err)
	b := &countingBlob{Store: inner}
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }

	// The owner carries a display name and an address, because the page a refused visitor gets must
	// carry neither.
	u := &store.User{ID: "U", Email: "u@example.com", Name: "Ada Owner", CreatedAt: now, LastLoginAt: now}
	require.NoError(t, db.Users().Create(ctx, u))
	if visitor == nil {
		none, err := auth.NewNone(ctx, db, now)
		require.NoError(t, err)
		visitor = OpenVisitor{Auth: none}
	}
	// The lookup the server wires in internal/server/app.go, which is the one that sees deleted rows:
	// a fixture on GetBySlug would leave the handler's deleted branch unreachable here and pass.
	drops := NewSlugCache(func(ctx context.Context, slug string) (*store.Drop, error) {
		return db.Drops().GetBySlugIncludingDeleted(ctx, slug)
	}, time.Second, nowFn)
	// The reader the server wires, not a copy of it: the newest-deploy selection these answers turn on
	// has one implementation, and this is the one that runs in production, over the real queries and
	// the ordering they promise.
	rows := NewStoreDropReader(db)
	// The access reader the server wires, for the same reason: the admin flag a drop host judges a
	// visitor by is read from the user row here, not taken from the cookie, and a fixture that posed
	// it any other way would be a claim about something production does not do.
	acc := NewStoreAccess(db, nowFn)
	manifests := NewManifestCache(b, 1<<20, nil)
	// The outage test drives the handler's error logging on purpose, so the logger is discarded to
	// keep a passing run's output clean.
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cache, cacheDir := newCache(t, log)
	h := New(testConfig(maxObject), drops, manifests, rows, acc, cache, b, visitor, nowFn, nil, log, nil)
	// The ask for access is wired as the server wires it, so the restricted page every test sees is
	// production's. A test of the handler without it sets nil.
	h.SetAsks(NewStoreAsks(db, nowFn))
	return &fixture{t: t, h: h, st: db, blob: b, now: now, cacheDir: cacheDir, drops: drops, rows: rows, access: acc, visitor: visitor, nowFn: nowFn, log: log}
}

// testConfig is the one Config every fixture builds, so the three places that build a handler cannot
// describe different instances.
func testConfig(maxObject int64) Config {
	return Config{
		DashboardURL:   "https://drop.example.com",
		MaxObjectBytes: maxObject,
	}
}

// onVersion is a request to a version's own host, which is where a preview is served. The router
// parses "v<n>--<slug>.<baseDomain>" in production (internal/server.Classify); a test states the two
// halves directly, the same way get states the slug.
func (f *fixture) onVersion(method, slug string, version int, target string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "https://v"+strconv.Itoa(version)+"--"+slug+".drop.example.com"+target, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	ctx := WithPreviewVersion(WithSlug(req.Context(), slug), version)
	rr := httptest.NewRecorder()
	f.h.ServeHTTP(rr, req.WithContext(ctx))
	return rr
}

// captureLog rebuilds the fixture's handler over a logger the test can read, at the given level so a
// downgraded line is visible rather than filtered out before it is asserted on.
func (f *fixture) captureLog(level slog.Level) *strings.Builder {
	var buf strings.Builder
	f.log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: level}))
	f.rebind(f.blob, 5<<20)
	return &buf
}

// rebind points the fixture's handler at another blob store, with caches of its own. Publishing
// writes through the real store first, so a test can swap in one that behaves differently on reads.
func (f *fixture) rebind(b blob.Store, maxObject int64) {
	cache, cacheDir := newCache(f.t, f.log)
	f.cacheDir = cacheDir
	asks := f.h.asks
	f.h = New(testConfig(maxObject),
		f.drops, NewManifestCache(b, 1<<20, nil), f.rows, f.access, cache, b, f.visitor, f.nowFn, nil, f.log, f.plat)
	f.h.SetAsks(asks)
}

// publish creates a live drop with the given files through the real uploader.
func (f *fixture) publish(t *testing.T, slug string, files map[string]string) {
	ctx := context.Background()
	days := 7
	exp := f.now.Add(7 * 24 * time.Hour)
	drop := &store.Drop{Type: store.TypeSite, ID: "S-" + slug, Slug: slug, OwnerID: "U", RetentionDays: &days, ExpiresAt: &exp, CreatedAt: f.now, UpdatedAt: f.now}
	require.NoError(t, f.st.Drops().Create(ctx, drop))
	depID := "D-" + slug
	m := f.upload(t, drop.ID, depID, files)
	dep := &store.Deploy{ID: depID, DropID: drop.ID, Status: store.DeployLive, FileCount: m.FileCount, TotalBytes: m.TotalBytes, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, dep))
	f.pointAt(t, drop, depID)
	f.drop, f.live = drop, dep
	f.blob.gets.Store(0)
}

// pointAt writes a drop's deploy pointer the way deploy.Service's flip does, through the one store
// method that writes the column: a statement naming current_deploy_id and updated_at and carrying
// nothing else. This is the write whose ordering against the deploy read the whole nothing-serving
// branch rests on, so the fixture poses it the way production makes it rather than a way production
// cannot.
func (f *fixture) pointAt(t *testing.T, drop *store.Drop, depID string) {
	t.Helper()
	fired, err := f.st.Drops().SetCurrentDeploy(context.Background(), drop.ID, depID, drop.CurrentDeployID, f.now)
	require.NoError(t, err)
	require.True(t, fired, "the fixture's pointer has to be the one the row holds")
	drop.CurrentDeployID = &depID
}

// upload writes one deploy's objects and manifest through the real uploader and returns the manifest.
func (f *fixture) upload(t *testing.T, dropID, depID string, files map[string]string) *deploy.Manifest {
	t.Helper()
	limits := deploy.Limits{MaxFiles: 100, MaxFileBytes: 1 << 20, MaxTotalBytes: 1 << 20}
	var zfiles []zfile
	for name, body := range files {
		zfiles = append(zfiles, zfile{name: name, body: body})
	}
	zr := buildZip(t, zfiles...)
	tree, err := deploy.ZipTree(zr, limits)
	require.NoError(t, err)
	insp, err := deploy.InspectTree(tree, limits)
	require.NoError(t, err)
	up := &deploy.Uploader{Blob: f.blob.Store, Concurrency: 2, SpoolDir: t.TempDir()}
	m, err := up.Upload(context.Background(), tree, insp, dropID, depID, limits)
	require.NoError(t, err)
	return m
}

// goLive flips an existing drop onto a pending deploy that has just uploaded, which is what
// deploy.Service's commit does: the deploy row goes live and the drop row points at it. It
// deliberately leaves this replica's slug cache alone, because the flip it stands in for is one that
// happened somewhere else.
func (f *fixture) goLive(t *testing.T, drop *store.Drop, dep *store.Deploy, files map[string]string) {
	t.Helper()
	ctx := context.Background()
	m := f.upload(t, drop.ID, dep.ID, files)
	finished := f.now
	dep.Status, dep.FileCount, dep.TotalBytes = store.DeployLive, m.FileCount, m.TotalBytes
	dep.FinishedAt, dep.LeaseUntil = &finished, nil
	require.NoError(t, f.st.Deploys().Update(ctx, dep))
	f.pointAt(t, drop, dep.ID)
	f.blob.gets.Store(0)
}

func (f *fixture) get(method, slug, target string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "https://"+slug+".drop.example.com"+target, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	req = req.WithContext(WithSlug(req.Context(), slug))
	rr := httptest.NewRecorder()
	f.h.ServeHTTP(rr, req)
	return rr
}

// getWith is get for a request whose context the test controls, which is how a visitor hangs up.
func (f *fixture) getWith(ctx context.Context, method, slug, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "https://"+slug+".drop.example.com"+target, nil)
	req = req.WithContext(WithSlug(ctx, slug))
	rr := httptest.NewRecorder()
	f.h.ServeHTTP(rr, req)
	return rr
}

func TestServeFileHeadersAndConditional(t *testing.T) {
	f := newFixture(t, nil, 5<<20)
	f.publish(t, "drop", map[string]string{"index.html": "<h1>hi</h1>", "about.html": "about", "docs/index.html": "docs", "404.html": "custom 404", "assets/app.js": "1;"})

	rr := f.get("GET", "drop", "/", nil)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "<h1>hi</h1>", rr.Body.String())
	require.Equal(t, "text/html; charset=utf-8", rr.Header().Get("Content-Type"))
	require.Equal(t, "private, no-cache", rr.Header().Get("Cache-Control"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "strict-origin-when-cross-origin", rr.Header().Get("Referrer-Policy"))
	require.Empty(t, rr.Header().Get("X-Frame-Options"), "drops may be framed")
	etag := rr.Header().Get("ETag")
	require.Regexp(t, `^"[0-9a-f]{64}"$`, etag)
	require.Equal(t, int32(2), f.blob.gets.Load(), "one Get for the manifest, one for the object")

	rr = f.get("GET", "drop", "/", map[string]string{"If-None-Match": etag})
	require.Equal(t, 304, rr.Code)
	require.Equal(t, int32(2), f.blob.gets.Load(), "304 needs no bucket call")

	rr = f.get("GET", "drop", "/index.html", nil)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, int32(2), f.blob.gets.Load(), "cached object, no bucket call")

	rr = f.get("GET", "drop", "/about", nil)
	require.Equal(t, "about", rr.Body.String())
	rr = f.get("GET", "drop", "/docs", nil)
	require.Equal(t, 302, rr.Code)
	require.Equal(t, "/docs/", rr.Header().Get("Location"))
	require.Equal(t, "private, no-cache", rr.Header().Get("Cache-Control"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"), "http.Redirect writes an HTML body of its own")
	rr = f.get("GET", "drop", "/docs?x=1", nil)
	require.Equal(t, "/docs/?x=1", rr.Header().Get("Location"))
	rr = f.get("GET", "drop", "/docs/", nil)
	require.Equal(t, "docs", rr.Body.String())

	rr = f.get("GET", "drop", "/missing", nil)
	require.Equal(t, 404, rr.Code)
	require.Equal(t, "custom 404", rr.Body.String())
	// Every path under the reserved prefix is a platform route, so the manifest is answered as a
	// problem, not as the file and not as the deploy's own 404 page (design 2026-09-29 section 5.1).
	rr = f.get("GET", "drop", "/_dropshelf/manifest.json", nil)
	require.Equal(t, 404, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	require.NotContains(t, rr.Body.String(), "custom 404")

	rr = f.get("HEAD", "drop", "/", nil)
	require.Equal(t, 200, rr.Code)
	require.Empty(t, rr.Body.String())
	rr = f.get("POST", "drop", "/", nil)
	require.Equal(t, 405, rr.Code)
	require.Equal(t, "GET, HEAD", rr.Header().Get("Allow"))
	require.True(t, strings.HasPrefix(rr.Header().Get("Content-Type"), "text/html"), "branded page, not plain text")
	require.Contains(t, rr.Body.String(), "Method not allowed")
}

// TestServeRedirectTargetIsEscaped pins the encoding of the directory redirect. An entry name may
// legally hold a "?", a "#" or a space, and writing the decoded name into Location would hand the
// browser a query string or a broken header instead of the path we meant.
func TestServeRedirectTargetIsEscaped(t *testing.T) {
	f := newFixture(t, nil, 5<<20)
	f.publish(t, "esc", map[string]string{
		"index.html":       "root",
		"a?b/index.html":   "question",
		"c d/index.html":   "space",
		"e#f/g/index.html": "hash",
	})

	rr := f.get("GET", "esc", "/a%3Fb", nil)
	require.Equal(t, 302, rr.Code)
	require.Equal(t, "/a%3Fb/", rr.Header().Get("Location"))

	rr = f.get("GET", "esc", "/a%3Fb?x=1", nil)
	require.Equal(t, 302, rr.Code)
	require.Equal(t, "/a%3Fb/?x=1", rr.Header().Get("Location"))

	rr = f.get("GET", "esc", "/c%20d", nil)
	require.Equal(t, 302, rr.Code)
	require.Equal(t, "/c%20d/", rr.Header().Get("Location"))

	rr = f.get("GET", "esc", "/e%23f/g", nil)
	require.Equal(t, 302, rr.Code)
	require.Equal(t, "/e%23f/g/", rr.Header().Get("Location"))

	// The escaped target is the one that works: following it serves the directory index.
	rr = f.get("GET", "esc", "/a%3Fb/", nil)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "question", rr.Body.String())
	rr = f.get("GET", "esc", "/c%20d/", nil)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "space", rr.Body.String())
	rr = f.get("GET", "esc", "/e%23f/g/", nil)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "hash", rr.Body.String())
}

func TestServeLargeObjectStreamsWithRange(t *testing.T) {
	f := newFixture(t, nil, 4) // anything over 4 bytes streams
	f.publish(t, "big", map[string]string{"index.html": "0123456789"})
	rr := f.get("GET", "big", "/", map[string]string{"Range": "bytes=2-4"})
	require.Equal(t, 206, rr.Code)
	require.Equal(t, "234", rr.Body.String())
	require.Equal(t, "bytes 2-4/10", rr.Header().Get("Content-Range"))
	require.Equal(t, int32(2), f.blob.gets.Load(), "manifest plus one ranged Get")
	rr = f.get("GET", "big", "/", nil)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "0123456789", rr.Body.String())
	require.Equal(t, int32(3), f.blob.gets.Load(), "large objects are not cached")
}

// TestServeStreamedAndCachedHeadersAgree pins that crossing the cache threshold changes nothing a
// visitor can see. The same bytes are served by two different code paths, so a header set that
// drifted between them would stay invisible until a file grew past MaxObjectBytes.
func TestServeStreamedAndCachedHeadersAgree(t *testing.T) {
	body := "0123456789"
	headers := func(maxObject int64) http.Header {
		f := newFixture(t, nil, maxObject)
		f.publish(t, "same", map[string]string{"index.html": body})
		rr := f.get("GET", "same", "/", nil)
		require.Equal(t, 200, rr.Code)
		require.Equal(t, body, rr.Body.String())
		return rr.Header()
	}
	cached := headers(1 << 20)
	streamed := headers(4)
	require.Equal(t, cached, streamed)
	require.Equal(t, "10", cached.Get("Content-Length"))
	require.Equal(t, "bytes", cached.Get("Accept-Ranges"))
}

// TestServeCustom404CrossesTheCacheThreshold pins that a deploy's own 404.html obeys the object cache
// threshold like every other file. Caching a page above MaxObjectBytes would evict the hot objects
// it lands among. The visitor must not be able to tell which branch answered, so the two are
// compared header for header.
func TestServeCustom404CrossesTheCacheThreshold(t *testing.T) {
	body := "a custom 404 page"
	answer := func(maxObject int64, method string) *httptest.ResponseRecorder {
		f := newFixture(t, nil, maxObject)
		f.publish(t, "cust", map[string]string{"index.html": "root", "404.html": body})
		rr := f.get(method, "cust", "/missing", nil)
		require.Equal(t, 404, rr.Code)
		return rr
	}
	cached, streamed := answer(1<<20, "GET"), answer(4, "GET")
	require.Equal(t, body, cached.Body.String())
	require.Equal(t, body, streamed.Body.String())
	require.Equal(t, cached.Header(), streamed.Header())
	require.Equal(t, "text/html; charset=utf-8", cached.Header().Get("Content-Type"))
	require.Equal(t, "17", cached.Header().Get("Content-Length"))

	cachedHead, streamedHead := answer(1<<20, "HEAD"), answer(4, "HEAD")
	require.Empty(t, cachedHead.Body.String())
	require.Empty(t, streamedHead.Body.String())
	require.Equal(t, cachedHead.Header(), streamedHead.Header())
	require.Equal(t, "17", streamedHead.Header().Get("Content-Length"), "HEAD reports the size it would have sent")

	// The point of the branch: the large page never enters the cache, so it costs a Get every time
	// rather than a place in the LRU.
	f := newFixture(t, nil, 4)
	f.publish(t, "big404", map[string]string{"index.html": "root", "404.html": body})
	require.Equal(t, body, f.get("GET", "big404", "/missing", nil).Body.String())
	require.Equal(t, int32(2), f.blob.gets.Load(), "the manifest plus one Get for the page")
	require.Equal(t, body, f.get("GET", "big404", "/other", nil).Body.String())
	require.Equal(t, int32(3), f.blob.gets.Load(), "a large 404 page is not cached")
	size, objects := f.h.cache.Stats()
	require.Zero(t, objects, "nothing entered the object cache")
	require.Zero(t, size)
}

func TestServeSingleflight(t *testing.T) {
	f := newFixture(t, nil, 5<<20)
	f.publish(t, "sf", map[string]string{"index.html": "x"})
	var wg sync.WaitGroup
	for i := 0; i < 25; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rr := f.get("GET", "sf", "/", nil)
			require.Equal(t, 200, rr.Code)
		}()
	}
	wg.Wait()
	require.Equal(t, int32(2), f.blob.gets.Load(), "manifest and object each fetched exactly once for 25 concurrent misses")
}

// The object cache's flight answers to the same rule as the manifest cache's: the visitor who
// happened to arrive first owns none of it, so hanging up must not turn the waiters' 200 into a 503.
func TestServeSingleflightSurvivesALeaderThatHangsUp(t *testing.T) {
	f := newFixture(t, nil, 5<<20)
	f.publish(t, "sf", map[string]string{"index.html": "x"})
	b := newBlockingBlob(f.blob.Store, "index.html")
	f.rebind(b, 5<<20)

	leadCtx, hangUp := context.WithCancel(context.Background())
	leadDone := make(chan struct{})
	go func() { defer close(leadDone); f.getWith(leadCtx, "GET", "sf", "/") }()
	<-b.started

	const waiters = 5
	var ready, done sync.WaitGroup
	ready.Add(waiters)
	done.Add(waiters)
	codes := make(chan *httptest.ResponseRecorder, waiters)
	for i := 0; i < waiters; i++ {
		go func() {
			defer done.Done()
			ready.Done()
			codes <- f.get("GET", "sf", "/", nil)
		}()
	}
	// See TestManifestCacheSurvivesALeaderThatHangsUp: the pause lets the waiters reach the flight,
	// and the Get count below is what refuses a waiter that missed it.
	ready.Wait()
	time.Sleep(50 * time.Millisecond)

	hangUp()
	close(b.release)
	done.Wait()
	<-leadDone
	close(codes)
	for rr := range codes {
		require.Equal(t, 200, rr.Code, "a waiter must not inherit the leader's cancellation")
		require.Equal(t, "x", rr.Body.String())
	}
	require.Equal(t, int32(2), b.gets.Load(), "one manifest fetch, and one object fetch shared by every waiter")
}

// TestServeFallsBackToTheBucketWhenTheCacheFails is the fail-open rule: a cache that cannot be written
// makes a replica slower, never wrong. Every miss becomes one bucket read through the streaming
// branch, and the visitor sees the same 200 with the same headers.
func TestServeFallsBackToTheBucketWhenTheCacheFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory modes")
	}
	f := newFixture(t, nil, 5<<20)
	f.publish(t, "fo", map[string]string{"index.html": "<h1>hi</h1>", "404.html": "custom 404"})
	for _, sub := range []string{"objects", "tmp"} {
		p := filepath.Join(f.cacheDir, sub)
		require.NoError(t, os.Chmod(p, 0o500))
		t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
	}
	rr := f.get("GET", "fo", "/", nil)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "<h1>hi</h1>", rr.Body.String())
	require.Equal(t, "text/html; charset=utf-8", rr.Header().Get("Content-Type"))
	require.Equal(t, int32(2), f.blob.gets.Load(), "the manifest, then one streaming Get; the failed fill asked the bucket for nothing")
	rr = f.get("GET", "fo", "/", nil)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, int32(3), f.blob.gets.Load(), "nothing was cached, so the next request streams again")
	rr = f.get("GET", "fo", "/", map[string]string{"Range": "bytes=4-5"})
	require.Equal(t, 206, rr.Code)
	require.Equal(t, "hi", rr.Body.String())
	require.Equal(t, "bytes 4-5/11", rr.Header().Get("Content-Range"))
	require.Equal(t, int32(4), f.blob.gets.Load())
	rr = f.get("HEAD", "fo", "/", nil)
	require.Equal(t, 200, rr.Code)
	require.Empty(t, rr.Body.String())
	require.Equal(t, "11", rr.Header().Get("Content-Length"))
	require.Equal(t, int32(4), f.blob.gets.Load(), "fallback HEAD needs no body fetch")
	rr = f.get("GET", "fo", "/missing", nil)
	require.Equal(t, 404, rr.Code)
	require.Equal(t, "custom 404", rr.Body.String())
	require.Equal(t, "10", rr.Header().Get("Content-Length"))
	require.Equal(t, int32(5), f.blob.gets.Load())
	rr = f.get("HEAD", "fo", "/missing", nil)
	require.Equal(t, 404, rr.Code)
	require.Empty(t, rr.Body.String())
	require.Equal(t, "10", rr.Header().Get("Content-Length"))
	require.Equal(t, int32(5), f.blob.gets.Load(), "fallback custom 404 HEAD needs no body fetch")
	_, objects := f.h.cache.Stats()
	require.Zero(t, objects)
}

// A vanished cached file leaves the index before a refill runs. If that refill fails too, the
// gauges must shrink with the index while the visitor still receives the bytes from the bucket.
func TestServeRefreshesCacheGaugesAfterFailedRefill(t *testing.T) {
	f := newFixture(t, nil, 5<<20)
	f.h.metrics = obs.NewMetrics(nil)
	f.publish(t, "gauges", map[string]string{"index.html": "hello"})
	require.Equal(t, 200, f.get("GET", "gauges", "/", nil).Code)
	mrr := httptest.NewRecorder()
	f.h.metrics.Handler().ServeHTTP(mrr, httptest.NewRequest("GET", "/metrics", nil))
	require.Contains(t, mrr.Body.String(), `dropshelf_cache_bytes{cache="object"} 5`)
	require.Contains(t, mrr.Body.String(), `dropshelf_cache_objects{cache="object"} 1`)

	files, err := filepath.Glob(filepath.Join(f.cacheDir, "objects", "*", "*"))
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.NoError(t, os.Remove(files[0]))
	tmp := filepath.Join(f.cacheDir, "tmp")
	require.NoError(t, os.RemoveAll(tmp))
	require.NoError(t, os.WriteFile(tmp, []byte("refills cannot create a scratch file"), 0o600))
	rr := f.get("GET", "gauges", "/", nil)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "hello", rr.Body.String())
	bytes, objects := f.h.cache.Stats()
	require.Zero(t, bytes)
	require.Zero(t, objects)
	mrr = httptest.NewRecorder()
	f.h.metrics.Handler().ServeHTTP(mrr, httptest.NewRequest("GET", "/metrics", nil))
	require.Contains(t, mrr.Body.String(), `dropshelf_cache_bytes{cache="object"} 0`)
	require.Contains(t, mrr.Body.String(), `dropshelf_cache_objects{cache="object"} 0`)
}

// TestServeCachedObjectHonoursRange pins that the cached branch answers Range requests the way the
// streaming branch always has, now as a seek on the local file rather than a ranged bucket read.
func TestServeCachedObjectHonoursRange(t *testing.T) {
	f := newFixture(t, nil, 5<<20)
	f.publish(t, "rng", map[string]string{"index.html": "0123456789"})
	rr := f.get("GET", "rng", "/", map[string]string{"Range": "bytes=2-4"})
	require.Equal(t, 206, rr.Code)
	require.Equal(t, "234", rr.Body.String())
	require.Equal(t, "bytes 2-4/10", rr.Header().Get("Content-Range"))
	require.Equal(t, int32(2), f.blob.gets.Load(), "the manifest and one fill; the range is a seek on the cached file")
	rr = f.get("GET", "rng", "/", map[string]string{"Range": "bytes=20-30"})
	require.Equal(t, 416, rr.Code)
	require.Equal(t, "bytes */10", rr.Header().Get("Content-Range"))
	require.Equal(t, int32(2), f.blob.gets.Load(), "answered from the cache")
	rr = f.get("GET", "rng", "/", nil)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "0123456789", rr.Body.String())
	require.Equal(t, int32(2), f.blob.gets.Load())
}

func TestServeRecoversAfterCacheOpen(t *testing.T) {
	for _, fault := range []string{"directory", "truncated"} {
		for _, response := range []string{"full", "range", "multipart", "custom404"} {
			t.Run(fault+"/"+response, func(t *testing.T) {
				f := newFixture(t, nil, 5<<20)
				var reported []error
				var err error
				f.h.cache, err = diskcache.New(f.cacheDir, 1<<20, diskcache.OnError(func(op string, err error) {
					require.Equal(t, "open", op)
					reported = append(reported, err)
				}))
				require.NoError(t, err)
				path, file := "/", "index.html"
				status := http.StatusOK
				if response == "custom404" {
					path, file, status = "/missing", "404.html", http.StatusNotFound
				}
				f.publish(t, "fault", map[string]string{file: "0123456789"})
				require.Equal(t, "0123456789", f.get("GET", "fault", path, nil).Body.String())
				files, err := filepath.Glob(filepath.Join(f.cacheDir, "objects", "*", "*"))
				require.NoError(t, err)
				require.Len(t, files, 1)
				if fault == "directory" {
					require.NoError(t, os.Remove(files[0]))
					require.NoError(t, os.Mkdir(files[0], 0o755))
				} else {
					require.NoError(t, os.Truncate(files[0], 4))
				}
				headers := map[string]string{}
				switch response {
				case "range":
					headers["Range"] = "bytes=2-8"
					status = http.StatusPartialContent
				case "multipart":
					headers["Range"] = "bytes=2-5,8-9"
					status = http.StatusPartialContent
				}
				rr := f.get("GET", "fault", path, headers)
				require.Equal(t, status, rr.Code)
				switch response {
				case "range":
					require.Equal(t, "2345678", rr.Body.String())
					require.Equal(t, "bytes 2-8/10", rr.Header().Get("Content-Range"))
				case "multipart":
					media, params, err := mime.ParseMediaType(rr.Header().Get("Content-Type"))
					require.NoError(t, err)
					require.Equal(t, "multipart/byteranges", media)
					parts := multipart.NewReader(rr.Body, params["boundary"])
					for _, want := range []struct{ body, contentRange string }{{"2345", "bytes 2-5/10"}, {"89", "bytes 8-9/10"}} {
						part, err := parts.NextPart()
						require.NoError(t, err)
						body, err := io.ReadAll(part)
						require.NoError(t, err)
						require.Equal(t, want.body, string(body))
						require.Equal(t, want.contentRange, part.Header.Get("Content-Range"))
					}
					_, err = parts.NextPart()
					require.ErrorIs(t, err, io.EOF)
				default:
					require.Equal(t, "0123456789", rr.Body.String())
					require.Equal(t, "10", rr.Header().Get("Content-Length"))
				}
				require.Len(t, reported, 1)
				require.ErrorIs(t, reported[0], diskcache.ErrCache)
				bytes, objects := f.h.cache.Stats()
				require.Equal(t, int64(10), bytes, "a reader fault does not release accounted storage")
				require.Equal(t, int64(1), objects)
			})
		}
	}
}

// corruptingBlob answers a Get for a key ending in suffix with different bytes than the bucket holds,
// which is what a fill's digest check exists to catch.
type corruptingBlob struct {
	blob.Store
	suffix string
}

func (c corruptingBlob) Get(ctx context.Context, key string, opts blob.GetOptions) (*blob.Object, error) {
	obj, err := c.Store.Get(ctx, key, opts)
	if err != nil || !strings.HasSuffix(key, c.suffix) {
		return obj, err
	}
	data, err := io.ReadAll(obj.Body)
	_ = obj.Body.Close()
	if err != nil {
		return nil, err
	}
	for i := range data {
		data[i] = 'x'
	}
	obj.Body = io.NopCloser(bytes.NewReader(data))
	return obj, nil
}

// TestServeDigestMismatchIsAnErrorLineAndABucketRead: bytes that do not match what the deploy
// recorded are a fault upstream of the cache. The cache refuses them, its hook logs that at error
// level, and the visitor is served from the bucket as after any other cache failure. The cache is
// not a verifier of the bucket, so the corrupt bytes still go out.
func TestServeDigestMismatchIsAnErrorLineAndABucketRead(t *testing.T) {
	f := newFixture(t, nil, 5<<20)
	f.publish(t, "dg", map[string]string{"index.html": "genuine"})
	buf := f.captureLog(slog.LevelError)
	f.rebind(corruptingBlob{Store: f.blob.Store, suffix: "index.html"}, 5<<20)
	rr := f.get("GET", "dg", "/", nil)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "xxxxxxx", rr.Body.String())
	require.Contains(t, buf.String(), "level=ERROR")
	require.Contains(t, buf.String(), "digest")
	require.Contains(t, buf.String(), "op=fill")
	require.Equal(t, 1, strings.Count(buf.String(), "object cache failed"), "the hook owns the one error line")
	_, objects := f.h.cache.Stats()
	require.Zero(t, objects, "nothing was cached")
}

// requirePageHeaders pins the headers the branded pages share with every other drop-host response.
// The page renderers are shared code, so the drop host sets the policy the templates know nothing about.
func requirePageHeaders(t *testing.T, rr *httptest.ResponseRecorder) {
	t.Helper()
	require.Equal(t, "text/html; charset=utf-8", rr.Header().Get("Content-Type"))
	require.Equal(t, "private, no-cache", rr.Header().Get("Cache-Control"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "strict-origin-when-cross-origin", rr.Header().Get("Referrer-Policy"))
}

func TestServeDropStates(t *testing.T) {
	f := newFixture(t, nil, 5<<20)
	rr := f.get("GET", "nothing", "/", nil)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "No drop at this address")
	require.Contains(t, rr.Body.String(), "https://drop.example.com")
	requirePageHeaders(t, rr)

	ctx := context.Background()
	days := 1
	future := f.now.Add(time.Hour)
	// A drop and its first deploy are one transaction, so the pending row goes in with the drop here
	// as it does in production. It is the row that says a deploy is on its way, and the holding page
	// is now what it says rather than what the empty drop row leaves a reader to assume.
	f.newDrop(t, "pending", f.pendingDeploy("D-pending"))
	rr = f.get("GET", "pending", "/", nil)
	require.Equal(t, 503, rr.Code)
	require.Equal(t, "2", rr.Header().Get("Retry-After"))
	requirePageHeaders(t, rr)

	f.publish(t, "old", map[string]string{"index.html": "x"})
	past := f.now.Add(-time.Minute)
	require.NoError(t, f.st.Drops().SetRetention(ctx, f.drop.ID, f.drop.RetentionDays, &past, f.now))
	f.drop.ExpiresAt = &past
	f.h.drops.Invalidate("old")
	rr = f.get("GET", "old", "/", nil)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "expired")
	requirePageHeaders(t, rr)

	f.publish(t, "gone", map[string]string{"index.html": "x"})
	require.NoError(t, f.st.Drops().SoftDelete(ctx, f.drop.ID, store.ReasonDeleted, f.now))
	f.h.drops.Invalidate("gone")
	rr = f.get("GET", "gone", "/", nil)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "This drop was deleted", "a visitor who followed a link is told what happened to it")
	require.Contains(t, rr.Body.String(), f.now.Format(time.RFC1123), "and when")
	requirePageHeaders(t, rr)

	// The same name deployed again. The live row wins over the deletion it replaced, so the answer is
	// about the new drop: its first deploy is still running, which is the holding page rather than
	// any 404.
	reused := &store.Drop{Type: store.TypeSite, ID: "R", Slug: "gone", OwnerID: "U", RetentionDays: &days, ExpiresAt: &future, CreatedAt: f.now, UpdatedAt: f.now}
	require.NoError(t, f.st.Drops().Create(ctx, reused))
	reusedDeploy := f.pendingDeploy("D-reused")
	reusedDeploy.DropID = reused.ID
	require.NoError(t, f.st.Deploys().Create(ctx, reusedDeploy))
	f.h.drops.Invalidate("gone")
	rr = f.get("GET", "gone", "/", nil)
	require.Equal(t, 503, rr.Code, "the reused slug resolves to the new drop, not to the old deletion")
	require.NotContains(t, rr.Body.String(), "This drop was deleted")
}

// A failed first deploy frees its slug at once rather than waiting for a retention window, so the
// deploy service, and the janitor after it, soft-delete the drop with reason failed_first_deploy.
// That row is what most visitors of a drop whose first deploy failed actually meet, and the page for
// it said the drop "was deleted on" that timestamp: an act nobody performed, at a time nothing was
// published. The reason has an answer of its own now.
func TestServeDropWhoseFirstDeployFailedIsNotReportedAsDeleted(t *testing.T) {
	f := newFixture(t, nil, 5<<20)
	drop := f.newDrop(t, "flopped", f.failedDeploy("D-flopped"))
	require.NoError(t, f.st.Drops().SoftDelete(context.Background(), drop.ID, store.ReasonFailedFirstDeploy, f.now))
	f.h.drops.Invalidate("flopped")

	rr := f.get("GET", "flopped", "/", nil)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "Nothing was published here")
	require.Contains(t, rr.Body.String(), "failed")
	require.NotContains(t, rr.Body.String(), "was deleted", "nobody deleted this drop")
	require.NotContains(t, rr.Body.String(), f.now.Format(time.RFC1123), "and no date on the row says when anything was published")
	requirePageHeaders(t, rr)
}

// newDrop creates a live drop with no deploy serving, which is the state every case below starts
// from, and the deploys the case wants behind it. The drop host resolves a slug to a row that says
// only that nothing is serving, so what a visitor is owed comes from the deploys.
func (f *fixture) newDrop(t *testing.T, slug string, deploys ...*store.Deploy) *store.Drop {
	t.Helper()
	ctx := context.Background()
	days := 1
	future := f.now.Add(time.Hour)
	drop := &store.Drop{Type: store.TypeSite, ID: "S-" + slug, Slug: slug, OwnerID: "U", RetentionDays: &days,
		ExpiresAt: &future, CreatedAt: f.now, UpdatedAt: f.now}
	require.NoError(t, f.st.Drops().Create(ctx, drop))
	for _, d := range deploys {
		d.DropID = drop.ID
		require.NoError(t, f.st.Deploys().Create(ctx, d))
	}
	f.h.drops.Invalidate(slug)
	return drop
}

func (f *fixture) pendingDeploy(id string) *store.Deploy {
	lease := f.now.Add(2 * time.Minute)
	return &store.Deploy{ID: id, Status: store.DeployPending, Source: "web", CreatedBy: "U",
		CreatedAt: f.now, LeaseUntil: &lease}
}

func (f *fixture) failedDeploy(id string) *store.Deploy {
	finished := f.now
	return &store.Deploy{ID: id, Status: store.DeployFailed, Error: "zip: not a valid archive",
		Source: "web", CreatedBy: "U", CreatedAt: f.now, FinishedAt: &finished}
}

func (f *fixture) supersededDeploy(id string) *store.Deploy {
	at := f.now
	return &store.Deploy{ID: id, Status: store.DeploySuperseded, Source: "web", CreatedBy: "U",
		CreatedAt: f.now, FinishedAt: &at, SupersededAt: &at}
}

// TestServeDropWithNothingServing covers the answers a drop whose slug resolves but which has no
// deploy serving yet can get. The drop row cannot tell a first deploy that is running from one that
// failed, and the two owe a visitor opposite things: the first is worth waiting for and the second
// never resolves, so a page that refreshes itself every two seconds for as long as the tab is open
// is exactly wrong for it. The drop's newest deploy is what separates them, and the server has it.
//
// Every case here is answered from a pair of observations read at one moment, the drop's newest
// deploy and then the drop's row: the last two are the ones the row re-read decides, and
// TestServeNeverPairsAStaleRowWithAFreshDeploy is the race that pair exists for.
func TestServeDropWithNothingServing(t *testing.T) {
	const refresh = `http-equiv="refresh"`

	t.Run("a deploy that is still running", func(t *testing.T) {
		f := newFixture(t, nil, 5<<20)
		f.newDrop(t, "running", f.pendingDeploy("D-running"))
		rr := f.get("GET", "running", "/", nil)
		require.Equal(t, 503, rr.Code)
		require.Equal(t, "2", rr.Header().Get("Retry-After"))
		require.Contains(t, rr.Body.String(), refresh, "a deploy is on its way, so waiting is the answer")
		require.Contains(t, rr.Body.String(), "refreshes itself")
		requirePageHeaders(t, rr)
	})

	// A deploy that has gone live and a drop row that does not point at it. The flip writes both in
	// one transaction and store.DropRepo keeps every other writer off the pointer, so no writer this
	// server has leaves this pair behind; it was reachable until the retention change stopped writing
	// the row back whole, which is what TestARetentionChangeNeverWritesTheDeployPointer holds shut.
	// The page is still owed an answer for it, and it is the waiting one, because what the pair says
	// is that a deploy of this drop succeeded. The page's sentence therefore has to be true of a
	// deploy that has finished as well as one that has not.
	t.Run("a deploy that has gone live with the row not pointing at it", func(t *testing.T) {
		f := newFixture(t, nil, 5<<20)
		live := &store.Deploy{ID: "D-live", Status: store.DeployLive, Source: "web", CreatedBy: "U", CreatedAt: f.now}
		f.newDrop(t, "flipping", live)
		rr := f.get("GET", "flipping", "/", nil)
		require.Equal(t, 503, rr.Code)
		require.Contains(t, rr.Body.String(), refresh)
		require.NotContains(t, rr.Body.String(), "uploading", "the upload is over; the page must not say otherwise")
	})

	// The defect: nothing is uploading, nothing will be, and the committed page tells every visitor
	// the first deploy is still uploading and goes on refreshing itself for as long as the tab is open.
	t.Run("a first deploy that failed", func(t *testing.T) {
		f := newFixture(t, nil, 5<<20)
		f.newDrop(t, "broken", f.failedDeploy("D-broken"))
		rr := f.get("GET", "broken", "/", nil)
		require.Equal(t, 404, rr.Code, "nothing is published at this address and nothing is on its way")
		require.NotContains(t, rr.Body.String(), refresh, "a refresh here never resolves")
		require.Empty(t, rr.Header().Get("Retry-After"), "and a retry gains the visitor nothing")
		require.Contains(t, rr.Body.String(), "failed")
		require.NotContains(t, rr.Body.String(), "uploading")
		require.NotContains(t, rr.Body.String(), "was deleted", "nobody deleted it")
		requirePageHeaders(t, rr)
	})

	// A retry after the first failure, still with nothing live: the newest deploy decides, so this is
	// the running page rather than the failed one.
	t.Run("a second deploy after a first that failed", func(t *testing.T) {
		f := newFixture(t, nil, 5<<20)
		first := f.failedDeploy("D-first")
		first.CreatedAt = f.now.Add(-time.Minute)
		f.newDrop(t, "retried", first, f.pendingDeploy("D-second"))
		rr := f.get("GET", "retried", "/", nil)
		require.Equal(t, 503, rr.Code)
		require.Contains(t, rr.Body.String(), refresh)
	})

	// A drop row with no deploy behind it at all is a state the deploy path cannot produce, since the
	// drop and its first deploy are one transaction. So the page says what the server can establish,
	// which is that nothing is serving and it cannot tell whether anything will, and it does not
	// refresh: a page that reloads itself forever on a state nobody can resolve is the defect again.
	t.Run("a drop with no deploy on record", func(t *testing.T) {
		f := newFixture(t, nil, 5<<20)
		f.newDrop(t, "bare")
		rr := f.get("GET", "bare", "/", nil)
		require.Equal(t, 503, rr.Code)
		require.NotContains(t, rr.Body.String(), refresh)
		require.Empty(t, rr.Header().Get("Retry-After"), "no interval this server has grounds to name")
		require.Contains(t, rr.Body.String(), "could not tell")
		requirePageHeaders(t, rr)
	})

	// The branch that exists for a status nobody anticipated, anticipated. A superseded deploy is one
	// a newer deploy replaced, so a superseded deploy being the drop's newest contradicts itself:
	// there is no state to report and no resolution to promise, and the answer is the same uncertain
	// page, which neither refreshes nor names a retry interval a client could follow.
	t.Run("a newest deploy whose status explains neither", func(t *testing.T) {
		f := newFixture(t, nil, 5<<20)
		f.newDrop(t, "odd", f.supersededDeploy("D-odd"))
		rr := f.get("GET", "odd", "/", nil)
		require.Equal(t, 503, rr.Code)
		require.NotContains(t, rr.Body.String(), refresh)
		require.Empty(t, rr.Header().Get("Retry-After"))
		require.Contains(t, rr.Body.String(), "could not tell")
		require.NotContains(t, rr.Body.String(), "Nothing was published here", "no terminal claim on a state nobody can read")
		requirePageHeaders(t, rr)
	})

	// The row this branch re-reads is judged by its own state and never by the cached row's. A drop
	// deleted while this replica held a row that said a deploy was on its way gets the deletion's
	// page, rather than a holding page that would go on refreshing itself over a drop that is gone.
	t.Run("a drop deleted since the cached row was read", func(t *testing.T) {
		f := newFixture(t, nil, 5<<20)
		drop := f.newDrop(t, "dropped", f.pendingDeploy("D-dropped"))
		require.Equal(t, 503, f.get("GET", "dropped", "/", nil).Code)
		require.NoError(t, f.st.Drops().SoftDelete(context.Background(), drop.ID, store.ReasonDeleted, f.now))

		rr := f.get("GET", "dropped", "/", nil)
		require.Equal(t, 404, rr.Code)
		require.Contains(t, rr.Body.String(), "This drop was deleted")
		require.NotContains(t, rr.Body.String(), refresh)
		requirePageHeaders(t, rr)
	})

	// And a row purged out from under a cached entry. The reaper's purge grace is twice the slug
	// cache's TTL so that no replica is still holding the slug when the row goes, so this is the
	// answer for a name with nothing behind it rather than a 503 about a drop nobody can name.
	t.Run("a drop purged since the cached row was read", func(t *testing.T) {
		ctx := context.Background()
		f := newFixture(t, nil, 5<<20)
		drop := f.newDrop(t, "purged", f.pendingDeploy("D-purged"))
		require.Equal(t, 503, f.get("GET", "purged", "/", nil).Code)
		require.NoError(t, f.st.Deploys().DeleteByDrop(ctx, drop.ID))
		require.NoError(t, f.st.Drops().HardDelete(ctx, drop.ID))

		rr := f.get("GET", "purged", "/", nil)
		require.Equal(t, 404, rr.Code)
		require.Contains(t, rr.Body.String(), "No drop at this address")
		requirePageHeaders(t, rr)
	})
}

// TestServeNeverPairsAStaleRowWithAFreshDeploy is the race the answers above are drawn into. Each
// one of them combines two observations, the drop row and the drop's newest deploy, and the row this
// replica resolves a request with comes from a cache that may be up to its TTL behind the store. Pair
// a stale row with a deploy read now and the pair describes no moment that ever existed:
//
//	this replica caches a row that says nothing is serving, the first deploy goes live on another
//	replica, a redeploy then fails, and the newest deploy read here says failed while the cached row
//	still says nothing is serving.
//
// The answer that came out of that pair was the terminal one, "Nothing was published here", on a drop
// that was live, on a page that carries no refresh and so never corrects itself.
func TestServeNeverPairsAStaleRowWithAFreshDeploy(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20)
	pending := f.pendingDeploy("D-raced-1")
	drop := f.newDrop(t, "raced", pending)

	// The first request caches the row that says nothing is serving, which is the honest answer then.
	rr := f.get("GET", "raced", "/", nil)
	require.Equal(t, 503, rr.Code)

	// The first deploy succeeds elsewhere, so the drop is live, and a redeploy fails behind it. This
	// replica's cached row is untouched by both.
	f.goLive(t, drop, pending, map[string]string{"index.html": "<h1>live</h1>"})
	second := f.failedDeploy("D-raced-2")
	second.DropID = drop.ID
	second.CreatedAt = f.now.Add(time.Minute)
	require.NoError(t, f.st.Deploys().Create(ctx, second))

	rows := &countingRows{DropReader: f.rows}
	f.h.rows = rows
	rr = f.get("GET", "raced", "/", nil)
	require.NotContains(t, rr.Body.String(), "Nothing was published here",
		"the drop is live, and the failed deploy was a redeploy behind it")
	require.Equal(t, 200, rr.Code, "the row this answer was drawn from has a deploy serving")
	require.Equal(t, "<h1>live</h1>", rr.Body.String())
	require.Equal(t, int32(2), rows.reads.Load(), "one pair of reads: the newest deploy, then the row")

	// And the stale entry is gone, so the next visitor resolves with a row that answers on its own
	// rather than paying for the pair again.
	rr = f.get("GET", "raced", "/", nil)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, int32(2), rows.reads.Load(), "nothing past the slug cache was read a second time")
}

// countingRows counts the reads a request makes past the slug cache, which is how the test above
// tells whether a request went through the nothing-serving branch at all.
type countingRows struct {
	DropReader
	reads atomic.Int32
}

func (c *countingRows) Drop(ctx context.Context, dropID string) (*store.Drop, error) {
	c.reads.Add(1)
	return c.DropReader.Drop(ctx, dropID)
}

func (c *countingRows) NewestDeploy(ctx context.Context, dropID string) (*store.Deploy, error) {
	c.reads.Add(1)
	return c.DropReader.NewestDeploy(ctx, dropID)
}

func TestServeChallengesUnauthenticated(t *testing.T) {
	f := newFixture(t, denyVisitor{}, 5<<20)
	f.publish(t, "auth", map[string]string{"index.html": "secret"})
	rr := f.get("GET", "auth", "/", nil)
	require.Equal(t, 418, rr.Code, "Challenge is called before any lookup")
	require.NotContains(t, rr.Body.String(), "secret")
	rr = f.get("GET", "unknown-slug", "/", nil)
	require.Equal(t, 418, rr.Code, "unauthenticated clients cannot tell unknown slugs from real ones")
}

// brokenVisitor stands in for a visitor authenticator whose store did not answer: CookieVisitor
// reports that as itself rather than as a revoked visitor, and so does the bearer path underneath it.
type brokenVisitor struct{ err error }

func (b brokenVisitor) Authenticate(http.ResponseWriter, *http.Request) (*auth.Principal, error) {
	return nil, b.err
}
func (brokenVisitor) Challenge(w http.ResponseWriter, r *http.Request) { w.WriteHeader(418) }
func (brokenVisitor) StreamCheck(context.Context, *http.Request, *auth.Principal, time.Time) StreamVerdict {
	return StreamUnavailable
}

// TestServeStoreOutageIsNotAChallenge pins that a visitor whose row could not be read is not a
// visitor who needs to sign in. Sending the browser to the identity provider over a database blip is
// a round trip that ends back here for someone who is already signed in, and it hides the outage. A
// drop host answers 503, as it does for the two other dependency failures below.
func TestServeStoreOutageIsNotAChallenge(t *testing.T) {
	f := newFixture(t, brokenVisitor{err: errors.New("serve: read visitor user U: dial tcp: connection refused")}, 5<<20)
	f.publish(t, "auth", map[string]string{"index.html": "secret"})
	rr := f.get("GET", "auth", "/", map[string]string{"Sec-Fetch-Mode": "navigate"})
	require.Equal(t, 503, rr.Code)
	require.NotContains(t, rr.Body.String(), "secret")
	require.Empty(t, rr.Header().Get("Location"), "an outage is not a login redirect")

	// A genuinely unauthenticated visitor still gets the challenge.
	f = newFixture(t, brokenVisitor{err: auth.ErrUnauthenticated}, 5<<20)
	f.publish(t, "auth", map[string]string{"index.html": "secret"})
	require.Equal(t, 418, f.get("GET", "auth", "/", nil).Code)
}

// TestServeLogsAVisitorFailureOnceAtTheRightLevel pins the log an operator actually sees when a
// visitor authenticator fails, which is this boundary's line and only this one. CookieVisitor used to
// log the same failure itself, so an outage was two entries per request, and the boundary's was an
// unconditional Error: the debug downgrade for a client that hung up mid-request was undone one frame
// up, and ordinary disconnects kept producing the noise the downgrade exists to remove. Asserting it
// through ServeHTTP rather than through Authenticate is the point, because Authenticate alone cannot
// see the second line.
func TestServeLogsAVisitorFailureOnceAtTheRightLevel(t *testing.T) {
	// A visitor who hung up mid-request reaches this branch through the same path as an outage, and
	// the handling is identical, so only the level separates them.
	f := newFixture(t, brokenVisitor{err: fmt.Errorf("serve: read visitor user U: %w", context.Canceled)}, 5<<20)
	logged := f.captureLog(slog.LevelDebug)
	f.publish(t, "auth", map[string]string{"index.html": "secret"})
	rr := f.get("GET", "auth", "/", map[string]string{"Sec-Fetch-Mode": "navigate"})
	require.Equal(t, 503, rr.Code, "the request is still refused")
	require.Equal(t, 1, strings.Count(logged.String(), "visitor authentication failed"), "reported once, not twice")
	require.Contains(t, logged.String(), "level=DEBUG")
	require.NotContains(t, logged.String(), "level=ERROR", "a client disconnect is not an error")

	// Every other failure is still an error, so the downgrade did not silence the outages an operator
	// has to act on.
	f = newFixture(t, brokenVisitor{err: errors.New("serve: read visitor user U: dial tcp: connection refused")}, 5<<20)
	logged = f.captureLog(slog.LevelDebug)
	f.publish(t, "auth", map[string]string{"index.html": "secret"})
	require.Equal(t, 503, f.get("GET", "auth", "/", nil).Code)
	require.Equal(t, 1, strings.Count(logged.String(), "visitor authentication failed"), "reported once here too")
	require.Contains(t, logged.String(), "level=ERROR")
	require.Contains(t, logged.String(), "connection refused", "and the cause is in the line")

	// A refused credential is not an operational failure at all: it is answered, not logged.
	f = newFixture(t, brokenVisitor{err: auth.ErrUnauthenticated}, 5<<20)
	logged = f.captureLog(slog.LevelDebug)
	f.publish(t, "auth", map[string]string{"index.html": "secret"})
	require.Equal(t, 418, f.get("GET", "auth", "/", nil).Code)
	require.NotContains(t, logged.String(), "visitor authentication failed")
}

// TestServeRefusesAVisitorAuthThatAnswersNothing pins the VisitorAuth contract at the boundary that
// depends on it. A nil principal with a nil error is not an authenticated visitor, and the branch
// used to check only the error, so such an implementation would have been served the drop. The
// control plane has the same guard, auth.Require's errNoPrincipal, added for the same reason: the
// contract needs enforcing rather than trusting. CookieVisitor never does this today, which is
// exactly why nothing would have caught a future implementation that did.
//
// It takes the 503 path rather than the challenge, because no credential was rejected: sending the
// browser to the identity provider would be a round trip that ends back here.
func TestServeRefusesAVisitorAuthThatAnswersNothing(t *testing.T) {
	f := newFixture(t, brokenVisitor{err: nil}, 5<<20)
	f.publish(t, "auth", map[string]string{"index.html": "secret"})
	rr := f.get("GET", "auth", "/", map[string]string{"Sec-Fetch-Mode": "navigate"})
	// 503 rather than brokenVisitor's 418, so Challenge was not called: no credential was refused.
	require.Equal(t, 503, rr.Code)
	require.NotContains(t, rr.Body.String(), "secret", "and the drop is not served to nobody")
	require.Empty(t, rr.Header().Get("Location"), "a broken contract is not a login redirect")

	// An unknown slug takes the same answer, so the refusal is the authenticator and not the lookup.
	require.Equal(t, 503, f.get("GET", "unknown-slug", "/", nil).Code)
}

func TestServeBlobOutage(t *testing.T) {
	f := newFixture(t, nil, 5<<20)
	f.publish(t, "out", map[string]string{"index.html": "x"})
	f.blob.Store = failingBlob{err: errors.New("s3 down")}
	rr := f.get("GET", "out", "/", nil)
	require.Equal(t, 503, rr.Code)
}

type failingBlob struct{ err error }

func (f failingBlob) Put(context.Context, string, io.Reader, int64, blob.PutOptions) error {
	return f.err
}
func (f failingBlob) Get(context.Context, string, blob.GetOptions) (*blob.Object, error) {
	return nil, f.err
}
func (f failingBlob) Head(context.Context, string) (*blob.Info, error)            { return nil, f.err }
func (f failingBlob) Delete(context.Context, []string) error                      { return f.err }
func (f failingBlob) List(context.Context, string, func(blob.Info) error) error   { return f.err }
func (f failingBlob) Health(context.Context) error                                { return f.err }
func (f failingBlob) Copy(context.Context, string, string, blob.PutOptions) error { return f.err }

// TestServeBrandedErrorAnswers pins that a visitor never meets a bare browser error string on a drop
// host. Every answer here is a person who followed a link, so every one of them is a page from
// dropshelf with the status-specific header that makes it correct: Allow on the 405, Retry-After on
// each 503. The five 503 paths are asserted one at a time because they are five separate branches
// that used to write five copies of the same plain sentence.
func TestServeBrandedErrorAnswers(t *testing.T) {
	requireBrandedError := func(t *testing.T, rr *httptest.ResponseRecorder, status int, title string) {
		t.Helper()
		require.Equal(t, status, rr.Code)
		require.True(t, strings.HasPrefix(rr.Header().Get("Content-Type"), "text/html"), "branded page, not plain text")
		require.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
		require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
		require.Equal(t, "strict-origin-when-cross-origin", rr.Header().Get("Referrer-Policy"))
		require.Contains(t, rr.Body.String(), title)
		require.True(t, strings.HasSuffix(strings.TrimSpace(rr.Body.String()), "</html>"), "a whole document")
	}

	t.Run("a method the drop does not answer", func(t *testing.T) {
		f := newFixture(t, nil, 5<<20)
		f.publish(t, "drop", map[string]string{"index.html": "x"})
		rr := f.get("POST", "drop", "/", nil)
		requireBrandedError(t, rr, 405, "Method not allowed")
		require.Equal(t, "GET, HEAD", rr.Header().Get("Allow"))
		require.Contains(t, rr.Body.String(), "https://drop.example.com", "and a way back to dropshelf")
	})

	t.Run("a drop lookup that failed", func(t *testing.T) {
		f := newFixture(t, nil, 5<<20)
		f.h.drops = NewSlugCache(func(context.Context, string) (*store.Drop, error) {
			return nil, errors.New("sqlite: database is locked")
		}, time.Second, f.nowFn)
		rr := f.get("GET", "drop", "/", nil)
		requireBrandedError(t, rr, 503, "Temporarily unavailable")
		require.Equal(t, "5", rr.Header().Get("Retry-After"))
	})

	t.Run("a manifest fetch that failed", func(t *testing.T) {
		f := newFixture(t, nil, 5<<20)
		f.publish(t, "out", map[string]string{"index.html": "x"})
		f.blob.Store = failingBlob{err: errors.New("s3 down")}
		rr := f.get("GET", "out", "/", nil)
		requireBrandedError(t, rr, 503, "Temporarily unavailable")
		require.Equal(t, "5", rr.Header().Get("Retry-After"))
	})

	t.Run("an object fetch that failed", func(t *testing.T) {
		f := newFixture(t, nil, 5<<20)
		f.publish(t, "obj", map[string]string{"index.html": "x", "other.html": "y"})
		// The first request warms the manifest, so the second one fails on the object alone and takes
		// objectError's branch rather than the manifest one above.
		require.Equal(t, 200, f.get("GET", "obj", "/", nil).Code)
		f.blob.Store = failingBlob{err: errors.New("s3 down")}
		rr := f.get("GET", "obj", "/other.html", nil)
		requireBrandedError(t, rr, 503, "Temporarily unavailable")
		require.Equal(t, "5", rr.Header().Get("Retry-After"))
	})

	t.Run("an authentication outage", func(t *testing.T) {
		f := newFixture(t, brokenVisitor{err: errors.New("dial tcp: connection refused")}, 5<<20)
		f.publish(t, "auth", map[string]string{"index.html": "secret"})
		rr := f.get("GET", "auth", "/", map[string]string{"Sec-Fetch-Mode": "navigate"})
		requireBrandedError(t, rr, 503, "Temporarily unavailable")
		require.Equal(t, "5", rr.Header().Get("Retry-After"))
		require.NotContains(t, rr.Body.String(), "secret")
	})

	t.Run("a first deploy still running", func(t *testing.T) {
		// The holding page is asserted here so the set of answers a drop host can give is covered in
		// one place: this one keeps its own Retry-After of 2 and its own private, no-cache, because it
		// is a page that refreshes itself. Which of the holding page's states a drop gets, and the two
		// that carry no refresh at all, are TestServeDropWithNothingServing's.
		f := newFixture(t, nil, 5<<20)
		f.newDrop(t, "pending", f.pendingDeploy("D-pending"))
		rr := f.get("GET", "pending", "/", nil)
		require.Equal(t, 503, rr.Code)
		require.Equal(t, "2", rr.Header().Get("Retry-After"))
		requirePageHeaders(t, rr)
	})

	t.Run("a deploy lookup that failed", func(t *testing.T) {
		// The store not answering is a dependency failure like the drop lookup above, and it takes the
		// same 503: a page that guessed at the drop's state instead would be the defect this branch
		// was written to remove.
		f := newFixture(t, nil, 5<<20)
		f.newDrop(t, "pending", f.pendingDeploy("D-pending"))
		f.h.rows = brokenRows{DropReader: f.rows, newestDeploy: func(context.Context, string) (*store.Deploy, error) {
			return nil, errors.New("sqlite: database is locked")
		}}
		rr := f.get("GET", "pending", "/", nil)
		requireBrandedError(t, rr, 503, "Temporarily unavailable")
		require.Equal(t, "5", rr.Header().Get("Retry-After"))
	})

	t.Run("a drop row lookup that failed", func(t *testing.T) {
		// The second of the two observations. Without it nothing can be paired, so there is no answer
		// to give about the drop and this is the same 503 as the first.
		f := newFixture(t, nil, 5<<20)
		f.newDrop(t, "pending", f.pendingDeploy("D-pending"))
		f.h.rows = brokenRows{DropReader: f.rows, drop: func(context.Context, string) (*store.Drop, error) {
			return nil, errors.New("sqlite: database is locked")
		}}
		rr := f.get("GET", "pending", "/", nil)
		requireBrandedError(t, rr, 503, "Temporarily unavailable")
	})

	t.Run("a deploy lookup that answered with neither a deploy nor an error", func(t *testing.T) {
		// DropReader's contract broken. Reading a status off the nil would panic and assuming one is
		// what this branch exists to stop, so it is a fault and not a state.
		f := newFixture(t, nil, 5<<20)
		f.newDrop(t, "pending", f.pendingDeploy("D-pending"))
		f.h.rows = brokenRows{DropReader: f.rows, newestDeploy: func(context.Context, string) (*store.Deploy, error) { return nil, nil }}
		rr := f.get("GET", "pending", "/", nil)
		requireBrandedError(t, rr, 503, "Temporarily unavailable")
	})

	t.Run("a drop row lookup that answered with neither a drop nor an error", func(t *testing.T) {
		// The same contract on the other read. Every field this branch judges a row by, its deletion,
		// its expiry and the deploy it points at, would be read off the nil.
		f := newFixture(t, nil, 5<<20)
		f.newDrop(t, "pending", f.pendingDeploy("D-pending"))
		f.h.rows = brokenRows{DropReader: f.rows, drop: func(context.Context, string) (*store.Drop, error) { return nil, nil }}
		rr := f.get("GET", "pending", "/", nil)
		requireBrandedError(t, rr, 503, "Temporarily unavailable")
	})
}

// brokenRows stands in for a DropReader whose store did not answer, or which broke its own contract
// by returning a nil value with a nil error. Whichever read a case is not breaking is the real one,
// so a case exercises one fault and nothing else.
type brokenRows struct {
	DropReader
	newestDeploy func(ctx context.Context, dropID string) (*store.Deploy, error)
	drop         func(ctx context.Context, dropID string) (*store.Drop, error)
}

func (b brokenRows) NewestDeploy(ctx context.Context, dropID string) (*store.Deploy, error) {
	if b.newestDeploy != nil {
		return b.newestDeploy(ctx, dropID)
	}
	return b.DropReader.NewestDeploy(ctx, dropID)
}

func (b brokenRows) Drop(ctx context.Context, dropID string) (*store.Drop, error) {
	if b.drop != nil {
		return b.drop(ctx, dropID)
	}
	return b.DropReader.Drop(ctx, dropID)
}

// TestOpenVisitorChallengeIsAPage covers the one answer that is not the Handler's. OpenVisitor wraps
// an authenticator that always succeeds, so Challenge is unreachable, but it is the answer a visitor
// would meet if that ever changed and it is a page like every other. It carries no dashboard link:
// OpenVisitor is handed an authenticator and nothing else.
func TestOpenVisitorChallengeIsAPage(t *testing.T) {
	rr := httptest.NewRecorder()
	OpenVisitor{}.Challenge(rr, httptest.NewRequest("GET", "https://drop.drop.example.com/", nil))
	require.Equal(t, 401, rr.Code)
	require.True(t, strings.HasPrefix(rr.Header().Get("Content-Type"), "text/html"), "branded page, not plain text")
	require.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "strict-origin-when-cross-origin", rr.Header().Get("Referrer-Policy"))
	require.Contains(t, rr.Body.String(), "Sign-in required")
	require.NotContains(t, rr.Body.String(), "<a href", "there is no dashboard URL to offer")
}
