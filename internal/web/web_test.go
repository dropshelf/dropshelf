package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
)

// testProblem stands in for internal/api's WriteProblem, which is what internal/server passes to
// Handler. This package owes the control plane no error body of its own, so the only thing the tests
// need from a writer is that it is the one that ran.
func testProblem(w http.ResponseWriter, r *http.Request, status int, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"title": title, "status": status, "detail": detail, "instance": r.URL.Path})
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "https://drop.example.com"+path, nil))
	return rr
}

// The Go suite runs with or without a web build, so it asserts the contract, not the content.
func TestHandlerServesIndexAndFallsBack(t *testing.T) {
	h := Handler(testProblem)
	for _, p := range []string{"/", "/tokens", "/sites/lunch/update", "/deep/link"} {
		rr := get(t, h, p)
		require.Equal(t, 200, rr.Code, p)
		require.True(t, strings.HasPrefix(rr.Header().Get("Content-Type"), "text/html"), p)
		// Not "no-cache", which RFC 9111 lets a shared cache store: the index is the one document the
		// server mounts inside session renewal, so it must carry the control plane's own default.
		require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"), p)
		require.Contains(t, strings.ToLower(rr.Body.String()), "<!doctype html>", p)
	}
	rr := get(t, h, "/assets/missing-abc123.js")
	require.Equal(t, 404, rr.Code, "a path with an extension is a file or nothing")
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	rr = get(t, h, "/favicon.ico")
	require.Contains(t, []int{200, 404}, rr.Code, "present in a real build, absent in the placeholder")

	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("POST", "https://drop.example.com/", nil))
	require.Equal(t, 405, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	require.Equal(t, "GET, HEAD", rr.Header().Get("Allow"))
}

func TestAssetsAreImmutable(t *testing.T) {
	if !haveBuild() {
		t.Skip("no web build in dist; run make web")
	}
	h := Handler(testProblem)
	rr := get(t, h, "/")
	// The real index.html references at least one hashed script.
	i := strings.Index(rr.Body.String(), "/assets/")
	require.Greater(t, i, 0)
	end := strings.IndexAny(rr.Body.String()[i:], `"'`)
	asset := rr.Body.String()[i : i+end]
	rr = get(t, h, asset)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "public, max-age=31536000, immutable", rr.Header().Get("Cache-Control"))
}

// buildFS is shaped like what Vite writes: the index, one hashed asset, and one unhashed file at the
// root. It is what lets the branches below be pinned in a checkout where nobody has run Node.
func buildFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":             {Data: []byte(`<!doctype html><html><head><script type="module" crossorigin src="/assets/index-abc123.js"></script></head><body><div id="root"></div></body></html>`)},
		"assets/index-abc123.js": {Data: []byte("console.log('dropshelf')\n")},
		"favicon.ico":            {Data: []byte("\x00icon")},
	}
}

// TestHandlerWithABuild pins every branch of the handler against a build that is always present, so
// the contract holds in CI whether or not the web build ran.
func TestHandlerWithABuild(t *testing.T) {
	h := handler(buildFS(), testProblem)

	rr := get(t, h, "/assets/index-abc123.js")
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "public, max-age=31536000, immutable", rr.Header().Get("Cache-Control"),
		"a name that carries the build hash can be kept forever")
	require.Contains(t, rr.Body.String(), "dropshelf")

	// An unhashed file keeps its name across builds, so a cache has to revalidate it. It carries no
	// credential: the server mounts this branch outside session renewal.
	rr = get(t, h, "/favicon.ico")
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "no-cache", rr.Header().Get("Cache-Control"))

	// A client route gets the real index, not the placeholder.
	rr = get(t, h, "/sites/lunch")
	require.Equal(t, 200, rr.Code)
	require.Contains(t, rr.Body.String(), `id="root"`)
	require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"))
	require.NotEmpty(t, rr.Header().Get("Content-Length"), "the shell is a fixed body, so its length is known")

	// A file name the build does not have is not a route: the client router cannot help.
	for _, p := range []string{"/assets/gone-000000.js", "/robots.txt", "/assets/../../go.mod"} {
		rr = get(t, h, p)
		require.Equal(t, 404, rr.Code, p)
		require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"), p)
	}

	// A directory is not a file, and /assets/ has no index of its own.
	rr = get(t, h, "/assets")
	require.Equal(t, 200, rr.Code, "extensionless, so it is a client route like any other")
	require.Contains(t, rr.Body.String(), `id="root"`)

	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("HEAD", "https://drop.example.com/", nil))
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"))
}

// A binary built without the dashboard has to say so: the page is the only place a contributor who
// forgot the web build finds out what to run.
func TestPlaceholderSaysHowToBuild(t *testing.T) {
	h := handler(fstest.MapFS{}, testProblem)
	rr := get(t, h, "/")
	require.Equal(t, 200, rr.Code)
	body := rr.Body.String()
	require.Contains(t, strings.ToLower(body), "<!doctype html>")
	require.Contains(t, body, "make web")
	// Nothing is served out of an empty build, whatever the name looks like.
	require.Equal(t, 404, get(t, h, "/assets/index-abc123.js").Code)
}
