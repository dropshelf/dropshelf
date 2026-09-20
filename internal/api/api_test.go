package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob/fs"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/retention"
	"github.com/dropshelf/dropshelf/internal/slug"
	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/sqlite"
)

// headerAuth picks a principal from X-Test-User so tests can act as admin or a plain user.
type headerAuth struct{ users map[string]*auth.Principal }

func (h headerAuth) Authenticate(r *http.Request) (*auth.Principal, error) {
	if p, ok := h.users[r.Header.Get("X-Test-User")]; ok {
		return p, nil
	}
	return nil, auth.ErrUnauthenticated
}

type fixture struct {
	h    http.Handler
	deps Deps // kept so a test can rebuild the handler with one setting changed
	st   store.Store
	// bl is the deploy service's object store, wrapped so a test can hold a deploy where production
	// holds it longest: between its pending row and the flip that points the site at it.
	bl    *lifecycletest.HeldBlob
	svc   *deploy.Service
	now   time.Time
	users map[string]*auth.Principal
}

const origin = "https://drop.example.com"

func newFixture(t *testing.T) *fixture {
	db, err := sqlite.Open("file:" + filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	require.NoError(t, db.Migrate(ctx))
	objects, err := fs.New(t.TempDir())
	require.NoError(t, err)
	// Every fixture gets the wrapper, and with nothing held it is a pass-through, so the deploys the
	// other tests drive are unchanged.
	bl := lifecycletest.NewHeldBlob(objects)
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	for _, u := range []*store.User{
		{ID: "ADMIN", Email: "admin@example.com", Name: "Admin", IsAdmin: true, CreatedAt: now, LastLoginAt: now},
		{ID: "ALICE", Email: "alice@example.com", Name: "Alice", CreatedAt: now, LastLoginAt: now},
		{ID: "BOB", Email: "bob@example.com", Name: "Bob", CreatedAt: now, LastLoginAt: now},
	} {
		require.NoError(t, db.Users().Create(ctx, u))
	}
	// A discard logger keeps the deploy service's own info lines out of the test output.
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	checker := slug.NewChecker([]string{"admin", "www"})
	rules := retention.Rules{Default: 7, MaxCustom: 365, AllowPinned: true}
	// The clocks read f.now rather than capturing it, so a test that advances the fixture's clock is
	// answered by the handlers on the time it set. Nothing calls either closure before f.now is
	// assigned below.
	f := &fixture{}
	svc := &deploy.Service{Store: db, Blob: bl, Uploader: &deploy.Uploader{Blob: bl, Concurrency: 2, SpoolDir: t.TempDir()},
		Limits: deploy.Limits{MaxFiles: 100, MaxFileBytes: 1 << 20, MaxTotalBytes: 4 << 20}, MaxZipBytes: 1 << 20, MaxConcurrent: 4,
		LeaseTTL: 2 * time.Minute, Retention: rules, Slugs: checker, MaxSitesPerUser: 10, SpoolDir: t.TempDir(),
		Now: func() time.Time { return f.now }, Log: log}
	svc.Init()
	users := map[string]*auth.Principal{
		"admin": {UserID: "ADMIN", Email: "admin@example.com", Name: "Admin", Admin: true, Kind: auth.KindSession},
		"alice": {UserID: "ALICE", Email: "alice@example.com", Name: "Alice", Kind: auth.KindSession},
		"bob":   {UserID: "BOB", Email: "bob@example.com", Name: "Bob", Kind: auth.KindSession},
	}
	deps := Deps{Store: db, Deploys: svc, Auth: headerAuth{users}, Blob: bl, Slugs: checker, Retention: rules,
		SiteURL: func(s string) string { return "https://" + s + ".drop.example.com" },
		// A version's own address, as config.ServerConfig.PreviewURL builds it: one label,
		// "v<n>--<slug>", so it sits inside the same single-label wildcard a site does.
		PreviewURL: func(slug string, version int) string {
			label := "v" + strconv.Itoa(version) + "--" + slug
			if len(label) > 63 {
				return ""
			}
			return "https://" + label + ".drop.example.com"
		},
		PublicOrigin: origin,
		MaxZipBytes:  1 << 20, LongPollMax: 10 * time.Second, UploadTimeout: time.Minute, MaxCommentBytes: 4096,
		MaxAvatarBytes: 2 << 20, MaxBioBytes: 1024,
		TokenDefaultTTL: 90 * 24 * time.Hour, TokenMaxTTL: 365 * 24 * time.Hour,
		Instance: InstanceRepr{Version: "test", AuthProvider: "test", BaseDomain: "drop.example.com",
			Retention: RetentionRulesRepr{Default: "7d", Presets: []string{"1d", "7d"}, MaxCustom: "365d", AllowPinned: true},
			Limits:    LimitsRepr{MaxZipBytes: 1 << 20, MaxFiles: 100, MaxFileBytes: 1 << 20, MaxTotalBytes: 4 << 20, MaxSitesPerUser: 10},
			Tokens:    TokenRulesRepr{DefaultTTL: "90d", MaxTTL: "365d"},
			Deploy:    DeployRulesRepr{KeepHistory: 5},
			Social:    SocialRulesRepr{MaxCommentBytes: 4096},
			Profiles:  ProfileRulesRepr{MaxAvatarBytes: 2 << 20, MaxBioBytes: 1024}},
		Now: func() time.Time { return f.now }, Log: log}
	f.h, f.deps, f.st, f.bl, f.svc, f.now, f.users = New(deps), deps, db, bl, svc, now, users
	return f
}

// pendingDeploy inserts a deploy row that stays pending. No route can produce one on demand, because
// the service always finishes what it starts, and the schema requires a lease on a pending row so
// that a stalled deploy is reclaimable.
func (f *fixture) pendingDeploy(t *testing.T, slugName string) string {
	t.Helper()
	ctx := context.Background()
	site, err := f.st.Sites().GetBySlug(ctx, slugName)
	require.NoError(t, err)
	lease := f.now.Add(2 * time.Minute)
	d := &store.Deploy{ID: "PENDING-" + slugName, SiteID: site.ID, Status: store.DeployPending,
		Source: "api", CreatedBy: site.OwnerID, CreatedAt: f.now, LeaseUntil: &lease}
	require.NoError(t, f.st.Deploys().Create(ctx, d))
	return d.ID
}

// principalLike clones one fixture principal under a new id and address and puts the user row in
// the store, for a test that needs a member the fixture does not already have.
func (f *fixture) principalLike(t *testing.T, from, id, email string) *auth.Principal {
	t.Helper()
	p := *f.users[from]
	p.UserID, p.Email = id, email
	require.NoError(t, f.st.Users().Create(context.Background(), &store.User{ID: id, Email: email, Name: id,
		CreatedAt: f.now, LastLoginAt: f.now}))
	return &p
}

type call struct {
	method, path, user, body, contentType string
	noOrigin                              bool
}

func (f *fixture) do(t *testing.T, c call) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var body io.Reader
	if c.body != "" {
		body = bytes.NewReader([]byte(c.body))
	}
	req := httptest.NewRequest(c.method, origin+c.path, body)
	req.Header.Set("X-Test-User", c.user)
	if !c.noOrigin {
		req.Header.Set("Origin", origin)
	}
	if c.contentType != "" {
		req.Header.Set("Content-Type", c.contentType)
	} else if c.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	f.h.ServeHTTP(rr, req)
	var out map[string]any
	if rr.Body.Len() > 0 && json.Valid(rr.Body.Bytes()) {
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
	}
	return rr, out
}

