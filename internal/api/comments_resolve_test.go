package api

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

// commentOn posts a top-level change request as user and answers its id: these tests are about
// resolving, which only a change request is (design 2026-10-24 section 15).
func (f *fixture) commentOn(t *testing.T, slugName, user, body string) string {
	t.Helper()
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/" + slugName + "/comments", user: user, body: `{"body":"` + body + `","changeRequest":true}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	return out["id"].(string)
}

func resolvedPath(slugName, id string) string {
	return "/api/v1/drops/" + slugName + "/comments/" + id + "/resolved"
}

func TestACommentRecordsTheLiveVersion(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "bob", body: `{"body":"hi"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Equal(t, float64(1), out["version"])
	require.Nil(t, out["resolved"])
	require.Nil(t, out["via"], "a session writes no via")

	site := zipOf(t, map[string]string{"index.html": "<h1>draft</h1>"})
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops?type=site&slug=drafty&publish=false", user: "alice", body: site, contentType: "application/zip"})
	require.Less(t, rr.Code, 300, rr.Body.String())
	f.svc.Wait()
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/drafty/comments", user: "alice", body: `{"body":"hi"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Nil(t, out["version"], "nothing is live")
}

// TestResolveRights walks design 2026-10-24 section 4.2: the author, the owner, an editor and an
// admin may resolve; another member who can see the drop may not.
func TestResolveRights(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	f.users["carol"] = f.principalLike(t, "bob", "CAROL", "carol@example.com")
	f.users["ed"] = f.principalLike(t, "bob", "ED", "ed@example.com")
	f.grant(t, "talk", "ed@example.com", store.RoleEditor)
	for _, tc := range []struct {
		user string
		want int
	}{{"bob", 200}, {"alice", 200}, {"ed", 200}, {"admin", 200}, {"carol", 403}} {
		id := f.commentOn(t, "talk", "bob", "fix it")
		rr, _ := f.do(t, putJSON(resolvedPath("talk", id), tc.user))
		require.Equal(t, tc.want, rr.Code, "%s resolving: %s", tc.user, rr.Body.String())
		rr, _ = f.do(t, call{method: "DELETE", path: resolvedPath("talk", id), user: tc.user})
		require.Equal(t, tc.want, rr.Code, "%s reopening: %s", tc.user, rr.Body.String())
	}
}

func TestResolveIsIdempotentAndKeepsTheFirst(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	id := f.commentOn(t, "talk", "bob", "fix it")
	rr, out := f.do(t, putJSON(resolvedPath("talk", id), "bob"))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	resolved := out["resolved"].(map[string]any)
	require.Equal(t, "BOB", resolved["by"].(map[string]any)["id"])
	require.Equal(t, float64(1), resolved["version"])

	rr, out = f.do(t, putJSON(resolvedPath("talk", id), "alice"))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, "BOB", out["resolved"].(map[string]any)["by"].(map[string]any)["id"], "the first resolver is kept")
}

