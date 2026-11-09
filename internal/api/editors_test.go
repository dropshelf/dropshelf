package api

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// grant adds email to the drop with role straight through the store, so these tests do not depend on
// the people routes.
func (f *fixture) grant(t *testing.T, slugName, email, role string) {
	t.Helper()
	d, err := f.st.Drops().GetBySlug(context.Background(), slugName)
	require.NoError(t, err)
	require.NoError(t, f.st.Grants().Add(context.Background(), &store.Grant{DropID: d.ID, Email: email, Role: role, AddedBy: d.OwnerID, AddedAt: f.now}))
}

// TestEditorEditsAndDoesNotAdminister walks design 2026-10-04 section 7.2 for an editor on a
// restricted drop: every edit-level route answers, every administer-level route is a 403 that says so.
func TestEditorEditsAndDoesNotAdminister(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "team")
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/drops/team", user: "alice", body: `{"visibility":"restricted"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	f.grant(t, "team", "bob@example.com", store.RoleEditor)

	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/team", user: "bob"})
	require.Equal(t, 200, rr.Code, "an editor sees a restricted drop")
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/drops/team", user: "bob", body: `{"retention":"30d"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/drops/team", user: "bob", body: `{"slug":"team-two"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())

	rr, out := f.do(t, call{method: "PATCH", path: "/api/v1/drops/team-two", user: "bob", body: `{"visibility":"public"}`})
	require.Equal(t, 403, rr.Code)
	require.Equal(t, "Only the owner or an admin can do this.", out["detail"])
	rr, out = f.do(t, call{method: "DELETE", path: "/api/v1/drops/team-two", user: "bob"})
	require.Equal(t, 403, rr.Code)
	require.Equal(t, "Only the owner or an admin can do this.", out["detail"])
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/team-two/people", user: "bob"})
	require.Equal(t, 403, rr.Code, "the people list is the owner's")
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/team-two/people", user: "bob", body: `{"email":"x@example.com"}`})
	require.Equal(t, 403, rr.Code, "an editor does not share")
}

// TestEditorRedeploysAndPublishes: the two things an editor exists for.
func TestEditorRedeploysAndPublishes(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "shipit")
	f.grant(t, "shipit", "bob@example.com", store.RoleEditor)

	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/shipit/deploys?publish=false", user: "bob",
		body: zipOf(t, map[string]string{"index.html": "<h1>bob's draft</h1>"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	draftID := out["deploy"].(map[string]any)["id"].(string)
	f.svc.Wait()
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/shipit/deploys/" + draftID + "/publish", user: "bob", contentType: publishContentType})
	require.Equal(t, 200, rr.Code, rr.Body.String())

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/shipit/deploys", user: "bob",
		body: zipOf(t, map[string]string{"index.html": "<h1>live</h1>"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	f.svc.Wait()
}

// TestEditorMayNotDeleteAnotherMembersComment: only the author and admins delete a comment; an
// editor's moderation is resolving.
func TestEditorMayNotDeleteAnotherMembersComment(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "talk")
	f.users["carol"] = f.principalLike(t, "bob", "CAROL", "carol@example.com")
	f.grant(t, "talk", "carol@example.com", store.RoleEditor)
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/talk/comments", user: "bob", body: `{"body":"hello"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/talk/comments/" + out["id"].(string), user: "carol"})
	require.Equal(t, 403, rr.Code, "an editor may not delete another member's comment")
}

// TestEditorPatchWithVisibilityChangesNothing: a PATCH is all or nothing, so an editor's body that
// also names visibility is refused before its retention half is written.
func TestEditorPatchWithVisibilityChangesNothing(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "both")
	f.grant(t, "both", "bob@example.com", store.RoleEditor)
	_, before := f.do(t, call{method: "GET", path: "/api/v1/drops/both", user: "alice"})
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/drops/both", user: "bob", body: `{"retention":"forever","visibility":"restricted"}`})
	require.Equal(t, 403, rr.Code)
	_, after := f.do(t, call{method: "GET", path: "/api/v1/drops/both", user: "alice"})
	require.Equal(t, before["retention"], after["retention"], "the retention half was not applied")
	require.Equal(t, before["visibility"], after["visibility"])
}