// doWithHeaders is do with extra request headers, for the few tests that need one the call struct
// does not carry.
func (f *fixture) doWithHeaders(t *testing.T, c call, hdr map[string]string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var body io.Reader
	if c.body != "" {
		body = bytes.NewReader([]byte(c.body))
	}
	req := httptest.NewRequest(c.method, origin+c.path, body)
	req.Header.Set("X-Test-User", c.user)
	if !c.noOrigin {
		req.Header.Set("Origin", origin)
	}
	if c.contentType != "" {
		req.Header.Set("Content-Type", c.contentType)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	f.h.ServeHTTP(rr, req)
	var out map[string]any
	if rr.Body.Len() > 0 && json.Valid(rr.Body.Bytes()) {
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
	}
	return rr, out
}

func zipOf(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := newZipWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, _ = w.Write([]byte(body))
	}
	require.NoError(t, zw.Close())
	return buf.String()
}

// deploySite puts a live site in the store by driving the real create route, so every test that needs
// a site exercises the same path a client takes.
func (f *fixture) deploySite(t *testing.T, user, slugName string) string {
	t.Helper()
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/sites?slug=" + slugName + "&retention=30d", user: user,
		body: zipOf(t, map[string]string{"index.html": "<h1>" + slugName + "</h1>"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	id := out["deploy"].(map[string]any)["id"].(string)
	f.svc.Wait()
	dep, err := f.st.Deploys().Get(context.Background(), id)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, dep.Status, "fixture deploy did not go live")
	return id
}

func TestMe(t *testing.T) {
	f := newFixture(t)
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/me", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "alice@example.com", out["email"])
	require.Equal(t, false, out["admin"])
	require.Equal(t, "application/json", rr.Header().Get("Content-Type"))
	require.Equal(t, "frame-ancestors 'none'", rr.Header().Get("Content-Security-Policy"))
	require.Equal(t, "DENY", rr.Header().Get("X-Frame-Options"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/me", user: "nobody"})
	require.Equal(t, 401, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	require.Equal(t, float64(401), out["status"])
	require.Equal(t, "/api/v1/me", out["instance"])
	require.Equal(t, "about:blank", out["type"])
}

// brokenAuth stands in for an authenticator whose store did not answer. It returns the error as
// itself, which is what TokenAuth and SessionAuth do rather than folding an outage into
// ErrUnauthenticated.
type brokenAuth struct{ err error }

func (b brokenAuth) Authenticate(*http.Request) (*auth.Principal, error) { return nil, b.err }

// TestStoreOutageOnTheAuthPathIs503 pins the difference between a refused credential and an
// authenticator that could not reach its store. Both used to answer 401 "Log in or present a bearer
// token", so a database blip told every agent its token was invalid, and the agent guide tells an
// agent to read detail first: it would discard or regenerate a perfectly good token. An outage is a
// 503 the client should retry, and it is logged at the boundary that decides.
func TestStoreOutageOnTheAuthPathIs503(t *testing.T) {
	f := newFixture(t)
	var logged bytes.Buffer
	deps := f.deps
	deps.Auth = brokenAuth{err: fmt.Errorf("auth: read token user U: %w", errors.New("dial tcp: connection refused"))}
	deps.Log = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelError}))
	h := New(deps)

	req := httptest.NewRequest("GET", origin+"/api/v1/me", nil)
	req.Header.Set("Authorization", "Bearer odp_whatever")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	require.Equal(t, http.StatusServiceUnavailable, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	var out map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &out))
	require.Equal(t, float64(503), out["status"])
	require.Contains(t, out["title"], "Authentication")
	require.NotContains(t, out["detail"], "connection refused", "the store's error stays in the log")
	require.Contains(t, logged.String(), "connection refused", "and it does reach the log")

	// A genuinely absent or rejected credential is unchanged: 401 with the sentence a client acts on.
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/me", user: "nobody"})
	require.Equal(t, 401, rr.Code)
	require.Equal(t, "Log in or present a bearer token.", out["detail"])
}

