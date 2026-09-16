package serve

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// previewCookie is the Set-Cookie the preview path answered with, or nil.
func previewCookie(rr *httptest.ResponseRecorder) *http.Cookie {
	return cookieNamed(rr, PreviewCookieName(true))
}

func cookieNamed(rr *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rr.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// insecure rebuilds the fixture's handler as a plain-http instance. It is the one thing rebind does
// not vary, and it is what the cookie's name and its Secure flag both turn on.
func (f *fixture) insecure() {
	cache, dir := newCache(f.t, f.log)
	f.cacheDir = dir
	f.h = New(Config{DashboardURL: "https://drop.example.com", MaxObjectBytes: 5 << 20, Secure: false},
		f.sites, NewManifestCache(f.blob, 1<<20, nil), f.rows, f.access, cache, f.blob, f.visitor, f.nowFn, nil, f.log)
}

// TestPreviewCookieNameFollowsTheScheme pins the one rule the name carries: the __Host- prefix is
// what stops a sibling site planting the cookie, and it is dropped over plain http, where a browser
// refuses a prefixed cookie outright and the site host would be setting a name nobody keeps.
func TestPreviewCookieNameFollowsTheScheme(t *testing.T) {
	require.Equal(t, "__Host-dropshelf_preview", PreviewCookieName(true))
	require.Equal(t, "dropshelf_preview", PreviewCookieName(false))
}

func TestPreviewServesAKeptVersionToTheOwner(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"U"}, 5<<20)
	f.publish(t, "pv", map[string]string{"index.html": "live"})
	old := &store.Deploy{ID: "D-old", SiteID: f.site.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.site.ID, old.ID, map[string]string{"index.html": "old"})

	rr := f.get("GET", "pv", "/_dropshelf/preview/D-old", nil)
	require.Equal(t, 303, rr.Code)
	require.Equal(t, "/", rr.Header().Get("Location"))
	require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"), "the redirect that carries the cookie is not stored either")
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"), "http.Redirect writes an HTML body of its own")
	ck := previewCookie(rr)
	require.NotNil(t, ck, "the preview cookie is set")
	require.Equal(t, "D-old", ck.Value)
	require.Equal(t, "/", ck.Path)
	require.True(t, ck.HttpOnly)
	require.True(t, ck.Secure)
	require.Empty(t, ck.Domain, "host-only: the __Host- prefix forbids a Domain")
	require.Equal(t, http.SameSiteLaxMode, ck.SameSite)
	require.Equal(t, 3600, ck.MaxAge)

	hdr := map[string]string{"Cookie": ck.Name + "=" + ck.Value}
	rr = f.get("GET", "pv", "/", hdr)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "old", rr.Body.String(), "the previewed version is served")
	require.Equal(t, "D-old", rr.Header().Get("X-Dropshelf-Preview"))
	require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"), "a preview is never stored")

	rr = f.get("GET", "pv", "/", nil)
	require.Equal(t, "live", rr.Body.String(), "without the cookie the live version is served")

	rr = f.get("GET", "pv", "/_dropshelf/preview/off", hdr)
	require.Equal(t, 303, rr.Code)
	require.Equal(t, "/", rr.Header().Get("Location"))
	require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
	ck = previewCookie(rr)
	require.NotNil(t, ck)
	require.Less(t, ck.MaxAge, 0, "off clears the cookie")
	require.Empty(t, ck.Value, "and carries no deploy id to fall back on")

	// The cookie the browser was just handed back is the empty one, and an empty cookie is no preview.
	rr = f.get("GET", "pv", "/", map[string]string{"Cookie": PreviewCookieName(true) + "="})
	require.Equal(t, "live", rr.Body.String())
	require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"))
}

