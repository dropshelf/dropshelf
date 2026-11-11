package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// The reactions on comments and replies (design 2026-11-09).

func reactionPath(slugName, id, emoji string) string {
	return "/api/v1/drops/" + slugName + "/comments/" + id + "/reactions/" + url.PathEscape(emoji)
}

// postComment posts a comment (or a reply, with a parent) as user and answers its id.
func (f *fixture) postComment(t *testing.T, slugName, user, body, parent string) string {
	t.Helper()
	b := `{"body":"` + body + `"}`
	if parent != "" {
		b = `{"body":"` + body + `","parentId":"` + parent + `"}`
	}
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/" + slugName + "/comments", user: user, body: b})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	return out["id"].(string)
}

func (f *fixture) react(t *testing.T, method, slugName, id, emoji, user string) int {
	t.Helper()
	// A session's writes say they are JSON, as the app's do; the CSRF rule refuses them otherwise.
	rr, _ := f.do(t, call{method: method, path: reactionPath(slugName, id, emoji), user: user, contentType: "application/json"})
	return rr.Code
}

// commentsByID lists the drop's comments as user and answers every comment and reply by id.
func (f *fixture) commentsByID(t *testing.T, slugName, user string) map[string]map[string]any {
	t.Helper()
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops/" + slugName + "/comments", user: user})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	all := map[string]map[string]any{}
	for _, it := range out["items"].([]any) {
		c := it.(map[string]any)
		all[c["id"].(string)] = c
		for _, r := range c["replies"].([]any) {
			all[r.(map[string]any)["id"].(string)] = r.(map[string]any)
		}
	}
	return all
}

func reactionsOf(c map[string]any) []map[string]any {
	var out []map[string]any
	for _, r := range c["reactions"].([]any) {
		out = append(out, r.(map[string]any))
	}
	return out
}

func byIDs(r map[string]any) []string {
	var out []string
	for _, p := range r["by"].([]any) {
		out = append(out, p.(map[string]any)["id"].(string))
	}
	return out
}

func TestReactToACommentAndAReply(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	c := f.postComment(t, "talk", "alice", "make it blue", "")
	r := f.postComment(t, "talk", "bob", "agreed", c)
	quiet := f.postComment(t, "talk", "bob", "nothing to see", "")

	require.Equal(t, 204, f.react(t, "PUT", "talk", c, "thumbsup", "bob"))
	require.Equal(t, 204, f.react(t, "PUT", "talk", r, "heart", "alice"))

	all := f.commentsByID(t, "talk", "alice")
	got := reactionsOf(all[c])
	require.Len(t, got, 1)
	require.Equal(t, "thumbsup", got[0]["emoji"])
	require.EqualValues(t, 1, got[0]["count"])
	require.Equal(t, false, got[0]["mine"])
	require.Equal(t, []string{"BOB"}, byIDs(got[0]))
	require.Equal(t, "bob@example.com", got[0]["by"].([]any)[0].(map[string]any)["email"])

	got = reactionsOf(all[r])
	require.Len(t, got, 1)
	require.Equal(t, "heart", got[0]["emoji"])
	require.Equal(t, true, got[0]["mine"])
	require.Equal(t, []string{"ALICE"}, byIDs(got[0]))

	require.NotNil(t, all[quiet]["reactions"], "an array, never null")
	require.Empty(t, all[quiet]["reactions"])
}

func TestReactingIsIdempotent(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	c := f.postComment(t, "talk", "alice", "hi", "")
	require.Equal(t, 204, f.react(t, "PUT", "talk", c, "tada", "bob"))
	require.Equal(t, 204, f.react(t, "PUT", "talk", c, "tada", "bob"))
	got := reactionsOf(f.commentsByID(t, "talk", "bob")[c])
	require.Len(t, got, 1)
	require.EqualValues(t, 1, got[0]["count"])
	require.Equal(t, true, got[0]["mine"])

	require.Equal(t, 204, f.react(t, "DELETE", "talk", c, "tada", "bob"))
	require.Equal(t, 204, f.react(t, "DELETE", "talk", c, "tada", "bob"))
	require.Empty(t, f.commentsByID(t, "talk", "bob")[c]["reactions"])
}

