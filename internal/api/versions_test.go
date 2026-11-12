package api

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/store"
)

// publishContentType is what a session-authenticated publish has to declare. The route takes no
// body, but auth.SameOrigin refuses any unsafe method from a session whose Content-Type is not
// application/json or application/zip, which is the CSRF rule of spec section 10 and applies to
// every route alike. A bearer token skips the check entirely, which is why the guide's curl needs
// no header.
const publishContentType = "application/json"

func TestDraftUploadAndPublish(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	first := f.deployDrop(t, "alice", "vers")

	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/vers/deploys?publish=false", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "<h1>draft</h1>"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	// The 202 that accepts an upload renders the in-memory deploy the service has just built, so
	// this is the one place the number can be missing while every later read of the same row has it.
	// The drop's first deploy is v1, so this one is v2; a zero here is the field claiming to be
	// always present while answering nothing.
	require.Equal(t, float64(2), out["deploy"].(map[string]any)["version"],
		"the acceptance carries the number the driver assigned")
	draftID := out["deploy"].(map[string]any)["id"].(string)
	f.svc.Wait()

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/deploys/" + draftID, user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "ready", out["status"])
	require.NotNil(t, out["drop"], "a finished draft carries its drop, so a client learns where to publish it")
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/vers", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, first, out["currentDeploy"].(map[string]any)["id"], "the draft did not go live")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/vers/deploys", user: "bob"})
	require.Equal(t, 200, rr.Code, "any member who can see the drop can list its versions")
	items := out["items"].([]any)
	require.Len(t, items, 2)
	newest := items[0].(map[string]any)
	require.Equal(t, draftID, newest["id"], "newest first")
	require.Equal(t, "ready", newest["status"])
	require.Equal(t, false, newest["live"])
	require.Equal(t, false, newest["purged"])
	// The drop's live deploy was made first and is therefore v1; this draft is v2. The number is
	// asserted beside the address so a wrong one cannot hide inside a string. JSON numbers decode as
	// float64 through map[string]any, which is why the comparison is written that way.
	require.Equal(t, float64(2), newest["version"])
	require.Equal(t, "https://v2--vers.drop.example.com", newest["previewUrl"],
		"a version has an address of its own; the drop's own address always serves the live one")
	require.Equal(t, "ALICE", newest["createdBy"].(map[string]any)["id"])
	require.Equal(t, true, items[1].(map[string]any)["live"])
	require.Equal(t, first, items[1].(map[string]any)["id"])
	require.Equal(t, float64(1), items[1].(map[string]any)["version"])
	require.Equal(t, "https://v1--vers.drop.example.com", items[1].(map[string]any)["previewUrl"],
		"the live version is previewable too")

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/vers/deploys/" + draftID + "/publish", user: "bob", contentType: publishContentType})
	require.Equal(t, 403, rr.Code, "publishing is the manager's")
	require.Equal(t, "Forbidden", out["title"])
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/vers/deploys/" + draftID + "/publish", user: "alice", contentType: publishContentType})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, draftID, out["currentDeploy"].(map[string]any)["id"], "the answer is the drop as it now stands")

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/vers/deploys/" + draftID + "/publish", user: "alice", contentType: publishContentType})
	require.Equal(t, 409, rr.Code, "already live")
	require.Equal(t, "Already live", out["title"], "and it says which 409 it is")
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/vers/deploys/" + first + "/publish", user: "alice", contentType: publishContentType})
	require.Equal(t, 200, rr.Code, "and back to the first version")
	require.Equal(t, first, out["currentDeploy"].(map[string]any)["id"])

	// Publishing an older version is not only a pointer move: the drop serves that version's objects
	// again, which is what the deploy row identity below stands for.
	dep, err := f.st.Deploys().Get(ctx, first)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, dep.Status, "the older version is live again")
	require.Nil(t, dep.SupersededAt, "and no longer dated as superseded")
	dep, err = f.st.Deploys().Get(ctx, draftID)
	require.NoError(t, err)
	require.Equal(t, store.DeploySuperseded, dep.Status, "the one it replaced stepped down")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/vers/deploys", user: "alice"})
	require.Equal(t, 200, rr.Code)
	items = out["items"].([]any)
	live := 0
	for _, it := range items {
		if it.(map[string]any)["live"] == true {
			live++
			require.Equal(t, first, it.(map[string]any)["id"])
		}
	}
	require.Equal(t, 1, live, "exactly one version is marked live")

	// A purged version answers 410 and is marked so in the list.
	dep, err = f.st.Deploys().Get(ctx, draftID)
	require.NoError(t, err)
	now := f.now
	dep.PurgedAt = &now
	require.NoError(t, f.st.Deploys().Update(ctx, dep))
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/vers/deploys/" + draftID + "/publish", user: "alice", contentType: publishContentType})
	require.Equal(t, 410, rr.Code)
	require.Equal(t, "Version purged", out["title"])
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/vers/deploys", user: "alice"})
	require.Equal(t, 200, rr.Code, "a purged version is still history, so the list still answers")
	require.Equal(t, true, out["items"].([]any)[0].(map[string]any)["purged"])
	require.Nil(t, out["items"].([]any)[0].(map[string]any)["previewUrl"], "nothing to preview")

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/vers/deploys/01J000000000000000000000NO/publish", user: "alice", contentType: publishContentType})
	require.Equal(t, 404, rr.Code)
	require.Equal(t, "Not found", out["title"])
	f.pendingDeploy(t, "vers")
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/vers/deploys/" + first + "/publish", user: "alice", contentType: publishContentType})
	require.Equal(t, 409, rr.Code, "a pending deploy blocks publishing")
	require.Equal(t, "Deploy in progress", out["title"], "and it is not confused with the already-live 409")
}