// TestPreviewServesTheSitesOwnLiveVersion is the case the status switch's live arm exists for. The
// dashboard's versions list renders a preview link for every previewable row, the live one included,
// so a manager who clicks the live row's link has to land on a working preview rather than the
// unknown-site page. Dropping store.DeployLive from previewable's switch turns the redirect below
// into a 404 and takes the header off the answer after it.
func TestPreviewServesTheSitesOwnLiveVersion(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"U"}, 5<<20)
	f.publish(t, "cur", map[string]string{"index.html": "the live one"})
	live := *f.site.CurrentDeployID
	old := &store.Deploy{ID: "D-cur-old", SiteID: f.site.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.site.ID, old.ID, map[string]string{"index.html": "the old one"})

	// Preview the old version first, so the handler and its caches are demonstrably showing that one
	// when the live version's link is followed next. Without this the body below would prove nothing:
	// it is the same body a request with no cookie at all gets.
	rr := f.get("GET", "cur", "/_dropshelf/preview/"+old.ID, nil)
	require.Equal(t, 303, rr.Code)
	require.Equal(t, "the old one", f.get("GET", "cur", "/", map[string]string{"Cookie": PreviewCookieName(true) + "=" + old.ID}).Body.String())

	// Now the live row's own preview link, which is what Task 14 renders.
	rr = f.get("GET", "cur", "/_dropshelf/preview/"+live, nil)
	require.Equal(t, 303, rr.Code, "the live version is previewable")
	require.Equal(t, "/", rr.Header().Get("Location"))
	ck := previewCookie(rr)
	require.NotNil(t, ck)
	require.Equal(t, live, ck.Value)

	rr = f.get("GET", "cur", "/", map[string]string{"Cookie": ck.Name + "=" + ck.Value})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "the live one", rr.Body.String(), "the live version's own content, not the one just previewed")
	require.Equal(t, live, rr.Header().Get("X-Dropshelf-Preview"), "and it came through the preview branch")
	require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"))

	// Switching back is the same machinery in the other direction, which is what proves the cookie
	// and not some cache decided each of the two bodies above.
	rr = f.get("GET", "cur", "/", map[string]string{"Cookie": PreviewCookieName(true) + "=" + old.ID})
	require.Equal(t, "the old one", rr.Body.String())
	require.Equal(t, old.ID, rr.Header().Get("X-Dropshelf-Preview"))

	// And with no cookie the site is unchanged: previewing the live version left nothing behind.
	rr = f.get("GET", "cur", "/", nil)
	require.Equal(t, "the live one", rr.Body.String())
	require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"))
	require.Equal(t, "private, no-cache", rr.Header().Get("Cache-Control"))
}

// TestPreviewCookieOverPlainHTTP is the other half of PreviewCookieName's rule. A browser refuses a
// __Host- cookie over plain http, so a dev instance has to set the bare name, and the Secure flag
// moves with it: a Secure cookie over http is dropped just as silently. The name alone being right
// is not enough, which is why the attributes are asserted on the cookie this instance really sets.
func TestPreviewCookieOverPlainHTTP(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"U"}, 5<<20)
	f.publish(t, "dev", map[string]string{"index.html": "live"})
	old := &store.Deploy{ID: "D-dev-old", SiteID: f.site.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.site.ID, old.ID, map[string]string{"index.html": "old"})
	f.insecure()

	rr := f.get("GET", "dev", "/_dropshelf/preview/"+old.ID, nil)
	require.Equal(t, 303, rr.Code)
	require.Nil(t, previewCookie(rr), "no prefixed cookie over plain http")
	ck := cookieNamed(rr, "dropshelf_preview")
	require.NotNil(t, ck, "the bare name is what a dev instance sets")
	require.Equal(t, old.ID, ck.Value)
	require.Equal(t, "/", ck.Path)
	require.True(t, ck.HttpOnly)
	require.False(t, ck.Secure, "a Secure cookie over plain http is dropped")
	require.Empty(t, ck.Domain, "still host-only, prefix or no prefix")
	require.Equal(t, http.SameSiteLaxMode, ck.SameSite)
	require.Equal(t, 3600, ck.MaxAge)

	rr = f.get("GET", "dev", "/", map[string]string{"Cookie": ck.Name + "=" + ck.Value})
	require.Equal(t, "old", rr.Body.String(), "and the bare cookie is the one this instance reads")
	require.Equal(t, old.ID, rr.Header().Get("X-Dropshelf-Preview"))

	// The prefixed name means nothing here, so a cookie jar carried over from an https instance
	// cannot preview through a dev one, and vice versa.
	rr = f.get("GET", "dev", "/", map[string]string{"Cookie": PreviewCookieName(true) + "=" + old.ID})
	require.Equal(t, "live", rr.Body.String())
	require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"))

	rr = f.get("GET", "dev", "/_dropshelf/preview/off", map[string]string{"Cookie": ck.Name + "=" + ck.Value})
	require.Equal(t, 303, rr.Code)
	off := cookieNamed(rr, "dropshelf_preview")
	require.NotNil(t, off)
	require.Less(t, off.MaxAge, 0)
	require.False(t, off.Secure, "the clearing cookie has to match the one it clears")
}

