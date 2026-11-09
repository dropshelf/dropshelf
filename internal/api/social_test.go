package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// socialOf reads the social block of a drop representation, failing the test when there is none.
// Every drop answer carries one, so a missing block is the defect this reports rather than a panic
// somewhere further down the assertion.
func socialOf(t *testing.T, drop map[string]any) map[string]any {
	t.Helper()
	s, ok := drop["social"].(map[string]any)
	require.True(t, ok, "the drop representation carries no social block: %v", drop)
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
	f.deployDrop(t, "alice", "liked")

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops/liked", user: "bob"})
	require.Equal(t, 200, rr.Code)
	social := socialOf(t, out)
	require.Equal(t, float64(0), social["likes"])
	require.Equal(t, float64(0), social["comments"])
	require.Equal(t, false, social["likedByMe"])
	require.Equal(t, false, social["bookmarkedByMe"])

	rr, _ = f.do(t, putJSON("/api/v1/drops/liked/like", "bob"))
	require.Equal(t, 204, rr.Code, rr.Body.String())
	// Twice is one like. The second call also sends {}, which a hand-written client may: the body is
	// not read either way.
	rr, _ = f.do(t, call{method: "PUT", path: "/api/v1/drops/liked/like", user: "bob", body: `{}`})
	require.Equal(t, 204, rr.Code, "idempotent")
	rr, _ = f.do(t, putJSON("/api/v1/drops/liked/bookmark", "bob"))
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, call{method: "PUT", path: "/api/v1/drops/liked/bookmark", user: "bob", body: `{}`})
	require.Equal(t, 204, rr.Code, "idempotent")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/liked", user: "bob"})
	require.Equal(t, 200, rr.Code)
	social = socialOf(t, out)
	require.Equal(t, float64(1), social["likes"], "liking twice leaves one like")
	require.Equal(t, true, social["likedByMe"])
	require.Equal(t, true, social["bookmarkedByMe"])

	// The same drop read by its owner: the like is everyone's and the bookmark is bob's alone.
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/liked", user: "alice"})
	require.Equal(t, 200, rr.Code)
	social = socialOf(t, out)
	require.Equal(t, float64(1), social["likes"], "the count is everyone's")
	require.Equal(t, false, social["likedByMe"], "alice liked nothing")
	require.Equal(t, false, social["bookmarkedByMe"], "the bookmark is bob's alone")
	// Not even an admin sees another member's bookmark.
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/liked", user: "admin"})
	require.Equal(t, false, socialOf(t, out)["bookmarkedByMe"], "an admin does not inherit bob's bookmark either")

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/liked/comments", user: "bob", body: `{"body":"  Nice one.  "}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Equal(t, "Nice one.", out["body"], "trimmed")
	require.Equal(t, "BOB", out["author"].(map[string]any)["id"])
	require.Equal(t, "bob@example.com", out["author"].(map[string]any)["email"])
	require.NotEmpty(t, out["createdAt"])
	commentID := out["id"].(string)
	require.Len(t, commentID, 26, "the id is a ULID, which is what the comment cursor carries")

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/liked/comments", user: "bob", body: `{"body":"   "}`})
	require.Equal(t, 400, rr.Code, "empty after trimming")
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/liked/comments", user: "bob", body: `{"body":"` + strings.Repeat("x", 5000) + `"}`})
	require.Equal(t, 400, rr.Code, "over the cap")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/liked/comments", user: "alice"})
	require.Equal(t, 200, rr.Code)
	items := out["items"].([]any)
	require.Len(t, items, 1, "the two refused comments were not stored")
	require.Equal(t, "Nice one.", items[0].(map[string]any)["body"], "a comment is visible to everyone who can see the drop")
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/liked", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, float64(1), socialOf(t, out)["comments"])

	// Who may delete: the author and an admin. Nobody else, the drop's owner included.
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/liked/comments/" + commentID, user: "admin"})
	require.Equal(t, 204, rr.Code, "an admin may")
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/liked", user: "alice"})
	require.Equal(t, float64(0), socialOf(t, out)["comments"], "the row is gone, not hidden")

	f.users["carol"] = f.principalLike(t, "bob", "CAROL", "carol@example.com")
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/liked/comments", user: "bob", body: `{"body":"again"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	second := out["id"].(string)
	rr, out = f.do(t, call{method: "DELETE", path: "/api/v1/drops/liked/comments/" + second, user: "carol"})
	require.Equal(t, 403, rr.Code, "a bystander may not")
	require.Equal(t, "Forbidden", out["title"])
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/liked/comments", user: "carol"})
	require.Equal(t, 200, rr.Code, "though she may read it")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/liked/comments/" + second, user: "bob"})
	require.Equal(t, 204, rr.Code, "the author may")

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/liked/comments", user: "bob", body: `{"body":"third"}`})
	require.Equal(t, 201, rr.Code)
	third := out["id"].(string)
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/liked/comments/" + third, user: "alice"})
	require.Equal(t, 403, rr.Code, "the drop's owner may not delete someone else's comment")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/liked/comments/" + third, user: "bob"})
	require.Equal(t, 204, rr.Code, "its author may")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/liked/comments/" + third, user: "bob"})
	require.Equal(t, 404, rr.Code, "and once is enough")

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/liked/like", user: "bob"})
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/liked/like", user: "bob"})
	require.Equal(t, 204, rr.Code, "removing a like that is not there is still a 204")
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/liked", user: "bob"})
	require.Equal(t, float64(0), socialOf(t, out)["likes"])
	require.Equal(t, false, socialOf(t, out)["likedByMe"])
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/liked/bookmark", user: "bob"})
	require.Equal(t, 204, rr.Code)
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/liked", user: "bob"})
	require.Equal(t, false, socialOf(t, out)["bookmarkedByMe"])
}

