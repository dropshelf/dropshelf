package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// socialOf reads the social block of a site representation, failing the test when there is none.
// Every site answer carries one, so a missing block is the defect this reports rather than a panic
// somewhere further down the assertion.
func socialOf(t *testing.T, site map[string]any) map[string]any {
	t.Helper()
	s, ok := site["social"].(map[string]any)
	require.True(t, ok, "the site representation carries no social block: %v", site)
	return s
}

// like and bookmark carry no body. They declare application/json because the CSRF check requires a
// media type on PUT whether or not anything is sent, which is the same rule the dashboard's client
// follows: it sets the header on every non-GET except DELETE, body or no body.
func putJSON(path, user string) call {
	return call{method: "PUT", path: path, user: user, contentType: "application/json"}
}

func TestLikesBookmarksAndComments(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "liked")

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/sites/liked", user: "bob"})
	require.Equal(t, 200, rr.Code)
	social := socialOf(t, out)
	require.Equal(t, float64(0), social["likes"])
	require.Equal(t, float64(0), social["comments"])
	require.Equal(t, false, social["likedByMe"])
	require.Equal(t, false, social["bookmarkedByMe"])

	rr, _ = f.do(t, putJSON("/api/v1/sites/liked/like", "bob"))
	require.Equal(t, 204, rr.Code, rr.Body.String())
	// Twice is one like. The second call also sends {}, which a hand-written client may: the body is
	// not read either way.
	rr, _ = f.do(t, call{method: "PUT", path: "/api/v1/sites/liked/like", user: "bob", body: `{}`})
	require.Equal(t, 204, rr.Code, "idempotent")
	rr, _ = f.do(t, putJSON("/api/v1/sites/liked/bookmark", "bob"))
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, call{method: "PUT", path: "/api/v1/sites/liked/bookmark", user: "bob", body: `{}`})
	require.Equal(t, 204, rr.Code, "idempotent")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites/liked", user: "bob"})
	require.Equal(t, 200, rr.Code)
	social = socialOf(t, out)
	require.Equal(t, float64(1), social["likes"], "liking twice leaves one like")
	require.Equal(t, true, social["likedByMe"])
	require.Equal(t, true, social["bookmarkedByMe"])

	// The same site read by its owner: the like is everyone's and the bookmark is bob's alone.
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites/liked", user: "alice"})
	require.Equal(t, 200, rr.Code)
	social = socialOf(t, out)
	require.Equal(t, float64(1), social["likes"], "the count is everyone's")
	require.Equal(t, false, social["likedByMe"], "alice liked nothing")
	require.Equal(t, false, social["bookmarkedByMe"], "the bookmark is bob's alone")
	// Not even an admin sees another member's bookmark.
	_, out = f.do(t, call{method: "GET", path: "/api/v1/sites/liked", user: "admin"})
	require.Equal(t, false, socialOf(t, out)["bookmarkedByMe"], "an admin does not inherit bob's bookmark either")

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/sites/liked/comments", user: "bob", body: `{"body":"  Nice one.  "}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Equal(t, "Nice one.", out["body"], "trimmed")
	require.Equal(t, "BOB", out["author"].(map[string]any)["id"])
	require.Equal(t, "bob@example.com", out["author"].(map[string]any)["email"])
	require.NotEmpty(t, out["createdAt"])
	commentID := out["id"].(string)
	require.Len(t, commentID, 26, "the id is a ULID, which is what the comment cursor carries")

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/sites/liked/comments", user: "bob", body: `{"body":"   "}`})
	require.Equal(t, 400, rr.Code, "empty after trimming")
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/sites/liked/comments", user: "bob", body: `{"body":"` + strings.Repeat("x", 5000) + `"}`})
	require.Equal(t, 400, rr.Code, "over the cap")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites/liked/comments", user: "alice"})
	require.Equal(t, 200, rr.Code)
	items := out["items"].([]any)
	require.Len(t, items, 1, "the two refused comments were not stored")
	require.Equal(t, "Nice one.", items[0].(map[string]any)["body"], "a comment is visible to everyone who can see the site")
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites/liked", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, float64(1), socialOf(t, out)["comments"])

	// Who may delete: the author, the site's owner, an admin. Nobody else.
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/sites/liked/comments/" + commentID, user: "admin"})
	require.Equal(t, 204, rr.Code, "an admin may")
	_, out = f.do(t, call{method: "GET", path: "/api/v1/sites/liked", user: "alice"})
	require.Equal(t, float64(0), socialOf(t, out)["comments"], "the row is gone, not hidden")

	f.users["carol"] = f.principalLike(t, "bob", "CAROL", "carol@example.com")
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/sites/liked/comments", user: "bob", body: `{"body":"again"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	second := out["id"].(string)
	rr, out = f.do(t, call{method: "DELETE", path: "/api/v1/sites/liked/comments/" + second, user: "carol"})
	require.Equal(t, 403, rr.Code, "a bystander may not")
	require.Equal(t, "Forbidden", out["title"])
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/liked/comments", user: "carol"})
	require.Equal(t, 200, rr.Code, "though she may read it")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/sites/liked/comments/" + second, user: "bob"})
	require.Equal(t, 204, rr.Code, "the author may")

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/sites/liked/comments", user: "bob", body: `{"body":"third"}`})
	require.Equal(t, 201, rr.Code)
	third := out["id"].(string)
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/sites/liked/comments/" + third, user: "alice"})
	require.Equal(t, 204, rr.Code, "the site's owner may")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/sites/liked/comments/" + third, user: "alice"})
	require.Equal(t, 404, rr.Code, "and once is enough")

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/sites/liked/like", user: "bob"})
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/sites/liked/like", user: "bob"})
	require.Equal(t, 204, rr.Code, "removing a like that is not there is still a 204")
	_, out = f.do(t, call{method: "GET", path: "/api/v1/sites/liked", user: "bob"})
	require.Equal(t, float64(0), socialOf(t, out)["likes"])
	require.Equal(t, false, socialOf(t, out)["likedByMe"])
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/sites/liked/bookmark", user: "bob"})
	require.Equal(t, 204, rr.Code)
	_, out = f.do(t, call{method: "GET", path: "/api/v1/sites/liked", user: "bob"})
	require.Equal(t, false, socialOf(t, out)["bookmarkedByMe"])
}

