package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/api"
	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/version"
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
cache:
  dir: `+filepath.Join(dir, "cache")+`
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
// URL is not a path. The postgres branch of OpenStore never calls this, which is the other half of
// the same rule: only a file: URL names a directory anyone has to make.
func TestEnsureDBDirLeavesOtherURLsAlone(t *testing.T) {
	t.Chdir(t.TempDir())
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
	// /metrics on the control plane is an extensionless path, which the dashboard now answers with its
	// own shell like any other client route. What this asserts is what it always asserted: the metrics
	// endpoint itself is on the metrics listener alone.
	rr := get("drop.localhost:8080", "/metrics", nil)
	require.Equal(t, 200, rr.Code)
	require.NotContains(t, rr.Body.String(), "dropshelf_build_info", "metrics only on the metrics listener")
	require.Equal(t, 200, get("drop.localhost:8080", "/", nil).Code, "dashboard")
	// The discovery routes are public in both auth modes, so they are mounted in none mode too.
	for _, p := range []string{"/docs", "/docs/agents.md", "/openapi.json", "/llms.txt"} {
		require.Equal(t, 200, get("drop.localhost:8080", p, nil).Code, p)
	}
	// In none mode the login route needs no round trip: it sends the browser straight back.
	rr = get("drop.localhost:8080", "/auth/login", nil)
	require.Equal(t, http.StatusSeeOther, rr.Code)
	require.Equal(t, "http://drop.localhost:8080/", rr.Header().Get("Location"))
	rr = get("drop.localhost:8080", "/api/v1/me", nil)
	require.Equal(t, 200, rr.Code)
	require.Contains(t, rr.Body.String(), "local@dropshelf.invalid")
	require.Equal(t, 404, get("nothing.drop.localhost:8080", "/", nil).Code)
	require.Equal(t, 404, get("other.example.com", "/", nil).Code)

	mrr := httptest.NewRecorder()
	app.MetricsHandler().ServeHTTP(mrr, httptest.NewRequest("GET", "/metrics", nil))
	require.Equal(t, 200, mrr.Code)
	require.Contains(t, mrr.Body.String(), "dropshelf_build_info")
}

// readyz drives one readiness probe through the whole application handler. Every test below calls it
// once and only once before the state it poses, because the answer is cached for readyCacheTTL: a
// 200 read first would be served from that cache for five seconds, and a test that read one would
// pass whatever the probe does.
func readyz(app *App) *httptest.ResponseRecorder {
	return do(app.Handler(), "GET", "10.0.0.1:8080", "/readyz", nil, nil)
}

// TestReadyzRefusesAnUnwritableSpool is the defect task 13 met on the Compose stack. Docker remounts
// a tmpfs mode 755 on start where it was 1777 on create, so after a stop and a start the
// unprivileged user cannot write in the spool. The MkdirAll in Build still succeeds, because the
// directory is there; every deploy then answers 500 identically in every browser while /readyz goes
// on answering 200. A daemon restart or a host reboot starts containers rather than recreating them,
// so a reboot can leave a stack reporting itself ready and refusing every deploy.
func TestReadyzRefusesAnUnwritableSpool(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a directory whose mode forbids it, so this state cannot be posed as root")
	}
	c := devConfig(t)
	app := buildApp(t, c)
	require.NoError(t, os.Chmod(c.Server.SpoolDir, 0o555))
	// Restored whatever the assertions do, so the temporary directory can still be removed.
	t.Cleanup(func() { _ = os.Chmod(c.Server.SpoolDir, 0o755) })

	rr := readyz(app)
	require.Equal(t, 503, rr.Code, "a spool the process cannot write in cannot take a single deploy")
	require.Contains(t, rr.Body.String(), "spool", "and the body names the dependency that failed")
}