// TestACommentBelongsToItsOwnDrop pins the one thing the id in the path could otherwise do: reach
// another drop's thread through a drop the caller can see.
func TestACommentBelongsToItsOwnDrop(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "one")
	f.deployDrop(t, "bob", "two")
	_, out := f.do(t, call{method: "POST", path: "/api/v1/drops/one/comments", user: "alice", body: `{"body":"mine"}`})
	id := out["id"].(string)

	// bob owns "two", but this comment is not on it.
	rr, _ := f.do(t, call{method: "DELETE", path: "/api/v1/drops/two/comments/" + id, user: "bob"})
	require.Equal(t, 404, rr.Code, "an id from another drop's thread is an unknown comment")
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/one", user: "alice"})
	require.Equal(t, float64(1), socialOf(t, out)["comments"], "and it is still there")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/one/comments/nosuchcomment", user: "alice"})
	require.Equal(t, 404, rr.Code)
}

// TestReactionsOnADeletedDropAreUnknown covers the deliberate choice about a soft-deleted drop: every
// reaction route resolves the drop through dropFor, which reads live rows only, so a deleted drop is
// as unknown here as it is everywhere else. Without that the store would take the write, since it
// does not refuse a reaction on a soft-deleted row, and the reaper would carry it away later.
func TestReactionsOnADeletedDropAreUnknown(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "gone")
	rr, _ := f.do(t, call{method: "DELETE", path: "/api/v1/drops/gone", user: "alice"})
	require.Equal(t, 204, rr.Code)

	for _, c := range []call{
		putJSON("/api/v1/drops/gone/like", "bob"),
		putJSON("/api/v1/drops/gone/bookmark", "bob"),
		{method: "DELETE", path: "/api/v1/drops/gone/like", user: "bob"},
		{method: "GET", path: "/api/v1/drops/gone/comments", user: "bob"},
		{method: "POST", path: "/api/v1/drops/gone/comments", user: "bob", body: `{"body":"hi"}`},
	} {
		rr, _ := f.do(t, c)
		require.Equal(t, 404, rr.Code, "%s %s", c.method, c.path)
	}
}