// TestPreviewMarksEveryAnswerDrawnFromTheVersion covers the answers that are not a plain body. The
// directory redirect and the deploy's own 404 page both come out of the previewed manifest, so both
// say which version they came from and neither is stored, and a path that exists in one version and
// not in the other proves they really are the previewed manifest's answers.
func TestPreviewMarksEveryAnswerDrawnFromTheVersion(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"U"}, 5<<20)
	f.publish(t, "shape", map[string]string{"index.html": "live"})
	old := &store.Deploy{ID: "D-shape-old", SiteID: f.site.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.site.ID, old.ID, map[string]string{"index.html": "old", "docs/index.html": "old docs", "404.html": "old 404"})
	hdr := map[string]string{"Cookie": PreviewCookieName(true) + "=" + old.ID}

	// The live version has no /docs at all, so the redirect is the previewed version's answer.
	require.Equal(t, 404, f.get("GET", "shape", "/docs", nil).Code)
	rr := f.get("GET", "shape", "/docs", hdr)
	require.Equal(t, 302, rr.Code)
	require.Equal(t, "/docs/", rr.Header().Get("Location"))
	require.Equal(t, old.ID, rr.Header().Get("X-Dropshelf-Preview"))
	require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"))

	// The deploy's own 404 page is content too, so it carries both headers.
	rr = f.get("GET", "shape", "/nope", hdr)
	require.Equal(t, 404, rr.Code)
	require.Equal(t, "old 404", rr.Body.String())
	require.Equal(t, old.ID, rr.Header().Get("X-Dropshelf-Preview"))
	require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"))

	// A version with no 404.html of its own takes the branded path-miss page instead, which is the
	// other branch and the one that returns before the shared header block. Which paths exist is the
	// previewed version's answer, so it says which version answered.
	bare := &store.Deploy{ID: "D-shape-bare", SiteID: f.site.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, bare))
	f.upload(t, f.site.ID, bare.ID, map[string]string{"index.html": "bare"})
	bareHdr := map[string]string{"Cookie": PreviewCookieName(true) + "=" + bare.ID}
	require.Equal(t, "bare", f.get("GET", "shape", "/", bareHdr).Body.String(), "the preview is running")

	rr = f.get("GET", "shape", "/nope", bareHdr)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "File not found on this site", "the branded page, not a version's own 404")
	require.NotContains(t, rr.Body.String(), "old 404")
	require.Equal(t, bare.ID, rr.Header().Get("X-Dropshelf-Preview"))
}

// TestPreviewLeavesNothingBehindForTheNextVisitor is the cache half of the claim above. The two
// caches a served object passes through, the manifest cache and the object cache on disk, are keyed
// by deploy id and by object key, and an object key carries the deploy id. So a preview fills
// entries of its own rather than overwriting the live ones, and the anonymous visitor who arrives
// next sees the live version whichever order the two requests happen in. It is asserted both ways
// round, because a cache poisoned by a preview would show up in one order only.
func TestPreviewLeavesNothingBehindForTheNextVisitor(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"U"}, 5<<20)
	f.publish(t, "cold", map[string]string{"index.html": "live"})
	old := &store.Deploy{ID: "D-cold-old", SiteID: f.site.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.site.ID, old.ID, map[string]string{"index.html": "old"})
	hdr := map[string]string{"Cookie": PreviewCookieName(true) + "=" + old.ID}

	// Cold caches, preview first.
	require.Equal(t, "old", f.get("GET", "cold", "/", hdr).Body.String())
	rr := f.get("GET", "cold", "/", nil)
	require.Equal(t, "live", rr.Body.String(), "the preview did not become what the site serves")
	require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"))
	require.Equal(t, "private, no-cache", rr.Header().Get("Cache-Control"))

	// And the other way round, over caches the live version has already filled.
	f.rebind(f.blob, 5<<20)
	require.Equal(t, "live", f.get("GET", "cold", "/", nil).Body.String())
	require.Equal(t, "old", f.get("GET", "cold", "/", hdr).Body.String())
	require.Equal(t, "live", f.get("GET", "cold", "/", nil).Body.String())
}

