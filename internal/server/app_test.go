package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/obs"
)

// quietLogger keeps the suite's output pristine. Build logs a warning for the none auth provider on
// every call, which would otherwise print once per test.
func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func devConfig(t *testing.T) *config.Config {
	t.Helper()
	dir := t.TempDir()
	c, err := config.Parse([]byte(`
server:
  baseDomain: drop.localhost
  publicBaseURL: http://drop.localhost:8080
  spoolDir: `+filepath.Join(dir, "spool")+`
database:
  driver: sqlite
  url: file:`+filepath.Join(dir, "o.db")+`
storage:
  driver: fs
  fs: { root: `+filepath.Join(dir, "blobs")+` }
auth:
  provider: none
log: { level: warn, format: text }
`), func(string) (string, bool) { return "", false })
	require.NoError(t, err)
	return c
}

// A fresh clone, or a fresh volume, has nothing at the path the database URL names. sqlite.Open does
// not create it, so the directory is made here rather than in the run target, which is what makes the
// binary work for anyone who starts it and not only for make run.
func TestOpenStoreCreatesTheDatabaseDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state", "nested")
	c := devConfig(t)
	c.Database.URL = "file:" + filepath.Join(dir, "dropshelf.db")
	st, err := OpenStore(c)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, st.Close()) })
	require.FileExists(t, filepath.Join(dir, "dropshelf.db"))
}

// The dev config's URL is relative, which url.Parse reports as an opaque path rather than a Path.
func TestOpenStoreCreatesTheDatabaseDirectoryForARelativeURL(t *testing.T) {
	t.Chdir(t.TempDir())
	c := devConfig(t)
	c.Database.URL = "file:.dropshelf-dev/dropshelf.db"
	st, err := OpenStore(c)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, st.Close()) })
	require.FileExists(t, filepath.Join(".dropshelf-dev", "dropshelf.db"))
}

// Nothing is created for a URL with no directory of its own, and nothing at all for a driver whose
// URL is not a path.
func TestOpenStoreLeavesOtherURLsAlone(t *testing.T) {
	c := devConfig(t)
	c.Database.Driver = "postgres"
	c.Database.URL = "postgres://user@host:5432/dropshelf"
	_, err := OpenStore(c)
	require.ErrorContains(t, err, "postgres arrives in Plan 2")

	require.NoError(t, ensureDBDir("file::memory:"))
	require.NoError(t, ensureDBDir("file:dropshelf.db?mode=memory"))
	require.NoError(t, ensureDBDir("postgres://user@host:5432/dropshelf"))
	require.NoDirExists(t, "dropshelf.db")
}

func buildApp(t *testing.T, c *config.Config) *App {
	t.Helper()
	app, err := Build(context.Background(), c, quietLogger())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, app.Close()) })
	return app
}

