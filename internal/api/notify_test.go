package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

// notificationsOf reads user's notifications through the route, newest first.
func (f *fixture) notificationsOf(t *testing.T, user string) []map[string]any {
	t.Helper()
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/me/notifications?limit=200", user: user})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	var items []map[string]any
	for _, it := range out["items"].([]any) {
		items = append(items, it.(map[string]any))
	}
	return items
}

// told is who holds a notification of kind about slug from actor (a user id), among users.
func (f *fixture) told(t *testing.T, users []string, slugName, kind, actor string) []string {
	t.Helper()
	var out []string
	for _, u := range users {
		for _, n := range f.notificationsOf(t, u) {
			if n["kind"] == kind && n["drop"].(map[string]any)["slug"] == slugName && n["actor"].(map[string]any)["id"] == actor {
				out = append(out, u)
				break
			}
		}
	}
	return out
}

// talkOn writes a plain comment, not a change request: the conversation the comment line is for.
func (f *fixture) talkOn(t *testing.T, slugName, user, body string) {
	t.Helper()
	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/" + slugName + "/comments", user: user, body: `{"body":"` + body + `"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
}

func (f *fixture) replyTo(t *testing.T, slugName, user, parent, body string) {
	t.Helper()
	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/" + slugName + "/comments", user: user, body: `{"body":"` + body + `","parentId":"` + parent + `"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
}

