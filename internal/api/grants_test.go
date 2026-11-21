package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/admin"
	"github.com/dropshelf/dropshelf/internal/store"
)

func grantsBody(t *testing.T, version float64, grants ...map[string]any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"grants": grants, "grantsVersion": version})
	require.NoError(t, err)
	return string(b)
}

var marketingOnly = map[string]any{"kind": "email", "value": "alice@example.com", "all": false, "scope": []map[string]string{{"schema": "marketing", "table": "all_types"}}}

func TestGrantsThroughTheAPI(t *testing.T) {
	f := newFixture(t)
	withConnectors(t, f)
	sourceID, hash := connectorDrop(t, f, "alice@example.com", store.QueryApproved)
	path := "/api/v1/admin/connectors/" + sourceID

	rr, out := f.do(t, call{method: "GET", path: path, user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code)
	gs := out["grants"].([]any)
	require.NotEmpty(t, gs[0].(map[string]any)["id"], "a grant says its id")
	delete(gs[0].(map[string]any), "id")
	require.Equal(t, []any{map[string]any{"kind": "email", "value": "alice@example.com", "all": false, "scope": []any{map[string]any{"schema": "marketing"}},
		"policy": "open", "visibility": "any"}}, gs)
	require.EqualValues(t, 0, out["grantsVersion"])
	require.NotContains(t, out, "scope")
	require.NotContains(t, out, "access")

	for _, body := range []string{`{"scope":[{"schema":"marketing"}]}`, `{"access":[{"kind":"crew","value":"sales"}]}`} {
		rr, _ = f.do(t, call{method: "PATCH", path: path, user: "admin", body: body, contentType: "application/json"})
		require.Equal(t, http.StatusBadRequest, rr.Code, "a source has grants, not a scope or an access list: %s", body)
	}

	// The dry run says what saving would do, and does nothing.
	rr, out = f.do(t, call{method: "PATCH", path: path + "?dryRun=true", user: "admin", body: grantsBody(t, 0, marketingOnly), contentType: "application/json"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, map[string]any{"blocked": float64(1), "restored": float64(0), "unchecked": float64(0), "drops": float64(1)}, out["impact"])
	a, err := f.st.Connectors().GetApproval(context.Background(), dashID(t, f), sourceID, hash)
	require.NoError(t, err)
	require.Equal(t, store.QueryApproved, a.State, "a dry run writes nothing")

	rr, out = f.do(t, call{method: "PATCH", path: path, user: "admin", body: grantsBody(t, 0, marketingOnly), contentType: "application/json"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, map[string]any{"blocked": float64(1), "restored": float64(0), "unchecked": float64(0), "drops": float64(1)}, out["impact"])
	require.EqualValues(t, 1, out["grantsVersion"])

	rr, out = f.do(t, call{method: "PATCH", path: path, user: "admin", body: grantsBody(t, 0, marketingOnly), contentType: "application/json"})
	require.Equal(t, http.StatusOK, rr.Code, "the same grants again change nothing")
	require.Nil(t, out["impact"])
	rr, out = f.do(t, call{method: "PATCH", path: path, user: "admin", body: grantsBody(t, 0, map[string]any{"kind": "everyone", "value": "", "all": true}), contentType: "application/json"})
	require.Equal(t, http.StatusConflict, rr.Code, "another admin saved since version 0 was read")
	require.Equal(t, "Grants changed", out["title"])

	rr, out = f.do(t, call{method: "PATCH", path: path, user: "admin", body: `{"grants":[{"kind":"everyone","value":"","all":true}]}`, contentType: "application/json"})
	require.Equal(t, http.StatusBadRequest, rr.Code, "grants without the version they were read at")
	require.Contains(t, out["detail"], "grantsVersion")

	rr, out = f.do(t, call{method: "POST", path: path + "/recheck", user: "admin", body: "{}", contentType: "application/json"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, out, "impact")
	rr, _ = f.do(t, call{method: "POST", path: path + "/recheck", user: "alice", body: "{}", contentType: "application/json"})
	require.Equal(t, http.StatusForbidden, rr.Code)

	rr, out = f.do(t, call{method: "POST", path: path + "/test", user: "admin", body: "{}", contentType: "application/json"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.EqualValues(t, 1, out["covered"], "the grants together cover marketing.all_types")
	require.NotContains(t, out, "inScope")
}

func dashID(t *testing.T, f *fixture) string {
	t.Helper()
	d, err := f.st.Drops().GetBySlug(context.Background(), "dash")
	require.NoError(t, err)
	return d.ID
}

func TestMembersSeeTheirOwnScope(t *testing.T) {
	f := newFixture(t)
	withConnectors(t, f)
	connectorDrop(t, f, "alice@example.com", store.QueryApproved)
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/connectors", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code)
	src := out["sources"].([]any)[0].(map[string]any)
	require.Equal(t, map[string]any{"all": false, "scope": []any{map[string]any{"schema": "marketing"}}}, src["scope"])
	require.Equal(t, []any{map[string]any{"kind": "email", "value": "alice@example.com", "all": false, "scope": []any{map[string]any{"schema": "marketing"}},
		"policy": "open", "visibility": "any"}}, src["grants"], "the grants that name her, with their rules")
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/connectors", user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, map[string]any{"all": true}, out["sources"].([]any)[0].(map[string]any)["scope"])
}

func TestQueryListsSayWhatTheyRunUnder(t *testing.T) {
	f := newFixture(t)
	withConnectors(t, f)
	sourceID, _ := connectorDrop(t, f, "alice@example.com", store.QueryApproved)
	src, err := f.st.Connectors().GetSource(context.Background(), sourceID)
	require.NoError(t, err)
	bound := []any{map[string]any{"id": src.Grants[0].ID, "kind": "email", "value": "alice@example.com"}}
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops/dash/queries", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, bound, out["queries"].([]any)[0].(map[string]any)["boundTo"])
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/admin/queries", user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, bound, out["items"].([]any)[0].(map[string]any)["boundTo"])
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/admin/queries?under=email:alice@example.com", user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Len(t, out["items"], 1)
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/admin/queries?under=crew:sales", user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Empty(t, out["items"])
	for _, bad := range []string{"crew:", "email:", ":x"} {
		rr, _ = f.do(t, call{method: "GET", path: "/api/v1/admin/queries?under=" + bad, user: "admin"})
		require.Equal(t, http.StatusBadRequest, rr.Code, bad)
	}
	// A kind this server does not use is matched as written, so grants another version saved can
	// still be filtered.
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/admin/queries?under=unknownkind:x", user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Empty(t, out["items"])
}

// A blocked query tells a viewer only that it is blocked; its reason, which names a grant and
// tables, is for the drop's managers.
func TestABlockedQuerysReasonIsForManagers(t *testing.T) {
	f := newFixture(t)
	withConnectors(t, f)
	sourceID, _ := connectorDrop(t, f, "alice@example.com", store.QueryApproved)
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/admin/connectors/" + sourceID, user: "admin", body: grantsBody(t, 0, marketingOnly), contentType: "application/json"})
	require.Equal(t, http.StatusOK, rr.Code)

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/me/notifications", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code)
	var kinds []string
	for _, n := range out["items"].([]any) {
		kinds = append(kinds, n.(map[string]any)["kind"].(string))
	}
	require.Contains(t, kinds, "query_blocked", "the drop's owner is told")
}

// Approving a query a grant change blocked is refused in the grant model's words.
func TestApprovingABlockedQueryNamesItsGrants(t *testing.T) {
	f := newFixture(t)
	withConnectors(t, f)
	sourceID, hash := connectorDrop(t, f, "alice@example.com", store.QueryBlocked)
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/admin/queries/" + dashID(t, f) + "/" + sourceID + "/" + hash + "/approve", user: "admin", body: "{}", contentType: "application/json"})
	require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())
	require.Equal(t, "Blocked by its grants", out["title"])
	require.NotContains(t, out["detail"], "scope")
}

// Check again says when some of its writes failed, rather than answering a partial impact as if it
// were all of it.
func TestCheckAgainReportsFailedWrites(t *testing.T) {
	out := recheckOut(admin.Impact{Blocked: 1, Err: "2 queries could not be updated"})
	require.Equal(t, ImpactRepr{Blocked: 1}, out["impact"])
	require.Contains(t, out["recheckError"], "could not be updated")
	require.NotContains(t, recheckOut(admin.Impact{Restored: 1}), "recheckError")
}

// The source list carries what the Sources and Grants tabs count.
func TestSourceListCarriesUsage(t *testing.T) {
	f := newFixture(t)
	withConnectors(t, f)
	sourceID, _ := connectorDrop(t, f, "alice@example.com", store.QueryPending)
	src, err := f.st.Connectors().GetSource(context.Background(), sourceID)
	require.NoError(t, err)
	want := map[string]any{"grants": float64(1), "drops": float64(1), "waiting": float64(1), "blocked": float64(0), "errorsDay": float64(0),
		"grantQueries": []any{map[string]any{"id": src.Grants[0].ID, "kind": "email", "value": "alice@example.com", "queries": float64(1)}}}
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/admin/connectors", user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, want, out["sources"].([]any)[0].(map[string]any)["usage"])
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/admin/connectors/" + sourceID, user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, want, out["usage"])
}

// Test connection on typed fields: a new source before its first save, or an edit with the stored
// credential.
func TestTestTypedFieldsThroughTheAPI(t *testing.T) {
	f := newFixture(t)
	withConnectors(t, f)
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/admin/connectors/test", user: "admin", body: sourceBody(t, "", nil), contentType: "application/json"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, true, out["ok"], out["error"])
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/admin/connectors", user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Contains(t, rr.Body.String(), `"sources":[]`, "nothing is saved")

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/admin/connectors/test", user: "admin", body: `{"driver":"oracle"}`, contentType: "application/json"})
	require.Equal(t, http.StatusBadRequest, rr.Code)
	require.Contains(t, out["detail"], "oracle")
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/admin/connectors/test", user: "alice", body: sourceBody(t, "", nil), contentType: "application/json"})
	require.Equal(t, http.StatusForbidden, rr.Code)

	sourceID, _ := connectorDrop(t, f, "alice@example.com", store.QueryApproved)
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/admin/connectors/test?source=" + sourceID, user: "admin", body: `{"maxRows":5}`, contentType: "application/json"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, true, out["ok"], "the stored credential: %v", out["error"])
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/admin/connectors/test?source=nope", user: "admin", body: `{}`, contentType: "application/json"})
	require.Equal(t, http.StatusNotFound, rr.Code)
}

// Admins keep notes on grants and queries; members and drop managers never see them.
func TestNotesAreForAdmins(t *testing.T) {
	f := newFixture(t)
	withConnectors(t, f)
	sourceID, hash := connectorDrop(t, f, "alice@example.com", store.QueryPending)
	src, err := f.st.Connectors().GetSource(context.Background(), sourceID)
	require.NoError(t, err)
	body := fmt.Sprintf(`{"grantsVersion":%d,"grants":[{"kind":"email","value":"alice@example.com","all":false,"scope":[{"schema":"marketing"}],"note":"Alice owns the signups board."}]}`, src.GrantsVersion)
	rr, out := f.do(t, call{method: "PATCH", path: "/api/v1/admin/connectors/" + sourceID, user: "admin", body: body, contentType: "application/json"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, "Alice owns the signups board.", out["grants"].([]any)[0].(map[string]any)["note"])

	d, err := f.st.Drops().GetBySlug(context.Background(), "dash")
	require.NoError(t, err)
	notePath := "/api/v1/admin/queries/" + d.ID + "/" + sourceID + "/" + hash + "/note"
	rr, out = f.do(t, call{method: "PUT", path: notePath, user: "admin", body: `{"note":"Finance asked for it."}`, contentType: "application/json"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, "Finance asked for it.", out["note"])
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/admin/queries", user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, "Finance asked for it.", out["items"].([]any)[0].(map[string]any)["note"])
	rr, _ = f.do(t, call{method: "PUT", path: notePath, user: "alice", body: `{"note":"mine"}`, contentType: "application/json"})
	require.Equal(t, http.StatusForbidden, rr.Code)
	rr, _ = f.do(t, call{method: "PUT", path: notePath, user: "admin", body: `{"note":"` + strings.Repeat("x", 501) + `"}`, contentType: "application/json"})
	require.Equal(t, http.StatusBadRequest, rr.Code)

	for _, path := range []string{"/api/v1/connectors", "/api/v1/drops/dash/queries"} {
		rr, _ = f.do(t, call{method: "GET", path: path, user: "alice"})
		require.Equal(t, http.StatusOK, rr.Code, path)
		require.NotContains(t, rr.Body.String(), "Alice owns", path)
		require.NotContains(t, rr.Body.String(), "Finance asked", path)
	}
}

// Changing who a grant is for keeps its id, so its queries stay bound to it: they keep running, the
// lists name the new grantee, and filtering by them finds the queries (grant ids, 2026-10-26).
func TestChangingWhoAGrantIsForKeepsItsQueries(t *testing.T) {
	f := newFixture(t)
	withConnectors(t, f)
	sourceID, _ := connectorDrop(t, f, "alice@example.com", store.QueryApproved)
	src, err := f.st.Connectors().GetSource(context.Background(), sourceID)
	require.NoError(t, err)
	id := src.Grants[0].ID
	require.NotEmpty(t, id)
	path := "/api/v1/admin/connectors/" + sourceID
	rr, out := f.do(t, call{method: "GET", path: path, user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, id, out["grants"].([]any)[0].(map[string]any)["id"], "a grant says its id")

	body := fmt.Sprintf(`{"grantsVersion":%d,"grants":[{"id":%q,"kind":"email","value":"bob@example.com","all":false,"scope":[{"schema":"marketing"}]}]}`, src.GrantsVersion, id)
	rr, out = f.do(t, call{method: "PATCH", path: path + "?dryRun=true", user: "admin", body: body, contentType: "application/json"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.EqualValues(t, 0, out["impact"].(map[string]any)["blocked"], "nothing is blocked: the queries go with the grant")
	rr, _ = f.do(t, call{method: "PATCH", path: path, user: "admin", body: body, contentType: "application/json"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/admin/queries?under=email:bob@example.com", user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Len(t, out["items"], 1, "found under the grant's new grantee")
	row := out["items"].([]any)[0].(map[string]any)
	require.Equal(t, "approved", row["state"])
	require.Equal(t, []any{map[string]any{"id": id, "kind": "email", "value": "bob@example.com"}}, row["boundTo"])
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/admin/queries?under=email:alice@example.com", user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Empty(t, out["items"], "nothing runs under alice now")

	rr, _ = f.do(t, call{method: "PATCH", path: path, user: "admin", contentType: "application/json",
		body: fmt.Sprintf(`{"grantsVersion":%d,"grants":[{"id":"not-ours","kind":"everyone","value":"","all":true}]}`, src.GrantsVersion+1)})
	require.Equal(t, http.StatusBadRequest, rr.Code, "a grant id the source does not have")
}