// TestACommentBelongsToItsOwnSite pins the one thing the id in the path could otherwise do: reach
// another site's thread through a site the caller can see.
func TestACommentBelongsToItsOwnSite(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "one")
	f.deploySite(t, "bob", "two")
	_, out := f.do(t, call{method: "POST", path: "/api/v1/sites/one/comments", user: "alice", body: `{"body":"mine"}`})
	id := out["id"].(string)

	// bob owns "two" and so may delete anything on it, but this comment is not on it.
	rr, _ := f.do(t, call{method: "DELETE", path: "/api/v1/sites/two/comments/" + id, user: "bob"})
	require.Equal(t, 404, rr.Code, "an id from another site's thread is an unknown comment")
	_, out = f.do(t, call{method: "GET", path: "/api/v1/sites/one", user: "alice"})
	require.Equal(t, float64(1), socialOf(t, out)["comments"], "and it is still there")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/sites/one/comments/nosuchcomment", user: "alice"})
	require.Equal(t, 404, rr.Code)
}

// TestReactionsOnADeletedSiteAreUnknown covers the deliberate choice about a soft-deleted site: every
// reaction route resolves the site through siteFor, which reads live rows only, so a deleted site is
// as unknown here as it is everywhere else. Without that the store would take the write, since it
// does not refuse a reaction on a soft-deleted row, and the reaper would carry it away later.
func TestReactionsOnADeletedSiteAreUnknown(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "gone")
	rr, _ := f.do(t, call{method: "DELETE", path: "/api/v1/sites/gone", user: "alice"})
	require.Equal(t, 204, rr.Code)

	for _, c := range []call{
		putJSON("/api/v1/sites/gone/like", "bob"),
		putJSON("/api/v1/sites/gone/bookmark", "bob"),
		{method: "DELETE", path: "/api/v1/sites/gone/like", user: "bob"},
		{method: "GET", path: "/api/v1/sites/gone/comments", user: "bob"},
		{method: "POST", path: "/api/v1/sites/gone/comments", user: "bob", body: `{"body":"hi"}`},
	} {
		rr, _ := f.do(t, c)
		require.Equal(t, 404, rr.Code, "%s %s", c.method, c.path)
	}
}

