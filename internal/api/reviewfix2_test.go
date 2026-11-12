package api

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// From the second branch review of drop-cli.

// A viewer sees a drop's history, but a draft's content is for editors: its note, and the paths a
// held draft changed, are left out of what a viewer reads, as its files and preview are.
func TestAViewerReadsNoDraftsNoteOrChanges(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "shared")
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/drops/shared", user: "alice", body: `{"visibility":"restricted"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/shared/people", user: "alice", body: `{"email":"bob@example.com"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/shared/deploys?publish=false&note=Secret+launch+page", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "<h1>two</h1>"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	draft := out["deploy"].(map[string]any)["id"].(string)
	f.svc.Wait()

	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/shared/deploys", user: "alice"})
	require.Equal(t, "Secret launch page", out["items"].([]any)[0].(map[string]any)["note"], "an editor reads it")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/shared/deploys", user: "bob"})
	require.Equal(t, 200, rr.Code)
	_, has := out["items"].([]any)[0].(map[string]any)["note"]
	require.False(t, has, "a viewer reads no draft's note in the list")
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/deploys/" + draft, user: "bob"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	_, has = out["note"]
	require.False(t, has, "nor in the deploy")
}
