package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/api"
)

func newHarnessConnectors(t *testing.T) *harness {
	t.Helper()
	return newHarnessOpts(t, harnessOpts{connectors: true})
}

// The connector tools exist only where connectors are on, as the data tools follow the database.
func TestConnectorToolsFollowTheSwitch(t *testing.T) {
	for _, spec := range (&server{}).tools() {
		require.NotContains(t, []string{"list_sources", "describe_source", "run_query"}, spec.name)
	}
	on := &server{cfg: Config{Instance: api.InstanceRepr{Platform: api.PlatformRepr{Connectors: api.PlatformConnectorsRepr{Enabled: true}}}}}
	var names []string
	for _, spec := range on.tools() {
		names = append(names, spec.name)
	}
	require.Subset(t, names, []string{"list_sources", "describe_source", "run_query"})
}

func TestListSourcesIsWhatTheCallerMayUse(t *testing.T) {
	h := newHarnessConnectors(t)
	res := call(t, h.session(t, "alice"), "list_sources", nil)
	require.False(t, res.IsError, text(res))
	require.Contains(t, text(res), "1 source")
	srcs := res.StructuredContent.(map[string]any)["sources"].([]any)
	require.Equal(t, "sales", srcs[0].(map[string]any)["name"])
	require.Equal(t, map[string]any{"all": false, "scope": []any{map[string]any{"schema": "marketing"}}}, srcs[0].(map[string]any)["scope"],
		"each caller's own scope")
	require.NotContains(t, text(res)+mustJSON(t, res.StructuredContent), "reader", "no credential, no connection details")

	res = call(t, h.session(t, "bob"), "list_sources", nil)
	require.False(t, res.IsError, text(res))
	require.Empty(t, res.StructuredContent.(map[string]any)["sources"])
}

func TestDescribeSourceIsTheScopedCatalog(t *testing.T) {
	h := newHarnessConnectors(t)
	res := call(t, h.session(t, "alice"), "describe_source", map[string]any{"name": "sales"})
	require.False(t, res.IsError, text(res))
	body := mustJSON(t, res.StructuredContent)
	require.Contains(t, body, "daily_signups")
	require.Contains(t, body, "signups", "with columns")
	require.NotContains(t, body, "revenue_by_region", "out of scope")

	res = call(t, h.session(t, "bob"), "describe_source", map[string]any{"name": "sales"})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "no such source: sales", "a source the caller may not use is unknown to them")
}

func TestRunQueryAnswersAndRefusesAsTheAPIDoes(t *testing.T) {
	h := newHarnessConnectors(t)
	s := h.session(t, "alice")
	res := call(t, s, "run_query", map[string]any{"source": "sales", "sql": "SELECT channel, sum(signups) AS n FROM marketing.daily_signups WHERE channel = :channel GROUP BY channel",
		"params": map[string]any{"channel": "web"}})
	require.False(t, res.IsError, text(res))
	require.Contains(t, text(res), "1 row")
	out := res.StructuredContent.(map[string]any)
	require.Len(t, out["rows"], 1)
	require.Equal(t, "web", out["rows"].([]any)[0].([]any)[0])

	res = call(t, s, "run_query", map[string]any{"source": "sales", "sql": "SELECT * FROM sales.revenue_by_region"})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "sales.revenue_by_region", "the API's detail names what is out of scope")
	require.Equal(t, 400, int(res.StructuredContent.(map[string]any)["status"].(float64)))

	res = call(t, h.session(t, "bob"), "run_query", map[string]any{"source": "sales", "sql": "SELECT 1"})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "no such source: sales")
}

const queriesYAML = "queries:\n  signups:\n    source: sales\n    sql: SELECT day, signups FROM marketing.daily_signups\n"

// write_drop_files and get_drop carry the version's queries and their states, so an agent sees a query
// waiting for an admin without opening the dashboard.
func TestDeployAndGetDropListTheQueries(t *testing.T) {
	h := newHarnessConnectors(t)
	s := h.session(t, "alice")
	res := call(t, s, "write_drop_files", map[string]any{"slug": "board", "type": "site", "note": "First", "files": []map[string]any{
		{"path": "index.html", "content": "<p>hi</p>"}, {"path": "_dropshelf/queries.yaml", "content": queriesYAML}}})
	require.False(t, res.IsError, text(res))
	require.Contains(t, text(res), "1 query approved")
	qs := res.StructuredContent.(map[string]any)["queries"].([]any)
	require.Equal(t, "signups", qs[0].(map[string]any)["name"])
	require.Equal(t, "approved", qs[0].(map[string]any)["state"])

	res = call(t, s, "get_drop", map[string]any{"slug": "board"})
	require.False(t, res.IsError, text(res))
	qs = res.StructuredContent.(map[string]any)["queries"].([]any)
	require.Equal(t, "signups", qs[0].(map[string]any)["name"])

	res = call(t, s, "write_drop_files", map[string]any{"slug": "board", "base": liveVersionID(t, h, "board"), "note": "Bad", "publish": true, "files": []map[string]any{{"path": "index.html", "content": "<p>hi</p>"},
		{"path": "_dropshelf/queries.yaml", "content": "queries:\n  bad:\n    source: sales\n    sql: SELECT * FROM sales.revenue_by_region\n"}}})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "sales.revenue_by_region", "a refused queries file is the tool error, with the API's reason")
}

// The connectors flow is in the instructions only where connectors are on, and both forms fit.
func TestInstructionsNameTheConnectorFlowWhenOn(t *testing.T) {
	on := Instructions(api.InstanceRepr{BaseDomain: "drop.example.com", Platform: api.PlatformRepr{DB: api.PlatformDBRepr{Enabled: true}, Assets: api.PlatformAssetsRepr{Enabled: true},
		Connectors: api.PlatformConnectorsRepr{Enabled: true}}})
	off := Instructions(api.InstanceRepr{BaseDomain: "drop.example.com", Platform: api.PlatformRepr{DB: api.PlatformDBRepr{Enabled: true}, Assets: api.PlatformAssetsRepr{Enabled: true}}})
	require.Less(t, len(on), maxInstructions)
	for _, want := range []string{"list_sources", "describe_source", "run_query", "_dropshelf/queries.yaml", "dropshelf.connect", "pending"} {
		require.Contains(t, on, want)
		require.NotContains(t, off, want)
	}
	require.Less(t, strings.Index(on, "/_dropshelf/"), 512)
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}
