package mcpserver

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func commentsOf(t *testing.T, res map[string]any) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, it := range res["items"].([]any) {
		out = append(out, it.(map[string]any))
	}
	return out
}

// TestCommentToolsRoundTrip is the agent's side of the review loop (design 2026-10-24 section 7):
// list the unresolved comments, reply, resolve with nothing but the comment's id, and reopen.
func TestCommentToolsRoundTrip(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "board", map[string]string{"index.html": "a"})
	h.apiCall(t, "bob", "POST", "/api/v1/drops/board/comments", strings.NewReader(`{"body":"make March blue","changeRequest":true}`), "application/json", 201)
	// Praise is conversation, not work, so the default listing leaves it out (design 2026-10-24 section 15).
	h.apiCall(t, "bob", "POST", "/api/v1/drops/board/comments", strings.NewReader(`{"body":"love the colours"}`), "application/json", 201)
	alice := h.session(t, "alice")

	res := call(t, alice, "list_comments", map[string]any{"slug": "board"})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "1 open change request on board", text(res))
	items := commentsOf(t, res.StructuredContent.(map[string]any))
	require.Len(t, items, 1)
	id := items[0]["id"].(string)
	require.Equal(t, "make March blue", items[0]["body"])

	res = call(t, alice, "reply_to_comment", map[string]any{"slug": "board", "comment_id": id, "body": "Fixed in v2: March is blue."})
	require.False(t, res.IsError, text(res))
	res = call(t, alice, "reply_to_comment", map[string]any{"slug": "board", "comment_id": id, "resolve": true})
	require.False(t, res.IsError, text(res))
	require.NotNil(t, res.StructuredContent.(map[string]any)["resolved"], "resolve with no body resolves, and answers the comment")

	res = call(t, alice, "list_comments", map[string]any{"slug": "board"})
	require.Empty(t, commentsOf(t, res.StructuredContent.(map[string]any)))
	res = call(t, alice, "list_comments", map[string]any{"slug": "board", "all": true})
	require.Equal(t, "2 comments on board", text(res), "all of them: the change request and the praise")
	items = commentsOf(t, res.StructuredContent.(map[string]any))
	require.Len(t, items, 2)
	require.Equal(t, "ALICE", items[0]["resolved"].(map[string]any)["by"].(map[string]any)["id"])
	reply := items[0]["replies"].([]any)[0].(map[string]any)
	require.Equal(t, "MCP", reply["via"], "the harness's bearer principals carry no grant")

	res = call(t, alice, "reply_to_comment", map[string]any{"slug": "board", "comment_id": id, "reopen": true})
	require.False(t, res.IsError, text(res))
	require.Nil(t, res.StructuredContent.(map[string]any)["resolved"])
	res = call(t, alice, "list_comments", map[string]any{"slug": "board"})
	require.Len(t, commentsOf(t, res.StructuredContent.(map[string]any)), 1)
}

// TestCommentToolsTakeANumber: an agent can name a comment by the number people see (design
// 2026-11-14 section 1.1).
func TestCommentToolsTakeANumber(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "board", map[string]string{"index.html": "a"})
	h.apiCall(t, "bob", "POST", "/api/v1/drops/board/comments", strings.NewReader(`{"body":"make March blue","changeRequest":true}`), "application/json", 201)
	alice := h.session(t, "alice")
	res := call(t, alice, "list_comments", map[string]any{"slug": "board"})
	require.Equal(t, float64(1), commentsOf(t, res.StructuredContent.(map[string]any))[0]["number"])
	res = call(t, alice, "reply_to_comment", map[string]any{"slug": "board", "comment_id": "1", "body": "Fixed in v2."})
	require.False(t, res.IsError, text(res))
	res = call(t, alice, "reply_to_comment", map[string]any{"slug": "board", "comment_id": "1", "resolve": true})
	require.False(t, res.IsError, text(res))
	require.NotNil(t, res.StructuredContent.(map[string]any)["resolved"])
}