func TestReactionsKeepThePickerOrder(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	c := f.postComment(t, "talk", "alice", "hi", "")
	for _, e := range []string{"rocket", "thumbsup", "eyes"} {
		require.Equal(t, 204, f.react(t, "PUT", "talk", c, e, "bob"))
		f.now = f.now.Add(time.Minute)
	}
	var order []string
	for _, r := range reactionsOf(f.commentsByID(t, "talk", "bob")[c]) {
		order = append(order, r["emoji"].(string))
	}
	require.Equal(t, []string{"thumbsup", "eyes", "rocket"}, order)
}

func TestUnknownReactionIs400(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	c := f.postComment(t, "talk", "alice", "hi", "")
	rr, out := f.do(t, call{method: "PUT", path: reactionPath("talk", c, "smile"), user: "bob", contentType: "application/json"})
	require.Equal(t, 400, rr.Code)
	require.Equal(t, "Unknown reaction", out["title"])
	for _, name := range []string{"thumbsup", "heart", "laugh", "tada", "surprised", "eyes", "pray", "rocket"} {
		require.Contains(t, out["detail"], name)
	}
	rr, _ = f.do(t, call{method: "DELETE", path: reactionPath("talk", c, "smile"), user: "bob"})
	require.Equal(t, 400, rr.Code)
}

func TestReactionOnAnotherDropsCommentIs404(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "one")
	f.deployDrop(t, "alice", "two")
	c := f.postComment(t, "two", "alice", "hi", "")
	require.Equal(t, 404, f.react(t, "PUT", "one", c, "heart", "bob"))
	rs, err := f.st.Social().ListReactions(context.Background(), []string{c})
	require.NoError(t, err)
	require.Empty(t, rs, "nothing was written")
	require.Equal(t, 404, f.react(t, "PUT", "two", "01JNOSUCHCOMMENT0000000000", "heart", "bob"))
}

func TestReactionOnAHiddenDropIs404(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "secret")
	c := f.postComment(t, "secret", "alice", "hi", "")
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/drops/secret", user: "alice", body: `{"visibility":"restricted"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, 404, f.react(t, "PUT", "secret", c, "heart", "bob"))
	require.Equal(t, 404, f.react(t, "DELETE", "secret", c, "heart", "bob"))
}

func TestReactionByListsTenOldestAndCountsAll(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	c := f.postComment(t, "talk", "alice", "hi", "")
	var want []string
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("u%02d", i)
		id := strings.ToUpper(name)
		f.users[name] = f.principalLike(t, "bob", id, name+"@example.com")
		require.Equal(t, 204, f.react(t, "PUT", "talk", c, "heart", name))
		want = append(want, id)
		f.now = f.now.Add(time.Minute)
	}
	got := reactionsOf(f.commentsByID(t, "talk", "alice")[c])
	require.Len(t, got, 1)
	require.EqualValues(t, 12, got[0]["count"])
	require.Equal(t, want[:10], byIDs(got[0]), "the first ten, oldest first")
	require.Equal(t, false, got[0]["mine"])
}