// TestViewerIsSightOnly: a viewer grant opens a restricted drop and nothing else.
func TestViewerIsSightOnly(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "seen")
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/drops/seen", user: "alice", body: `{"visibility":"restricted"}`})
	require.Equal(t, 200, rr.Code)
	f.grant(t, "seen", "bob@example.com", store.RoleViewer)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/seen", user: "bob"})
	require.Equal(t, 200, rr.Code)
	rr, out := f.do(t, call{method: "PATCH", path: "/api/v1/drops/seen", user: "bob", body: `{"retention":"30d"}`})
	require.Equal(t, 403, rr.Code)
	require.Equal(t, "Only the owner, an editor or an admin can do this.", out["detail"])
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/seen/deploys", user: "bob",
		body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	require.Equal(t, 403, rr.Code, "a viewer does not deploy")
}

// TestEditorManagesTheDropsData: export and wipe are edits (design 2026-10-04 section 7.1).
func TestEditorManagesTheDropsData(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "data")
	f.seedDocs(t, "data", "votes", 2)
	f.grant(t, "data", "bob@example.com", store.RoleEditor)
	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/drops/data/db/votes/export", user: "bob"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/data/db/votes", user: "bob"})
	require.Equal(t, 204, rr.Code, rr.Body.String())
}

// TestViewerMayNotDeleteAnotherMembersComment: moderation needs edit, not sight.
func TestViewerMayNotDeleteAnotherMembersComment(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "chat")
	f.users["carol"] = f.principalLike(t, "bob", "CAROL", "carol@example.com")
	f.grant(t, "chat", "carol@example.com", store.RoleViewer)
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/chat/comments", user: "bob", body: `{"body":"hi"}`})
	require.Equal(t, 201, rr.Code)
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/chat/comments/" + out["id"].(string), user: "carol"})
	require.Equal(t, 403, rr.Code)
}

// TestEditorTicketsAndARemovedEditorsTicket: an editor may ask for an upload ticket for the drop, and
// a ticket whose editor was removed before the upload is refused as a changed drop.
func TestEditorTicketsAndARemovedEditorsTicket(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "tick")
	f.grant(t, "tick", "bob@example.com", store.RoleEditor)
	tk := f.ticket(t, "bob", `{"slug": "tick"}`)
	require.Equal(t, false, tk["newDrop"], "a ticket for the existing drop, not a taken name")

	d, err := f.st.Drops().GetBySlug(context.Background(), "tick")
	require.NoError(t, err)
	require.NoError(t, f.st.Grants().Remove(context.Background(), d.ID, "bob@example.com"))
	rr, out := f.uploadWith(t, tk["ticket"].(string), "application/zip", zipOf(t, map[string]string{"index.html": "x"}))
	require.Equal(t, 409, rr.Code, rr.Body.String())
	require.Contains(t, out["detail"], "no longer yours to edit")
}

// TestAnEditorExtendsRetentionButNeverShortensIt: a shorter retention would let an editor schedule
// the drop's deletion, which only the owner and admins may do. An editor's change stands when the new
// expiry is not earlier than the current one.
func TestAnEditorExtendsRetentionButNeverShortensIt(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "keep")
	f.grant(t, "keep", "bob@example.com", store.RoleEditor)
	_, before := f.do(t, call{method: "GET", path: "/api/v1/drops/keep", user: "alice"})

	rr, out := f.do(t, call{method: "PATCH", path: "/api/v1/drops/keep", user: "bob", body: `{"retention":"1d"}`})
	require.Equal(t, 403, rr.Code, rr.Body.String())
	require.Equal(t, "An editor may extend a drop's retention but not shorten it. Ask the owner or an admin.", out["detail"])
	_, after := f.do(t, call{method: "GET", path: "/api/v1/drops/keep", user: "alice"})
	require.Equal(t, before["expiresAt"], after["expiresAt"], "nothing was written")

	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/drops/keep", user: "bob", body: `{"retention":"30d"}`})
	require.Equal(t, 200, rr.Code, "longer is allowed")
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/drops/keep", user: "bob", body: `{"retention":"7d"}`})
	require.Equal(t, 403, rr.Code, "back to 7d would be earlier than the 30d just set")
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/drops/keep", user: "bob", body: `{"retention":"forever"}`})
	require.Equal(t, 200, rr.Code, "forever is never earlier")
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/drops/keep", user: "bob", body: `{"retention":"365d"}`})
	require.Equal(t, 403, rr.Code, "any end is earlier than forever")

	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/drops/keep", user: "alice", body: `{"retention":"1d"}`})
	require.Equal(t, 200, rr.Code, "the owner may shorten")
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/drops/keep", user: "admin", body: `{"retention":"1d"}`})
	require.Equal(t, 200, rr.Code, "and an admin")
}
