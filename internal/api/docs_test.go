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