func TestReactingIsNotActivity(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	older := f.postComment(t, "talk", "alice", "older", "")
	f.now = f.now.Add(time.Minute)
	newer := f.postComment(t, "talk", "alice", "newer", "")
	f.now = f.now.Add(time.Minute)
	_, before := f.do(t, call{method: "GET", path: "/api/v1/drops/talk", user: "alice"})
	notes := func() int {
		t.Helper()
		page, err := f.st.Notifications().List(context.Background(), "ALICE", store.ListOptions{Limit: 50})
		require.NoError(t, err)
		return len(page.Items)
	}
	n := notes()

	require.Equal(t, 204, f.react(t, "PUT", "talk", older, "thumbsup", "bob"))

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments?order=activity", user: "alice"})
	require.Equal(t, 200, rr.Code)
	var ids []string
	for _, it := range out["items"].([]any) {
		ids = append(ids, it.(map[string]any)["id"].(string))
	}
	require.Equal(t, []string{newer, older}, ids, "a reaction does not bring a thread back to the top")
	_, after := f.do(t, call{method: "GET", path: "/api/v1/drops/talk", user: "alice"})
	require.Equal(t, before["updatedAt"], after["updatedAt"])
	require.Equal(t, before["social"], after["social"], "the counts do not move")
	require.Equal(t, n, notes(), "no notification for a reaction")
}

func TestResolveAnswerCarriesReactions(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	c := f.commentOn(t, "talk", "bob", "fix the chart")
	require.Equal(t, 204, f.react(t, "PUT", "talk", c, "thumbsup", "alice"))
	rr, out := f.do(t, call{method: "PUT", path: resolvedPath("talk", c), user: "alice", contentType: "application/json"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	got := reactionsOf(out)
	require.Len(t, got, 1)
	require.Equal(t, "thumbsup", got[0]["emoji"])
	require.Equal(t, true, got[0]["mine"])

	// A new comment's answer has none, as an array.
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "bob", body: `{"body":"hi"}`})
	require.Equal(t, 201, rr.Code)
	require.NotNil(t, out["reactions"])
	require.Empty(t, out["reactions"])
}

// countingReactions counts the ListReactions calls a request makes and how many ids each asks about.
type countingReactions struct {
	store.SocialRepo
	sizes *[]int
}

func (c countingReactions) ListReactions(ctx context.Context, ids []string) ([]store.Reaction, error) {
	*c.sizes = append(*c.sizes, len(ids))
	return c.SocialRepo.ListReactions(ctx, ids)
}

type countingReactionsStore struct {
	store.Store
	sizes *[]int
}

func (s countingReactionsStore) Social() store.SocialRepo {
	return countingReactions{SocialRepo: s.Store.Social(), sizes: s.sizes}
}

// TestAPageOfCommentsReadsReactionsOnce pins the spec's "no query per comment": a page of threads
// with replies reads every reaction on it in one call.
func TestAPageOfCommentsReadsReactionsOnce(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	for i := 0; i < 3; i++ {
		c := f.postComment(t, "talk", "alice", fmt.Sprintf("thread %d", i), "")
		r := f.postComment(t, "talk", "bob", "a reply", c)
		require.Equal(t, 204, f.react(t, "PUT", "talk", c, "heart", "bob"))
		require.Equal(t, 204, f.react(t, "PUT", "talk", r, "eyes", "alice"))
	}
	var sizes []int
	deps := f.deps
	deps.Store = countingReactionsStore{Store: f.st, sizes: &sizes}
	f.h = New(deps)

	all := f.commentsByID(t, "talk", "alice")
	require.Equal(t, []int{6}, sizes, "one call for the three threads and their three replies")
	for _, c := range all {
		require.Len(t, reactionsOf(c), 1, "and every comment and reply has its own")
	}
}

// brokenReactions stands in for an instance whose reactions table cannot be read.
type brokenReactionsStore struct{ store.Store }

func (s brokenReactionsStore) Social() store.SocialRepo { return brokenReactions{s.Store.Social()} }

type brokenReactions struct{ store.SocialRepo }

func (brokenReactions) ListReactions(context.Context, []string) ([]store.Reaction, error) {
	return nil, errors.New("SELECT: the reactions table is gone")
}

