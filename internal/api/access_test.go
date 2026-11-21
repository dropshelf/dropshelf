package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/store"
)

// publishCall gives a live drop of user's one call on company-mcp, as a version they published would.
func (m *mcpAPI) publishCall(t *testing.T, user, slug string) *store.Drop {
	t.Helper()
	ctx := context.Background()
	m.deployDrop(t, user, slug)
	d, err := m.st.Drops().GetBySlug(ctx, slug)
	require.NoError(t, err)
	p := m.users[user]
	checker := &connector.Checker{Store: m.st}
	qs, err := checker.Check(ctx, *p, d.ID, d.Visibility, []byte("queries:\n  me: { source: company-mcp, tool: whoami }\n"))
	require.NoError(t, err)
	for i := range qs {
		qs[i].Query.DeployID = *d.CurrentDeployID
	}
	require.NoError(t, m.st.Tx(ctx, func(tx store.Store) error {
		_, err := checker.Record(ctx, tx, d.ID, *d.CurrentDeployID, p.UserID, qs, m.now)
		return err
	}))
	return d
}

func withCalls(t *testing.T) (*mcpAPI, *store.Drop) {
	m := newMCPAPI(t, "token")
	m.connect(t, "admin")
	m.allow(t, "whoami")
	m.connect(t, "alice")
	return m, m.publishCall(t, "alice", "sales")
}

// The access read lists the servers the drop's calls sign the caller in to, with the caller's own
// connection to each: every call runs on it.
func TestDropAccessListsTheCallersConnections(t *testing.T) {
	m, _ := withCalls(t)
	rr, out := m.do(t, call{method: "GET", path: "/api/v1/drops/sales/access", user: "bob"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, map[string]any{"sources": []any{map[string]any{"name": "company-mcp", "connected": false}}}, out)
	_, out = m.do(t, call{method: "GET", path: "/api/v1/drops/sales/access", user: "alice"})
	require.Equal(t, []any{map[string]any{"name": "company-mcp", "connected": true}}, out["sources"])

	// A drop with no call that signs its visitor in has nothing to connect to.
	m.deployDrop(t, "alice", "plain")
	rr, _ = m.do(t, call{method: "GET", path: "/api/v1/drops/plain/access", user: "bob"})
	require.Equal(t, http.StatusNotFound, rr.Code)
}

func TestDropAccessFollowsVisibility(t *testing.T) {
	m, d := withCalls(t)
	require.NoError(t, m.st.Drops().SetVisibility(context.Background(), d.ID, store.VisibilityPrivate, m.now))
	rr, _ := m.do(t, call{method: "GET", path: "/api/v1/drops/sales/access", user: "bob"})
	require.Equal(t, http.StatusNotFound, rr.Code, "a drop the caller may not open has nothing to show them")
}

// The drop's managers see what a call calls; it runs under no grant and no member.
func TestDropQueriesNameTheTool(t *testing.T) {
	m, _ := withCalls(t)
	rr, out := m.do(t, call{method: "GET", path: "/api/v1/drops/sales/queries", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	q := out["queries"].([]any)[0].(map[string]any)
	require.Equal(t, "whoami", q["tool"])
	require.Equal(t, []any{}, q["boundTo"])
	require.NotContains(t, q, "runsAs")
}

// The admin's Queries list says what a call calls: it has no statement to show.
func TestAdminQueriesNameTheTool(t *testing.T) {
	m, _ := withCalls(t)
	rr, out := m.do(t, call{method: "GET", path: "/api/v1/admin/queries", user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	items := out["items"].([]any)
	require.NotEmpty(t, items)
	q := items[0].(map[string]any)
	require.Equal(t, "whoami", q["tool"])
	require.Empty(t, q["sql"])
}

// A source's usage counts its blocked queries: a call whose tool the source stops allowing.
func TestAdminSeesWhatIsBlocked(t *testing.T) {
	m, _ := withCalls(t)
	usage := func() map[string]any {
		rr, out := m.do(t, call{method: "GET", path: "/api/v1/admin/connectors/" + m.sourceID, user: "admin"})
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		return out["usage"].(map[string]any)
	}
	require.EqualValues(t, 0, usage()["blocked"])
	rr, _ := m.do(t, call{method: "DELETE", path: "/api/v1/connections/company-mcp", user: "alice"})
	require.Equal(t, http.StatusNoContent, rr.Code, rr.Body.String())
	m.deps.Admin.WaitRechecks()
	require.EqualValues(t, 0, usage()["blocked"], "a member's lost connection blocks nothing: every visitor uses their own")
}

// An admin sees who is connected to an MCP server and whose sign-in ran out. It is the admins'
// alone, and it shows no token.
func TestAdminListsAnMCPSourcesMembers(t *testing.T) {
	m, _ := withCalls(t)
	rr, out := m.do(t, call{method: "GET", path: "/api/v1/admin/connectors/" + m.sourceID + "/members", user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	members := out["members"].([]any)
	require.NotEmpty(t, members)
	var alice map[string]any
	for _, x := range members {
		if mm := x.(map[string]any); mm["email"] == "alice@example.com" {
			alice = mm
		}
	}
	require.NotNil(t, alice)
	require.Equal(t, "connected", alice["state"])
	require.Equal(t, "Alice", alice["name"])
	require.NotContains(t, alice, "queries")
	require.NotContains(t, rr.Body.String(), "tok-")

	rr, _ = m.do(t, call{method: "GET", path: "/api/v1/admin/connectors/" + m.sourceID + "/members", user: "alice"})
	require.Equal(t, http.StatusForbidden, rr.Code)
}
