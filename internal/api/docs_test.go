package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDocsRoutes(t *testing.T) {
	h, err := Docs("https://drop.example.com")
	require.NoError(t, err)
	get := func(path string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest("GET", "https://drop.example.com"+path, nil))
		return rr
	}

	rr := get("/docs")
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "text/html; charset=utf-8", rr.Header().Get("Content-Type"))
	require.Contains(t, rr.Body.String(), `data-url="/openapi.json"`)
	require.Equal(t, "DENY", rr.Header().Get("X-Frame-Options"), "security headers apply to public pages too")

	rr = get("/docs/agents.md")
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "text/markdown; charset=utf-8", rr.Header().Get("Content-Type"))
	require.Contains(t, rr.Body.String(), "Authorization: Bearer $DROPSHELF_TOKEN")
	require.Contains(t, rr.Body.String(), "/api/v1/deploys/")

	rr = get("/openapi.json")
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "application/json", rr.Header().Get("Content-Type"))
	var doc map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &doc))
	require.Equal(t, "https://drop.example.com", doc["servers"].([]any)[0].(map[string]any)["url"])

	rr = get("/llms.txt")
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "text/plain; charset=utf-8", rr.Header().Get("Content-Type"))
	require.Contains(t, rr.Body.String(), "https://drop.example.com/docs/agents.md")
	require.Contains(t, rr.Body.String(), "https://drop.example.com/openapi.json")
	require.NotContains(t, rr.Body.String(), "{{")

	require.Equal(t, 404, get("/docs/other").Code)
	require.Equal(t, http.StatusMethodNotAllowed, func() int {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest("POST", "https://drop.example.com/docs", nil))
		return rr.Code
	}())
}

// TestScalarScriptIsPinnedAndConfined covers the one third-party script dropshelf serves. /docs needs
// no credential, but a browser sends the control-plane session cookie on any same-origin request the
// page makes, so a hijacked bundle could mint a token as whoever opened the docs. The version is
// pinned exactly, the bytes are checked against a subresource-integrity hash, and the response
// carries a policy of its own that confines the page to that one origin.
func TestScalarScriptIsPinnedAndConfined(t *testing.T) {
	h, err := Docs("https://drop.example.com")
	require.NoError(t, err)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "https://drop.example.com/docs", nil))
	require.Equal(t, 200, rr.Code)
	body := rr.Body.String()

	// The script tag: an exact version, an sha384 integrity hash and the CORS attribute integrity
	// checking requires. A bare @scalar/api-reference URL would serve whatever the CDN has today.
	tag := regexp.MustCompile(`<script src="([^"]+)" integrity="([^"]+)" crossorigin="anonymous"></script>`).FindStringSubmatch(body)
	require.Len(t, tag, 3, "the docs page loads one pinned, integrity-checked script")
	src, integrity := tag[1], tag[2]
	require.Regexp(t, `^https://[^/]+/npm/@scalar/api-reference@\d+\.\d+\.\d+/`, src, "an exact version, not a floating tag")
	require.Regexp(t, `^sha384-[A-Za-z0-9+/]{64}$`, integrity)
	require.NotContains(t, body, "cdn.jsdelivr.net/npm/@scalar/api-reference\"", "no unpinned URL left behind")

	// The policy replaces the frame-ancestors-only default of SecurityHeaders on this route alone, and
	// script-src names exactly the origin the pinned script comes from.
	csp := rr.Header().Get("Content-Security-Policy")
	origin, err := url.Parse(src)
	require.NoError(t, err)
	require.Contains(t, csp, "script-src "+origin.Scheme+"://"+origin.Host+";")
	require.Contains(t, csp, "default-src 'none'")
	require.Contains(t, csp, "connect-src 'self'", "the page reads /openapi.json and nothing else")
	require.Contains(t, csp, "frame-ancestors 'none'", "the framing ban the security headers set must survive")
	require.NotContains(t, csp, "unsafe-eval")
	require.NotContains(t, csp, "script-src 'unsafe-inline'")

	// The policy is scoped to /docs: every other discovery route keeps the default headers, so a
	// future change to this one cannot silently loosen or tighten the rest.
	for _, path := range []string{"/docs/agents.md", "/openapi.json", "/llms.txt"} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest("GET", "https://drop.example.com"+path, nil))
		require.Equal(t, "frame-ancestors 'none'", rr.Header().Get("Content-Security-Policy"), path)
	}
}

