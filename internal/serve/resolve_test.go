package serve

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/deploy"
)

func manifest(paths ...string) *deploy.Manifest {
	m := &deploy.Manifest{Files: map[string]deploy.FileEntry{}}
	for _, p := range paths {
		m.Files[p] = deploy.FileEntry{Size: 1, SHA256: "h-" + p, ContentType: "text/html"}
	}
	return m
}

func TestResolve(t *testing.T) {
	m := manifest("index.html", "about.html", "docs/index.html", "assets/app.js", "404.html", "_dropshelf/manifest.json")
	cases := []struct {
		url, raw string
		want     Resolution
	}{
		{"/", "", Resolution{Path: "index.html"}},
		{"", "", Resolution{Path: "index.html"}},
		{"/index.html", "", Resolution{Path: "index.html"}},
		{"/about", "", Resolution{Path: "about.html"}},
		{"/about.html", "", Resolution{Path: "about.html"}},
		{"/docs", "", Resolution{Redirect: "/docs/"}},
		{"/docs/", "", Resolution{Path: "docs/index.html"}},
		{"/docs/index.html", "", Resolution{Path: "docs/index.html"}},
		{"/assets/app.js", "", Resolution{Path: "assets/app.js"}},
		{"/assets/../about", "", Resolution{Path: "about.html"}},
		{"/missing", "", Resolution{Path: "404.html", Custom404: true}},
		{"/missing/", "", Resolution{Path: "404.html", Custom404: true}},
		{"/_dropshelf/manifest.json", "", Resolution{Path: "404.html", Custom404: true}},
		{"/about", "/about%2Fx", Resolution{Path: "404.html", Custom404: true}},
		{"/ABOUT", "", Resolution{Path: "404.html", Custom404: true}},
	}
	for _, c := range cases {
		got := Resolve(m, c.url, c.raw)
		got.Entry = deploy.FileEntry{}
		require.Equal(t, c.want, got, c.url)
	}
	got := Resolve(m, "/about", "")
	require.Equal(t, "h-about.html", got.Entry.SHA256, "entry is filled in")
}

func TestResolveWithoutCustom404(t *testing.T) {
	m := manifest("index.html")
	require.Equal(t, Resolution{}, Resolve(m, "/nope", ""))
}

// TestResolveNormalisesBeforeLookup covers the shapes a request path can arrive in that a manifest
// path is never stored in: dot segments, duplicate slashes, a trailing slash on a file.
func TestResolveNormalisesBeforeLookup(t *testing.T) {
	m := manifest("index.html", "about.html", "docs/index.html", "assets/app.js")
	cases := []struct {
		name, url string
		want      Resolution
	}{
		{"dot segment", "/./about", Resolution{Path: "about.html"}},
		{"duplicate slashes", "//about", Resolution{Path: "about.html"}},
		{"inner duplicate slashes", "/docs//index.html", Resolution{Path: "docs/index.html"}},
		{"trailing slashes", "/docs//", Resolution{Path: "docs/index.html"}},
		{"parent of root stays at root", "/../about", Resolution{Path: "about.html"}},
		{"parent above root stays at root", "/../../../about", Resolution{Path: "about.html"}},
		{"parent walk back down", "/assets/../../docs/", Resolution{Path: "docs/index.html"}},
		{"trailing slash on a file", "/about.html/", Resolution{}},
		// Spec section 9.2 step 4 takes the index branch when the cleaned path is empty, so a path
		// that cleans to the site root is the site root however it was spelled.
		{"dot dot at the root", "/..", Resolution{Path: "index.html"}},
		{"dot at the root", "/.", Resolution{Path: "index.html"}},
		{"walk out and back to the root", "/a/../..", Resolution{Path: "index.html"}},
	}
	for _, c := range cases {
		got := Resolve(m, c.url, "")
		got.Entry = deploy.FileEntry{}
		require.Equal(t, c.want, got, c.name)
	}
}

// TestResolveHostilePaths pins the paths that must never resolve to anything. A manifest cannot hold
// a control character or a backslash, deploy rejects those at upload, so these are all misses, but
// the resolver has to reach that answer without panicking and without matching something else.
func TestResolveHostilePaths(t *testing.T) {
	m := manifest("index.html", "about.html")
	for _, c := range []struct{ name, url, raw string }{
		{"null byte", "/about\x00", ""},
		{"null byte inside a segment", "/ab\x00out", ""},
		{"carriage return and newline", "/about\r\n", ""},
		{"backslash traversal", `/..\..\about`, ""},
		{"encoded slash lowercase", "/about/x", "/about%2fx"},
		{"encoded slash uppercase", "/about/x", "/about%2Fx"},
		{"encoded slash anywhere in raw", "/a/b", "/a/%2F%2E%2E/b"},
		{"encoded slash on a path that would otherwise hit", "/about", "/%2Fabout"},
		{"very long path", "/" + strings.Repeat("a", 8192), ""},
		{"very long segment list", strings.Repeat("/a", 4096), ""},
		{"absolute url as path", "http://evil.example.com/about", ""},
	} {
		require.Equal(t, Resolution{}, Resolve(m, c.url, c.raw), c.name)
	}
}

