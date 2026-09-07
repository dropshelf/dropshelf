package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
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