// The global constraint of spec section 10 admits one HTML exception and no plain-text one, so the
// two error paths of the discovery handler answer problem+json like every other route. A bare status
// assertion is what lets net/http's plain-text body survive, hence the fields.
func TestDocsErrorsAreProblemJSON(t *testing.T) {
	h, err := Docs("https://drop.example.com")
	require.NoError(t, err)
	do := func(method, path string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(method, "https://drop.example.com"+path, nil))
		return rr
	}
	problemOf := func(t *testing.T, rr *httptest.ResponseRecorder) Problem {
		t.Helper()
		require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
		var p Problem
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &p))
		require.Equal(t, "about:blank", p.Type)
		require.NotEmpty(t, p.Title)
		require.NotEmpty(t, p.Detail)
		require.Equal(t, rr.Code, p.Status, "the body's status matches the response's")
		return p
	}

	// An unknown path is a 404 whatever the method, and carries no Allow: the path, not the method,
	// is what is wrong.
	for _, tc := range []struct{ method, path string }{
		{"GET", "/docs/other"}, {"POST", "/docs/other"}, {"GET", "/docs/"}, {"GET", "/nope"},
	} {
		rr := do(tc.method, tc.path)
		require.Equal(t, http.StatusNotFound, rr.Code, "%s %s", tc.method, tc.path)
		p := problemOf(t, rr)
		require.Equal(t, tc.path, p.Instance)
		require.Empty(t, rr.Header().Get("Allow"), "%s %s", tc.method, tc.path)
	}

	// A wrong method on a known path is a 405 that says what is allowed.
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		for _, path := range []string{"/docs", "/docs/agents.md", "/openapi.json", "/llms.txt"} {
			rr := do(method, path)
			require.Equal(t, http.StatusMethodNotAllowed, rr.Code, "%s %s", method, path)
			p := problemOf(t, rr)
			require.Equal(t, path, p.Instance)
			require.Equal(t, "GET, HEAD", rr.Header().Get("Allow"), "%s %s", method, path)
		}
	}

	// HEAD is the read method net/http pairs with GET, so it keeps the headers of the GET.
	rr := do("HEAD", "/llms.txt")
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, "text/plain; charset=utf-8", rr.Header().Get("Content-Type"))

	// The security headers wrap the error paths too, which is the reason SecurityHeaders is outermost.
	require.Equal(t, "DENY", do("POST", "/docs").Header().Get("X-Frame-Options"))
	require.Equal(t, "DENY", do("GET", "/docs/other").Header().Get("X-Frame-Options"))
}

// Spec 10.1: the served guide and the skill file are the same text. The skill adds frontmatter only.
func TestSkillFileMatchesAgentsGuide(t *testing.T) {
	served, err := os.ReadFile("docs/agents.md")
	require.NoError(t, err)
	skill, err := os.ReadFile("../../skills/dropshelf/SKILL.md")
	require.NoError(t, err)
	body := string(skill)
	require.True(t, strings.HasPrefix(body, "---\n"), "SKILL.md starts with frontmatter")
	rest := body[4:]
	end := strings.Index(rest, "\n---\n")
	require.Greater(t, end, 0, "frontmatter is closed")
	front := rest[:end]
	require.Contains(t, front, "name: dropshelf")
	require.Contains(t, front, "description: ")
	require.Equal(t, strings.TrimSpace(string(served)), strings.TrimSpace(rest[end+len("\n---\n"):]))
}