func TestSlugAvailability(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "taken")
	cases := map[string][2]any{
		"/api/v1/slugs/free":  {true, nil},
		"/api/v1/slugs/taken": {false, "taken"},
		"/api/v1/slugs/admin": {false, "reserved"},
		"/api/v1/slugs/Bad_x": {false, "invalid"},
	}
	for path, want := range cases {
		rr, out := f.do(t, call{method: "GET", path: path, user: "bob"})
		require.Equal(t, 200, rr.Code, path)
		require.Equal(t, want[0], out["available"], path)
		require.Equal(t, want[1], out["reason"], path)
	}

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/slugs/taken", user: "bob"})
	require.Equal(t, 200, rr.Code)
	sugg, ok := out["suggestions"].([]any)
	require.True(t, ok, "a taken name carries suggestions: %v", out)
	require.NotEmpty(t, sugg)
	require.LessOrEqual(t, len(sugg), 3)
	for _, s := range sugg {
		require.Regexp(t, `^taken-[0-9]{1,3}$`, s)
	}
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/slugs/free", user: "bob"})
	require.Equal(t, 200, rr.Code)
	require.Nil(t, out["suggestions"], "a free name needs none")
}

// slowSites is a site repository whose ExistingSlugs answers nothing until its context is done, or
// until block elapses if nothing ever cancels it. Every other call passes through.
type slowSites struct {
	store.SiteRepo
	block time.Duration
}

func (r slowSites) ExistingSlugs(ctx context.Context, _ []string) (map[string]bool, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(r.block):
		return map[string]bool{}, nil
	}
}

// slowSuggestStore is a store that hands out slowSites in place of its own site repository.
type slowSuggestStore struct {
	store.Store
	block time.Duration
}

