package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/obs"
)

// events returns every event record the fixture's logger wrote, newest last.
func events(buf *bytes.Buffer) []map[string]any {
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["msg"] == "event" {
			out = append(out, rec)
		}
	}
	return out
}

// eventFixture is a fixture whose API logger writes JSON into the returned buffer, so a test can read
// back the event lines a request produced.
func eventFixture(t *testing.T) (*fixture, *bytes.Buffer) {
	t.Helper()
	f := newFixture(t)
	var buf bytes.Buffer
	f.deps.Log = slog.New(slog.NewJSONHandler(&buf, nil))
	f.h = New(f.deps)
	return f, &buf
}

// TestEveryWriteRouteEmitsOneEvent walks the route table. Every route that is not a GET is either
// driven here and seen to emit its event, or listed as exempt with the reason. A new write route that
// is in neither list fails, so nobody adds one without deciding.
func TestEveryWriteRouteEmitsOneEvent(t *testing.T) {
	f, buf := eventFixture(t)

	exempt := map[string]string{
		"likeSite": "a reaction, not a change anyone asks about", "unlikeSite": "same",
		"bookmarkSite": "private to the member", "unbookmarkSite": "same",
		"addComment": "content, listed on the site itself", "updateMe": "a bio", "putAvatar": "a picture", "deleteAvatar": "same",
	}
	site := zipOf(t, map[string]string{"index.html": "<h1>hi</h1>"})
	// Later cases name ids that earlier answers carried: the draft to publish, the token to revoke,
	// the comment to delete.
	var draftID, tokenID, commentID string
	cases := []struct {
		op     string
		setup  func() // runs before the buffer is reset, so its own writes are not counted
		call   func() call
		event  string
		target func() string
		keep   func(out map[string]any)
	}{
		{op: "createSite", call: func() call {
			return call{method: "POST", path: "/api/v1/sites?slug=ev-one", user: "alice", body: site, contentType: "application/zip"}
		}, event: "site.create", target: func() string { return "ev-one" }},
		{op: "redeploySite", call: func() call {
			return call{method: "POST", path: "/api/v1/sites/ev-one/deploys?publish=false", user: "alice", body: site, contentType: "application/zip"}
		}, event: "site.draft", target: func() string { return "ev-one" },
			keep: func(out map[string]any) { draftID = out["deploy"].(map[string]any)["id"].(string) }},
		{op: "publishVersion", call: func() call {
			return call{method: "POST", path: "/api/v1/sites/ev-one/deploys/" + draftID + "/publish", user: "alice", contentType: publishContentType}
		}, event: "site.publish", target: func() string { return "ev-one" }},
		{op: "updateSite", call: func() call {
			return call{method: "PATCH", path: "/api/v1/sites/ev-one", user: "alice", body: `{"retention":"pinned"}`}
		}, event: "site.retention", target: func() string { return "ev-one" }},
		{op: "addViewer", call: func() call {
			return call{method: "POST", path: "/api/v1/sites/ev-one/viewers", user: "alice", body: `{"email":"c@example.com"}`}
		}, event: "grant.add", target: func() string { return "c@example.com" }},
		{op: "removeViewer", call: func() call {
			return call{method: "DELETE", path: "/api/v1/sites/ev-one/viewers/C@Example.com", user: "alice"}
		}, event: "grant.remove", target: func() string { return "c@example.com" }},
		{op: "deleteComment", setup: func() {
			rr, out := f.do(t, call{method: "POST", path: "/api/v1/sites/ev-one/comments", user: "bob", body: `{"body":"hi"}`})
			require.Equal(t, 201, rr.Code, rr.Body.String())
			commentID = out["id"].(string)
		}, call: func() call {
			return call{method: "DELETE", path: "/api/v1/sites/ev-one/comments/" + commentID, user: "alice"}
		}, event: "comment.delete", target: func() string { return commentID }},
		{op: "createToken", call: func() call {
			return call{method: "POST", path: "/api/v1/tokens", user: "alice", body: `{"name":"t"}`}
		}, event: "token.create", target: func() string { return tokenID },
			keep: func(out map[string]any) { tokenID = out["id"].(string) }},
		{op: "deleteToken", call: func() call {
			return call{method: "DELETE", path: "/api/v1/tokens/" + tokenID, user: "alice"}
		}, event: "token.revoke", target: func() string { return tokenID }},
		{op: "updateUser", call: func() call {
			return call{method: "PATCH", path: "/api/v1/admin/users/BOB", user: "admin", body: `{"disabled":true}`}
		}, event: "user.disable", target: func() string { return "BOB" }},
		{op: "deleteSite", call: func() call {
			return call{method: "DELETE", path: "/api/v1/sites/ev-one", user: "alice"}
		}, event: "site.delete", target: func() string { return "ev-one" }},
	}
	covered := map[string]bool{}
	for _, c := range cases {
		if c.setup != nil {
			c.setup()
		}
		buf.Reset()
		cl := c.call()
		rr, out := f.do(t, cl)
		require.Less(t, rr.Code, 300, "%s: %s", c.op, rr.Body.String())
		if c.keep != nil {
			c.keep(out)
		}
		// The event fires on the answer, not on the finished deploy, so it is already in the buffer.
		// The wait is for the next case: a second upload, a publish and a delete all refuse a site
		// that still has a pending deploy.
		f.svc.Wait()
		got := events(buf)
		require.Len(t, got, 1, "%s emitted %d events", c.op, len(got))
		require.Equal(t, c.event, got[0]["event"], c.op)
		require.Equal(t, "user", got[0]["actor_kind"], c.op)
		require.Equal(t, f.users[cl.user].UserID, got[0]["actor"], c.op)
		require.Equal(t, "web", got[0]["source"], c.op)
		require.Equal(t, c.target(), got[0]["target"], c.op)
		require.NotEmpty(t, got[0]["target_kind"], c.op)
		require.NotEmpty(t, got[0]["ip"], c.op)
		covered[c.op] = true
	}
	for _, rt := range f.h.(*routedHandler).routes {
		if rt.method == "GET" {
			continue
		}
		if _, ok := exempt[rt.operationID]; ok {
			continue
		}
		require.True(t, covered[rt.operationID], "write route %s is neither covered nor exempt", rt.operationID)
	}
}