func TestDraftCreateNeverPublishes(t *testing.T) {
	f := newFixture(t)
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops?type=site&slug=fresh&publish=false", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	id := out["deploy"].(map[string]any)["id"].(string)
	f.svc.Wait()
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/fresh", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Nil(t, out["currentDeploy"], "a drop whose only upload is a draft has nothing live")
	dep, err := f.st.Deploys().Get(context.Background(), id)
	require.NoError(t, err)
	require.Equal(t, store.DeployReady, dep.Status)

	// The one version there is answers the list, is not live, and is publishable: a first upload that
	// stayed a draft is a drop with a pointer still null, which is the case the pointer write in
	// deploy.swap has no live row to exclude on.
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/fresh/deploys", user: "alice"})
	require.Equal(t, 200, rr.Code)
	items := out["items"].([]any)
	require.Len(t, items, 1)
	require.Equal(t, false, items[0].(map[string]any)["live"])
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/fresh/deploys/" + id + "/publish", user: "alice", contentType: publishContentType})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, id, out["currentDeploy"].(map[string]any)["id"])
}

// TestPublishIsRefusedForEveryDeployErrorByTitle pins one status and one title per refusal the
// publish route can produce. Three of them are 409s, so a status-only assertion would pass on a
// handler that mapped all three to whichever case it reached first, and the client would be told to
// wait for a deploy that is not running.
func TestPublishStatusesAreDistinct(t *testing.T) {
	for _, c := range []struct {
		name   string
		err    error
		status int
		title  string
	}{
		{"purged", deploy.ErrVersionGone, 410, "Version purged"},
		{"already live", deploy.ErrAlreadyLive, 409, "Already live"},
		{"not a version", deploy.ErrNotAVersion, 409, "Not a version"},
		{"moved", deploy.ErrMoved, 409, "Drop changed"},
		{"pending", deploy.ErrPending, 409, "Deploy in progress"},
		{"drop deleted", deploy.ErrDropDeleted, 404, "Not found"},
		{"unknown deploy", store.ErrNotFound, 404, "Not found"},
	} {
		t.Run(c.name, func(t *testing.T) {
			status, title, detail := MapError(c.err)
			require.Equal(t, c.status, status)
			require.Equal(t, c.title, title)
			require.NotEqual(t, 500, status, "an unmapped error would fall through to a bare 500")
			if c.status != 404 {
				require.NotEmpty(t, detail, "a refusal a client can act on says what to do")
			}
		})
	}
}