func (s slowSuggestStore) Sites() store.SiteRepo {
	return slowSites{SiteRepo: s.Store.Sites(), block: s.block}
}

// TestSlugAvailabilityAnswersWhenSuggestionsTimeOut pins the budget the suggestion lookup runs
// under. The availability answer is one cheap indexed read and the dashboard asks for it while a
// person types; the suggestions are a second query on top, so a store that has gone slow must cost
// that keystroke a fraction of a second and then be dropped, not hold the answer for the lifetime of
// the request. The request here carries no deadline of its own, exactly as a real one may not, so
// the only thing that can end the wait is the handler's own timeout: without it this test would sit
// for the whole of block and fail on the elapsed bound below.
func TestSlugAvailabilityAnswersWhenSuggestionsTimeOut(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "taken")
	var logged bytes.Buffer
	deps := f.deps
	// Far longer than the handler's budget, so a handler that waited on the store rather than on its
	// own deadline is unmistakable in the elapsed time.
	deps.Store = slowSuggestStore{Store: f.st, block: 10 * time.Second}
	deps.Log = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelWarn}))
	h := New(deps)

	req := httptest.NewRequest("GET", origin+"/api/v1/slugs/taken", nil)
	req.Header.Set("X-Test-User", "bob")
	req.Header.Set("Origin", origin)
	rr := httptest.NewRecorder()
	start := time.Now()
	h.ServeHTTP(rr, req)
	elapsed := time.Since(start)

	require.Equal(t, 200, rr.Code, "the availability answer still goes out")
	var out map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &out))
	require.Equal(t, false, out["available"])
	require.Equal(t, "taken", out["reason"])
	require.Nil(t, out["suggestions"], "a lookup that ran out of time contributes none")
	require.GreaterOrEqual(t, elapsed, suggestionTimeout, "the budget is actually waited out")
	require.Less(t, elapsed, 5*time.Second, "and it is the handler's budget, not the store's own pace")
	require.Contains(t, logged.String(), "slug suggestions failed", "the dropped lookup is logged")
	require.Contains(t, logged.String(), context.DeadlineExceeded.Error())
}

func TestListAndGetSites(t *testing.T) {
	f := newFixture(t)
	for _, s := range []string{"a1", "a2", "a3"} {
		f.deploySite(t, "alice", s)
	}
	f.deploySite(t, "bob", "b1")

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/sites?limit=2", user: "alice"})
	require.Equal(t, 200, rr.Code)
	items := out["items"].([]any)
	require.Len(t, items, 2)
	require.NotEmpty(t, out["nextCursor"])
	first := items[0].(map[string]any)
	require.Equal(t, "https://a3.drop.example.com", first["url"])
	require.Equal(t, "30d", first["retention"])
	require.Equal(t, "alice@example.com", first["owner"].(map[string]any)["email"])
	require.Equal(t, "live", first["currentDeploy"].(map[string]any)["status"])

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites?limit=2&cursor=" + out["nextCursor"].(string), user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Len(t, out["items"].([]any), 1)
	require.Nil(t, out["nextCursor"])

	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites?all=true", user: "alice"})
	require.Equal(t, 403, rr.Code, "only admins list everything")
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites?all=true", user: "admin"})
	require.Equal(t, 200, rr.Code)
	require.Len(t, out["items"].([]any), 4)

	_, out = f.do(t, call{method: "GET", path: "/api/v1/sites?q=A1", user: "alice"})
	require.Len(t, out["items"].([]any), 1)

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites/b1", user: "alice"})
	require.Equal(t, 200, rr.Code, "any authenticated user may read metadata")
	require.Equal(t, "b1", out["slug"])
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/nope", user: "alice"})
	require.Equal(t, 404, rr.Code)
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites?cursor=garbage!", user: "alice"})
	require.Equal(t, 400, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	require.Equal(t, "Invalid cursor", out["title"])
	require.NotContains(t, out["detail"], "store:", "the detail must not name an internal package")
}

func TestSiteReprShape(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "shape")
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/sites/shape", user: "alice"})
	require.Equal(t, 200, rr.Code)
	keys := make([]string, 0, len(out))
	for k := range out {
		keys = append(keys, k)
	}
	require.ElementsMatch(t, []string{"slug", "url", "owner", "visibility", "social", "retention", "expiresAt", "currentDeploy", "createdAt", "updatedAt"}, keys)
	social := out["social"].(map[string]any)
	socialKeys := make([]string, 0, len(social))
	for k := range social {
		socialKeys = append(socialKeys, k)
	}
	require.ElementsMatch(t, []string{"likes", "comments", "likedByMe", "bookmarkedByMe"}, socialKeys)
	require.Equal(t, "public", out["visibility"], "a site created without a visibility is public")
	require.Equal(t, "2026-10-05T10:00:00Z", out["expiresAt"], "30 days after the fixed clock")
	require.Equal(t, "2026-09-05T10:00:00Z", out["createdAt"])

	owner := out["owner"].(map[string]any)
	ownerKeys := make([]string, 0, len(owner))
	for k := range owner {
		ownerKeys = append(ownerKeys, k)
	}
	require.ElementsMatch(t, []string{"id", "email", "name"}, ownerKeys, "the owner is never exposed with an admin flag")

	dep := out["currentDeploy"].(map[string]any)
	require.Equal(t, "live", dep["status"])
	require.Equal(t, float64(1), dep["fileCount"])
	require.Equal(t, "web", dep["source"])
	require.NotEmpty(t, dep["totalBytes"])
	require.NotEmpty(t, dep["finishedAt"])
	require.NotContains(t, dep, "error", "a healthy deploy carries no error field")
	require.NotContains(t, dep, "site", "the site does not nest itself under its own deploy")
}