func TestPatchSiteEmitsOneEventPerFieldWrite(t *testing.T) {
	f, buf := eventFixture(t)
	f.deploySite(t, "alice", "ev-two")
	buf.Reset()

	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/sites/ev-two", user: "alice", body: `{"slug":"ev-three","visibility":"private","retention":"pinned"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	got := events(buf)
	require.Len(t, got, 3)
	require.Equal(t, "site.rename", got[0]["event"])
	require.Equal(t, "ev-three", got[0]["target"])
	require.Equal(t, map[string]any{"from": "ev-two", "to": "ev-three"}, got[0]["details"])
	require.Equal(t, "site.visibility", got[1]["event"])
	require.Equal(t, "ev-three", got[1]["target"])
	require.Equal(t, map[string]any{"from": "public", "to": "private"}, got[1]["details"])
	require.Equal(t, "site.retention", got[2]["event"])
	require.Equal(t, map[string]any{"from": "30d", "to": "pinned"}, got[2]["details"])

	// A field sent at the value the site already has is still written, so it is still an event. The
	// slug is the exception because it is not written: a rename to the current name is skipped.
	buf.Reset()
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/ev-three", user: "alice", body: `{"slug":"ev-three","visibility":"private","retention":"pinned"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	got = events(buf)
	require.Len(t, got, 2)
	require.Equal(t, "site.visibility", got[0]["event"])
	require.Equal(t, map[string]any{"from": "private", "to": "private"}, got[0]["details"])
	require.Equal(t, "site.retention", got[1]["event"])
	require.Equal(t, map[string]any{"from": "pinned", "to": "pinned"}, got[1]["details"])
}

func TestDeleteCommentByAnotherEmitsAndByAuthorDoesNot(t *testing.T) {
	f, buf := eventFixture(t)
	f.deploySite(t, "alice", "ev-c")
	_, c := f.do(t, call{method: "POST", path: "/api/v1/sites/ev-c/comments", user: "bob", body: `{"body":"hi"}`})
	buf.Reset()
	rr, _ := f.do(t, call{method: "DELETE", path: "/api/v1/sites/ev-c/comments/" + c["id"].(string), user: "bob"})
	require.Equal(t, 204, rr.Code, rr.Body.String())
	require.Empty(t, events(buf), "an author deleting their own comment is not an event")

	_, c = f.do(t, call{method: "POST", path: "/api/v1/sites/ev-c/comments", user: "bob", body: `{"body":"again"}`})
	buf.Reset()
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/sites/ev-c/comments/" + c["id"].(string), user: "alice"})
	require.Equal(t, 204, rr.Code, rr.Body.String())
	got := events(buf)
	require.Len(t, got, 1)
	require.Equal(t, "comment.delete", got[0]["event"])
	require.Equal(t, "comment", got[0]["target_kind"])
	require.Equal(t, map[string]any{"author": "BOB", "site": "ev-c"}, got[0]["details"])
}