// TestWhoIsTold walks design 2026-10-24 section 4.3 on drops alice owns, with ed an editor and vic a
// viewer: the owner and editors hear of comments, a thread's people hear of replies, the author hears
// of resolving, and nobody is ever told about what they did themselves.
func TestWhoIsTold(t *testing.T) {
	f := newFixture(t)
	f.users["kari"] = f.principalLike(t, "bob", "KARI", "kari@example.com")
	f.users["ed"] = f.principalLike(t, "bob", "ED", "ed@example.com")
	f.users["vic"] = f.principalLike(t, "bob", "VIC", "vic@example.com")
	everyone := []string{"alice", "kari", "ed", "vic", "admin"}
	n := 0
	drop := func() string {
		n++
		s := "told-" + string(rune('a'+n))
		f.deployDrop(t, "alice", s)
		f.grant(t, s, "ed@example.com", store.RoleEditor)
		f.grant(t, s, "vic@example.com", store.RoleViewer)
		return s
	}

	s := drop()
	f.talkOn(t, s, "alice", "mine")
	require.ElementsMatch(t, []string{"ed"}, f.told(t, everyone, s, "comment", "ALICE"), "the owner commenting tells the editors, not the owner")

	s = drop()
	f.talkOn(t, s, "kari", "hello")
	require.ElementsMatch(t, []string{"alice", "ed"}, f.told(t, everyone, s, "comment", "KARI"))

	// A change request is its own kind of line, told to the same people as a comment.
	s = drop()
	f.commentOn(t, s, "kari", "fix this")
	require.ElementsMatch(t, []string{"alice", "ed"}, f.told(t, everyone, s, "change_request", "KARI"))
	require.Empty(t, f.told(t, everyone, s, "comment", "KARI"))

	s = drop()
	f.talkOn(t, s, "ed", "from the editor")
	require.ElementsMatch(t, []string{"alice"}, f.told(t, everyone, s, "comment", "ED"))

	s = drop()
	c := f.commentOn(t, s, "kari", "question")
	f.replyTo(t, s, "vic", c, "answer")
	require.ElementsMatch(t, []string{"kari", "alice"}, f.told(t, everyone, s, "reply", "VIC"))
	f.replyTo(t, s, "ed", c, "another")
	require.ElementsMatch(t, []string{"kari", "vic", "alice"}, f.told(t, everyone, s, "reply", "ED"))

	s = drop()
	c = f.commentOn(t, s, "kari", "fix")
	rr, _ := f.do(t, putJSON(resolvedPath(s, c), "alice"))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.ElementsMatch(t, []string{"kari"}, f.told(t, everyone, s, "resolved", "ALICE"))

	s = drop()
	c = f.commentOn(t, s, "kari", "fix")
	rr, _ = f.do(t, putJSON(resolvedPath(s, c), "kari"))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	rr, _ = f.do(t, call{method: "DELETE", path: resolvedPath(s, c), user: "kari"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Empty(t, f.told(t, everyone, s, "resolved", "KARI"))
	require.Empty(t, f.told(t, everyone, s, "reopened", "KARI"))

	// An admin is told nothing for being an admin, and is never told about their own actions.
	s = drop()
	c = f.commentOn(t, s, "kari", "fix")
	f.talkOn(t, s, "admin", "from an admin")
	require.ElementsMatch(t, []string{"alice", "ed"}, f.told(t, everyone, s, "comment", "ADMIN"))
	require.ElementsMatch(t, []string{"alice", "ed"}, f.told(t, everyone, s, "change_request", "KARI"), "the admin is not told of kari's change request")
	rr, _ = f.do(t, putJSON(resolvedPath(s, c), "admin"))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.ElementsMatch(t, []string{"kari"}, f.told(t, everyone, s, "resolved", "ADMIN"))
}

// TestAnMCPActionIsTheTokenOwners: an agent acts as the person whose token it holds, so its owner is
// never told about what their own agent did.
func TestAnMCPActionIsTheTokenOwners(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "agented")
	f.users["agent"] = &auth.Principal{UserID: "ALICE", Email: "alice@example.com", Name: "Alice", Kind: auth.KindToken}
	mcp := map[string]string{ClientHeader: MCPClientPrefix + "test"}
	c := f.commentOn(t, "agented", "bob", "fix")
	rr, _ := f.doWithHeaders(t, call{method: "POST", path: "/api/v1/drops/agented/comments", user: "agent", body: `{"body":"done","parentId":"` + c + `"}`, contentType: "application/json"}, mcp)
	require.Equal(t, 201, rr.Code, rr.Body.String())
	rr, _ = f.doWithHeaders(t, call{method: "PUT", path: resolvedPath("agented", c), user: "agent", contentType: "application/json"}, mcp)
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.ElementsMatch(t, []string{"bob"}, f.told(t, []string{"alice", "bob"}, "agented", "resolved", "ALICE"))
	require.ElementsMatch(t, []string{"bob"}, f.told(t, []string{"alice", "bob"}, "agented", "reply", "ALICE"))
}

func TestExcerpt(t *testing.T) {
	body := strings.Repeat("øl\n👍 ", 100) // 400 runes with newlines
	got := excerpt(body)
	require.True(t, utf8.ValidString(got))
	require.LessOrEqual(t, utf8.RuneCountInString(got), 140)
	require.GreaterOrEqual(t, utf8.RuneCountInString(got), 135, "cut near the limit, not far short of it")
	require.False(t, strings.HasSuffix(got, " "), "a cut that lands on a space does not keep it")
	require.NotContains(t, got, "\n")
	require.Equal(t, "a b", excerpt("  a \n\t b  "), "whitespace runs collapse and the ends are trimmed")

	// A cut never splits what a reader sees as one character: a skin tone, a combining accent, a
	// variation selector or a joined emoji goes with the character it belongs to.
	for name, tail := range map[string]string{"skin tone": "👍🏽", "combining acute": "e\u0301", "variation selector": "❤\ufe0f", "zero-width joiner": "👩\u200d💻", "spacing vowel sign": "क\u093e", "flag": "🇳🇴"} {
		body := strings.Repeat("x", notifyExcerptRunes-1) + tail
		got := excerpt(body)
		require.Equal(t, strings.Repeat("x", notifyExcerptRunes-1), got, name)
	}
}

func TestGroupingIntoOneLine(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "grouped")
	first := f.commentOn(t, "grouped", "bob", "one")
	f.now = f.now.Add(5 * time.Minute)
	second := f.commentOn(t, "grouped", "bob", "two")
	items := f.notificationsOf(t, "alice")
	require.Len(t, items, 1, "two comments five minutes apart are one line")
	require.Equal(t, float64(2), items[0]["count"])
	require.Equal(t, "two", items[0]["excerpt"])
	require.Equal(t, second, items[0]["commentId"])
	require.NotEqual(t, first, second)
}