func TestPreviewIsForManagersAndForThisSiteOnly(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"V"}, 5<<20)
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "V", Email: "v@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	f.publish(t, "pm", map[string]string{"index.html": "live"})
	old := &store.Deploy{ID: "D-pm-old", SiteID: f.site.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.site.ID, old.ID, map[string]string{"index.html": "old"})

	// A visitor who is not a manager cannot set the cookie, and a cookie they hold anyway is inert
	// and cleared.
	rr := f.get("GET", "pm", "/_dropshelf/preview/D-pm-old", nil)
	require.Equal(t, 404, rr.Code)
	require.Nil(t, previewCookie(rr), "a refusal sets no cookie")
	rr = f.get("GET", "pm", "/", map[string]string{"Cookie": PreviewCookieName(true) + "=D-pm-old"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "live", rr.Body.String())
	require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"))
	require.Equal(t, "private, no-cache", rr.Header().Get("Cache-Control"), "the ordinary answer, header for header")
	ck := previewCookie(rr)
	require.NotNil(t, ck, "the inert cookie is cleared in the answer")
	require.Less(t, ck.MaxAge, 0)

	// The same for an anonymous visitor, and for a signed-in visitor the store has never heard of.
	for _, who := range []string{"", "GHOST"} {
		f.visitor = asUser{who}
		f.rebind(f.blob, 5<<20)
		rr = f.get("GET", "pm", "/_dropshelf/preview/D-pm-old", nil)
		require.Equal(t, 404, rr.Code, "visitor %q", who)
		rr = f.get("GET", "pm", "/", map[string]string{"Cookie": PreviewCookieName(true) + "=D-pm-old"})
		require.Equal(t, 200, rr.Code, "visitor %q", who)
		require.Equal(t, "live", rr.Body.String(), "visitor %q", who)
		require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"), "visitor %q", who)
	}

	// The owner cannot preview another site's deploy through this host, and the answer is the one an
	// id that names nothing gets, so the attempt says nothing about whether the deploy exists.
	other := &store.Site{ID: "S-other", Slug: "other", OwnerID: "U", CreatedAt: f.now, UpdatedAt: f.now}
	require.NoError(t, f.st.Sites().Create(ctx, other))
	foreign := &store.Deploy{ID: "D-foreign", SiteID: other.ID, Status: store.DeployLive, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, foreign))
	f.visitor = asUser{"U"}
	f.rebind(f.blob, 5<<20)
	rr = f.get("GET", "pm", "/_dropshelf/preview/D-foreign", nil)
	require.Equal(t, 404, rr.Code)
	require.Nil(t, previewCookie(rr), "no cookie is handed out for another site's deploy")
	foreignBody := rr.Body.String()
	absent := f.get("GET", "pm", "/_dropshelf/preview/D-does-not-exist", nil)
	require.Equal(t, 404, absent.Code)
	require.Equal(t, foreignBody, absent.Body.String(), "a deploy that exists elsewhere answers as one that does not exist at all")
	rr = f.get("GET", "pm", "/", map[string]string{"Cookie": PreviewCookieName(true) + "=D-foreign"})
	require.Equal(t, "live", rr.Body.String(), "a cookie naming another site's deploy is ignored")
	require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"))
	require.NotNil(t, previewCookie(rr), "and is cleared")

	// A purged version is not previewable either, neither through the path nor through a cookie that
	// was set while it still had its objects.
	good := f.get("GET", "pm", "/_dropshelf/preview/D-pm-old", nil)
	require.Equal(t, 303, good.Code, "the owner could preview it a moment ago")
	require.Equal(t, "old", f.get("GET", "pm", "/", map[string]string{"Cookie": PreviewCookieName(true) + "=D-pm-old"}).Body.String())
	purged := f.now
	old.PurgedAt = &purged
	require.NoError(t, f.st.Deploys().Update(ctx, old))
	rr = f.get("GET", "pm", "/_dropshelf/preview/D-pm-old", nil)
	require.Equal(t, 404, rr.Code)
	require.Nil(t, previewCookie(rr))
	rr = f.get("GET", "pm", "/", map[string]string{"Cookie": PreviewCookieName(true) + "=D-pm-old"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "live", rr.Body.String(), "a cookie naming a purged version is ignored")
	require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"))
	require.NotNil(t, previewCookie(rr), "and is cleared")

	// A pending deploy has no objects to look at, so it is not previewable either.
	lease := f.now.Add(time.Minute)
	pending := &store.Deploy{ID: "D-pm-pending", SiteID: f.site.ID, Status: store.DeployPending, Source: "api", CreatedBy: "U", CreatedAt: f.now, LeaseUntil: &lease}
	require.NoError(t, f.st.Deploys().Create(ctx, pending))
	require.Equal(t, 404, f.get("GET", "pm", "/_dropshelf/preview/D-pm-pending", nil).Code)
}