// TestLikedByMeAndBookmarkedByMeAreAboutTheAskingMember is the viewer test. Two members react to
// different drops, so a handler that answered with the wrong viewer, the drop's owner or whoever was
// asked about last, would put the flags on the wrong drop rather than on none.
func TestLikedByMeAndBookmarkedByMeAreAboutTheAskingMember(t *testing.T) {
	f := newFixture(t)
	for _, s := range []string{"s1", "s2"} {
		f.deployDrop(t, "alice", s)
	}
	rr, _ := f.do(t, putJSON("/api/v1/drops/s1/like", "bob"))
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, putJSON("/api/v1/drops/s1/bookmark", "bob"))
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, putJSON("/api/v1/drops/s2/like", "carol"))
	require.Equal(t, 401, rr.Code, "carol does not exist yet")
	f.users["carol"] = f.principalLike(t, "bob", "CAROL", "carol@example.com")
	rr, _ = f.do(t, putJSON("/api/v1/drops/s2/like", "carol"))
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, putJSON("/api/v1/drops/s2/bookmark", "carol"))
	require.Equal(t, 204, rr.Code)

	want := map[string]map[string][2]bool{
		// user -> slug -> {likedByMe, bookmarkedByMe}
		"bob":   {"s1": {true, true}, "s2": {false, false}},
		"carol": {"s1": {false, false}, "s2": {true, true}},
		"alice": {"s1": {false, false}, "s2": {false, false}},
	}
	for user, slugs := range want {
		for slug, flags := range slugs {
			_, out := f.do(t, call{method: "GET", path: "/api/v1/drops/" + slug, user: user})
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
		require.Len(t, items, 1, "%s bookmarked one drop", user)
		require.Equal(t, slug, items[0].(map[string]any)["slug"], "%s sees their own bookmark and nobody else's", user)
	}
	_, out := f.do(t, call{method: "GET", path: "/api/v1/me/bookmarks", user: "alice"})
	require.Empty(t, out["items"], "the owner of both drops bookmarked neither")
	_, out = f.do(t, call{method: "GET", path: "/api/v1/me/bookmarks", user: "admin"})
	require.Empty(t, out["items"], "and an admin inherits nobody's bookmarks")
}

// countingSocial counts the Summaries calls a request makes, so the batched fill can be shown to be
// one query for a page rather than one per drop.
type countingSocial struct {
	store.SocialRepo
	calls *int
	ids   *[]int
}

func (c countingSocial) Summaries(ctx context.Context, dropIDs []string, viewerID string) (map[string]store.SocialSummary, error) {
	*c.calls++
	*c.ids = append(*c.ids, len(dropIDs))
	return c.SocialRepo.Summaries(ctx, dropIDs, viewerID)
}

type countingSocialStore struct {
	store.Store
	calls *int
	ids   *[]int
}

func (s countingSocialStore) Social() store.SocialRepo {
	return countingSocial{SocialRepo: s.Store.Social(), calls: s.calls, ids: s.ids}
}