func TestLimitBounds(t *testing.T) {
	f := newFixture(t)
	for _, l := range []string{"0", "-1", "201", "abc"} {
		rr, out := f.do(t, call{method: "GET", path: "/api/v1/sites?limit=" + l, user: "alice"})
		require.Equal(t, 400, rr.Code, "limit=%q", l)
		require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
		require.Equal(t, "Invalid limit", out["title"])
	}
	for _, l := range []string{"1", "200", ""} {
		rr, _ := f.do(t, call{method: "GET", path: "/api/v1/sites?limit=" + l, user: "alice"})
		require.Equal(t, 200, rr.Code, "limit=%q", l)
	}
}

func TestUnknownRouteIsProblemJSON(t *testing.T) {
	f := newFixture(t)
	for _, c := range []call{
		{method: "GET", path: "/api/v1/nope", user: "alice"},
		{method: "GET", path: "/api/v1/", user: "alice"},
		{method: "DELETE", path: "/api/v1/me", user: "alice"},
	} {
		rr, out := f.do(t, c)
		require.Equal(t, 404, rr.Code, c.path)
		require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"), c.path)
		require.Equal(t, float64(404), out["status"], c.path)
		require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"), c.path)
	}
}

func TestMapError(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		title  string
	}{
		{"validation", &deploy.ValidationError{Msg: "path escapes the archive: .."}, 422, "Zip rejected"},
		{"wrapped validation", fmt.Errorf("upload: %w", &deploy.ValidationError{Msg: "bad"}), 422, "Zip rejected"},
		{"too large", deploy.ErrTooLarge, 413, "Zip too large"},
		{"busy", deploy.ErrBusy, 503, "Too many deploys in flight"},
		{"draining", deploy.ErrDraining, 503, "Server is shutting down"},
		{"slug taken", deploy.ErrSlugTaken, 409, "Slug taken"},
		{"pending", deploy.ErrPending, 409, "Deploy in progress"},
		{"site limit", deploy.ErrSiteLimit, 403, "Site limit reached"},
		{"forbidden", deploy.ErrForbidden, 403, "Forbidden"},
		{"site deleted", deploy.ErrSiteDeleted, 404, "Not found"},
		{"wrapped site deleted", fmt.Errorf("redeploy: %w", deploy.ErrSiteDeleted), 404, "Not found"},
		{"reserved slug", slug.ErrReserved, 409, "Slug reserved"},
		{"invalid slug", slug.ErrInvalid, 400, "Invalid slug"},
		{"invalid retention", fmt.Errorf("%w: got \"999d\", max 365d", retention.ErrInvalid), 400, "Invalid retention"},
		{"not found", store.ErrNotFound, 404, "Not found"},
		{"conflict", store.ErrConflict, 409, "Conflict"},
		{"invalid cursor", fmt.Errorf("%w: not base64url", store.ErrInvalidCursor), 400, "Invalid cursor"},
		{"unknown", errors.New("sqlite: SELECT id FROM sites: /var/lib/dropshelf/db is locked"), 500, "Internal error"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			status, title, _ := MapError(c.err)
			require.Equal(t, c.status, status)
			require.Equal(t, c.title, title)

			rr := httptest.NewRecorder()
			writeErr(rr, httptest.NewRequest("GET", "/api/v1/sites", nil), c.err)
			require.Equal(t, c.status, rr.Code)
			require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
			var p Problem
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &p))
			require.Equal(t, c.status, p.Status)
			require.Equal(t, c.title, p.Title)
			require.Equal(t, "about:blank", p.Type)
			require.Equal(t, "/api/v1/sites", p.Instance)
			for _, leak := range []string{"sqlite", "SELECT", "/var/lib"} {
				require.NotContains(t, p.Detail, leak, "detail leaked an internal string")
			}
		})
	}
}