func TestNotificationsRoutes(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "routes-a")
	f.deployDrop(t, "alice", "routes-b")
	f.talkOn(t, "routes-a", "bob", "a")
	f.talkOn(t, "routes-b", "bob", "b")
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/me/notifications", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, float64(2), out["unread"])
	require.Equal(t, float64(0), out["unreadChangeRequests"])
	items := out["items"].([]any)
	require.Len(t, items, 2)
	newest := items[0].(map[string]any)
	require.Equal(t, "routes-b", newest["drop"].(map[string]any)["slug"])
	require.Equal(t, "comment", newest["kind"])
	require.Equal(t, false, newest["read"])
	require.Equal(t, "Bob", newest["actor"].(map[string]any)["name"])

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/me/notifications?limit=1", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Len(t, out["items"], 1)
	require.NotEmpty(t, out["nextCursor"])
	require.Equal(t, float64(2), out["unread"], "the count is the whole unread count, not the page's")

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/me/notifications/read", user: "alice", body: `{"ids":["` + newest["id"].(string) + `"]}`})
	require.Equal(t, 204, rr.Code, rr.Body.String())
	_, out = f.do(t, call{method: "GET", path: "/api/v1/me/notifications", user: "alice"})
	require.Equal(t, float64(1), out["unread"])
	require.Equal(t, true, out["items"].([]any)[0].(map[string]any)["read"])

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/me/notifications/read", user: "bob", body: `{"all":true}`})
	require.Equal(t, 204, rr.Code, rr.Body.String())
	_, out = f.do(t, call{method: "GET", path: "/api/v1/me/notifications", user: "alice"})
	require.Equal(t, float64(1), out["unread"], "bob reading his does nothing to alice's")
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/me/notifications/read", user: "alice", body: `{"all":true}`})
	require.Equal(t, 204, rr.Code, rr.Body.String())
	_, out = f.do(t, call{method: "GET", path: "/api/v1/me/notifications", user: "alice"})
	require.Equal(t, float64(0), out["unread"])

	for _, body := range []string{`{}`, `{"all":false}`, `{"ids":[]}`, `{"ids":["x"],"all":true}`, `{"nope":1}`, `not json`} {
		rr, _ = f.do(t, call{method: "POST", path: "/api/v1/me/notifications/read", user: "alice", body: body})
		require.Equal(t, 400, rr.Code, "%s: %s", body, rr.Body.String())
	}
}

// failingNotifications makes every Notify fail, inside transactions too, so a test can see that a
// comment and its notifications are written together or not at all.
type failingNotifications struct{ store.Store }

func (s failingNotifications) Notifications() store.NotificationRepo {
	return failingNotify{s.Store.Notifications()}
}

func (s failingNotifications) Tx(ctx context.Context, fn func(tx store.Store) error) error {
	return s.Store.Tx(ctx, func(tx store.Store) error { return fn(failingNotifications{tx}) })
}

type failingNotify struct{ store.NotificationRepo }

func (failingNotify) Notify(context.Context, *store.Notification, time.Duration) error {
	return errors.New("notify failed")
}

func TestACommentAndItsNotificationsAreOneWrite(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "atomic")
	c := f.commentOn(t, "atomic", "bob", "kept")
	f.deps.Store = failingNotifications{f.st}
	f.h = New(f.deps)
	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/atomic/comments", user: "bob", body: `{"body":"lost"}`})
	require.Equal(t, 500, rr.Code, rr.Body.String())
	rr, _ = f.do(t, putJSON(resolvedPath("atomic", c), "alice"))
	require.Equal(t, 500, rr.Code, rr.Body.String())

	_, out := f.do(t, call{method: "GET", path: "/api/v1/drops/atomic/comments", user: "bob"})
	items := out["items"].([]any)
	require.Len(t, items, 1, "the comment whose notification failed was not written")
	require.Nil(t, items[0].(map[string]any)["resolved"], "nor the resolve")
}

func TestMeSaysWhatTheAgentIs(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "agent-me")
	agent := func() map[string]any {
		t.Helper()
		rr, out := f.do(t, call{method: "GET", path: "/api/v1/me", user: "alice"})
		require.Equal(t, 200, rr.Code, rr.Body.String())
		return out["agent"].(map[string]any)
	}
	require.Equal(t, map[string]any{"connected": false, "clientName": nil, "hasReadComments": false}, agent())

	g := &store.OAuthGrant{ID: "G1", UserID: "ALICE", ClientID: "https://client.example/meta", ClientName: "Claude Code",
		RefreshHash: "r1", RefreshSealed: "s1", IdleExpiresAt: f.now.Add(24 * time.Hour), ExpiresAt: f.now.Add(48 * time.Hour), CreatedAt: f.now}
	require.NoError(t, f.st.OAuthGrants().Create(context.Background(), g, &store.Token{ID: "T1", UserID: "ALICE", Name: "Claude Code", TokenHash: "h1", Prefix: "h1h1h1h1", ExpiresAt: f.now.Add(time.Hour), CreatedAt: f.now}))
	require.Equal(t, map[string]any{"connected": true, "clientName": "Claude Code", "hasReadComments": false}, agent())

	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/drops/agent-me/comments", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, false, agent()["hasReadComments"], "reading in the dashboard is not the agent reading")

	f.users["agent"] = &auth.Principal{UserID: "ALICE", Email: "alice@example.com", Name: "Alice", Kind: auth.KindToken, GrantID: "G1"}
	rr, _ = f.doWithHeaders(t, call{method: "GET", path: "/api/v1/drops/agent-me/comments", user: "agent"}, map[string]string{ClientHeader: MCPClientPrefix + "test"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, true, agent()["hasReadComments"])
}