// TestAPageOfDropsIsFilledFromOneQuery pins both halves of the batched fill: one query for the page,
// and each count on the drop it belongs to. The counts differ per drop on purpose, so a fill that
// attributed the first row's summary to every drop, or reversed the order, cannot pass.
func TestAPageOfDropsIsFilledFromOneQuery(t *testing.T) {
	f := newFixture(t)
	for _, s := range []string{"p1", "p2", "p3"} {
		f.deployDrop(t, "alice", s)
	}
	// p1: two likes and one comment. p2: one like, no comments. p3: nothing.
	for _, user := range []string{"bob", "admin"} {
		rr, _ := f.do(t, putJSON("/api/v1/drops/p1/like", user))
		require.Equal(t, 204, rr.Code)
	}
	rr, _ := f.do(t, putJSON("/api/v1/drops/p2/like", "bob"))
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/p1/comments", user: "bob", body: `{"body":"one"}`})
	require.Equal(t, 201, rr.Code)
	rr, _ = f.do(t, putJSON("/api/v1/drops/p3/bookmark", "alice"))
	require.Equal(t, 204, rr.Code)

	calls, sizes := 0, []int{}
	deps := f.deps
	deps.Store = countingSocialStore{Store: f.st, calls: &calls, ids: &sizes}
	f.h = New(deps)

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	items := out["items"].([]any)
	require.Len(t, items, 3)
	require.Equal(t, 1, calls, "a page of drops reads its summaries once, not once per drop")
	require.Equal(t, []int{3}, sizes, "and it asks about the whole page")

	got := map[string][3]any{}
	for _, it := range items {
		drop := it.(map[string]any)
		social := socialOf(t, drop)
		got[drop["slug"].(string)] = [3]any{social["likes"], social["comments"], social["bookmarkedByMe"]}
	}
	require.Equal(t, map[string][3]any{
		"p1": {float64(2), float64(1), false},
		"p2": {float64(1), float64(0), false},
		"p3": {float64(0), float64(0), true},
	}, got, "every count is on the drop it belongs to")
}