// A spool directory that has gone missing is the same defect in another disguise, and the one an
// emptyDir remount leaves. It is worth its own case because it is the half that holds as root, where
// a mode cannot forbid a write.
func TestReadyzRefusesAMissingSpool(t *testing.T) {
	c := devConfig(t)
	app := buildApp(t, c)
	require.NoError(t, os.RemoveAll(c.Server.SpoolDir))

	rr := readyz(app)
	require.Equal(t, 503, rr.Code, "a spool that is not there cannot take a deploy either")
	require.Contains(t, rr.Body.String(), "spool")
}

// The blob half of the same probe had the same hole the spool half was extended for. It used to read
// one key and treat a missing object as healthy, which it has to be, so nothing it could read told
// it apart from a store that is not there: on S3 a bucket that does not exist answers the same bare
// 404 as a missing key, and readiness answered 200 while no upload could work. The probe asks the
// driver about the store itself now, and the fs driver's answer is whether its directories are
// there, which this poses by removing them.
func TestReadyzRefusesABlobStoreThatIsGone(t *testing.T) {
	c := devConfig(t)
	app := buildApp(t, c)
	require.NoError(t, os.RemoveAll(c.Storage.FS.Root))

	rr := readyz(app)
	require.Equal(t, 503, rr.Code, "a store that is not there cannot take an object")
	require.Contains(t, rr.Body.String(), "blob", "and the body names the dependency that failed")
}

// The other side of it, so the probe is not simply strict: a store that is there and holds nothing
// is ready, which is every instance on its first start.
func TestReadyzAcceptsAnEmptyBlobStore(t *testing.T) {
	app := buildApp(t, devConfig(t))
	rr := readyz(app)
	require.Equal(t, 200, rr.Code, rr.Body.String())
}

// The probe runs at the kubelet's interval on every replica, so what it leaves behind matters as
// much as what it reports: the spool is a 2Gi emptyDir that a 500MB deploy needs the room in, and a
// probe file per interval would fill it eventually.
func TestReadyzLeavesNothingInTheSpool(t *testing.T) {
	c := devConfig(t)
	app := buildApp(t, c)

	rr := readyz(app)
	require.Equal(t, 200, rr.Code, rr.Body.String())
	entries, err := os.ReadDir(c.Server.SpoolDir)
	require.NoError(t, err)
	require.Empty(t, entries, "the probe removed what it wrote")
}

// The probe itself, run as often as a long-lived replica runs it. One call cannot show accumulation
// and the endpoint's cache is what stops a test from making many, so the check is exercised directly
// here: what it costs is one create and one unlink of an empty file, and the directory it probes has
// to look untouched afterwards.
func TestSpoolWritableLeavesNothingBehind(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 100; i++ {
		require.NoError(t, spoolWritable(dir))
	}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries, "a hundred probes, nothing left in the directory")
}

// The dashboard renders its retention selector, its upload limits and its token form from
// GET /api/v1/instance. A Build that did not fill Deps.Instance would answer an all-zero document,
// which no test inside the api package can catch, and the dashboard would offer a zero-byte upload
// limit and no retention at all. The values have to be this instance's own configuration and this
// binary's version.
func TestBuildWiresTheInstanceDocumentFromTheConfig(t *testing.T) {
	c := devConfig(t)
	app := buildApp(t, c)
	rr := do(app.Handler(), "GET", "drop.localhost:8080", "/api/v1/instance", nil, nil)
	require.Equal(t, 200, rr.Code, rr.Body.String())
	var got api.InstanceRepr
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))

	require.Equal(t, version.Version, got.Version)
	require.NotEmpty(t, got.Version)
	require.Equal(t, "none", got.AuthProvider, "the mode buildAuth switched on")
	require.Equal(t, "drop.localhost", got.BaseDomain, "the domain sites are served under")
	require.Equal(t, "7d", got.Retention.Default)
	require.Equal(t, int64(c.Deploy.MaxZipBytes), got.Limits.MaxZipBytes, "the same limit the upload gate enforces")
	require.Equal(t, c.Limits.MaxSitesPerUser, got.Limits.MaxSitesPerUser)
	require.Equal(t, api.InstanceFromConfig(c, version.Version), got, "and every other field of the same configuration")
}