// do drives one request through the whole application handler.
func do(h http.Handler, method, host, target string, body io.Reader, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://"+host+target, body)
	req.Host = host
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestBuildAndServe(t *testing.T) {
	app := buildApp(t, devConfig(t))
	h := app.Handler()

	get := func(host, path string, hdr map[string]string) *httptest.ResponseRecorder {
		return do(h, "GET", host, path, nil, hdr)
	}
	require.Equal(t, 200, get("10.0.0.1:8080", "/healthz", nil).Code)
	require.Equal(t, 200, get("10.0.0.1:8080", "/readyz", nil).Code)
	require.Equal(t, 404, get("drop.localhost:8080", "/metrics", nil).Code, "metrics only on the metrics listener")
	require.Equal(t, 200, get("drop.localhost:8080", "/", nil).Code, "placeholder dashboard page")
	rr := get("drop.localhost:8080", "/api/v1/me", nil)
	require.Equal(t, 200, rr.Code)
	require.Contains(t, rr.Body.String(), "local@dropshelf.invalid")
	require.Equal(t, 404, get("nothing.drop.localhost:8080", "/", nil).Code)
	require.Equal(t, 404, get("other.example.com", "/", nil).Code)

	mrr := httptest.NewRecorder()
	app.MetricsHandler().ServeHTTP(mrr, httptest.NewRequest("GET", "/metrics", nil))
	require.Equal(t, 200, mrr.Code)
	require.Contains(t, mrr.Body.String(), "dropshelf_build_info")
}

func TestBuildRejectsUndeliveredDrivers(t *testing.T) {
	postgres := devConfig(t)
	postgres.Database.Driver = "postgres"
	postgres.Database.URL = "postgres://x"
	_, err := Build(context.Background(), postgres, quietLogger())
	require.ErrorContains(t, err, "Plan 2")

	s3 := devConfig(t)
	s3.Storage.Driver = "s3"
	_, err = Build(context.Background(), s3, quietLogger())
	require.ErrorContains(t, err, "Plan 2")

	oidc := devConfig(t)
	oidc.Auth.Provider = "oidc"
	_, err = Build(context.Background(), oidc, quietLogger())
	require.ErrorContains(t, err, "Plan 2")
}

// TestControlPlaneUnknownPathIsProblemJSON pins the control mux's own fallback: the API router
// registers nothing at /, so without it these paths would get net/http's plain-text 404.
func TestControlPlaneUnknownPathIsProblemJSON(t *testing.T) {
	h := buildApp(t, devConfig(t)).Handler()
	for _, path := range []string{"/metrics", "/nope", "/api"} {
		rr := do(h, "GET", "drop.localhost:8080", path, nil, nil)
		require.Equal(t, 404, rr.Code, path)
		require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"), path)
		require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"), path)
	}
	// An unknown route below /api/v1/ is the API router's own fallback, also problem+json.
	rr := do(h, "GET", "drop.localhost:8080", "/api/v1/nope", nil, nil)
	require.Equal(t, 404, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	// An unknown host is the router's fallback.
	rr = do(h, "GET", "other.example.com", "/", nil, nil)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
}

func TestRequestIDIsOutermost(t *testing.T) {
	h := buildApp(t, devConfig(t)).Handler()
	// Every tree echoes the id, which only holds if RequestID wraps the router rather than one mux.
	for _, tc := range []struct{ host, path string }{
		{"10.0.0.1:8080", "/healthz"},
		{"drop.localhost:8080", "/api/v1/me"},
		{"nothing.drop.localhost:8080", "/"},
		{"other.example.com", "/"},
	} {
		rr := do(h, "GET", tc.host, tc.path, nil, map[string]string{"X-Request-Id": "rid-1234"})
		require.Equal(t, "rid-1234", rr.Header().Get("X-Request-Id"), tc.path)
	}
}

// TestMetricsRouteLabel pins that Metrics.HTTP sits directly around a mux: r.Pattern is set on the
// request pointer the mux receives, so anything doing r.WithContext in between empties the label.
// The API's own routes reach the label through auth.Require, which copies the pattern its inner mux
// matched back onto the request the metrics middleware is holding.
func TestMetricsRouteLabel(t *testing.T) {
	app := buildApp(t, devConfig(t))
	h := app.Handler()
	do(h, "GET", "drop.localhost:8080", "/api/v1/me", nil, nil)
	do(h, "GET", "drop.localhost:8080", "/api/v1/sites", nil, nil)
	do(h, "GET", "drop.localhost:8080", "/api/v1/nothing", nil, nil)
	do(h, "GET", "drop.localhost:8080", "/", nil, nil)
	do(h, "GET", "nothing.drop.localhost:8080", "/", nil, nil)

	mrr := httptest.NewRecorder()
	app.MetricsHandler().ServeHTTP(mrr, httptest.NewRequest("GET", "/metrics", nil))
	body := mrr.Body.String()
	require.Contains(t, body, `dropshelf_http_request_duration_seconds_count{host_class="control",route="GET /api/v1/me"}`)
	require.Contains(t, body, `dropshelf_http_request_duration_seconds_count{host_class="control",route="GET /api/v1/sites"}`)
	// The catch-all keeps every unknown API path in one series rather than one per path.
	require.Contains(t, body, `dropshelf_http_request_duration_seconds_count{host_class="control",route="/api/v1/"}`)
	require.Contains(t, body, `dropshelf_http_request_duration_seconds_count{host_class="control",route="GET /{$}"}`)
	require.Contains(t, body, `dropshelf_http_request_duration_seconds_count{host_class="site",route="site"}`)
	require.NotContains(t, body, `route=""`, "an empty route label means the metrics middleware is not directly around the mux")
	require.Contains(t, body, `dropshelf_http_requests_total{code="200",host_class="control",method="GET"}`)
}

// TestHostTreeCountsPanics pins that Recover is mounted inside Metrics.HTTP. Metrics.HTTP records
// after next.ServeHTTP with no defer, so a panic escaping it leaves the request uncounted.
func TestHostTreeCountsPanics(t *testing.T) {
	m := obs.NewMetrics(nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /boom", func(http.ResponseWriter, *http.Request) { panic("boom") })
	h := hostTree(m, quietLogger(), "control", patternRoute, mux)

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "http://x/boom", nil))
	require.Equal(t, 500, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))

	mrr := httptest.NewRecorder()
	m.Handler().ServeHTTP(mrr, httptest.NewRequest("GET", "/metrics", nil))
	body := mrr.Body.String()
	require.Contains(t, body, `dropshelf_http_requests_total{code="500",host_class="control",method="GET"} 1`)
	require.Contains(t, body, `dropshelf_http_request_duration_seconds_count{host_class="control",route="GET /boom"} 1`)
}

