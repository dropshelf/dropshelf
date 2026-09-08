package serve

import (
	"html/template"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNotFoundEscapes(t *testing.T) {
	rr := httptest.NewRecorder()
	RenderNotFound(rr, 404, NotFoundData{Slug: "<script>alert(1)</script>", Reason: "unknown", DashboardURL: "https://drop.example.com"})
	require.Equal(t, 404, rr.Code)
	require.Equal(t, "text/html; charset=utf-8", rr.Header().Get("Content-Type"))
	require.NotContains(t, rr.Body.String(), "<script>alert(1)</script>")
	require.Contains(t, rr.Body.String(), "&lt;script&gt;")
	require.Contains(t, rr.Body.String(), "https://drop.example.com")
}

func TestNotFoundReasons(t *testing.T) {
	for reason, want := range map[string]string{
		"unknown": "No site at this address",
		"expired": "expired",
		"deleted": "deleted",
		"path":    "not found on this site",
	} {
		rr := httptest.NewRecorder()
		RenderNotFound(rr, 404, NotFoundData{Slug: "x", Reason: reason, When: "2026-09-05"})
		require.Contains(t, rr.Body.String(), want, reason)
	}
}

func TestPublishing(t *testing.T) {
	rr := httptest.NewRecorder()
	RenderPublishing(rr, "x")
	require.Equal(t, 503, rr.Code)
	require.Equal(t, "2", rr.Header().Get("Retry-After"))
	require.Contains(t, rr.Body.String(), `http-equiv="refresh"`)
}

// TestNotFoundEscapesEveryField walks the fields a visitor can influence. The slug is user chosen
// and the reason and the timestamp come from the site row, so none of them may reach the browser
// as markup.
func TestNotFoundEscapesEveryField(t *testing.T) {
	const payload = `"><img src=x onerror=alert(1)>`
	for _, reason := range []string{"unknown", "expired", "deleted", "path", "", "weird"} {
		rr := httptest.NewRecorder()
		RenderNotFound(rr, 404, NotFoundData{Slug: payload, Reason: reason, When: payload, DashboardURL: payload})
		body := rr.Body.String()
		require.NotContains(t, body, "<img", reason)
		require.NotContains(t, body, `"><`, reason)
		require.Contains(t, body, "&lt;img", reason)
	}
}

// TestNotFoundRefusesAJavascriptDashboardURL pins that html/template's URL filter is in play: the
// dashboard URL is configuration, but it lands in an href and a bad scheme must not survive.
func TestNotFoundRefusesAJavascriptDashboardURL(t *testing.T) {
	rr := httptest.NewRecorder()
	RenderNotFound(rr, 404, NotFoundData{Slug: "x", Reason: "unknown", DashboardURL: "javascript:alert(1)"})
	require.NotContains(t, rr.Body.String(), "javascript:alert(1)")
}

// TestNotFoundOmitsTheDashboardLink keeps the page usable when no dashboard URL is configured.
func TestNotFoundOmitsTheDashboardLink(t *testing.T) {
	rr := httptest.NewRecorder()
	RenderNotFound(rr, 404, NotFoundData{Slug: "x", Reason: "unknown"})
	require.NotContains(t, rr.Body.String(), "<a href")
}

func TestNotFoundHeadersAndStatus(t *testing.T) {
	rr := httptest.NewRecorder()
	RenderNotFound(rr, 503, NotFoundData{Slug: "x", Reason: "unknown"})
	require.Equal(t, 503, rr.Code, "the caller picks the status")
	require.Equal(t, "private, no-cache", rr.Header().Get("Cache-Control"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
	require.True(t, strings.HasPrefix(rr.Body.String(), "<!doctype html>"))
}

func TestPublishingEscapesTheSlug(t *testing.T) {
	rr := httptest.NewRecorder()
	RenderPublishing(rr, "<script>alert(1)</script>")
	body := rr.Body.String()
	require.NotContains(t, body, "<script>alert(1)</script>")
	require.Contains(t, body, "&lt;script&gt;")
	require.Equal(t, "text/html; charset=utf-8", rr.Header().Get("Content-Type"))
	require.Equal(t, "private, no-cache", rr.Header().Get("Cache-Control"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
}

// TestErrorPageEscapesAndCaches covers the branded answer for the statuses a site host gives that
// are neither a file nor a 404. The caller's own header has to survive the renderer, because the
// Allow on a 405 and the Retry-After on a 503 are what make those answers correct.
func TestErrorPageEscapesAndCaches(t *testing.T) {
	rr := httptest.NewRecorder()
	rr.Header().Set("Allow", "GET, HEAD")
	RenderError(rr, ErrorData{Status: 405, Title: "Method not allowed", Detail: "<b>x</b>", DashboardURL: "https://drop.example.com"})
	require.Equal(t, 405, rr.Code)
	require.Equal(t, "text/html; charset=utf-8", rr.Header().Get("Content-Type"))
	require.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "GET, HEAD", rr.Header().Get("Allow"), "the caller's header survives")
	require.NotContains(t, rr.Body.String(), "<b>x</b>")
	require.Contains(t, rr.Body.String(), "&lt;b&gt;x&lt;/b&gt;")
	require.Contains(t, rr.Body.String(), "Method not allowed")
	require.Contains(t, rr.Body.String(), "https://drop.example.com")
}

// TestErrorPageEscapesEveryField walks the fields the page interpolates. None of them is visitor
// input today, but a renderer that escapes only the field its first caller happened to pass is one
// caller away from being an injection.
func TestErrorPageEscapesEveryField(t *testing.T) {
	const payload = `"><img src=x onerror=alert(1)>`
	rr := httptest.NewRecorder()
	RenderError(rr, ErrorData{Status: 503, Title: payload, Detail: payload, DashboardURL: payload})
	body := rr.Body.String()
	require.NotContains(t, body, "<img")
	require.NotContains(t, body, `"><`)
	require.Contains(t, body, "&lt;img")
}

// TestErrorPageRefusesAJavascriptDashboardURL pins that html/template's URL filter is in play here
// too: the dashboard URL is configuration, but it lands in an href and a bad scheme must not survive.
func TestErrorPageRefusesAJavascriptDashboardURL(t *testing.T) {
	rr := httptest.NewRecorder()
	RenderError(rr, ErrorData{Status: 503, Title: "Temporarily unavailable", DashboardURL: "javascript:alert(1)"})
	require.NotContains(t, rr.Body.String(), "javascript:alert(1)")
}

// TestErrorPageOmitsTheDashboardLink keeps the page usable when no dashboard URL is configured, and
// when the caller has none to give: OpenVisitor.Challenge is handed an authenticator and nothing else.
func TestErrorPageOmitsTheDashboardLink(t *testing.T) {
	rr := httptest.NewRecorder()
	RenderError(rr, ErrorData{Status: 401, Title: "Sign-in required", Detail: "d"})
	require.NotContains(t, rr.Body.String(), "<a href")
	require.Contains(t, rr.Body.String(), "Sign-in required")
}

// TestErrorPageIsWholeOrASentence pins the rendering order auth.RenderDenied established. The page
// is built in a buffer before the status is committed, so the visitor gets a whole document; and a
// template that could not execute still leaves the status answerable, with a sentence rather than
// half a page behind a status nobody can take back.
func TestErrorPageIsWholeOrASentence(t *testing.T) {
	rr := httptest.NewRecorder()
	RenderError(rr, ErrorData{Status: 503, Title: "Temporarily unavailable", Detail: "d"})
	require.True(t, strings.HasSuffix(strings.TrimSpace(rr.Body.String()), "</html>"),
		"rendered before the status was committed, so the visitor gets the whole page")

	original := pages
	t.Cleanup(func() { pages = original })
	pages = template.Must(template.New("error.html").Parse(`<p>{{.Title.Nope}}</p>`))
	rr = httptest.NewRecorder()
	rr.Header().Set("Retry-After", "5")
	RenderError(rr, ErrorData{Status: 503, Title: "Temporarily unavailable", Detail: "d"})
	require.Equal(t, 503, rr.Code, "the answer still stands")
	require.Equal(t, "text/plain; charset=utf-8", rr.Header().Get("Content-Type"))
	require.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "5", rr.Header().Get("Retry-After"), "and it still carries the caller's header")
	require.Equal(t, "Temporarily unavailable\n", rr.Body.String(), "a sentence, not a truncated document")
}
