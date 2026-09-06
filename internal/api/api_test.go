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
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob/fs"
	"github.com/dropshelf/dropshelf/internal/deploy"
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
	h     http.Handler
	st    store.Store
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
	bl, err := fs.New(t.TempDir())
	require.NoError(t, err)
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
	svc := &deploy.Service{Store: db, Blob: bl, Uploader: &deploy.Uploader{Blob: bl, Concurrency: 2, SpoolDir: t.TempDir()},
		Limits: deploy.Limits{MaxFiles: 100, MaxFileBytes: 1 << 20, MaxTotalBytes: 4 << 20}, MaxZipBytes: 1 << 20, MaxConcurrent: 4,
		LeaseTTL: 2 * time.Minute, Retention: rules, Slugs: checker, MaxSitesPerUser: 10, SpoolDir: t.TempDir(),
		Now: func() time.Time { return now }, Log: log}
	svc.Init()
	users := map[string]*auth.Principal{
		"admin": {UserID: "ADMIN", Email: "admin@example.com", Name: "Admin", Admin: true, Kind: auth.KindSession},
		"alice": {UserID: "ALICE", Email: "alice@example.com", Name: "Alice", Kind: auth.KindSession},
		"bob":   {UserID: "BOB", Email: "bob@example.com", Name: "Bob", Kind: auth.KindSession},
	}
	h := New(Deps{Store: db, Deploys: svc, Auth: headerAuth{users}, Slugs: checker, Retention: rules,
		SiteURL: func(s string) string { return "https://" + s + ".drop.example.com" }, PublicOrigin: origin,
		MaxZipBytes: 1 << 20, LongPollMax: 10 * time.Second, UploadTimeout: time.Minute,
		Now: func() time.Time { return now }, Log: log})
	return &fixture{h: h, st: db, svc: svc, now: now, users: users}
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

// deploySite puts a live site in the store. It drives the deploy service directly because POST
// /api/v1/sites arrives with the write paths in task 24, while the read paths need sites now.
func (f *fixture) deploySite(t *testing.T, user, slugName string) string {
	t.Helper()
	body := zipOf(t, map[string]string{"index.html": "<h1>" + slugName + "</h1>"})
	res, err := f.svc.Create(context.Background(), deploy.Request{Principal: *f.users[user], Slug: slugName,
		Retention: "30d", Body: bytes.NewReader([]byte(body)), ContentLength: int64(len(body)), Source: "web"})
	require.NoError(t, err)
	f.svc.Wait()
	dep, err := f.st.Deploys().Get(context.Background(), res.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, dep.Status, "fixture deploy did not go live")
	return res.Deploy.ID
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
	require.ElementsMatch(t, []string{"slug", "url", "owner", "retention", "expiresAt", "currentDeploy", "createdAt", "updatedAt"}, keys)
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