func TestPublishVersionEventNamesTheDeployAndItsVersion(t *testing.T) {
	f, buf := eventFixture(t)
	first := f.deploySite(t, "alice", "ev-p")
	// A published redeploy is site.deploy; the walk's redeploy is a draft.
	buf.Reset()
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/sites/ev-p/deploys", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "two"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	f.svc.Wait()
	got := events(buf)
	require.Len(t, got, 1)
	require.Equal(t, "site.deploy", got[0]["event"])
	require.Equal(t, map[string]any{"deploy": out["deploy"].(map[string]any)["id"], "version": float64(2)}, got[0]["details"])
	buf.Reset()

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/sites/ev-p/deploys/" + first + "/publish", user: "alice", contentType: publishContentType})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	got = events(buf)
	require.Len(t, got, 1)
	require.Equal(t, "site.publish", got[0]["event"])
	require.Equal(t, map[string]any{"deploy": first, "version": float64(1)}, got[0]["details"])

	// A refused publish writes nothing, so it says nothing: one already live, an id that does not
	// exist, and a deploy of a site the caller does not name.
	buf.Reset()
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/sites/ev-p/deploys/" + first + "/publish", user: "alice", contentType: publishContentType})
	require.Equal(t, 409, rr.Code, rr.Body.String())
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/sites/ev-p/deploys/NOPE/publish", user: "alice", contentType: publishContentType})
	require.Equal(t, 404, rr.Code, rr.Body.String())
	require.Empty(t, events(buf))
	other := f.deploySite(t, "alice", "ev-q")
	buf.Reset()
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/sites/ev-p/deploys/" + other + "/publish", user: "alice", contentType: publishContentType})
	require.Equal(t, 404, rr.Code, rr.Body.String())
	require.Empty(t, events(buf))
}

func TestDeleteTokenEventOnlyWhenATokenWasRevoked(t *testing.T) {
	f, buf := eventFixture(t)
	_, tok := f.do(t, call{method: "POST", path: "/api/v1/tokens", user: "alice", body: `{"name":"ci"}`})
	id := tok["id"].(string)

	// Bob cannot revoke Alice's token: a 404 and no event.
	buf.Reset()
	rr, _ := f.do(t, call{method: "DELETE", path: "/api/v1/tokens/" + id, user: "bob"})
	require.Equal(t, 404, rr.Code, rr.Body.String())
	require.Empty(t, events(buf))

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/tokens/" + id, user: "alice"})
	require.Equal(t, 204, rr.Code, rr.Body.String())
	got := events(buf)
	require.Len(t, got, 1)
	require.Equal(t, "token.revoke", got[0]["event"])
	require.Equal(t, "token", got[0]["target_kind"])
	require.Equal(t, id, got[0]["target"])
	require.Equal(t, "ALICE", got[0]["actor"])
}

func TestUpdateUserEmitsOnlyOnAChange(t *testing.T) {
	f, buf := eventFixture(t)
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/admin/users/BOB", user: "admin", body: `{"disabled":false}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Empty(t, events(buf), "enabling an enabled user changes nothing")

	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/admin/users/BOB", user: "admin", body: `{"disabled":true}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/admin/users/BOB", user: "admin", body: `{"disabled":true}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/admin/users/BOB", user: "admin", body: `{"disabled":false}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	got := events(buf)
	require.Len(t, got, 2)
	require.Equal(t, "user.disable", got[0]["event"])
	require.Equal(t, "user.enable", got[1]["event"])
	for _, e := range got {
		require.Equal(t, "user", e["target_kind"])
		require.Equal(t, "BOB", e["target"])
		require.Equal(t, "ADMIN", e["actor"])
		require.Equal(t, map[string]any{"email": "bob@example.com"}, e["details"])
	}
}

func TestClientSource(t *testing.T) {
	r := httptest.NewRequest("POST", "/", nil)
	require.Equal(t, obs.SourceWeb, clientSource(r, auth.Principal{Kind: auth.KindSession}))
	require.Equal(t, obs.SourceAPI, clientSource(r, auth.Principal{Kind: auth.KindToken}))
}

func TestEventForUpload(t *testing.T) {
	require.Equal(t, "site.draft", eventForUpload(true, true))
	require.Equal(t, "site.draft", eventForUpload(true, false))
	require.Equal(t, "site.create", eventForUpload(false, true))
	require.Equal(t, "site.deploy", eventForUpload(false, false))
}