// TestLikedByMeAndBookmarkedByMeAreAboutTheAskingMember is the viewer test. Two members react to
// different sites, so a handler that answered with the wrong viewer, the site's owner or whoever was
// asked about last, would put the flags on the wrong site rather than on none.
func TestLikedByMeAndBookmarkedByMeAreAboutTheAskingMember(t *testing.T) {
	f := newFixture(t)
	for _, s := range []string{"s1", "s2"} {
		f.deploySite(t, "alice", s)
	}
	rr, _ := f.do(t, putJSON("/api/v1/sites/s1/like", "bob"))
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, putJSON("/api/v1/sites/s1/bookmark", "bob"))
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, putJSON("/api/v1/sites/s2/like", "carol"))
	require.Equal(t, 401, rr.Code, "carol does not exist yet")
	f.users["carol"] = f.principalLike(t, "bob", "CAROL", "carol@example.com")
	rr, _ = f.do(t, putJSON("/api/v1/sites/s2/like", "carol"))
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, putJSON("/api/v1/sites/s2/bookmark", "carol"))
	require.Equal(t, 204, rr.Code)

	want := map[string]map[string][2]bool{
		// user -> slug -> {likedByMe, bookmarkedByMe}
		"bob":   {"s1": {true, true}, "s2": {false, false}},
		"carol": {"s1": {false, false}, "s2": {true, true}},
		"alice": {"s1": {false, false}, "s2": {false, false}},
	}
	for user, slugs := range want {
		for slug, flags := range slugs {
			_, out := f.do(t, call{method: "GET", path: "/api/v1/sites/" + slug, user: user})
			social := socialOf(t, out)
			require.Equal(t, float64(1), social["likes"], "%s reading %s: the count is everyone's", user, slug)
			require.Equal(t, flags[0], social["likedByMe"], "%s reading %s: likedByMe", user, slug)
			require.Equal(t, flags[1], social["bookmarkedByMe"], "%s reading %s: bookmarkedByMe", user, slug)
		}
	}

	// And the private half in the listing: each of them lists only their own bookmark.
	for user, slug := range map[string]string{"bob": "s1", "carol": "s2"} {
		_, out := f.do(t, call{method: "GET", path: "/api/v1/me/bookmarks", user: user})
		items := out["items"].([]any)
		require.Len(t, items, 1, "%s bookmarked one site", user)
		require.Equal(t, slug, items[0].(map[string]any)["slug"], "%s sees their own bookmark and nobody else's", user)
	}
	_, out := f.do(t, call{method: "GET", path: "/api/v1/me/bookmarks", user: "alice"})
	require.Empty(t, out["items"], "the owner of both sites bookmarked neither")
	_, out = f.do(t, call{method: "GET", path: "/api/v1/me/bookmarks", user: "admin"})
	require.Empty(t, out["items"], "and an admin inherits nobody's bookmarks")
}

// countingSocial counts the Summaries calls a request makes, so the batched fill can be shown to be
// one query for a page rather than one per site.
type countingSocial struct {
	store.SocialRepo
	calls *int
	ids   *[]int
}

func (c countingSocial) Summaries(ctx context.Context, siteIDs []string, viewerID string) (map[string]store.SocialSummary, error) {
	*c.calls++
	*c.ids = append(*c.ids, len(siteIDs))
	return c.SocialRepo.Summaries(ctx, siteIDs, viewerID)
}

type countingSocialStore struct {
	store.Store
	calls *int
	ids   *[]int
}

func (s countingSocialStore) Social() store.SocialRepo {
	return countingSocial{SocialRepo: s.Store.Social(), calls: s.calls, ids: s.ids}
}