// TestEveryDropRepresentationCarriesTheViewersBlock walks every answer that renders a drop. The
// reactions are split so the two flags disagree between the two members: alice liked her own drop and
// bob bookmarked it, so an answer built for the wrong viewer is wrong in a way a zeroed block is not.
func TestEveryDropRepresentationCarriesTheViewersBlock(t *testing.T) {
	f := newFixture(t)
	first := f.deployDrop(t, "alice", "every")
	rr, _ := f.do(t, putJSON("/api/v1/drops/every/like", "alice"))
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, putJSON("/api/v1/drops/every/bookmark", "bob"))
	require.Equal(t, 204, rr.Code)

	// alice liked it and bookmarked nothing; bob the reverse. The like count is everyone's.
	asAlice := func(t *testing.T, where string, drop map[string]any) {
		t.Helper()
		s := socialOf(t, drop)
		require.Equal(t, float64(1), s["likes"], where)
		require.Equal(t, true, s["likedByMe"], where+": alice liked it")
		require.Equal(t, false, s["bookmarkedByMe"], where+": the bookmark is bob's")
	}
	asBob := func(t *testing.T, where string, drop map[string]any) {
		t.Helper()
		s := socialOf(t, drop)
		require.Equal(t, float64(1), s["likes"], where)
		require.Equal(t, false, s["likedByMe"], where+": the like is alice's")
		require.Equal(t, true, s["bookmarkedByMe"], where+": bob bookmarked it")
	}
	// The admin reacted to nothing, so both flags are false in an answer built for them. That is what
	// makes the three management routes below discriminating: they can only be driven by someone who
	// may manage the drop, and if the builder took the drop's owner as the viewer rather than the
	// caller, an owner-only exercise of them would pass while this one fails on likedByMe.
	asAdmin := func(t *testing.T, where string, drop map[string]any) {
		t.Helper()
		s := socialOf(t, drop)
		require.Equal(t, float64(1), s["likes"], where)
		require.Equal(t, false, s["likedByMe"], where+": the like is alice's, not the admin's")
		require.Equal(t, false, s["bookmarkedByMe"], where+": the bookmark is bob's, not the admin's")
	}

	_, out := f.do(t, call{method: "GET", path: "/api/v1/drops/every", user: "alice"})
	asAlice(t, "getDrop", out)
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/every", user: "bob"})
	asBob(t, "getDrop", out)

	// getDeploy renders the drop under the deploy, which is the second way to read one.
	_, out = f.do(t, call{method: "GET", path: "/api/v1/deploys/" + first, user: "bob"})
	asBob(t, "getDeploy", out["drop"].(map[string]any))
	_, out = f.do(t, call{method: "GET", path: "/api/v1/deploys/" + first, user: "alice"})
	asAlice(t, "getDeploy", out["drop"].(map[string]any))

	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/drops/every", user: "alice", body: `{"retention":"forever"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	asAlice(t, "patchDrop", out)

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/every/deploys", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "v2"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	asAlice(t, "redeploy", out["drop"].(map[string]any))
	f.svc.Wait()

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/every/deploys/" + first + "/publish", user: "alice",
		contentType: "application/json"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	asAlice(t, "publishVersion", out)

	// The same three routes driven by a manager who is not the owner and who reacted to nothing.
	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/drops/every", user: "admin", body: `{"retention":"7d"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	asAdmin(t, "patchDrop as an admin", out)

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/every/deploys", user: "admin",
		body: zipOf(t, map[string]string{"index.html": "v3"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	asAdmin(t, "redeploy as an admin", out["drop"].(map[string]any))
	f.svc.Wait()

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/every/deploys/" + first + "/publish", user: "admin",
		contentType: "application/json"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	asAdmin(t, "publishVersion as an admin", out)

	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops", user: "alice"})
	asAlice(t, "listDrops", out["items"].([]any)[0].(map[string]any))
	_, out = f.do(t, call{method: "GET", path: "/api/v1/me/bookmarks", user: "bob"})
	asBob(t, "myBookmarks", out["items"].([]any)[0].(map[string]any))

	// A brand new drop has nothing on it yet, so all createDrop can show is that the block is there.
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops?type=site&slug=fresh", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	require.Equal(t, float64(0), socialOf(t, out["drop"].(map[string]any))["likes"], "createDrop")
	f.svc.Wait()
}

func TestBookmarksListAndVisibility(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "m1")
	f.deployDrop(t, "alice", "m2")
	for _, s := range []string{"m1", "m2"} {
		rr, _ := f.do(t, putJSON("/api/v1/drops/"+s+"/bookmark", "bob"))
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
	require.Empty(t, out["items"], "bookmarks are private, the drops' own owner included")

	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/drops/m2", user: "alice", body: `{"visibility":"restricted"}`})
	require.Equal(t, 200, rr.Code)
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/me/bookmarks", user: "bob"})
	require.Equal(t, 200, rr.Code)
	items = out["items"].([]any)
	require.Len(t, items, 1, "a bookmark on a drop bob may no longer see is not listed")
	require.Equal(t, "m1", items[0].(map[string]any)["slug"])
	rr, _ = f.do(t, putJSON("/api/v1/drops/m2/like", "bob"))
	require.Equal(t, 404, rr.Code, "nor can it be liked")
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/m2/comments", user: "bob"})
	require.Equal(t, 404, rr.Code)

	// The list pages of drops carry the block too, from one query per page.
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops", user: "alice"})
	require.Equal(t, 200, rr.Code)
	for _, it := range out["items"].([]any) {
		require.Contains(t, it.(map[string]any), "social")
	}

	// Paging is the drop listing's own, so a bad cursor is a 400 and a bad limit never reaches it.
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
	f.deployDrop(t, "alice", "talk")
	for _, body := range []string{"one", "two", "three"} {
		rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "bob", body: `{"body":"` + body + `"}`})
		require.Equal(t, 201, rr.Code)
	}
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments?limit=2", user: "alice"})
	require.Equal(t, 200, rr.Code)
	items := out["items"].([]any)
	require.Len(t, items, 2)
	require.Equal(t, "one", items[0].(map[string]any)["body"], "oldest first")
	require.Equal(t, "two", items[1].(map[string]any)["body"])
	cursor, ok := out["nextCursor"].(string)
	require.True(t, ok, "a full page carries a cursor: %v", out)

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments?limit=2&cursor=" + cursor, user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	items = out["items"].([]any)
	require.Len(t, items, 1)
	require.Equal(t, "three", items[0].(map[string]any)["body"])
	require.Nil(t, out["nextCursor"])

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments?limit=201", user: "alice"})
	require.Equal(t, 400, rr.Code)
	require.Equal(t, "Invalid limit", out["title"])
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments?cursor=garbage!", user: "alice"})
	require.Equal(t, 400, rr.Code)
}