func TestResolveCommentNeedsTheRight(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "board", map[string]string{"index.html": "a"})
	h.apiCall(t, "alice", "POST", "/api/v1/drops/board/comments", strings.NewReader(`{"body":"a note","changeRequest":true}`), "application/json", 201)
	bob := h.session(t, "bob")
	res := call(t, bob, "list_comments", map[string]any{"slug": "board"})
	id := commentsOf(t, res.StructuredContent.(map[string]any))[0]["id"].(string)
	res = call(t, bob, "reply_to_comment", map[string]any{"slug": "board", "comment_id": id, "resolve": true})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "Forbidden")
	require.Equal(t, float64(403), res.StructuredContent.(map[string]any)["status"])
}

func TestDeployAndGetMentionUnresolved(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "board", map[string]string{"index.html": "a"})
	alice := h.session(t, "alice")
	res := call(t, alice, "get_drop", map[string]any{"slug": "board"})
	require.NotContains(t, text(res), "change request")

	h.apiCall(t, "bob", "POST", "/api/v1/drops/board/comments", strings.NewReader(`{"body":"one","changeRequest":true}`), "application/json", 201)
	res = call(t, alice, "get_drop", map[string]any{"slug": "board"})
	require.True(t, strings.HasSuffix(text(res), " 1 open change request on this drop; list_comments reads them."), text(res))

	h.apiCall(t, "bob", "POST", "/api/v1/drops/board/comments", strings.NewReader(`{"body":"two","changeRequest":true}`), "application/json", 201)
	res = call(t, alice, "write_drop_files", map[string]any{"slug": "board", "base": liveVersionID(t, h, "board"), "note": "b", "files": []map[string]any{{"path": "index.html", "content": "b"}}})
	require.False(t, res.IsError, text(res))
	require.True(t, strings.HasSuffix(text(res), " 2 open change requests on this drop; list_comments reads them."), text(res))
}

// A page of comments that is not the last says so, so "2 unresolved comments" is not read as the
// drop's whole count.
func TestListCommentsSaysWhenThereIsMore(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "board", map[string]string{"index.html": "a"})
	for _, b := range []string{"one", "two", "three"} {
		h.apiCall(t, "bob", "POST", "/api/v1/drops/board/comments", strings.NewReader(`{"body":"`+b+`","changeRequest":true}`), "application/json", 201)
	}
	res := call(t, h.session(t, "alice"), "list_comments", map[string]any{"slug": "board", "limit": 2})
	require.False(t, res.IsError, text(res))
	require.True(t, strings.HasPrefix(text(res), "2 open change requests on this page of board; more with cursor "), text(res))
}

// TestAddCommentWritesAChangeRequest: an agent that reviewed a drop leaves what it found with a
// tool, and the next agent's list_comments reads it (MCP loop run one, 2026-11-24).
func TestAddCommentWritesAChangeRequest(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "board", map[string]string{"index.html": "a"})
	bob := h.session(t, "bob")

	res := call(t, bob, "add_comment", map[string]any{"slug": "board", "body": "The total is cut off on a phone.", "change_request": true})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "change request #1 written on board", text(res))
	made := res.StructuredContent.(map[string]any)
	require.Equal(t, true, made["changeRequest"])
	require.Equal(t, "MCP", made["via"])
	require.Equal(t, "BOB", made["author"].(map[string]any)["id"])

	res = call(t, bob, "add_comment", map[string]any{"slug": "board", "body": "Nice colours."})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "comment #2 written on board", text(res))
	require.Equal(t, false, res.StructuredContent.(map[string]any)["changeRequest"])

	alice := h.session(t, "alice")
	res = call(t, alice, "list_comments", map[string]any{"slug": "board"})
	items := commentsOf(t, res.StructuredContent.(map[string]any))
	require.Len(t, items, 1, "only the change request is open work")
	require.Equal(t, "The total is cut off on a phone.", items[0]["body"])

	res = call(t, bob, "add_comment", map[string]any{"slug": "nope", "body": "x"})
	require.True(t, res.IsError)
	require.Equal(t, "no such drop: nope", text(res))
	res = call(t, bob, "add_comment", map[string]any{"slug": "board", "body": ""})
	require.True(t, res.IsError, "the API's refusal of an empty body is the tool error")
}

