package api

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Every top-level comment has a number on its drop, and the comment routes take it in place of the
// id (design 2026-11-14 section 1.1).

func TestCommentsCarryNumber(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	first := f.commentOn(t, "talk", "bob", "one")
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "bob", body: `{"body":"two"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Equal(t, float64(2), out["number"])
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "bob", body: `{"body":"a reply","parentId":"` + first + `"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Nil(t, out["number"], "a reply has no number")
	require.NotContains(t, out, "pinNumber")

	rr, page := f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments", user: "bob"})
	require.Equal(t, 200, rr.Code)
	items := page["items"].([]any)
	top := items[0].(map[string]any)
	require.Equal(t, float64(1), top["number"])
	require.Nil(t, top["replies"].([]any)[0].(map[string]any)["number"])
}

func TestCommentRoutesTakeANumber(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	f.deployDrop(t, "alice", "other")
	f.commentOn(t, "talk", "bob", "one")
	second := f.commentOn(t, "talk", "bob", "two")
	otherFirst := f.commentOn(t, "other", "bob", "elsewhere")

	rr, out := f.do(t, putJSON(resolvedPath("talk", "2"), "alice"))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, second, out["id"])
	require.NotNil(t, out["resolved"])

	rr, out = f.do(t, putJSON(resolvedPath("other", "1"), "alice"))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, otherFirst, out["id"], "a number is the drop's own")

	rr, _ = f.do(t, putJSON(resolvedPath("talk", "99"), "alice"))
	require.Equal(t, 404, rr.Code)

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/talk/comments/2", user: "bob"})
	require.Equal(t, 204, rr.Code, rr.Body.String())
	rr, _ = f.do(t, putJSON(resolvedPath("talk", "2"), "alice"))
	require.Equal(t, 404, rr.Code, "a deleted comment's number finds nothing")
}

func TestReplyParentTakesANumber(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	first := f.commentOn(t, "talk", "bob", "one")
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "alice", body: `{"body":"ok","parentId":"1"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Equal(t, first, out["parentId"])
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "alice", body: `{"body":"ok","parentId":"7"}`})
	require.Equal(t, 400, rr.Code, "a number with no comment is no parent")
}