// TestAPageOfSitesIsFilledFromOneQuery pins both halves of the batched fill: one query for the page,
// and each count on the site it belongs to. The counts differ per site on purpose, so a fill that
// attributed the first row's summary to every site, or reversed the order, cannot pass.
func TestAPageOfSitesIsFilledFromOneQuery(t *testing.T) {
	f := newFixture(t)
	for _, s := range []string{"p1", "p2", "p3"} {
		f.deploySite(t, "alice", s)
	}
	// p1: two likes and one comment. p2: one like, no comments. p3: nothing.
	for _, user := range []string{"bob", "admin"} {
		rr, _ := f.do(t, putJSON("/api/v1/sites/p1/like", user))
		require.Equal(t, 204, rr.Code)
	}
	rr, _ := f.do(t, putJSON("/api/v1/sites/p2/like", "bob"))
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/sites/p1/comments", user: "bob", body: `{"body":"one"}`})
	require.Equal(t, 201, rr.Code)
	rr, _ = f.do(t, putJSON("/api/v1/sites/p3/bookmark", "alice"))
	require.Equal(t, 204, rr.Code)

	calls, sizes := 0, []int{}
	deps := f.deps
	deps.Store = countingSocialStore{Store: f.st, calls: &calls, ids: &sizes}
	f.h = New(deps)

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/sites", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	items := out["items"].([]any)
	require.Len(t, items, 3)
	require.Equal(t, 1, calls, "a page of sites reads its summaries once, not once per site")
	require.Equal(t, []int{3}, sizes, "and it asks about the whole page")

	got := map[string][3]any{}
	for _, it := range items {
		site := it.(map[string]any)
		social := socialOf(t, site)
		got[site["slug"].(string)] = [3]any{social["likes"], social["comments"], social["bookmarkedByMe"]}
	}
	require.Equal(t, map[string][3]any{
		"p1": {float64(2), float64(1), false},
		"p2": {float64(1), float64(0), false},
		"p3": {float64(0), float64(0), true},
	}, got, "every count is on the site it belongs to")
}

