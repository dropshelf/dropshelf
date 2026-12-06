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
		"unknown":    "No drop at this address",
		"restricted": "<code>x</code> is not shared with you",
		"expired":    "expired",
		"deleted":    "deleted",
		"failed":     "failed",
		"path":       "not found on this drop",
	} {
		rr := httptest.NewRecorder()
		RenderNotFound(rr, 404, NotFoundData{Slug: "x", Reason: reason, When: "2026-09-05"})
		require.Contains(t, rr.Body.String(), want, reason)
	}
}

// restricted renders the restricted page for d and answers its body.
func restricted(t *testing.T, d NotFoundData) string {
	t.Helper()
	d.Reason = "restricted"
	rr := httptest.NewRecorder()
	RenderNotFound(rr, 404, d)
	require.Equal(t, 404, rr.Code)
	return rr.Body.String()
}

// The page names the drop by its address, offers one button that asks its owner without naming them,
// and carries nothing else (design 2026-12-06, decided again that day: no owner on the page).
func TestRestrictedPageOffersToAsk(t *testing.T) {
	body := restricted(t, NotFoundData{Slug: "design-review", CanAsk: true})
	require.Contains(t, body, "<code>design-review</code> is not shared with you")
	require.Contains(t, body, `method="post"`)
	require.Contains(t, body, `action="/_dropshelf/access-request"`)
	require.Contains(t, body, `<button class="btn" type="submit">Ask for access</button>`)
	require.Contains(t, body, "<title>Access restricted</title>")
	require.NotContains(t, body, "exists, but")
	require.NotContains(t, body, "Asked")
}

// Once asked, the button is a disabled tick and a line says what comes next. There is no form to
// send again.
func TestRestrictedPageShowsAsked(t *testing.T) {
	body := restricted(t, NotFoundData{Slug: "x", CanAsk: true, Asked: true})
	require.Contains(t, body, "Asked")
	require.Contains(t, body, `type="button" disabled>`)
	require.Contains(t, body, "You will get a notification when you are added.")
	require.NotContains(t, body, "<form")
	require.NotContains(t, body, "Ask for access")
}

// A visitor who may not ask, or a drop past asking for, gets the heading alone.
func TestRestrictedPageWithNothingToOffer(t *testing.T) {
	body := restricted(t, NotFoundData{Slug: "x"})
	require.Contains(t, body, "<code>x</code> is not shared with you")
	require.NotContains(t, body, "<form")
	require.NotContains(t, body, "<button")
}

// The expired page told the visitor the drop "has been removed", which the server has not
// established: expiry soft-deletes the row and the objects stay in the bucket until the reaper's
// purge pass has run, a grace period later. What is true is that the drop expired and is not served
// any more, so that is what it says.
func TestExpiredPageDoesNotClaimTheFilesAreGone(t *testing.T) {
	rr := httptest.NewRecorder()
	RenderNotFound(rr, 404, NotFoundData{Slug: "x", Reason: "expired", When: "Mon, 07 Sep 2026 10:00:00 UTC"})
	body := rr.Body.String()
	require.NotContains(t, body, "removed")
	require.Contains(t, body, "expired on Mon, 07 Sep 2026 10:00:00 UTC")
	require.Contains(t, body, "no longer served")
}

// A first deploy that failed leaves nothing published, and the drop row that says so carries either
// no deploy at all or the reason failed_first_deploy. Neither is a deletion anyone performed, so the
// page names the failure instead of reporting an act nobody took.
func TestFailedPageNamesTheFailureRatherThanADeletion(t *testing.T) {
	rr := httptest.NewRecorder()
	RenderNotFound(rr, 404, NotFoundData{Slug: "x", Reason: "failed", DashboardURL: "https://drop.example.com"})
	body := rr.Body.String()
	require.Contains(t, body, "Nothing was published here")
	require.Contains(t, body, "failed")
	require.NotContains(t, body, "was deleted")
	require.NotContains(t, body, "expired")
	require.Contains(t, body, "https://drop.example.com", "and a way back to dropshelf")
}

