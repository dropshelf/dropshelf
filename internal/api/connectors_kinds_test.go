package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// futureSource stores a source of a kind this build does not have, as a newer release would have
// written it during a rolling update.
func futureSource(t *testing.T, f *fixture, name string) *store.ConnectorSource {
	t.Helper()
	src := &store.ConnectorSource{ID: ulid.Make().String(), Name: name, Kind: "future", Driver: "future", Config: json.RawMessage(`{"x":1}`),
		CacheDefault: time.Minute, CacheMin: time.Second, Timeout: time.Second, MaxRows: 100, MaxBytes: 1 << 20, MaxConcurrent: 4,
		CreatedBy: "ADMIN", CreatedAt: f.now, UpdatedAt: f.now}
	require.NoError(t, f.st.Connectors().CreateSource(context.Background(), src))
	return src
}

func sourceNames(out map[string]any) []string {
	names := []string{}
	for _, s := range out["sources"].([]any) {
		names = append(names, s.(map[string]any)["name"].(string))
	}
	return names
}

func TestMemberSourcesWithAnUnknownKind(t *testing.T) {
	m := newMCPAPI(t, "token")
	connectorDrop(t, m.fixture, "alice@example.com", store.QueryApproved)
	futureSource(t, m.fixture, "vault")

	rr, out := m.do(t, call{method: "GET", path: "/api/v1/connectors", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.ElementsMatch(t, []string{"sales", "company-mcp"}, sourceNames(out), "the source of an unknown kind is left out")
}

func TestMemberSourcesWithAnUnreadableMCPConfig(t *testing.T) {
	m := newMCPAPI(t, "token")
	connectorDrop(t, m.fixture, "alice@example.com", store.QueryApproved)
	ctx := context.Background()
	src, err := m.st.Connectors().GetSource(ctx, m.sourceID)
	require.NoError(t, err)
	src.Config = json.RawMessage(`{"nope":1}`)
	require.NoError(t, m.st.Connectors().UpdateSource(ctx, src))

	rr, out := m.do(t, call{method: "GET", path: "/api/v1/connectors", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, []string{"sales"}, sourceNames(out), "one unreadable source does not take the listing down")
}

func TestDescribeAnUnknownKind(t *testing.T) {
	f := newFixture(t)
	withConnectors(t, f)
	futureSource(t, f, "vault")

	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/connectors/vault", user: "alice"})
	require.Equal(t, http.StatusNotFound, rr.Code, "as for a source that does not exist")
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/connectors/vault/run", user: "alice", body: `{"sql":"SELECT 1"}`, contentType: "application/json"})
	require.Equal(t, http.StatusNotFound, rr.Code)
}

func TestAdminListsAnUnknownKind(t *testing.T) {
	f := newFixture(t)
	withConnectors(t, f)
	src := futureSource(t, f, "vault")

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/admin/connectors", user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var row map[string]any
	for _, s := range out["sources"].([]any) {
		if s.(map[string]any)["name"] == "vault" {
			row = s.(map[string]any)
		}
	}
	require.NotNil(t, row, "an admin still sees the row")
	require.Equal(t, "future", row["kind"])
	require.Nil(t, row["connections"], "nobody connects to a kind this server does not have")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/admin/connectors/" + src.ID, user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, "future", out["kind"])

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/admin/connectors/" + src.ID + "/test", user: "admin", body: "{}", contentType: "application/json"})
	require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())
	require.Equal(t, "This source has no catalog.", out["detail"])
	require.NotContains(t, rr.Body.String(), "MCP")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/admin/connectors/" + src.ID + "/catalog", user: "admin"})
	require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())
	require.Equal(t, "This source has no catalog.", out["detail"])
}