// TestPreviewDoesNotReachPastTheVisibilityCheck is the security claim the cookie has to carry: a
// visitor who may not see the site is refused before the cookie is looked at, whatever cookie they
// hold and whichever of the two preview paths they ask for. The site is restricted and the visitor
// has no grant, which is exactly the state ServeHTTP's CanView refuses.
//
// The page they get is the site root's own refusal, byte for byte, on every one of these paths. That
// is the point rather than which page it happens to be: a deploy id in the address must change
// nothing about the answer, or a visitor could learn from the page which ids this site holds.
func TestPreviewDoesNotReachPastTheVisibilityCheck(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"V"}, 5<<20)
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "V", Email: "v@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	f.publish(t, "priv", map[string]string{"index.html": "live"})
	old := &store.Deploy{ID: "D-priv-old", SiteID: f.site.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.site.ID, old.ID, map[string]string{"index.html": "old"})

	require.NoError(t, f.st.Sites().SetVisibility(ctx, f.site.ID, store.VisibilityPrivate, f.now))
	f.sites.Invalidate("priv")

	// The refusal this visitor gets for the site root, which every preview path below has to match.
	refused := f.get("GET", "priv", "/", nil)
	require.Equal(t, 404, refused.Code)
	require.Contains(t, refused.Body.String(), "This site is not shared with you")

	for _, target := range []string{"/", "/_dropshelf/preview/D-priv-old", "/_dropshelf/preview/off", "/_dropshelf/preview/D-does-not-exist"} {
		rr := f.get("GET", "priv", target, map[string]string{"Cookie": PreviewCookieName(true) + "=D-priv-old"})
		require.Equal(t, 404, rr.Code, "target %s", target)
		require.Equal(t, refused.Body.String(), rr.Body.String(), "target %s: the address tells them nothing", target)
		require.NotContains(t, rr.Body.String(), "old", "target %s: no previewed content", target)
		require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"), "target %s", target)
		require.Nil(t, previewCookie(rr), "target %s: no cookie is set or cleared past the visibility check", target)
	}

	// The owner of the same private site previews it, so the refusal above is about the visitor and
	// not about the site being unreachable.
	f.visitor = asUser{"U"}
	f.rebind(f.blob, 5<<20)
	rr := f.get("GET", "priv", "/_dropshelf/preview/D-priv-old", nil)
	require.Equal(t, 303, rr.Code)
	require.Equal(t, "old", f.get("GET", "priv", "/", map[string]string{"Cookie": PreviewCookieName(true) + "=D-priv-old"}).Body.String())
}

// TestPreviewIsBehindTheAnswersTheRowGivesOnItsOwn pins the other half of where the preview sits.
// A soft-deleted or expired row says everything a visitor is owed without anything else being read,
// and that includes the site's own owner: there is nothing left to preview, so the preview paths are
// not reachable past it and a cookie held over a deletion serves no bytes.
func TestPreviewIsBehindTheAnswersTheRowGivesOnItsOwn(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"U"}, 5<<20)
	f.publish(t, "gone", map[string]string{"index.html": "live"})
	old := &store.Deploy{ID: "D-gone-old", SiteID: f.site.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.site.ID, old.ID, map[string]string{"index.html": "old"})
	hdr := map[string]string{"Cookie": PreviewCookieName(true) + "=" + old.ID}
	require.Equal(t, 303, f.get("GET", "gone", "/_dropshelf/preview/"+old.ID, nil).Code, "previewable while the site lives")

	require.NoError(t, f.st.Sites().SoftDelete(ctx, f.site.ID, "owner", f.now))
	f.sites.Invalidate("gone")

	rr := f.get("GET", "gone", "/_dropshelf/preview/"+old.ID, nil)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "was deleted")
	require.Nil(t, previewCookie(rr), "a deleted site hands out no preview cookie")
	rr = f.get("GET", "gone", "/", hdr)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "was deleted")
	require.NotContains(t, rr.Body.String(), "old")
	require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"))
}