// TestDeployAndServeEndToEnd drives a real upload through the wired application and then fetches the
// published file from the site host. It is the one test that proves the deploy service, the uploader,
// the blob store and the serving path were handed the same components.
func TestDeployAndServeEndToEnd(t *testing.T) {
	h := buildApp(t, devConfig(t)).Handler()

	body := zipOf(t, map[string]string{"index.html": "<h1>hello from dropshelf</h1>"})
	rr := do(h, "POST", "drop.localhost:8080", "/api/v1/sites?slug=demo", bytes.NewReader(body), map[string]string{
		"Content-Type": "application/zip",
		"Origin":       "http://drop.localhost:8080",
	})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	var created struct {
		Deploy struct {
			ID string `json:"id"`
		} `json:"deploy"`
		Site struct {
			Slug string `json:"slug"`
			URL  string `json:"url"`
		} `json:"site"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &created))
	require.Equal(t, "demo", created.Site.Slug)
	require.Equal(t, "http://demo.drop.localhost:8080", created.Site.URL)

	var status string
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		pr := do(h, "GET", "drop.localhost:8080", "/api/v1/deploys/"+created.Deploy.ID+"?wait=5s", nil, nil)
		require.Equal(t, 200, pr.Code, pr.Body.String())
		var got struct {
			Status string `json:"status"`
			Error  string `json:"error"`
		}
		require.NoError(t, json.Unmarshal(pr.Body.Bytes(), &got))
		status = got.Status
		if status != "pending" {
			require.Equal(t, "live", status, got.Error)
			break
		}
	}
	require.Equal(t, "live", status)

	sr := do(h, "GET", "demo.drop.localhost:8080", "/", nil, nil)
	require.Equal(t, 200, sr.Code)
	require.Contains(t, sr.Body.String(), "hello from dropshelf")
	require.True(t, strings.HasPrefix(sr.Header().Get("Content-Type"), "text/html"))
}

func TestRunDrainsAndFlipsReadiness(t *testing.T) {
	c := devConfig(t)
	c.Server.Listen = "127.0.0.1:0"
	c.Server.MetricsListen = "127.0.0.1:0"
	c.Server.Timeouts.Shutdown = config.Duration(2 * time.Second)
	app := buildApp(t, c)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()
	time.Sleep(50 * time.Millisecond)
	rr := do(app.Handler(), "GET", "10.0.0.1:8080", "/readyz", nil, nil)
	require.Equal(t, 200, rr.Code)
	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the context was cancelled")
	}
	rr = do(app.Handler(), "GET", "10.0.0.1:8080", "/readyz", nil, nil)
	require.Equal(t, 503, rr.Code, "readiness stays down once draining began")
	require.Contains(t, rr.Body.String(), "shutting down")
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, err = w.Write([]byte(content))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}