// TestEverySiteRepresentationCarriesTheViewersBlock walks every answer that renders a site. The
// reactions are split so the two flags disagree between the two members: alice liked her own site and
// bob bookmarked it, so an answer built for the wrong viewer is wrong in a way a zeroed block is not.
func TestEverySiteRepresentationCarriesTheViewersBlock(t *testing.T) {
	f := newFixture(t)
	first := f.deploySite(t, "alice", "every")
	rr, _ := f.do(t, putJSON("/api/v1/sites/every/like", "alice"))
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, putJSON("/api/v1/sites/every/bookmark", "bob"))
	require.Equal(t, 204, rr.Code)

	// alice liked it and bookmarked nothing; bob the reverse. The like count is everyone's.
	asAlice := func(t *testing.T, where string, site map[string]any) {
		t.Helper()
		s := socialOf(t, site)
		require.Equal(t, float64(1), s["likes"], where)
		require.Equal(t, true, s["likedByMe"], where+": alice liked it")
		require.Equal(t, false, s["bookmarkedByMe"], where+": the bookmark is bob's")
	}
	asBob := func(t *testing.T, where string, site map[string]any) {
		t.Helper()
		s := socialOf(t, site)
		require.Equal(t, float64(1), s["likes"], where)
		require.Equal(t, false, s["likedByMe"], where+": the like is alice's")
		require.Equal(t, true, s["bookmarkedByMe"], where+": bob bookmarked it")
	}
	// The admin reacted to nothing, so both flags are false in an answer built for them. That is what
	// makes the three management routes below discriminating: they can only be driven by someone who
	// may manage the site, and if the builder took the site's owner as the viewer rather than the
	// caller, an owner-only exercise of them would pass while this one fails on likedByMe.
	asAdmin := func(t *testing.T, where string, site map[string]any) {
		t.Helper()
		s := socialOf(t, site)
		require.Equal(t, float64(1), s["likes"], where)
		require.Equal(t, false, s["likedByMe"], where+": the like is alice's, not the admin's")
		require.Equal(t, false, s["bookmarkedByMe"], where+": the bookmark is bob's, not the admin's")
	}

	_, out := f.do(t, call{method: "GET", path: "/api/v1/sites/every", user: "alice"})
	asAlice(t, "getSite", out)
	_, out = f.do(t, call{method: "GET", path: "/api/v1/sites/every", user: "bob"})
	asBob(t, "getSite", out)

	// getDeploy renders the site under the deploy, which is the second way to read one.
	_, out = f.do(t, call{method: "GET", path: "/api/v1/deploys/" + first, user: "bob"})
	asBob(t, "getDeploy", out["site"].(map[string]any))
	_, out = f.do(t, call{method: "GET", path: "/api/v1/deploys/" + first, user: "alice"})
	asAlice(t, "getDeploy", out["site"].(map[string]any))

	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/sites/every", user: "alice", body: `{"retention":"pinned"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	asAlice(t, "patchSite", out)

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/sites/every/deploys", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "v2"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	asAlice(t, "redeploy", out["site"].(map[string]any))
	f.svc.Wait()

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/sites/every/deploys/" + first + "/publish", user: "alice",
		contentType: "application/json"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	asAlice(t, "publishVersion", out)

	// The same three routes driven by a manager who is not the owner and who reacted to nothing.
	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/sites/every", user: "admin", body: `{"retention":"7d"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	asAdmin(t, "patchSite as an admin", out)

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/sites/every/deploys", user: "admin",
		body: zipOf(t, map[string]string{"index.html": "v3"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	asAdmin(t, "redeploy as an admin", out["site"].(map[string]any))
	f.svc.Wait()

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/sites/every/deploys/" + first + "/publish", user: "admin",
		contentType: "application/json"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	asAdmin(t, "publishVersion as an admin", out)

	_, out = f.do(t, call{method: "GET", path: "/api/v1/sites", user: "alice"})
	asAlice(t, "listSites", out["items"].([]any)[0].(map[string]any))
	_, out = f.do(t, call{method: "GET", path: "/api/v1/me/bookmarks", user: "bob"})
	asBob(t, "myBookmarks", out["items"].([]any)[0].(map[string]any))

	// A brand new site has nothing on it yet, so all createSite can show is that the block is there.
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/sites?slug=fresh", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	require.Equal(t, float64(0), socialOf(t, out["site"].(map[string]any))["likes"], "createSite")
	f.svc.Wait()
}

func TestBookmarksListAndVisibility(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "m1")
	f.deploySite(t, "alice", "m2")
	for _, s := range []string{"m1", "m2"} {
		rr, _ := f.do(t, putJSON("/api/v1/sites/"+s+"/bookmark", "bob"))
		require.Equal(t, 204, rr.Code)
	}
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/me/bookmarks", user: "bob"})
	require.Equal(t, 200, rr.Code)
	items := out["items"].([]any)
	require.Len(t, items, 2)
	require.Equal(t, "m2", items[0].(map[string]any)["slug"], "newest bookmark first")
	require.Equal(t, true, socialOf(t, items[0].(map[string]any))["bookmarkedByMe"])
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/me/bookmarks", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Empty(t, out["items"], "bookmarks are private, the sites' own owner included")

	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/m2", user: "alice", body: `{"visibility":"private"}`})
	require.Equal(t, 200, rr.Code)
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/me/bookmarks", user: "bob"})
	require.Equal(t, 200, rr.Code)
	items = out["items"].([]any)
	require.Len(t, items, 1, "a bookmark on a site bob may no longer see is not listed")
	require.Equal(t, "m1", items[0].(map[string]any)["slug"])
	rr, _ = f.do(t, putJSON("/api/v1/sites/m2/like", "bob"))
	require.Equal(t, 404, rr.Code, "nor can it be liked")
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/m2/comments", user: "bob"})
	require.Equal(t, 404, rr.Code)

	// The list pages of sites carry the block too, from one query per page.
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites", user: "alice"})
	require.Equal(t, 200, rr.Code)
	for _, it := range out["items"].([]any) {
		require.Contains(t, it.(map[string]any), "social")
	}

	// Paging is the site listing's own, so a bad cursor is a 400 and a bad limit never reaches it.
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/me/bookmarks?cursor=garbage!", user: "bob"})
	require.Equal(t, 400, rr.Code)
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/me/bookmarks?limit=0", user: "bob"})
	require.Equal(t, 400, rr.Code)
	require.Equal(t, "Invalid limit", out["title"])
}

// TestCommentPagingRoundTrips is also the check on the comment id: the cursor carries it and the
// store's decoder refuses an id that is not 26 characters, so an id of any other shape would page
// once and then reject the cursor it had just issued.
func TestCommentPagingRoundTrips(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "talk")
	for _, body := range []string{"one", "two", "three"} {
		rr, _ := f.do(t, call{method: "POST", path: "/api/v1/sites/talk/comments", user: "bob", body: `{"body":"` + body + `"}`})
		require.Equal(t, 201, rr.Code)
	}
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/sites/talk/comments?limit=2", user: "alice"})
	require.Equal(t, 200, rr.Code)
	items := out["items"].([]any)
	require.Len(t, items, 2)
	require.Equal(t, "one", items[0].(map[string]any)["body"], "oldest first")
	require.Equal(t, "two", items[1].(map[string]any)["body"])
	cursor, ok := out["nextCursor"].(string)
	require.True(t, ok, "a full page carries a cursor: %v", out)

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites/talk/comments?limit=2&cursor=" + cursor, user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	items = out["items"].([]any)
	require.Len(t, items, 1)
	require.Equal(t, "three", items[0].(map[string]any)["body"])
	require.Nil(t, out["nextCursor"])

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites/talk/comments?limit=201", user: "alice"})
	require.Equal(t, 400, rr.Code)
	require.Equal(t, "Invalid limit", out["title"])
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/talk/comments?cursor=garbage!", user: "alice"})
	require.Equal(t, 400, rr.Code)
}