func TestAReplyCannotBeResolved(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	id := f.commentOn(t, "talk", "bob", "fix it")
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "alice", body: `{"body":"ok","parentId":"` + id + `"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	rr, _ = f.do(t, putJSON(resolvedPath("talk", out["id"].(string)), "alice"))
	require.Equal(t, 400, rr.Code, rr.Body.String())
}

func TestAnotherDropsCommentIs404(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	f.deployDrop(t, "alice", "other")
	id := f.commentOn(t, "other", "bob", "fix it")
	rr, _ := f.do(t, putJSON(resolvedPath("talk", id), "alice"))
	require.Equal(t, 404, rr.Code, rr.Body.String())
	rr, _ = f.do(t, putJSON(resolvedPath("talk", "01ARZ3NDEKTSV4RRFFQ69G5FAV"), "alice"))
	require.Equal(t, 404, rr.Code, rr.Body.String())
}

func TestReopenClearsResolved(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	id := f.commentOn(t, "talk", "bob", "fix it")
	rr, _ := f.do(t, putJSON(resolvedPath("talk", id), "alice"))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	rr, out := f.do(t, call{method: "DELETE", path: resolvedPath("talk", id), user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Nil(t, out["resolved"])
	rr, out = f.do(t, call{method: "DELETE", path: resolvedPath("talk", id), user: "alice"})
	require.Equal(t, 200, rr.Code, "reopening an open comment is a no-op: %s", rr.Body.String())
	require.Nil(t, out["resolved"])
}

// TestAReplyDoesNotReopen pins design 2026-10-24 section 4.1: someone who replies "still wrong" to a
// resolved comment reopens it with the check, not by replying.
func TestAReplyDoesNotReopen(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	id := f.commentOn(t, "talk", "bob", "fix it")
	rr, _ := f.do(t, putJSON(resolvedPath("talk", id), "alice"))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "bob", body: `{"body":"still wrong","parentId":"` + id + `"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	_, out := f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments", user: "bob"})
	thread := out["items"].([]any)[0].(map[string]any)
	require.NotNil(t, thread["resolved"])
	require.Len(t, thread["replies"], 1)
}

func TestUnresolvedFilter(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	a := f.commentOn(t, "talk", "bob", "one")
	b := f.commentOn(t, "talk", "bob", "two")
	rr, _ := f.do(t, putJSON(resolvedPath("talk", a), "alice"))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments?openChangeRequests=true", user: "bob"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	items := out["items"].([]any)
	require.Len(t, items, 1)
	require.Equal(t, b, items[0].(map[string]any)["id"])
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments?openChangeRequests=maybe", user: "bob"})
	require.Equal(t, 400, rr.Code, rr.Body.String())
}

func TestUnresolvedCountOnTheDrop(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	a := f.commentOn(t, "talk", "bob", "one")
	f.commentOn(t, "talk", "bob", "two")
	rr, _ := f.do(t, putJSON(resolvedPath("talk", a), "alice"))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	_, out := f.do(t, call{method: "GET", path: "/api/v1/drops/talk", user: "bob"})
	require.Equal(t, float64(1), socialOf(t, out)["openChangeRequests"])
	require.Equal(t, float64(2), socialOf(t, out)["comments"])
}

// TestViaNamesTheOAuthClient pins design 2026-10-24 section 5.5: a comment written over MCP through an
// OAuth sign-in names that sign-in's client, copied so it outlives the sign-in; any other MCP request
// says MCP, and a session says nothing.
func TestViaNamesTheOAuthClient(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	ctx := context.Background()
	g := &store.OAuthGrant{ID: "G1", UserID: "ALICE", ClientID: "https://client.example/meta", ClientName: "Claude Code",
		RefreshHash: "r1", RefreshSealed: "s1", IdleExpiresAt: f.now.Add(24 * time.Hour), ExpiresAt: f.now.Add(48 * time.Hour), CreatedAt: f.now}
	require.NoError(t, f.st.OAuthGrants().Create(ctx, g, &store.Token{ID: "T1", UserID: "ALICE", Name: "Claude Code", TokenHash: "h1", Prefix: "h1h1h1h1", ExpiresAt: f.now.Add(time.Hour), CreatedAt: f.now}))
	f.users["agent"] = &auth.Principal{UserID: "ALICE", Email: "alice@example.com", Name: "Alice", Kind: auth.KindToken, GrantID: "G1"}
	f.users["pat"] = &auth.Principal{UserID: "ALICE", Email: "alice@example.com", Name: "Alice", Kind: auth.KindToken}
	mcp := map[string]string{ClientHeader: MCPClientPrefix + "test"}

	parent := f.commentOn(t, "talk", "bob", "fix it")
	rr, out := f.doWithHeaders(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "agent", body: `{"body":"done","parentId":"` + parent + `"}`, contentType: "application/json"}, mcp)
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Equal(t, "Claude Code", out["via"])
	replyID := out["id"].(string)

	require.NoError(t, f.st.OAuthGrants().Delete(ctx, "G1"))
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments", user: "bob"})
	reply := out["items"].([]any)[0].(map[string]any)["replies"].([]any)[0].(map[string]any)
	require.Equal(t, replyID, reply["id"])
	require.Equal(t, "Claude Code", reply["via"], "copied when written, so it outlives the sign-in")

	rr, out = f.doWithHeaders(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "agent", body: `{"body":"again"}`, contentType: "application/json"}, mcp)
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Equal(t, "MCP", out["via"], "a sign-in that is gone falls back to MCP")
	rr, out = f.doWithHeaders(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "pat", body: `{"body":"pat"}`, contentType: "application/json"}, mcp)
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Equal(t, "MCP", out["via"])
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "pat", body: `{"body":"api"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Nil(t, out["via"], "a bearer request that is not the MCP server writes no via")
}

func TestResolveWritesEventLines(t *testing.T) {
	f, buf := eventFixture(t)
	f.deployDrop(t, "alice", "ev-r")
	id := f.commentOn(t, "ev-r", "bob", "fix it")
	buf.Reset()
	rr, _ := f.do(t, putJSON(resolvedPath("ev-r", id), "bob"))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	got := events(buf)
	require.Len(t, got, 1)
	require.Equal(t, "comment.resolve", got[0]["event"])
	require.Equal(t, id, got[0]["target"])
	require.Equal(t, map[string]any{"author": "BOB", "drop": "ev-r"}, got[0]["details"])

	buf.Reset()
	rr, _ = f.do(t, putJSON(resolvedPath("ev-r", id), "alice"))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Empty(t, events(buf), "a resolve that changed nothing is not an event")

	buf.Reset()
	rr, _ = f.do(t, call{method: "DELETE", path: resolvedPath("ev-r", id), user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	got = events(buf)
	require.Len(t, got, 1)
	require.Equal(t, "comment.reopen", got[0]["event"])
}

// TestChangeRequests walks design 2026-10-24 section 15 through the API: the type is set when a
// comment is written, a reply cannot be one, only a change request is resolved, and only open change
// requests are listed as unresolved and counted on the drop.
func TestChangeRequests(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	post := func(body string) (int, map[string]any) {
		rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "bob", body: body})
		return rr.Code, out
	}
	code, out := post(`{"body":"nice work"}`)
	require.Equal(t, 201, code, out)
	require.Equal(t, false, out["changeRequest"])
	praise := out["id"].(string)
	code, out = post(`{"body":"make March blue","changeRequest":true}`)
	require.Equal(t, 201, code, out)
	require.Equal(t, true, out["changeRequest"])
	fix := out["id"].(string)

	code, out = post(`{"body":"agreed","parentId":"` + fix + `","changeRequest":true}`)
	require.Equal(t, 400, code, "a reply is never a change request: %v", out)

	rr, _ := f.do(t, putJSON(resolvedPath("talk", praise), "alice"))
	require.Equal(t, 400, rr.Code, "a comment is not resolved: %s", rr.Body.String())
	rr, _ = f.do(t, call{method: "DELETE", path: resolvedPath("talk", praise), user: "alice"})
	require.Equal(t, 400, rr.Code, "nor reopened: %s", rr.Body.String())

	rr, page := f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments?openChangeRequests=true", user: "bob"})
	require.Equal(t, 200, rr.Code)
	items := page["items"].([]any)
	require.Len(t, items, 1)
	require.Equal(t, fix, items[0].(map[string]any)["id"])
	_, drop := f.do(t, call{method: "GET", path: "/api/v1/drops/talk", user: "bob"})
	require.Equal(t, float64(1), socialOf(t, drop)["openChangeRequests"])

	rr, _ = f.do(t, putJSON(resolvedPath("talk", fix), "alice"))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	_, drop = f.do(t, call{method: "GET", path: "/api/v1/drops/talk", user: "bob"})
	require.Equal(t, float64(0), socialOf(t, drop)["openChangeRequests"])
}