func TestAClientWithNoNameIsNull(t *testing.T) {
	f := newFixture(t)
	g := &store.OAuthGrant{ID: "G1", UserID: "ALICE", ClientID: "https://client.example/meta", ClientName: "",
		RefreshHash: "r1", RefreshSealed: "s1", IdleExpiresAt: f.now.Add(24 * time.Hour), ExpiresAt: f.now.Add(48 * time.Hour), CreatedAt: f.now}
	require.NoError(t, f.st.OAuthGrants().Create(context.Background(), g, &store.Token{ID: "T1", UserID: "ALICE", Name: "x", TokenHash: "h1", Prefix: "h1h1h1h1", ExpiresAt: f.now.Add(time.Hour), CreatedAt: f.now}))
	_, out := f.do(t, call{method: "GET", path: "/api/v1/me", user: "alice"})
	require.Equal(t, map[string]any{"connected": true, "clientName": nil, "hasReadComments": false}, out["agent"])
}

// A reply line knows whether the thread is the reader's own, so the owner of a drop is not told
// "your comment" about a colleague's thread.
func TestNotificationsSayWhoseThread(t *testing.T) {
	f := newFixture(t)
	f.users["kari"] = f.principalLike(t, "bob", "KARI", "kari@example.com")
	f.deployDrop(t, "alice", "whose")
	c := f.commentOn(t, "whose", "kari", "question")
	f.replyTo(t, "whose", "bob", c, "answer")
	for user, mine := range map[string]bool{"kari": true, "alice": false} {
		var got *map[string]any
		for _, n := range f.notificationsOf(t, user) {
			if n["kind"] == "reply" {
				n := n
				got = &n
			}
		}
		require.NotNil(t, got, user)
		require.Equal(t, mine, (*got)["threadIsMine"], user)
	}
}

// A deleted reply takes its line with it, so the bell never quotes words that are gone.
func TestADeletedReplyTakesItsNotification(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "gone-reply")
	c := f.commentOn(t, "gone-reply", "alice", "question")
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/gone-reply/comments", user: "bob", body: `{"body":"oops","parentId":"` + c + `"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Len(t, f.notificationsOf(t, "alice"), 1)
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/gone-reply/comments/" + out["id"].(string), user: "bob"})
	require.Equal(t, 204, rr.Code, rr.Body.String())
	require.Empty(t, f.notificationsOf(t, "alice"))
}

// A change request is its own kind of line, so it never groups with a plain comment from the same
// person, and the page counts the unread ones beside the whole unread count: the bell turns amber
// while one is unread.
func TestAChangeRequestIsItsOwnLineAndCounted(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "asks")
	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/asks/comments", user: "bob", body: `{"body":"fix the header","changeRequest":true}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	f.talkOn(t, "asks", "bob", "and nice work")

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/me/notifications", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, float64(2), out["unread"])
	require.Equal(t, float64(1), out["unreadChangeRequests"])
	kinds := []any{}
	for _, n := range out["items"].([]any) {
		kinds = append(kinds, n.(map[string]any)["kind"])
	}
	require.ElementsMatch(t, []any{"change_request", "comment"}, kinds, "a plain comment within ten minutes does not join the change request's line")

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/me/notifications/read", user: "alice", body: `{"all":true}`})
	require.Equal(t, 204, rr.Code, rr.Body.String())
	_, out = f.do(t, call{method: "GET", path: "/api/v1/me/notifications?limit=1", user: "alice"})
	require.Equal(t, float64(0), out["unreadChangeRequests"])
}
