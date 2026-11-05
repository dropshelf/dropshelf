package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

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
	return getWith(t, h, path, nil)
}

// getWith is get with request headers, which is what a Range or a conditional case needs. The
// headers are a plain map so a case reads as the one line it is.
func getWith(t *testing.T, h http.Handler, path string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "https://drop.example.com"+path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	h.ServeHTTP(rr, req)
	return rr
}

// The Go suite runs with or without a web build, so it asserts the contract, not the content.
func TestHandlerServesIndexAndFallsBack(t *testing.T) {
	h := Handler(testProblem)
	for _, p := range []string{"/", "/tokens", "/drops/lunch/update", "/deep/link"} {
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

// assetBody is the fixture asset's exact bytes, so a range case can name the slice it expects.
const assetBody = "console.log('dropshelf')\n"

// assetModTime is a real modification time on the fixture files, because a zero one makes
// http.ServeContent skip Last-Modified and so puts a 304 out of reach.
var assetModTime = time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)

// buildFS is shaped like what Vite writes: the index, one hashed asset, and one unhashed file at the
// root. It is what lets the branches below be pinned in a checkout where nobody has run Node.
func buildFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":             {Data: []byte(`<!doctype html><html><head><script type="module" crossorigin src="/assets/index-abc123.js"></script></head><body><div id="root"></div></body></html>`), ModTime: assetModTime},
		"assets/index-abc123.js": {Data: []byte(assetBody), ModTime: assetModTime},
		"favicon.ico":            {Data: []byte("\x00icon"), ModTime: assetModTime},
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
	rr = get(t, h, "/drops/lunch")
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

// TestRangeFailureIsAProblemDocument is the regression for the one status http.ServeContent reaches
// that this handler used to let out unmediated. A malformed or unsatisfiable Range makes net/http
// write a plain-text body through its own error writer, which also deletes the Cache-Control this
// handler set; the control plane answers every error with RFC 9457, so the response has to be
// rewritten. Both content paths matter: the shell, which is what a Go-only build serves for every
// client route, and a file out of the build.
func TestRangeFailureIsAProblemDocument(t *testing.T) {
	shell := handler(fstest.MapFS{}, testProblem) // the placeholder shell, no build present
	built := handler(buildFS(), testProblem)
	for _, c := range []struct {
		name    string
		h       http.Handler
		path    string
		hdr     string
		wantCR  string // the Content-Range RFC 9110 section 14.4 wants on an unsatisfiable range
		wantErr string // the plain text net/http would have written, which must not be the body
	}{
		{"shell unsatisfiable", shell, "/", "bytes=99999-", "bytes */" + placeholderLen(), "failed to overlap"},
		{"shell malformed", shell, "/", "furlongs=1-2", "", "invalid range"},
		{"shell client route", shell, "/tokens", "bytes=99999-", "bytes */" + placeholderLen(), "failed to overlap"},
		{"asset unsatisfiable", built, "/assets/index-abc123.js", "bytes=99999-", "bytes */25", "failed to overlap"},
		{"asset malformed", built, "/assets/index-abc123.js", "bytes=4-2", "", "invalid range"},
		{"root file malformed", built, "/favicon.ico", "furlongs=1-2", "", "invalid range"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rr := getWith(t, c.h, c.path, map[string]string{"Range": c.hdr})
			require.Equal(t, http.StatusRequestedRangeNotSatisfiable, rr.Code)
			require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
			require.NotContains(t, rr.Body.String(), c.wantErr, "net/http's plain text must be discarded")

			var got map[string]any
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got), "the body is a problem document")
			require.Equal(t, float64(416), got["status"])
			require.Equal(t, "Range not satisfiable", got["title"])
			require.Equal(t, c.path, got["instance"])

			// net/http's error writer deletes Cache-Control. An error response is never cacheable, so
			// it carries the control plane's own default and never the asset branch's immutable
			// directive, which a shared cache could otherwise replay for a later plain GET.
			require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"))
			require.Equal(t, c.wantCR, rr.Header().Get("Content-Range"))
		})
	}
}

// placeholderLen is the placeholder shell's size, which is what an unsatisfiable range on the shell
// reports back. Reading it from the embedded bytes keeps the test from pinning a byte count that
// editing one sentence of the page would change.
func placeholderLen() string { return strconv.Itoa(len(placeholder)) }

// TestSuccessfulRangeAndConditionalAreUntouched is the other half of the wrapper's contract: it must
// rewrite a failure and nothing else. A 200, a 206 and a 304 all stay exactly what net/http wrote,
// headers and body, because the wrapper passes any status below 400 straight through.
func TestSuccessfulRangeAndConditionalAreUntouched(t *testing.T) {
	h := handler(buildFS(), testProblem)

	// 200, the whole asset.
	rr := get(t, h, "/assets/index-abc123.js")
	require.Equal(t, 200, rr.Code)
	require.Equal(t, assetBody, rr.Body.String())
	require.Equal(t, strconv.Itoa(len(assetBody)), rr.Header().Get("Content-Length"))
	require.Equal(t, "bytes", rr.Header().Get("Accept-Ranges"))
	require.Equal(t, assetCache, rr.Header().Get("Cache-Control"))

	// 206, a satisfiable range of the asset. The body is the slice and nothing more.
	rr = getWith(t, h, "/assets/index-abc123.js", map[string]string{"Range": "bytes=0-6"})
	require.Equal(t, http.StatusPartialContent, rr.Code)
	require.Equal(t, assetBody[0:7], rr.Body.String())
	require.Equal(t, "bytes 0-6/25", rr.Header().Get("Content-Range"))
	require.Equal(t, "7", rr.Header().Get("Content-Length"))
	require.Equal(t, assetCache, rr.Header().Get("Cache-Control"), "a 206 keeps the immutable directive")

	// 206 on the shell too, which is a different content source: a bytes.Reader over the index.
	shellBody := get(t, h, "/tokens").Body.String()
	rr = getWith(t, h, "/tokens", map[string]string{"Range": "bytes=0-8"})
	require.Equal(t, http.StatusPartialContent, rr.Code)
	require.Equal(t, shellBody[0:9], rr.Body.String())
	require.Equal(t, "bytes 0-8/"+strconv.Itoa(len(shellBody)), rr.Header().Get("Content-Range"))
	require.Equal(t, docCache, rr.Header().Get("Cache-Control"))

	// 304, the asset's own modification time handed back as If-Modified-Since. writeNotModified
	// drops Content-Type and Content-Length and keeps everything else, which includes the immutable
	// directive a cache needs to see on a revalidation.
	rr = getWith(t, h, "/assets/index-abc123.js", map[string]string{
		"If-Modified-Since": assetModTime.Format(http.TimeFormat)})
	require.Equal(t, http.StatusNotModified, rr.Code)
	require.Empty(t, rr.Body.String(), "a 304 carries no body")
	require.Equal(t, assetCache, rr.Header().Get("Cache-Control"))
	require.Equal(t, assetModTime.Format(http.TimeFormat), rr.Header().Get("Last-Modified"))
	require.Empty(t, rr.Header().Get("Content-Type"))

	// The shell is deliberately served with a zero modification time and no ETag, so no conditional
	// request can make it a 304: a redeploy replaces it and no cache may hold the old one.
	rr = getWith(t, h, "/tokens", map[string]string{
		"If-Modified-Since": assetModTime.Format(http.TimeFormat)})
	require.Equal(t, 200, rr.Code)
	require.Empty(t, rr.Header().Get("Last-Modified"))
}