// TestVersionsOfOneDropOnly is the leak the list must not have: two drops, each with two versions,
// and neither list names the other's.
func TestVersionsOfOneDropOnly(t *testing.T) {
	f := newFixture(t)
	mine := f.deployDrop(t, "alice", "mine")
	theirs := f.deployDrop(t, "bob", "theirs")
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/mine/deploys?publish=false", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "draft"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	mineDraft := out["deploy"].(map[string]any)["id"].(string)
	f.svc.Wait()

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/mine/deploys", user: "alice"})
	require.Equal(t, 200, rr.Code)
	ids := map[string]bool{}
	for _, it := range out["items"].([]any) {
		ids[it.(map[string]any)["id"].(string)] = true
	}
	require.Equal(t, map[string]bool{mine: true, mineDraft: true}, ids, "one drop's versions, and only that drop's")
	require.NotContains(t, rr.Body.String(), theirs)
	require.NotContains(t, rr.Body.String(), "theirs.drop.example.com")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/theirs/deploys", user: "bob"})
	require.Equal(t, 200, rr.Code)
	require.Len(t, out["items"].([]any), 1)
	require.Equal(t, theirs, out["items"].([]any)[0].(map[string]any)["id"])

	// A deploy id that belongs to another drop is not this drop's to publish, whoever asks.
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/mine/deploys/" + theirs + "/publish", user: "alice", contentType: publishContentType})
	require.Equal(t, 404, rr.Code, "a deploy of another drop is unknown here")
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/mine/deploys/" + theirs + "/publish", user: "admin", contentType: publishContentType})
	require.Equal(t, 404, rr.Code, "an admin cannot cross the drops either")
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/theirs", user: "bob"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, theirs, out["currentDeploy"].(map[string]any)["id"], "and the other drop did not move")
}

// TestFailedVersionIsNeitherPreviewableNorPublishable covers the one status ErrNotAVersion is
// reachable for: a failed deploy is history, with nothing behind it to look at or serve.
func TestFailedVersionIsNeitherPreviewableNorPublishable(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "broke")
	ctx := context.Background()
	drop, err := f.st.Drops().GetBySlug(ctx, "broke")
	require.NoError(t, err)
	finished := f.now
	require.NoError(t, f.st.Deploys().Create(ctx, &store.Deploy{ID: "FAILED-broke", DropID: drop.ID, Status: store.DeployFailed,
		Source: "api", CreatedBy: "ALICE", CreatedAt: f.now, FinishedAt: &finished, Error: "zip rejected"}))

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops/broke/deploys", user: "alice"})
	require.Equal(t, 200, rr.Code)
	var failed map[string]any
	for _, it := range out["items"].([]any) {
		if it.(map[string]any)["id"] == "FAILED-broke" {
			failed = it.(map[string]any)
		}
	}
	require.NotNil(t, failed, "a failed deploy is part of the history")
	require.Equal(t, "failed", failed["status"])
	require.Equal(t, false, failed["live"])
	require.Nil(t, failed["previewUrl"], "there is nothing behind a failed deploy to look at")

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/broke/deploys/FAILED-broke/publish", user: "alice", contentType: publishContentType})
	require.Equal(t, 409, rr.Code, rr.Body.String())
	require.Equal(t, "Not a version", out["title"])
}

// TestDraftIsNotServedAndPublishIsGatedOnVisibility is the second half of the gating rule for the
// two new routes: TestEveryStopRouteIsGated proves the 404 for a caller who may not see the drop,
// and this proves the 403 for one who can see it but may not manage it.
func TestListVersionsIsSeenButPublishIsManaged(t *testing.T) {
	f := newFixture(t)
	first := f.deployDrop(t, "alice", "shared")
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/drops/shared", user: "alice", body: `{"visibility":"restricted"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/shared/people", user: "alice", body: `{"email":"bob@example.com"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops/shared/deploys", user: "bob"})
	require.Equal(t, 200, rr.Code, "a grantee may list the versions of a drop they can see")
	require.Len(t, out["items"].([]any), 1)
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/shared/deploys/" + first + "/publish", user: "bob", contentType: publishContentType})
	require.Equal(t, 403, rr.Code, "sight is not management")
	// first is the live version, so a handler that asked the service before it asked the permission
	// rule would answer 409 "Already live" here and never reach the refusal that belongs to bob.
	require.Equal(t, "Forbidden", out["title"], "the refusal is the permission one, decided before the service")
}

// TestANoteTravelsFromTheUploadToTheVersionList: a note given with an upload is the version's,
// shown wherever versions are listed (design 2026-11-11 section 6.10).
func TestANoteTravelsFromTheUploadToTheVersionList(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "noted")
	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/noted/deploys?publish=false&note=Fixed+the+header", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "<h1>two</h1>"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	f.svc.Wait()
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops/noted/deploys", user: "alice"})
	require.Equal(t, 200, rr.Code)
	items := out["items"].([]any)
	require.Equal(t, "Fixed the header", items[0].(map[string]any)["note"])
	_, has := items[1].(map[string]any)["note"]
	require.False(t, has, "a version without a note has none")

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/noted/deploys?publish=false&note=" + strings.Repeat("a", 201), user: "alice",
		body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	require.Equal(t, 422, rr.Code, "a note over 200 characters is refused")
}
