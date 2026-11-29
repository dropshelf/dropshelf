package api

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

func commentPath(slugName, id string) string {
	return "/api/v1/drops/" + slugName + "/comments/" + id
}

func patchComment(slugName, id, user, body string) call {
	return call{method: "PATCH", path: commentPath(slugName, id), user: user, body: body}
}

// TestOnlyTheAuthorEditsAComment: not the drop's owner, an editor or an admin, and someone who cannot
// see the drop gets the usual 404.
func TestOnlyTheAuthorEditsAComment(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	f.users["ed"] = f.principalLike(t, "bob", "ED", "ed@example.com")
	f.grant(t, "talk", "ed@example.com", store.RoleEditor)
	id := f.commentOn(t, "talk", "bob", "fix it")
	for _, user := range []string{"alice", "ed", "admin"} {
		rr, _ := f.do(t, patchComment("talk", id, user, `{"body":"theirs now"}`))
		require.Equal(t, 403, rr.Code, "%s editing: %s", user, rr.Body.String())
	}
	rr, out := f.do(t, patchComment("talk", id, "bob", `{"body":"  fix the header  "}`))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, "fix the header", out["body"], "trimmed as when written")
	require.NotNil(t, out["editedAt"])
	require.Equal(t, true, out["changeRequest"], "a field left out keeps its value")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/talk/comments", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	got := out["items"].([]any)[0].(map[string]any)
	require.Equal(t, "fix the header", got["body"])
	require.NotNil(t, got["editedAt"])
}

func TestAnUneditedCommentHasNoEditedAt(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "bob", body: `{"body":"hi"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Contains(t, out, "editedAt")
	require.Nil(t, out["editedAt"])

	rr, out = f.do(t, patchComment("talk", out["id"].(string), "bob", `{"body":"hi"}`))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Nil(t, out["editedAt"], "saving the same text changes nothing")
}

func TestAnEditIsCheckedAsAComment(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	id := f.commentOn(t, "talk", "bob", "fix it")
	for _, body := range []string{`{"body":"   "}`, `{"body":"a\u0000b"}`, `not json`,
		`{"mentions":["A","B","C","D","E","F","G","H","I","J","K"]}`} {
		rr, _ := f.do(t, patchComment("talk", id, "bob", body))
		require.Equal(t, 400, rr.Code, "%s: %s", body, rr.Body.String())
	}
	rr, _ := f.do(t, patchComment("talk", "01ARZ3NDEKTSV4RRFFQ69G5FAV", "bob", `{"body":"x"}`))
	require.Equal(t, 404, rr.Code, rr.Body.String())
}

// TestAnEditSwitchesAChangeRequest: both ways on a top-level comment, never on a reply, and a
// resolved change request made a plain comment loses its resolution.
func TestAnEditSwitchesAChangeRequest(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	id := f.commentOn(t, "talk", "bob", "fix it")
	rr, _ := f.do(t, putJSON(resolvedPath("talk", id), "alice"))
	require.Equal(t, 200, rr.Code, rr.Body.String())

	rr, out := f.do(t, patchComment("talk", id, "bob", `{"changeRequest":false}`))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, false, out["changeRequest"])
	require.Nil(t, out["resolved"], "only a change request is resolved")
	require.Equal(t, "fix it", out["body"])

	rr, out = f.do(t, patchComment("talk", id, "bob", `{"changeRequest":true}`))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, true, out["changeRequest"])
	require.Nil(t, out["resolved"], "it comes back open")

	rr, reply := f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "alice", body: `{"body":"on it","parentId":"` + id + `"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	rid := reply["id"].(string)
	rr, _ = f.do(t, patchComment("talk", rid, "alice", `{"changeRequest":true}`))
	require.Equal(t, 400, rr.Code, "a reply is never a change request: %s", rr.Body.String())
	rr, out = f.do(t, patchComment("talk", rid, "alice", `{"body":"done","changeRequest":false}`))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, "done", out["body"])
	require.Equal(t, id, out["parentId"], "a reply is answered alone")
	require.NotNil(t, out["editedAt"])
}

// TestAnEditTellsOnlyThoseNewlyMentioned: someone tagged before hears nothing more, someone tagged by
// the edit hears of a mention, and nobody else is told of an edit.
func TestAnEditTellsOnlyThoseNewlyMentioned(t *testing.T) {
	f := newFixture(t)
	f.users["kari"] = f.principalLike(t, "bob", "KARI", "kari@example.com")
	f.users["vic"] = f.principalLike(t, "bob", "VIC", "vic@example.com")
	f.deployDrop(t, "alice", "talk")
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "bob", body: `{"body":"@KARI look","mentions":["KARI"]}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	id := out["id"].(string)
	before := map[string]int{}
	for _, u := range []string{"alice", "kari", "vic"} {
		before[u] = len(f.notificationsOf(t, u))
	}

	rr, out = f.do(t, patchComment("talk", id, "bob", `{"body":"@KARI @VIC look again","mentions":["KARI","VIC"]}`))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Len(t, out["mentions"].([]any), 2)
	require.Equal(t, before["alice"], len(f.notificationsOf(t, "alice")), "the owner is not told of an edit")
	require.Equal(t, before["kari"], len(f.notificationsOf(t, "kari")), "a mention kept is not told again")
	require.Equal(t, []string{"vic"}, f.told(t, []string{"vic"}, "talk", store.NotifyMention, "BOB"))
	vic := f.notificationsOf(t, "vic")[0]
	require.Equal(t, "@KARI @VIC look again", vic["excerpt"], "the excerpt is of the edited text")

	rr, out = f.do(t, patchComment("talk", id, "bob", `{"body":"look","mentions":[]}`))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Empty(t, out["mentions"].([]any))
}
