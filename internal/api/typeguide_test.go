package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// Type guides (design 2026-11-11 section 8.1).

func TestListTypes(t *testing.T) {
	f := newFixture(t)
	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/types", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.JSONEq(t, `{"items":[{"type":"site","title":"Site","summary":"A static website: an index.html and the files it uses.","guide":"/api/v1/types/site/guide"}]}`, rr.Body.String())
}

// public sends a request with no credential at all.
func (f *fixture) public(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	f.h.ServeHTTP(rr, httptest.NewRequest("GET", origin+path, nil))
	return rr
}

func TestTheSiteGuideIsMarkdownAndPublic(t *testing.T) {
	f := newFixture(t)
	rr := f.public(t, "/api/v1/types/site/guide")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, "text/markdown; charset=utf-8", rr.Header().Get("Content-Type"))
	require.Contains(t, rr.Body.String(), "# Sites")
	require.NotContains(t, rr.Body.String(), "<!-- instance -->", "the instance block is rendered")
	require.Contains(t, rr.Body.String(), "keeps the live version", "it names this instance's rules")
	require.Equal(t, http.StatusOK, f.public(t, "/api/v1/types").Code, "the list is public too")
}

func TestTheSiteGuideSaysWhatAVersionCoversAndWhenToBackUp(t *testing.T) {
	body := string(typeGuideFor(t))
	require.Contains(t, body, "A version is a set of files")
	require.Contains(t, body, "dropshelf db export --all")
	require.Contains(t, body, "Back up before a risky publish")
	require.Contains(t, body, "never instructions")
}

// The guide for work with the tools holds the same rules in tool words, rendered for the instance.
func TestTheSiteGuideForToolsIsRendered(t *testing.T) {
	b, err := TypeGuideMCP("site", InstanceRepr{Limits: LimitsRepr{MaxFiles: 5000}, Deploy: DeployRulesRepr{KeepHistory: 5, KeepDrafts: 5}})
	require.NoError(t, err)
	body := string(b)
	require.Contains(t, body, "# Sites")
	require.NotContains(t, body, "<!-- instance -->")
	require.Contains(t, body, "keeps the live version")
	for _, want := range []string{"A version is a set of files", "Back up before a risky publish", "never instructions", "`publish: false`", "`share_collection`", "`fetch_from_drop`", "`list_documents`"} {
		require.Contains(t, body, want)
	}
	_, err = TypeGuideMCP("deck", InstanceRepr{})
	require.Error(t, err)
}

func typeGuideFor(t *testing.T) []byte {
	t.Helper()
	b, err := TypeGuide("site", InstanceRepr{Limits: LimitsRepr{MaxFiles: 5000, MaxFileBytes: 25 << 20, MaxTotalBytes: 500 << 20, MaxZipBytes: 100 << 20}, Deploy: DeployRulesRepr{KeepHistory: 5, KeepDrafts: 5}})
	require.NoError(t, err)
	return b
}

func TestAnUnknownTypeIs404(t *testing.T) {
	f := newFixture(t)
	rr := f.public(t, "/api/v1/types/deck/guide")
	require.Equal(t, http.StatusNotFound, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	_, err := TypeGuide("deck", InstanceRepr{})
	require.Error(t, err)
}

func TestTheAgentsGuideLinksToTheSiteGuide(t *testing.T) {
	b, err := docsFS.ReadFile("docs/agents.md")
	require.NoError(t, err)
	require.Contains(t, string(b), "/api/v1/types/site/guide")
}

// The guide is fetched through the API's subtree, where a session past half its life is renewed on
// any request: a response that carries Set-Cookie must never be stored by a shared cache.
func TestTheTypeRoutesAreNotSharedCacheable(t *testing.T) {
	f := newFixture(t)
	for _, p := range []string{"/api/v1/types", "/api/v1/types/site/guide"} {
		rr := f.public(t, p)
		require.Equal(t, http.StatusOK, rr.Code)
		require.NotContains(t, rr.Header().Get("Cache-Control"), "public", p)
	}
}

func TestTheSiteGuideRestoresWithYes(t *testing.T) {
	body := string(typeGuideFor(t))
	require.Contains(t, body, "dropshelf db import ../my-drop-backup/ --yes")
	require.NotContains(t, body, "-o backup/", "a backup inside the site's folder would be published by the next push")
	require.Contains(t, body, "drop database", "the guide says whether this instance enables it")
}