func TestDeployLifecycle(t *testing.T) {
	f := newFixture(t)
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/sites?slug=hello&retention=30d", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "<h1>hi</h1>"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	dep := out["deploy"].(map[string]any)
	site := out["site"].(map[string]any)
	require.Equal(t, "pending", dep["status"])
	require.Equal(t, "https://hello.drop.example.com", site["url"])
	id := dep["id"].(string)

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/deploys/" + id + "?wait=5s", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "live", out["status"])
	require.Equal(t, float64(1), out["fileCount"])
	require.Equal(t, "hello", out["site"].(map[string]any)["slug"])
	require.NotNil(t, out["site"].(map[string]any)["expiresAt"])

	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/sites/hello", user: "alice", body: `{"retention":"pinned"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, "pinned", out["retention"])
	require.Nil(t, out["expiresAt"])

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/sites/hello/deploys", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "v2"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	id2 := out["deploy"].(map[string]any)["id"].(string)
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/deploys/" + id2 + "?wait=5s", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, "live", out["status"])
	require.Equal(t, id2, out["site"].(map[string]any)["currentDeploy"].(map[string]any)["id"])

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/sites/hello", user: "alice"})
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/hello", user: "alice"})
	require.Equal(t, 404, rr.Code)
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/deploys/" + id, user: "alice"})
	require.Equal(t, 200, rr.Code, "deploy rows stay readable until the reaper purges them")
	require.Equal(t, "superseded", out["status"])
}

func TestDeployErrors(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "mine")

	rr, out := f.do(t, call{method: "POST", path: "/api/v1/sites?slug=mine", user: "bob",
		body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	require.Equal(t, 409, rr.Code)
	require.Equal(t, "Slug taken", out["title"])

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/sites?slug=admin", user: "bob",
		body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	require.Equal(t, 409, rr.Code)
	require.Equal(t, "Slug reserved", out["title"])

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/sites?slug=Bad", user: "bob",
		body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	require.Equal(t, 400, rr.Code)

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/sites?retention=999d", user: "bob",
		body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	require.Equal(t, 400, rr.Code)

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/sites", user: "bob",
		body: zipOf(t, map[string]string{"../evil": "x"}), contentType: "application/zip"})
	require.Equal(t, 422, rr.Code)
	require.Equal(t, "Zip rejected", out["title"])
	require.Contains(t, out["detail"], "..")

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/sites", user: "bob", body: "not a zip", contentType: "application/zip"})
	require.Equal(t, 422, rr.Code)

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/sites", user: "bob", body: `{"x":1}`, contentType: "application/json"})
	require.Equal(t, 415, rr.Code, "uploads must be application/zip")

	big := bytes.Repeat([]byte("a"), 2<<20)
	req := httptest.NewRequest("POST", origin+"/api/v1/sites", bytes.NewReader(big))
	req.Header.Set("X-Test-User", "bob")
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/zip")
	rr = httptest.NewRecorder()
	f.h.ServeHTTP(rr, req)
	require.Equal(t, 413, rr.Code)

	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/mine", user: "bob", body: `{"retention":"1d"}`})
	require.Equal(t, 403, rr.Code, "not the owner")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/sites/mine", user: "bob"})
	require.Equal(t, 403, rr.Code)
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/mine", user: "admin", body: `{"retention":"1d"}`})
	require.Equal(t, 200, rr.Code, "admins may")
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/mine", user: "alice", body: `{"retention":"bogus"}`})
	require.Equal(t, 400, rr.Code)
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/mine", user: "alice", body: `{"retention":`})
	require.Equal(t, 400, rr.Code)

	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/deploys/nope", user: "alice"})
	require.Equal(t, 404, rr.Code)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/deploys/nope?wait=abc", user: "alice"})
	require.Equal(t, 400, rr.Code)
}