// TestTheCommentCapCountsBytes pins the cap at its boundary and pins what it counts. The value is the
// configured one, not a constant in the handler: the second half of the test moves it.
func TestTheCommentCapCountsBytes(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "cap")
	post := func(body string) int {
		rr, _ := f.do(t, call{method: "POST", path: "/api/v1/sites/cap/comments", user: "bob",
			body: `{"body":"` + body + `"}`})
		return rr.Code
	}
	require.Equal(t, 4096, f.deps.MaxCommentBytes, "the premise of the boundary below")
	require.Equal(t, 201, post(strings.Repeat("x", 4096)), "exactly the cap is accepted")
	require.Equal(t, 400, post(strings.Repeat("x", 4097)), "one byte over is not")

	// Two bytes per character: 2048 of them are 4096 bytes and fit, 2049 are 4098 bytes and do not,
	// though 2049 characters is far under the number the cap names. A cap counting characters would
	// accept the second.
	twoByte := "é"
	require.Len(t, twoByte, 2, "the premise: this character is two bytes")
	require.Equal(t, 201, post(strings.Repeat(twoByte, 2048)))
	require.Equal(t, 400, post(strings.Repeat(twoByte, 2049)), "the cap is bytes, not characters")

	// The handler reads the configured cap rather than a constant of its own.
	deps := f.deps
	deps.MaxCommentBytes = 10
	f.h = New(deps)
	require.Equal(t, 201, post(strings.Repeat("x", 10)))
	require.Equal(t, 400, post(strings.Repeat("x", 11)))
}

// escapedJSON renders s the way a client that escapes everything outside ASCII does, which is what
// Python's json.dumps produces by default: every non-ASCII rune as a six-character \uXXXX escape. It
// is written here rather than taken from encoding/json because Go's encoder deliberately does not
// escape those runes, so a body built with it would never reach the case this test is about.
func escapedJSON(s string) string {
	var b strings.Builder
	b.WriteString(`{"body":"`)
	for _, r := range s {
		if r < 0x80 {
			b.WriteRune(r)
			continue
		}
		for _, u := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&b, `\u%04x`, u)
		}
	}
	b.WriteString(`"}`)
	return b.String()
}

// TestTheCapCountsTheTextAndNotTheJSONThatCarriesIt is the reviewer's case. A client that escapes
// non-ASCII sends six wire bytes for each of the two or three bytes such a character decodes to, so a
// reader bounded by the cap itself cuts a legitimate body off mid-string and the client is told its
// JSON is malformed. The cap counts the text, so the reader may not be what enforces it.
func TestTheCapCountsTheTextAndNotTheJSONThatCarriesIt(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "escaped")
	post := func(body string) (*httptest.ResponseRecorder, map[string]any) {
		return f.do(t, call{method: "POST", path: "/api/v1/sites/escaped/comments", user: "bob",
			body: body, contentType: "application/json"})
	}

	// 1365 three-byte characters are 4095 bytes of text, one under the cap, and 8190 bytes on the
	// wire once escaped.
	under := strings.Repeat("価", 1365)
	require.Len(t, under, 4095, "the premise: just under the cap as text")
	wire := escapedJSON(under)
	require.Greater(t, len(wire), 2*f.deps.MaxCommentBytes, "the premise: and well over it on the wire")
	rr, out := post(wire)
	require.Equal(t, 201, rr.Code, "an escaped body under the cap is accepted: %s", rr.Body.String())
	require.Equal(t, under, out["body"], "and is stored intact, not truncated")

	// Read it back, so "intact" is what the store holds and not only what the answer echoed.
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites/escaped/comments", user: "alice"})
	require.Equal(t, 200, rr.Code)
	items := out["items"].([]any)
	require.Len(t, items, 1)
	require.Equal(t, under, items[0].(map[string]any)["body"])

	// Just over the cap: refused for its size, which is the answer a client can act on, and not as a
	// parse failure, which would tell it to fix JSON that was never wrong.
	over := strings.Repeat("価", 1366)
	require.Len(t, over, 4098)
	rr, out = post(escapedJSON(over))
	require.Equal(t, 400, rr.Code)
	require.Equal(t, "Invalid comment", out["title"], "the size rule answered, not the parser")
	require.Contains(t, out["detail"], "4096 bytes")

	// The same text unescaped is the same decision either way, so the two encodings of one comment
	// cannot disagree.
	rr, _ = post(`{"body":"` + under + `"}`)
	require.Equal(t, 201, rr.Code, rr.Body.String())
	rr, out = post(`{"body":"` + over + `"}`)
	require.Equal(t, 400, rr.Code)
	require.Equal(t, "Invalid comment", out["title"])
}