// TestResolveNeverServesTheReservedPrefix uses a manifest that lists entries deploy would refuse at
// upload. Nothing inside the reserved directory may be reachable even so. The two spellings deploy
// does accept, "_dropshelf.html" and a nested "assets/_dropshelf/x", must stay servable.
func TestResolveNeverServesTheReservedPrefix(t *testing.T) {
	m := manifest(
		"index.html",
		"404.html",
		"_dropshelf",
		"_dropshelf/manifest.json",
		"_dropshelf/index.html",
		"_dropshelf.html",
		"assets/_dropshelf/x.js",
		"assets/_dropshelf/index.html",
	)
	custom404 := Resolution{Path: "404.html", Custom404: true}
	for _, url := range []string{
		"/_dropshelf/",
		"/_dropshelf/index.html",
		"/_dropshelf/manifest.json",
		"/assets/.._dropshelf/../../_dropshelf/manifest.json",
		"/x/../_dropshelf/manifest.json",
		"/./_dropshelf/",
		"/_dropshelf//index.html",
	} {
		got := Resolve(m, url, "")
		got.Entry = deploy.FileEntry{}
		require.Equal(t, custom404, got, url)
	}

	// deploy accepts these two, so serving has to accept them as well. The bare "_dropshelf" entry
	// above is refused first, deploy rejects a file on that name because it occupies the directory
	// the manifest lives in, so the extension branch is what answers here.
	ext := Resolve(m, "/_dropshelf", "")
	require.Equal(t, "_dropshelf.html", ext.Path, "a file named _dropshelf.html is a legal upload")
	nested := Resolve(m, "/assets/_dropshelf/x.js", "")
	require.Equal(t, "assets/_dropshelf/x.js", nested.Path)
	require.Equal(t, "h-assets/_dropshelf/x.js", nested.Entry.SHA256)
	nestedDir := Resolve(m, "/assets/_dropshelf/", "")
	require.Equal(t, "assets/_dropshelf/index.html", nestedDir.Path)
}

// TestResolveOnlyReturnsManifestPaths is the property behind the traversal cases: whatever arrives,
// the resolved path is a key the manifest already holds, so no request can name an object outside
// the deploy prefix. The manifest is the only authority on what exists.
func TestResolveOnlyReturnsManifestPaths(t *testing.T) {
	m := manifest("index.html", "about.html", "docs/index.html", "assets/app.js", "404.html")
	for _, url := range []string{
		"/",
		"/about",
		"/../../../../etc/passwd",
		"/..%2f..%2fetc/passwd",
		"/docs/../../../about",
		"/./../.././about.html",
		"/a/b/c/../../../../../..",
		"//////",
		"/docs",
		"/sites/other/index.html",
		"/../other-site/index.html",
		"/\x00",
	} {
		got := Resolve(m, url, "")
		if got.Path != "" {
			_, ok := m.Lookup(got.Path)
			require.True(t, ok, "resolved path %q for %q is not in the manifest", got.Path, url)
			require.False(t, strings.HasPrefix(got.Path, "/"), url)
			require.False(t, strings.HasPrefix(got.Path, "../"), url)
			require.NotContains(t, got.Path, "/../", url)
		}
		if got.Redirect != "" {
			require.True(t, strings.HasPrefix(got.Redirect, "/"), url)
			require.NotContains(t, got.Redirect, "/../", url)
		}
	}
}

// TestResolveOrdersTheNonDirectoryBranches pins the precedence in spec section 9.2 step 4: an exact
// hit beats the .html extension, which beats the directory redirect.
func TestResolveOrdersTheNonDirectoryBranches(t *testing.T) {
	m := manifest("a", "a.html", "a/index.html", "b.html", "b/index.html", "c/index.html")

	exact := Resolve(m, "/a", "")
	require.Equal(t, "a", exact.Path)
	require.Equal(t, "h-a", exact.Entry.SHA256)

	html := Resolve(m, "/b", "")
	require.Equal(t, "b.html", html.Path)

	require.Equal(t, Resolution{Redirect: "/c/"}, Resolve(m, "/c", ""))
}

// TestResolveCustom404 pins that a site's own 404.html comes back as a body to serve with status
// 404, never as a redirect, and that only a file by that exact name counts.
func TestResolveCustom404(t *testing.T) {
	m := manifest("index.html", "404.html")
	got := Resolve(m, "/nope", "")
	require.True(t, got.Custom404)
	require.Equal(t, "404.html", got.Path)
	require.Equal(t, "h-404.html", got.Entry.SHA256)
	require.Empty(t, got.Redirect)

	// A directory named 404 does not stand in for the page.
	dir := manifest("index.html", "404/index.html")
	require.Equal(t, Resolution{}, Resolve(dir, "/nope", ""))

	// The custom page is reachable by its own name too, without the 404 flag.
	direct := Resolve(m, "/404.html", "")
	require.Equal(t, "404.html", direct.Path)
	require.False(t, direct.Custom404)
}
