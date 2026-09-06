package serve

import (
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