// TestControlCharactersAreRefused covers the 500 a member could otherwise trigger at will: Postgres
// refuses NUL in a text column, so a body carrying one would leave addComment as a store failure
// rather than as the 400 every other bad body gets. A newline, a carriage return and a tab are
// allowed, because a comment is multi-line text.
func TestControlCharactersAreRefused(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "ctrl")
	post := func(body string) (*httptest.ResponseRecorder, map[string]any) {
		return f.do(t, call{method: "POST", path: "/api/v1/sites/ctrl/comments", user: "bob",
			body: `{"body":"` + body + `"}`, contentType: "application/json"})
	}
	for _, bad := range []string{`\u0000`, `a\u0000b`, `\u0007`, `bell \u0007 here`, `\u001b[31m`, `del \u007f`} {
		rr, out := post(bad)
		require.Equal(t, 400, rr.Code, "body %q must be refused, not stored or answered with a 500", bad)
		require.Equal(t, "Invalid comment", out["title"], bad)
		require.Contains(t, out["detail"], "control characters", bad)
	}

	rr, out := post(`line one\nline two\ttabbed\r\nand a CRLF`)
	require.Equal(t, 201, rr.Code, "a newline, a tab and a carriage return belong in a comment: %s", rr.Body.String())
	require.Equal(t, "line one\nline two\ttabbed\r\nand a CRLF", out["body"], "and are stored as written")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites/ctrl/comments", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Len(t, out["items"].([]any), 1, "none of the refused bodies was stored")
}

// TestASocialOutageIsLogged pins the one degradation nothing else would show. A summary that cannot
// be read renders a site exactly like a site nobody has reacted to, so the answer itself cannot say
// anything went wrong and the log is the only place it can.
func TestASocialOutageIsLogged(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "quiet")
	rr, _ := f.do(t, putJSON("/api/v1/sites/quiet/like", "bob"))
	require.Equal(t, 204, rr.Code)

	var logged bytes.Buffer
	deps := f.deps
	deps.Store = brokenSummaryStore{Store: f.st}
	deps.Log = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelError}))
	f.h = New(deps)

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/sites/quiet", user: "bob"})
	require.Equal(t, 200, rr.Code, "the site is still the answer to the question that was asked")
	require.Equal(t, float64(0), socialOf(t, out)["likes"], "and the block degrades to zeroes")
	require.Contains(t, logged.String(), "social summaries could not be read")
	require.Contains(t, logged.String(), "tables are gone", "the store's own error reaches the log")
}

// brokenSummaryStore stands in for an instance whose social tables cannot be read. Every other call
// passes through.
type brokenSummaryStore struct{ store.Store }

func (s brokenSummaryStore) Social() store.SocialRepo { return brokenSummaries{s.Store.Social()} }

type brokenSummaries struct{ store.SocialRepo }

func (brokenSummaries) Summaries(context.Context, []string, string) (map[string]store.SocialSummary, error) {
	return nil, errors.New("sqlite: SELECT: the tables are gone")
}

// TestTheInstanceReportsTheCommentCap is the other end of the same value: the dashboard renders its
// counter from what the endpoint says, so it has to be what addComment enforces.
func TestTheInstanceReportsTheCommentCap(t *testing.T) {
	f := newFixture(t)
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/instance", user: "alice"})
	require.Equal(t, 200, rr.Code)
	social, ok := out["social"].(map[string]any)
	require.True(t, ok, "the instance carries a social block: %v", out)
	require.Equal(t, float64(f.deps.MaxCommentBytes), social["maxCommentBytes"])
}