// The holding page's two states. Both are a 503, because the slug names a drop and no
// representation of it exists; what separates them is the refresh and the Retry-After that goes with
// it, which only a deploy on its way earns.
func TestPublishing(t *testing.T) {
	rr := httptest.NewRecorder()
	RenderPublishing(rr, PublishingData{Slug: "x", State: Deploying})
	require.Equal(t, 503, rr.Code)
	require.Equal(t, "2", rr.Header().Get("Retry-After"))
	require.Contains(t, rr.Body.String(), `http-equiv="refresh"`)
	require.Contains(t, rr.Body.String(), "not serving yet")
	require.NotContains(t, rr.Body.String(), "uploading", "the deploy may have finished already")

	rr = httptest.NewRecorder()
	RenderPublishing(rr, PublishingData{Slug: "x", State: UnknownDeploy})
	require.Equal(t, 503, rr.Code)
	require.Empty(t, rr.Header().Get("Retry-After"), "no interval this server has grounds to name")
	require.NotContains(t, rr.Body.String(), `http-equiv="refresh"`, "a reload resolves nothing here")
	require.Contains(t, rr.Body.String(), "could not tell")
}

// TestNotFoundEscapesEveryField walks the fields a visitor can influence. The slug is user chosen
// and the reason and the timestamp come from the drop row, so none of them may reach the browser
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

// TestNotFoundOffersTheDeployLinkOnlyWhenTheNameIsFree walks every reason the page can carry, with a
// dashboard URL configured throughout, so the only thing deciding the link is the reason. The three
// reasons that describe a drop which exists must not invite a deploy on a name that is taken: the
// create behind that link could only answer that it is in use, and on the restricted page it would
// be offered to the one visitor who has just been told the drop is not theirs. The assertions name
// the link text rather than the anchor, because the restricted page may grow a link of its own.
func TestNotFoundOffersTheDeployLinkOnlyWhenTheNameIsFree(t *testing.T) {
	free := []string{"unknown", "expired", "deleted", "failed", "", "weird"}
	taken := []string{"path", "unpublished", "restricted"}
	for _, reason := range free {
		rr := httptest.NewRecorder()
		RenderNotFound(rr, 404, NotFoundData{Slug: "x", Reason: reason, When: "a date", DashboardURL: "https://drop.example.com"})
		require.Contains(t, rr.Body.String(), "Publish something here", reason)
	}
	for _, reason := range taken {
		rr := httptest.NewRecorder()
		RenderNotFound(rr, 404, NotFoundData{Slug: "x", Reason: reason, When: "a date", DashboardURL: "https://drop.example.com"})
		body := rr.Body.String()
		require.NotContains(t, body, "Publish something here", reason)
		require.NotContains(t, body, "https://drop.example.com", reason)
	}
}

// TestNameIsFreeMatchesThePagesThatDescribeAnExistingDrop pins the rule itself, so a reason added
// later has to decide which half it belongs to rather than falling silently into the free one.
func TestNameIsFreeMatchesThePagesThatDescribeAnExistingDrop(t *testing.T) {
	for _, reason := range []string{"unknown", "expired", "deleted", "failed", ""} {
		require.True(t, NotFoundData{Reason: reason}.NameIsFree(), reason)
	}
	for _, reason := range []string{"path", "unpublished", "restricted"} {
		require.False(t, NotFoundData{Reason: reason}.NameIsFree(), reason)
	}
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
	RenderPublishing(rr, PublishingData{Slug: "<script>alert(1)</script>", State: Deploying})
	body := rr.Body.String()
	require.NotContains(t, body, "<script>alert(1)</script>")
	require.Contains(t, body, "&lt;script&gt;")
	require.Equal(t, "text/html; charset=utf-8", rr.Header().Get("Content-Type"))
	require.Equal(t, "private, no-cache", rr.Header().Get("Cache-Control"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
}

// TestErrorPageEscapesAndCaches covers the branded answer for the statuses a drop host gives that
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