// TestAReplysAnswerHasNoNumber: only a top-level comment is numbered, so a reply's answer leaves the
// field out, where a null read as something missing.
func TestAReplysAnswerHasNoNumber(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "board", map[string]string{"index.html": "a"})
	h.apiCall(t, "bob", "POST", "/api/v1/drops/board/comments", strings.NewReader(`{"body":"make March blue","changeRequest":true}`), "application/json", 201)
	alice := h.session(t, "alice")

	res := call(t, alice, "reply_to_comment", map[string]any{"slug": "board", "comment_id": "1", "body": "On it."})
	require.False(t, res.IsError, text(res))
	out := res.StructuredContent.(map[string]any)
	require.Equal(t, "On it.", out["body"])
	require.NotContains(t, out, "number")
}

// TestReplyCanResolveInTheSameCall: the fix's answer and the resolve are one call, as publish
// --resolve N=TEXT is in the CLI.
func TestReplyCanResolveInTheSameCall(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "board", map[string]string{"index.html": "a"})
	h.apiCall(t, "bob", "POST", "/api/v1/drops/board/comments", strings.NewReader(`{"body":"make March blue","changeRequest":true}`), "application/json", 201)
	h.apiCall(t, "bob", "POST", "/api/v1/drops/board/comments", strings.NewReader(`{"body":"love the colours"}`), "application/json", 201)
	alice := h.session(t, "alice")

	res := call(t, alice, "reply_to_comment", map[string]any{"slug": "board", "comment_id": "1", "body": "Fixed in v2.", "resolve": true})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "replied on board, and comment #1 is resolved", text(res))
	out := res.StructuredContent.(map[string]any)
	require.Equal(t, "Fixed in v2.", out["body"], "the answer is the reply, as without resolve")
	// The reply's own resolved is null, which reads as "not resolved": the comment it answered is
	// in the answer too, so nobody lists the comments to find out (MCP loop run two).
	on := out["resolvedComment"].(map[string]any)
	require.EqualValues(t, 1, on["number"])
	require.NotNil(t, on["resolved"])
	require.Equal(t, true, on["changeRequest"])
	res = call(t, alice, "list_comments", map[string]any{"slug": "board"})
	require.Empty(t, commentsOf(t, res.StructuredContent.(map[string]any)), "nothing is open any more")

	// Conversation is not resolved, and the refusal comes before anything is written: no reply says
	// "Thanks." on a comment the call could not resolve.
	res = call(t, alice, "reply_to_comment", map[string]any{"slug": "board", "comment_id": "2", "body": "Thanks.", "resolve": true})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "the comment was not resolved, and no reply was written: ")
	res = call(t, alice, "list_comments", map[string]any{"slug": "board", "all": true})
	items := commentsOf(t, res.StructuredContent.(map[string]any))
	require.Empty(t, items[1]["replies"], "no reply was written")

	// A reply can reopen: the fix did not hold, and the answer names the comment it reopened.
	res = call(t, alice, "reply_to_comment", map[string]any{"slug": "board", "comment_id": "1", "body": "Still grey on mobile.", "reopen": true})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "replied on board, and comment #1 is reopened", text(res))
	require.Nil(t, res.StructuredContent.(map[string]any)["reopenedComment"].(map[string]any)["resolved"])

	res = call(t, alice, "reply_to_comment", map[string]any{"slug": "board", "comment_id": "1", "resolve": true, "reopen": true})
	require.True(t, res.IsError, "opposites are refused")
	res = call(t, alice, "reply_to_comment", map[string]any{"slug": "board", "comment_id": "1"})
	require.True(t, res.IsError, "nothing to do is refused")
}