func TestCSRFRules(t *testing.T) {
	f := newFixture(t)
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/sites", user: "alice", noOrigin: true,
		body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	require.Equal(t, 403, rr.Code)
	require.Equal(t, "Cross-origin request rejected", out["title"])

	req := httptest.NewRequest("POST", origin+"/api/v1/sites", bytes.NewReader([]byte("x")))
	req.Header.Set("X-Test-User", "alice")
	req.Header.Set("Origin", "https://evil.drop.example.com")
	req.Header.Set("Content-Type", "application/zip")
	rr = httptest.NewRecorder()
	f.h.ServeHTTP(rr, req)
	require.Equal(t, 403, rr.Code, "sibling subdomain origin is rejected")

	// The 415 and the 403 have to stay distinguishable on the same route. A misspelt media type in the
	// CSRF middleware would turn every 415 into a 403 and nothing else would notice. The detail is
	// asserted because the upload gate answers 415 too: only the middleware's wording proves that the
	// content-type branch of the CSRF dispatch is what ran.
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/sites", user: "alice", body: "a=b", contentType: "application/x-www-form-urlencoded"})
	require.Equal(t, 415, rr.Code)
	require.Equal(t, "Unsupported media type", out["title"])
	require.Equal(t, "Use application/json, application/zip or a PNG, JPEG or WebP image.", out["detail"])

	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/x", user: "alice", body: "a=b", contentType: "application/x-www-form-urlencoded"})
	require.Equal(t, 415, rr.Code)

	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/me", user: "alice", noOrigin: true})
	require.Equal(t, 200, rr.Code, "safe methods need no Origin")
}

// incompressible returns n bytes deflate cannot shrink, so a zip built from them is about as large
// on the wire as the payload.
func incompressible(n int) string {
	b := make([]byte, n)
	x := uint32(1)
	for i := range b {
		x = x*1664525 + 1013904223
		b[i] = byte(x >> 24)
	}
	return string(b)
}

// TestUploadDeadlinesUseWallClock drives a real upload over a real listener while the handlers run on
// the fixture's fixed clock, which sits in the past. A socket deadline is wall-clock by definition, so
// taking it from the injectable clock puts it behind the current time and the connection dies mid-body:
// the client sees EOF instead of 202. httptest.ResponseRecorder cannot catch this, because both
// deadline setters answer ErrNotSupported there and the handler discards the result.
func TestUploadDeadlinesUseWallClock(t *testing.T) {
	f := newFixture(t)
	require.True(t, f.now.Before(time.Now()), "the premise: the fixture clock is behind the wall clock")
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)

	// Bigger than the server's read buffer, so the body cannot already be buffered by the time the
	// handler sets the read deadline.
	body := zipOf(t, map[string]string{"index.html": incompressible(300 << 10)})
	require.Greater(t, len(body), 256<<10, "the body must outlast the server's read buffer")
	req, err := http.NewRequest("POST", srv.URL+"/api/v1/sites?slug=wall&retention=30d", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("X-Test-User", "alice")
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/zip")

	res, err := srv.Client().Do(req)
	require.NoError(t, err, "a fixed clock must not put the socket deadline in the past")
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	require.Equal(t, 202, res.StatusCode, string(out))
	f.svc.Wait()
}

func TestDeployWaitCapAndTimeout(t *testing.T) {
	f := newFixture(t)
	id := f.deploySite(t, "alice", "w")
	start := time.Now()
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/deploys/" + id + "?wait=30s", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "live", out["status"])
	require.Less(t, time.Since(start), 2*time.Second, "terminal deploys return at once regardless of wait")

	// A deploy that never finishes. The wait a client asks for is clamped to LongPollMax, and when
	// that elapses the answer is the pending row under a 200, not an error: a slow deploy is a
	// reason to poll again, not a failed request. The handler is rebuilt with a short cap because
	// the clamp is only observable when the asked-for wait is longer than it.
	deps := f.deps
	deps.LongPollMax = 400 * time.Millisecond
	f.h = New(deps)
	pending := f.pendingDeploy(t, "w")
	start = time.Now()
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/deploys/" + pending + "?wait=1h", user: "alice"})
	elapsed := time.Since(start)
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, "pending", out["status"])
	require.Nil(t, out["site"], "a pending deploy has nothing to visit yet")
	require.GreaterOrEqual(t, elapsed, 400*time.Millisecond, "the wait is honoured up to the cap")
	require.Less(t, elapsed, 5*time.Second, "and the hour the client asked for is not")
}