// TestAReactionsOutageIsLogged: the comments are still the answer, with no reactions, and the log
// says why, as a social outage does for drops.
func TestAReactionsOutageIsLogged(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	c := f.commentOn(t, "talk", "bob", "fix it")
	r := f.postComment(t, "talk", "alice", "on it", c)
	require.Equal(t, 204, f.react(t, "PUT", "talk", c, "heart", "alice"))
	require.Equal(t, 204, f.react(t, "PUT", "talk", r, "heart", "bob"))

	var logged bytes.Buffer
	deps := f.deps
	deps.Store = brokenReactionsStore{Store: f.st}
	deps.Log = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelError}))
	f.h = New(deps)

	all := f.commentsByID(t, "talk", "alice")
	require.Empty(t, all[c]["reactions"])
	require.NotNil(t, all[r]["reactions"])
	require.Empty(t, all[r]["reactions"])
	rr, out := f.do(t, call{method: "PUT", path: resolvedPath("talk", c), user: "alice", contentType: "application/json"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Empty(t, out["reactions"])
	require.Contains(t, logged.String(), "comment reactions could not be read")
	require.Contains(t, logged.String(), "the reactions table is gone")
}

// TestReactingFromASessionNeedsJSON: the CSRF rule refuses a session's PUT without a declared media
// type, as for likes, and the document says so.
func TestReactingFromASessionNeedsJSON(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	c := f.postComment(t, "talk", "alice", "hi", "")
	rr, _ := f.do(t, call{method: "PUT", path: reactionPath("talk", c, "heart"), user: "bob"})
	require.Equal(t, 415, rr.Code)
	doc := contractDoc(t)
	requireAnswerMatches(t, doc, "PUT", "/api/v1/drops/{slug}/comments/{id}/reactions/{emoji}", 415, rr)
}

// countingUsers counts the single-user and batched reads a request makes.
type countingUsers struct {
	store.UserRepo
	gets, many *int
}

func (c countingUsers) Get(ctx context.Context, id string) (*store.User, error) {
	*c.gets++
	return c.UserRepo.Get(ctx, id)
}

func (c countingUsers) GetMany(ctx context.Context, ids []string) (map[string]*store.User, error) {
	*c.many++
	return c.UserRepo.GetMany(ctx, ids)
}

type countingUsersStore struct {
	store.Store
	gets, many *int
}

func (s countingUsersStore) Users() store.UserRepo {
	return countingUsers{UserRepo: s.Store.Users(), gets: s.gets, many: s.many}
}

// TestAPageOfCommentsNamesEveryoneFromOneQuery: authors, mentions, resolvers and reactors on a page are
// read in one batched query, not one query per person.
func TestAPageOfCommentsNamesEveryoneFromOneQuery(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	c := f.commentOn(t, "talk", "bob", "fix it")
	r := f.postComment(t, "talk", "alice", "on it", c)
	for i := 0; i < 4; i++ {
		name := fmt.Sprintf("p%d", i)
		f.users[name] = f.principalLike(t, "bob", strings.ToUpper(name), name+"@example.com")
		require.Equal(t, 204, f.react(t, "PUT", "talk", c, "heart", name))
		require.Equal(t, 204, f.react(t, "PUT", "talk", r, "eyes", name))
	}
	rr, _ := f.do(t, call{method: "PUT", path: resolvedPath("talk", c), user: "alice", contentType: "application/json"})
	require.Equal(t, 200, rr.Code)

	gets, many := 0, 0
	deps := f.deps
	deps.Store = countingUsersStore{Store: f.st, gets: &gets, many: &many}
	f.h = New(deps)

	all := f.commentsByID(t, "talk", "alice")
	require.Equal(t, 0, gets, "no single-user reads")
	require.Equal(t, 1, many, "one batched read for the page")
	require.Equal(t, "alice@example.com", all[r]["author"].(map[string]any)["email"])
	require.Len(t, reactionsOf(all[c])[0]["by"], 4)
	require.Equal(t, "p0@example.com", reactionsOf(all[c])[0]["by"].([]any)[0].(map[string]any)["email"])
	require.Equal(t, "alice@example.com", all[c]["resolved"].(map[string]any)["by"].(map[string]any)["email"])
}