func TestADraftOnANeverPublishedSitePreviewsAndExplainsItself(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"U"}, 5<<20)
	site := &store.Site{ID: "S-draft", Slug: "draft", OwnerID: "U", CreatedAt: f.now, UpdatedAt: f.now}
	require.NoError(t, f.st.Sites().Create(ctx, site))
	fin := f.now
	d := &store.Deploy{ID: "D-draft", SiteID: site.ID, Status: store.DeployReady, Source: "api", CreatedBy: "U", CreatedAt: f.now, FinishedAt: &fin}
	require.NoError(t, f.st.Deploys().Create(ctx, d))
	f.upload(t, site.ID, d.ID, map[string]string{"index.html": "draft"})

	rr := f.get("GET", "draft", "/", nil)
	require.Equal(t, 404, rr.Code, "nothing is published")
	require.Contains(t, rr.Body.String(), "not published yet")

	rr = f.get("GET", "draft", "/_dropshelf/preview/D-draft", nil)
	require.Equal(t, 303, rr.Code)
	ck := previewCookie(rr)
	require.NotNil(t, ck)
	rr = f.get("GET", "draft", "/", map[string]string{"Cookie": ck.Name + "=" + ck.Value})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "draft", rr.Body.String(), "the preview runs before the nothing-serving branch")
	require.Equal(t, "D-draft", rr.Header().Get("X-Dropshelf-Preview"))
	require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"))

	// A stranger gets the draft-only page and never the draft, cookie or no cookie.
	f.visitor = asUser{""}
	f.rebind(f.blob, 5<<20)
	rr = f.get("GET", "draft", "/", map[string]string{"Cookie": ck.Name + "=" + ck.Value})
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "not published yet")
	require.NotEqual(t, "draft", rr.Body.String(), "the page, never the draft's content")
	require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"))
}

// TestUnpublishedIsOnlyForADraft keeps the new page honest: it is the answer for a site whose newest
// deploy is a finished draft, and for nothing else. The three other states a site with no pointer
// can be in each keep the answer they had before this task.
func TestUnpublishedIsOnlyForADraft(t *testing.T) {
	ctx := context.Background()
	newest := func(t *testing.T, slug string, status store.DeployStatus) *fixture {
		t.Helper()
		f := newFixture(t, asUser{"U"}, 5<<20)
		site := &store.Site{ID: "S-" + slug, Slug: slug, OwnerID: "U", CreatedAt: f.now, UpdatedAt: f.now}
		require.NoError(t, f.st.Sites().Create(ctx, site))
		if status != "" {
			fin := f.now
			d := &store.Deploy{ID: "D-" + slug, SiteID: site.ID, Status: status, Source: "api", CreatedBy: "U", CreatedAt: f.now, FinishedAt: &fin}
			if status == store.DeployPending {
				// The store refuses a pending deploy with no lease, since a lease is what the janitor
				// reclaims one by.
				lease := f.now.Add(time.Minute)
				d.FinishedAt, d.LeaseUntil = nil, &lease
			}
			require.NoError(t, f.st.Deploys().Create(ctx, d))
		}
		return f
	}

	rr := newest(t, "draftonly", store.DeployReady).get("GET", "draftonly", "/", nil)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "not published yet")

	// A site with no deploy at all has nothing to explain and keeps the holding page, so the new
	// sentence cannot be handed to a site that is simply empty.
	rr = newest(t, "empty", "").get("GET", "empty", "/", nil)
	require.Equal(t, 503, rr.Code)
	require.NotContains(t, rr.Body.String(), "not published yet")

	rr = newest(t, "broke", store.DeployFailed).get("GET", "broke", "/", nil)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "Nothing was published here")
	require.NotContains(t, rr.Body.String(), "not published yet")

	rr = newest(t, "running", store.DeployPending).get("GET", "running", "/", nil)
	require.Equal(t, 503, rr.Code)
	require.NotContains(t, rr.Body.String(), "not published yet")
}