// TestOversizeChunkedUpload covers the one oversize path the declared-length gate cannot catch. A
// request that declares no length gets past requireZip, so the MaxBytesReader is what stops it, and
// that error is answered with a 413 plus Connection: close because the rest of the body is never
// read and the connection would otherwise be left desynchronised for the next request on it.
func TestOversizeChunkedUpload(t *testing.T) {
	f := newFixture(t)
	src := &countingReader{r: io.LimitReader(endless{}, 8<<20)}
	req := httptest.NewRequest("POST", origin+"/api/v1/sites?slug=huge", src)
	require.Equal(t, int64(-1), req.ContentLength, "an undeclared length is the whole point of this case")
	req.Header.Set("X-Test-User", "alice")
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/zip")
	rr := httptest.NewRecorder()
	f.h.ServeHTTP(rr, req)

	require.Equal(t, 413, rr.Code, rr.Body.String())
	require.Equal(t, "close", rr.Header().Get("Connection"))
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	require.Equal(t, int64(1<<20)+1, src.n, "the body is bounded at the limit, never drained or buffered whole")
	_, err := f.st.Sites().GetBySlug(context.Background(), "huge")
	require.ErrorIs(t, err, store.ErrNotFound, "a refused upload leaves no rows behind")
}

// endless is an unbounded body. Nothing but the server's own limit stops a client like this.
type endless struct{}

func (endless) Read(p []byte) (int, error) { return len(p), nil }

// countingReader records how much of a body the server actually read.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// TestDeployPollEndsWhenTheClientHangsUp pins the early exit of the long poll. Without it a client
// that disconnects would still hold a connection, a goroutine and a 4/second read of the deploy row
// for the whole wait it asked for.
func TestDeployPollEndsWhenTheClientHangsUp(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "hangup")
	id := f.pendingDeploy(t, "hangup")

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", origin+"/api/v1/deploys/"+id+"?wait=30s", nil).WithContext(ctx)
	req.Header.Set("X-Test-User", "alice")
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.h.ServeHTTP(httptest.NewRecorder(), req)
	}()

	time.Sleep(100 * time.Millisecond) // let the handler get into the poll loop
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the poll outlived the client that asked for it")
	}
}

// A long poll ends early when the process starts draining, with a normal 200 carrying the current
// state, so the connection closes on its own inside the listener's drain window.
func TestGetDeployWaitEndsOnDrain(t *testing.T) {
	f := newFixture(t)
	draining := make(chan struct{})
	f.deps.Draining = draining
	f.h = New(f.deps)
	f.deploySite(t, "alice", "poll")
	id := f.pendingDeploy(t, "poll")
	go func() {
		time.Sleep(100 * time.Millisecond)
		close(draining)
	}()
	start := time.Now()
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/deploys/" + id + "?wait=10s", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "pending", out["status"])
	require.Less(t, time.Since(start), 5*time.Second)
}

// An upload that reaches a replica which has begun draining is refused, and the refusal has to say
// "come back", not "you are wrong": 503 with a Retry-After, so the client retries and lands on a
// replica that is staying. Nothing is written for the deploy that never started.
func TestUploadWhileDrainingIsUnavailableWithRetryAfter(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "existing")
	site, err := f.st.Sites().GetBySlug(context.Background(), "existing")
	require.NoError(t, err)
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	f.svc.Shutdown(expired) // nothing is in flight, so this only closes admission

	for _, c := range []call{
		{method: "POST", path: "/api/v1/sites?slug=late", user: "alice"},
		{method: "POST", path: "/api/v1/sites/existing/deploys", user: "alice"},
	} {
		c.body, c.contentType = zipOf(t, map[string]string{"index.html": "<h1>late</h1>"}), "application/zip"
		rr, out := f.do(t, c)
		require.Equal(t, 503, rr.Code, rr.Body.String())
		require.Equal(t, "5", rr.Header().Get("Retry-After"), c.path)
		require.Equal(t, "Server is shutting down", out["title"], c.path)
	}
	_, err = f.st.Sites().GetBySlug(context.Background(), "late")
	require.ErrorIs(t, err, store.ErrNotFound)
	deps, err := f.st.Deploys().ListBySite(context.Background(), site.ID)
	require.NoError(t, err)
	require.Len(t, deps, 1, "the refused redeploy left no row behind")
}