// A reaper whose KeepHistory is left at its zero value purges every superseded and ready version
// past the grace period, drafts included, which is not what an unconfigured instance promises.
// devConfig names no keepHistory, so this is what a plain configuration file actually runs with, and
// the instance answer has to report the same number the reaper enforces.
func TestBuildWiresKeepHistoryFromTheConfig(t *testing.T) {
	c := devConfig(t)
	require.Equal(t, 5, c.Deploy.KeepHistory, "the default an unconfigured file parses to")
	app := buildApp(t, c)
	require.Equal(t, 5, app.reaper.KeepHistory)

	c = devConfig(t)
	c.Deploy.KeepHistory = 2
	app = buildApp(t, c)
	require.Equal(t, 2, app.reaper.KeepHistory, "the configured count reaches the reaper")
	rr := do(app.Handler(), "GET", "drop.localhost:8080", "/api/v1/instance", nil, nil)
	require.Equal(t, 200, rr.Code, rr.Body.String())
	var got api.InstanceRepr
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
	require.Equal(t, 2, got.Deploy.KeepHistory, "and the same count is what the dashboard is told")
}

// TestBuildWiresTheCommentCapFromTheConfig pins both ends of social.maxCommentBytes: the number the
// instance endpoint reports and the number addComment enforces are the configured one, from one
// Config. A Deps left unwired would carry zero here, which refuses every comment ever written while
// the endpoint went on reporting 4096, so the enforcing half is driven through the real route rather
// than read off the document.
func TestBuildWiresTheCommentCapFromTheConfig(t *testing.T) {
	c := devConfig(t)
	require.Equal(t, 4096, c.Social.MaxCommentBytes, "the default an unconfigured file parses to")
	c.Social.MaxCommentBytes = 12
	app := buildApp(t, c)
	h := app.Handler()

	rr := do(h, "GET", "drop.localhost:8080", "/api/v1/instance", nil, nil)
	require.Equal(t, 200, rr.Code, rr.Body.String())
	var inst api.InstanceRepr
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &inst))
	require.Equal(t, 12, inst.Social.MaxCommentBytes, "the cap the dashboard renders its counter from")

	json200 := map[string]string{"Content-Type": "application/json", "Origin": "http://drop.localhost:8080"}
	rr = do(h, "POST", "drop.localhost:8080", "/api/v1/sites?slug=capped",
		bytes.NewReader(zipOf(t, map[string]string{"index.html": "x"})), map[string]string{
			"Content-Type": "application/zip", "Origin": "http://drop.localhost:8080",
		})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	var created struct {
		Deploy struct {
			ID string `json:"id"`
		} `json:"deploy"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &created))

	rr = do(h, "POST", "drop.localhost:8080", "/api/v1/sites/capped/comments",
		bytes.NewReader([]byte(`{"body":"`+strings.Repeat("x", 12)+`"}`)), json200)
	require.Equal(t, 201, rr.Code, "exactly the configured cap is accepted: %s", rr.Body.String())
	rr = do(h, "POST", "drop.localhost:8080", "/api/v1/sites/capped/comments",
		bytes.NewReader([]byte(`{"body":"`+strings.Repeat("x", 13)+`"}`)), json200)
	require.Equal(t, 400, rr.Code, "one byte over the configured cap is not")

	// Let the background deploy finish before the cleanup closes the application under it.
	rr = do(h, "GET", "drop.localhost:8080", "/api/v1/deploys/"+created.Deploy.ID+"?wait=10s", nil, nil)
	require.Equal(t, 200, rr.Code, rr.Body.String())
}

// The reaper must wait twice the slug cache TTL before purging a soft-deleted site: every replica's
// slug cache has lapsed and is already answering 404 for the site before its objects go, rather than
// a 503 from whichever replica still has the old entry cached. This is what section 9.4 of the spec
// promises, and it is only true if Build actually wires the field.
func TestBuildWiresThePurgeGraceToTwiceTheSlugCacheTTL(t *testing.T) {
	app := buildApp(t, devConfig(t))
	require.NotZero(t, app.reaper.PurgeGrace, "a zero PurgeGrace purges on the same tick a site expires")
	require.Equal(t, 2*slugCacheTTL, app.reaper.PurgeGrace)
}

// Build must fail rather than start when a dependency it cannot serve without is unreachable: a pod
// with no store or no identity provider is worse than one that restarts until both answer.
func TestBuildSurfacesDriverErrors(t *testing.T) {
	postgres := devConfig(t)
	postgres.Database.Driver = "postgres"
	postgres.Database.URL = "postgres://nobody@127.0.0.1:1/dropshelf?connect_timeout=1"
	_, err := Build(context.Background(), postgres, quietLogger())
	require.Error(t, err, "an unreachable Postgres fails Build rather than serving without a store")
	require.NotContains(t, err.Error(), "Plan 2")

	oidc := devConfig(t)
	oidc.Auth.Provider = "oidc"
	oidc.Auth.OIDC.Issuer = "http://127.0.0.1:1"
	oidc.Auth.OIDC.ClientID, oidc.Auth.OIDC.ClientSecret = "c", "s"
	oidc.Auth.Session.Secrets = []string{"0123456789abcdef0123456789abcdef"}
	_, err = Build(context.Background(), oidc, quietLogger())
	require.Error(t, err, "an unreachable issuer fails Build; the pod restarts until discovery works")
	require.NotContains(t, err.Error(), "Plan 2")
}

// The s3 driver is reachable from the wiring. The SDK resolves its configuration and builds a client
// without contacting the bucket, so this needs no object store; the environment is pinned to nothing
// so the result does not depend on whatever AWS configuration the machine happens to carry.
func TestOpenBlobBuildsTheS3Driver(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "absent-config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "absent-credentials"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")

	c := devConfig(t)
	c.Storage.Driver = "s3"
	c.Storage.S3 = config.S3Config{Bucket: "dropshelf-test", Region: "us-east-1",
		Endpoint: "http://127.0.0.1:1", ForcePathStyle: true, Checksums: "auto"}
	require.NoError(t, config.Validate(c))
	bl, err := openBlob(context.Background(), c)
	require.NoError(t, err)
	require.NotNil(t, bl)
}

// TestControlPlaneUnknownPathIsProblemJSON pins the control mux's own fallback: the API router
// registers nothing at /, so without it these paths would get net/http's plain-text 404. The
// dashboard owns that fallback now, so the paths carry extensions: a file name it does not have is a
// 404, while a bare /nope is a client route the app answers with its own shell.
func TestControlPlaneUnknownPathIsProblemJSON(t *testing.T) {
	h := buildApp(t, devConfig(t)).Handler()
	for _, path := range []string{"/metrics.json", "/nope.txt", "/api.js", "/assets/gone-abc123.js"} {
		rr := do(h, "GET", "drop.localhost:8080", path, nil, nil)
		require.Equal(t, 404, rr.Code, path)
		require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"), path)
		require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"), path)
	}
	// A method the dashboard does not serve is a 405 with an Allow header, in the same problem+json.
	rr405 := do(h, "POST", "drop.localhost:8080", "/nope", nil, nil)
	require.Equal(t, 405, rr405.Code)
	require.Equal(t, "GET, HEAD", rr405.Header().Get("Allow"))
	require.Equal(t, "application/problem+json", rr405.Header().Get("Content-Type"))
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
	c := devConfig(t)
	var logs strings.Builder
	app, err := Build(context.Background(), c, slog.New(slog.NewTextHandler(&logs, nil)))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, app.Close()) })
	h := app.Handler()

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

	// An indexed file disappearing is repaired from the bucket, but it must still be observable.
	files, err := filepath.Glob(filepath.Join(c.Cache.Dir, "objects", "*", "*"))
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.NoError(t, os.Remove(files[0]))
	sr = do(h, "GET", "demo.drop.localhost:8080", "/", nil, nil)
	require.Equal(t, 200, sr.Code)
	require.Equal(t, "<h1>hello from dropshelf</h1>", sr.Body.String())
	require.FileExists(t, files[0])
	require.Contains(t, logs.String(), "level=WARN")
	require.Contains(t, logs.String(), "op=open")
	require.Equal(t, 1, strings.Count(logs.String(), "object cache failed"))
	mrr := httptest.NewRecorder()
	app.MetricsHandler().ServeHTTP(mrr, httptest.NewRequest("GET", "/metrics", nil))
	require.Contains(t, mrr.Body.String(), `dropshelf_cache_errors_total{cache="object",op="open"} 1`)

	// Corruption is logged by the same hook at error level. The uncached bucket read still wins.
	require.NoError(t, filepath.Walk(c.Storage.FS.Root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && info.Name() == "index.html" {
			return os.WriteFile(path, bytes.Repeat([]byte("x"), int(info.Size())), 0o600)
		}
		return nil
	}))
	require.NoError(t, os.Remove(files[0]))
	sr = do(h, "GET", "demo.drop.localhost:8080", "/", nil, nil)
	require.Equal(t, 200, sr.Code)
	require.Equal(t, strings.Repeat("x", len("<h1>hello from dropshelf</h1>")), sr.Body.String())
	require.NoFileExists(t, files[0])
	require.Contains(t, logs.String(), "level=ERROR")
	require.Contains(t, logs.String(), "op=fill")
	require.Equal(t, 2, strings.Count(logs.String(), "object cache failed"),
		"the second missing open falls inside the first one's log window and is only counted; the mismatch is its own key and is logged")
	require.Contains(t, logs.String(), "suppressed=0")
	mrr = httptest.NewRecorder()
	app.MetricsHandler().ServeHTTP(mrr, httptest.NewRequest("GET", "/metrics", nil))
	require.Contains(t, mrr.Body.String(), `dropshelf_cache_errors_total{cache="object",op="open"} 2`)
	require.Contains(t, mrr.Body.String(), `dropshelf_cache_errors_total{cache="object",op="fill"} 1`)
	require.Equal(t, 200, readyz(app).Code)
}

func TestRunDrainsAndFlipsReadiness(t *testing.T) {
	c := devConfig(t)
	c.Server.Listen = "127.0.0.1:0"
	c.Server.MetricsListen = "127.0.0.1:0"
	// Both drain budgets, so the drain is bounded and the pair is still one validation accepts: a
	// shutdown budget shorter than the listener budget would launch a deploy admitted late in the
	// drain and cancel it at once. The assertion is what keeps this fixture honest about that.
	c.Server.Timeouts.Default = config.Duration(2 * time.Second)
	c.Server.Timeouts.Shutdown = config.Duration(2 * time.Second)
	require.NoError(t, config.Validate(c))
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

// TestRunForcesTheDrainWhenAnUploadOutlastsIt covers what the readiness test above cannot reach. An
// upload whose body stalls holds a connection open past the listeners' budget, so http.Server's
// Shutdown returns its deadline error and leaves both the connection and the handler running. That
// handler has an upload deadline of its own that is far longer, and it calls into the deploy service
// and the store, so the drain has to cancel the request contexts, force the listener closed and join
// the handler before Run returns and Close is allowed to release the store.
func TestRunForcesTheDrainWhenAnUploadOutlastsIt(t *testing.T) {
	c := devConfig(t)
	c.Server.Listen = "127.0.0.1:0"
	c.Server.MetricsListen = "127.0.0.1:0"
	c.Server.Timeouts.Default = config.Duration(200 * time.Millisecond)  // the listeners' budget
	c.Server.Timeouts.Shutdown = config.Duration(200 * time.Millisecond) // the deploys' budget, never the shorter
	c.Server.Timeouts.Upload = config.Duration(time.Hour)                // the handler's own, far longer
	require.NoError(t, config.Validate(c))
	app := buildApp(t, c)

	// The application handler is wrapped rather than replaced: the request goes through the real API,
	// and the wrapper is only how the test sees the handler block on the body and, later, return.
	body := zipOf(t, map[string]string{"index.html": "<h1>held</h1>"})
	stalled := make(chan struct{})
	var returned atomic.Bool
	inner := app.handler
	app.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			r.Body = &stalledBody{ReadCloser: r.Body, want: len(body), blocked: stalled}
			defer returned.Store(true)
		}
		inner.ServeHTTP(w, r)
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()
	var addr string
	require.Eventually(t, func() bool { addr = app.Addr(); return addr != "" }, 5*time.Second, 5*time.Millisecond,
		"Run never began serving the main listener")

	// An upload that declares one more byte than it sends. The handler blocks reading the rest, which
	// is what neither the drain's budget nor a cancelled context can end: only closing the connection
	// or the upload deadline an hour away does.
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	require.NoError(t, err)
	defer conn.Close()
	_, err = fmt.Fprintf(conn, "POST /api/v1/sites?slug=held HTTP/1.1\r\nHost: drop.localhost:8080\r\n"+
		"Content-Type: application/zip\r\nOrigin: http://drop.localhost:8080\r\nContent-Length: %d\r\n\r\n", len(body)+1)
	require.NoError(t, err)
	_, err = conn.Write(body)
	require.NoError(t, err)
	// Waiting for the handler to be inside the read that cannot finish, rather than merely to have
	// started, is what makes the rest of this deterministic: the drain below then always finds a
	// deploy admitted and a request that only a closed connection can end.
	select {
	case <-stalled:
	case <-time.After(5 * time.Second):
		t.Fatal("the upload never blocked reading its body")
	}

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(20 * time.Second):
		t.Fatal("Run did not return: the drain is waiting for a request its own budget had given up on")
	}
	require.True(t, returned.Load(),
		"Run returned while the upload handler was still running, so Close releases the store underneath it")

	// The refused upload is accounted for rather than abandoned: it never got past reading its body,
	// so it left no site and no deploy row for the janitor to guess about.
	_, err = app.store.Sites().GetBySlug(context.Background(), "held")
	require.ErrorIs(t, err, store.ErrNotFound)

	// And the connection is gone, which is what actually ended that body read.
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, err = conn.Read(make([]byte, 1))
	require.Error(t, err, "the drain left the connection open after its budget had expired")
}

// stalledBody closes blocked as the handler enters the read that cannot return: every byte the
// client declared has been consumed, and no more is coming. Read is only ever called by the one
// handler goroutine, so the counter needs no lock of its own.
type stalledBody struct {
	io.ReadCloser
	want    int
	read    int
	blocked chan struct{}
	once    sync.Once
}

func (b *stalledBody) Read(p []byte) (int, error) {
	if b.read >= b.want {
		b.once.Do(func() { close(b.blocked) })
	}
	n, err := b.ReadCloser.Read(p)
	b.read += n
	return n, err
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

func TestBuildRequiresAWritableCacheDirectory(t *testing.T) {
	c := devConfig(t)
	require.NoError(t, os.WriteFile(c.Cache.Dir, []byte("not a directory"), 0o600))
	var logs strings.Builder
	log := slog.New(slog.NewTextHandler(&logs, nil))
	app, err := Build(context.Background(), c, log)
	if app != nil {
		require.NoError(t, app.Close())
	}
	require.Nil(t, app)
	require.ErrorContains(t, err, "cache dir:")
	require.Contains(t, logs.String(), "level=WARN")
	require.Contains(t, logs.String(), "op=fill")
	require.Equal(t, 1, strings.Count(logs.String(), "object cache failed"))
}

func TestReadyzAcceptsAMissingCacheDirectory(t *testing.T) {
	c := devConfig(t)
	app := buildApp(t, c)
	require.DirExists(t, filepath.Join(c.Cache.Dir, "objects"))
	require.NoError(t, os.RemoveAll(c.Cache.Dir))
	require.Equal(t, 200, readyz(app).Code, "cache failure never enters readiness")
}