// TestTheCommentCapCountsBytes pins the cap at its boundary and pins what it counts. The value is the
// configured one, not a constant in the handler: the second half of the test moves it.
func TestTheCommentCapCountsBytes(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "cap")
	post := func(body string) int {
		rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/cap/comments", user: "bob",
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
	f.deployDrop(t, "alice", "escaped")
	post := func(body string) (*httptest.ResponseRecorder, map[string]any) {
		return f.do(t, call{method: "POST", path: "/api/v1/drops/escaped/comments", user: "bob",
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
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/escaped/comments", user: "alice"})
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
	f.deployDrop(t, "alice", "ctrl")
	post := func(body string) (*httptest.ResponseRecorder, map[string]any) {
		return f.do(t, call{method: "POST", path: "/api/v1/drops/ctrl/comments", user: "bob",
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

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/ctrl/comments", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Len(t, out["items"].([]any), 1, "none of the refused bodies was stored")
}

// TestASocialOutageIsLogged pins the one degradation nothing else would show. A summary that cannot
// be read renders a drop exactly like a drop nobody has reacted to, so the answer itself cannot say
// anything went wrong and the log is the only place it can.
func TestASocialOutageIsLogged(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "quiet")
	rr, _ := f.do(t, putJSON("/api/v1/drops/quiet/like", "bob"))
	require.Equal(t, 204, rr.Code)

	var logged bytes.Buffer
	deps := f.deps
	deps.Store = brokenSummaryStore{Store: f.st}
	deps.Log = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelError}))
	f.h = New(deps)

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops/quiet", user: "bob"})
	require.Equal(t, 200, rr.Code, "the drop is still the answer to the question that was asked")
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

// Replies, one level deep (design 2026-10-18 section 3): a comment carries its replies, a reply
// names its parent, a reply to a reply or to another drop's comment is refused, deleting a comment
// takes its replies, and the drop's comment count counts them.
func TestCommentReplies(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	f.deployDrop(t, "alice", "other")
	rr, top := f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "bob", body: `{"body":"lunch?"}`})
	require.Equal(t, 201, rr.Code)
	require.Nil(t, top["parentId"])
	require.Equal(t, []any{}, top["replies"])
	topID := top["id"].(string)

	rr, reply := f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "alice", body: `{"body":"yes","parentId":"` + topID + `"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Equal(t, topID, reply["parentId"])
	replyID := reply["id"].(string)

	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "bob", body: `{"body":"no","parentId":"` + replyID + `"}`})
	require.Equal(t, 400, rr.Code, "a reply to a reply")
	require.Contains(t, out["detail"], "top-level comment")
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/other/comments", user: "bob", body: `{"body":"no","parentId":"` + topID + `"}`})
	require.Equal(t, 400, rr.Code, "a parent on another drop")
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "bob", body: `{"body":"no","parentId":"NOPE"}`})
	require.Equal(t, 400, rr.Code, "a parent that is not")

	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments", user: "alice"})
	items := out["items"].([]any)
	require.Len(t, items, 1, "a reply is not a page item")
	replies := items[0].(map[string]any)["replies"].([]any)
	require.Len(t, replies, 1)
	require.Equal(t, "yes", replies[0].(map[string]any)["body"])

	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/talk", user: "alice"})
	require.Equal(t, float64(2), out["social"].(map[string]any)["comments"], "replies count")

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/talk/comments/" + topID, user: "bob"})
	require.Equal(t, 204, rr.Code)
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments", user: "alice"})
	require.Empty(t, out["items"])
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/talk/comments/" + replyID, user: "alice"})
	require.Equal(t, 404, rr.Code, "the reply went with its comment")
}

// TestCommentsByActivity: with order=activity the threads come newest first by their latest activity,
// so a reply brings an old thread back to the top, and paging walks the same order without repeats.
func TestCommentsByActivity(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	post := func(body, parent string) string {
		t.Helper()
		b := `{"body":"` + body + `"}`
		if parent != "" {
			b = `{"body":"` + body + `","parentId":"` + parent + `"}`
		}
		rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "bob", body: b})
		require.Equal(t, 201, rr.Code, rr.Body.String())
		f.now = f.now.Add(time.Minute)
		return out["id"].(string)
	}
	first := post("first", "")
	post("second", "")
	post("third", "")
	post("a reply to first", first)

	bodies := func(path string) ([]string, string) {
		t.Helper()
		rr, out := f.do(t, call{method: "GET", path: path, user: "alice"})
		require.Equal(t, 200, rr.Code, rr.Body.String())
		var got []string
		for _, it := range out["items"].([]any) {
			got = append(got, it.(map[string]any)["body"].(string))
		}
		next, _ := out["nextCursor"].(string)
		return got, next
	}
	got, _ := bodies("/api/v1/drops/talk/comments")
	require.Equal(t, []string{"first", "second", "third"}, got, "oldest first by default")
	got, _ = bodies("/api/v1/drops/talk/comments?order=activity")
	require.Equal(t, []string{"first", "third", "second"}, got, "the reply brought first back to the top")

	page1, next := bodies("/api/v1/drops/talk/comments?order=activity&limit=2")
	require.Equal(t, []string{"first", "third"}, page1)
	require.NotEmpty(t, next)
	page2, _ := bodies("/api/v1/drops/talk/comments?order=activity&limit=2&cursor=" + url.QueryEscape(next))
	require.Equal(t, []string{"second"}, page2, "the next page carries on in the same order")

	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments?order=sideways", user: "alice"})
	require.Equal(t, 400, rr.Code)

	// A resolved change request goes below every open thread, across pages too, however recent.
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "bob", body: `{"body":"fix it","changeRequest":true}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	fix := out["id"].(string)
	f.now = f.now.Add(time.Minute)
	rr, _ = f.do(t, call{method: "PUT", path: "/api/v1/drops/talk/comments/" + fix + "/resolved", user: "alice", contentType: "application/json"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	got, _ = bodies("/api/v1/drops/talk/comments?order=activity")
	require.Equal(t, []string{"first", "third", "second", "fix it"}, got)
	page1, next = bodies("/api/v1/drops/talk/comments?order=activity&limit=3")
	require.Equal(t, []string{"first", "third", "second"}, page1)
	page2, next = bodies("/api/v1/drops/talk/comments?order=activity&limit=3&cursor=" + url.QueryEscape(next))
	require.Equal(t, []string{"fix it"}, page2)
	require.Empty(t, next)
	// A reply to a resolved change request does not lift it above the open threads.
	post("thanks, done", fix)
	page1, next = bodies("/api/v1/drops/talk/comments?order=activity&limit=1")
	require.Equal(t, []string{"first"}, page1)
	var all []string
	for next != "" {
		var p []string
		p, next = bodies("/api/v1/drops/talk/comments?order=activity&limit=1&cursor=" + url.QueryEscape(next))
		all = append(all, p...)
	}
	require.Equal(t, []string{"third", "second", "fix it"}, all)

	// The two orders' cursors are not interchangeable.
	_, oldest := bodies("/api/v1/drops/talk/comments?limit=1")
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments?order=activity&cursor=" + url.QueryEscape(oldest), user: "alice"})
	require.Equal(t, 400, rr.Code)
}
