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
	res := call(t, s, "write_drop_files", map[string]any{"slug": "board", "type": "site", "note": "First", "publish": true, "files": []map[string]any{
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

func newHarnessMCP(t *testing.T) *harness {
	t.Helper()
	return newHarnessOpts(t, harnessOpts{connectors: true, mcp: true})
}

func TestListSourcesToolShowsConnected(t *testing.T) {
	h := newHarnessMCP(t)
	find := func(user string) map[string]any {
		res := call(t, h.session(t, user), "list_sources", nil)
		require.False(t, res.IsError, text(res))
		for _, s := range res.StructuredContent.(map[string]any)["sources"].([]any) {
			if m := s.(map[string]any); m["name"] == "company-mcp" {
				return m
			}
		}
		t.Fatalf("%s is not shown company-mcp", user)
		return nil
	}
	alice := find("alice")
	require.Equal(t, "mcp", alice["kind"])
	require.Equal(t, true, alice["connected"])
	require.ElementsMatch(t, []any{"sales_by_day", "whoami"}, alice["tools"])
	require.Equal(t, false, find("bob")["connected"], "an MCP server is every member's to use; each connects for themselves")
}

func TestDescribeSourceOnAnMCPServerIsItsTools(t *testing.T) {
	h := newHarnessMCP(t)
	res := call(t, h.session(t, "alice"), "describe_source", map[string]any{"name": "company-mcp"})
	require.False(t, res.IsError, text(res))
	require.Contains(t, text(res), "2 tools")
	tools := res.StructuredContent.(map[string]any)["tools"].([]any)
	require.Len(t, tools, 2)
	require.NotNil(t, tools[0].(map[string]any)["inputSchema"], "with each tool's arguments, so a call names real ones")

	res = call(t, h.session(t, "bob"), "describe_source", map[string]any{"name": "company-mcp"})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "/connections", "a member who is not connected is told where to connect")
	require.Equal(t, "connect_required", res.StructuredContent.(map[string]any)["code"])
}

func TestRunQueryCallsAToolOnTheCallersConnection(t *testing.T) {
	h := newHarnessMCP(t)
	res := call(t, h.session(t, "alice"), "run_query", map[string]any{"source": "company-mcp", "tool": "whoami", "args": map[string]any{}})
	require.False(t, res.IsError, text(res))
	require.Equal(t, map[string]any{"subject": "alice"}, res.StructuredContent.(map[string]any)["result"])

	res = call(t, h.session(t, "alice"), "run_query", map[string]any{"source": "company-mcp", "tool": "create_note"})
	require.True(t, res.IsError, "a tool the source does not allow")
	res = call(t, h.session(t, "alice"), "run_query", map[string]any{"source": "company-mcp", "sql": "SELECT 1"})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "tool")
	res = call(t, h.session(t, "alice"), "run_query", map[string]any{"source": "sales", "sql": "SELECT count(*) AS n FROM marketing.daily_signups"})
	require.False(t, res.IsError, text(res))
}

// A version with calls is written with no confirmation: each viewer's call runs on their own
// connection.
func TestWritingCallsNeedsNoConfirmation(t *testing.T) {
	h := newHarnessMCP(t)
	files := []any{
		map[string]any{"path": "index.html", "content": "<h1>sales</h1>"},
		map[string]any{"path": "_dropshelf/queries.yaml", "content": "queries:\n  me: { source: company-mcp, tool: whoami }\n"},
	}
	args := map[string]any{"slug": "sales", "type": "site", "note": "first", "files": files}
	res := call(t, h.session(t, "alice"), "write_drop_files", args)
	require.False(t, res.IsError, text(res))
}

func TestInstructionsNameTheCallFlow(t *testing.T) {
	instr := Instructions(api.InstanceRepr{Platform: api.PlatformRepr{Connectors: api.PlatformConnectorsRepr{Enabled: true}}})
	require.Contains(t, instr, "tool")
	require.Contains(t, instr, "SQL runs as its publisher, MCP tools as each visitor", "the two kinds of source run under different access")
}

func newHarnessAPI(t *testing.T) *harness {
	t.Helper()
	return newHarnessOpts(t, harnessOpts{connectors: true, api: true})
}

func TestListSourcesShowsAnAPI(t *testing.T) {
	h := newHarnessAPI(t)
	find := func(user string) map[string]any {
		res := call(t, h.session(t, user), "list_sources", nil)
		require.False(t, res.IsError, text(res))
		for _, s := range res.StructuredContent.(map[string]any)["sources"].([]any) {
			if m := s.(map[string]any); m["name"] == "issues-api" {
				return m
			}
		}
		return nil
	}
	alice := find("alice")
	require.NotNil(t, alice)
	require.Equal(t, "http", alice["kind"])
	require.NotEmpty(t, alice["baseUrl"])
	require.Equal(t, "Issues only.", alice["note"])
	require.Equal(t, "https://docs.example.com/api", alice["docs"])
	require.Len(t, alice["scope"].(map[string]any)["scope"], 3, "the methods and paths their grants name")
	require.Nil(t, find("bob"), "an API is shown to those a grant names")
}

func TestDescribeSourceOnAnAPIIsWhatTheCallerMayCall(t *testing.T) {
	h := newHarnessAPI(t)
	res := call(t, h.session(t, "alice"), "describe_source", map[string]any{"name": "issues-api"})
	require.False(t, res.IsError, text(res))
	require.Contains(t, text(res), "issues-api: an API at ")
	require.Contains(t, text(res), "3 paths you may call")
	out := res.StructuredContent.(map[string]any)
	require.Equal(t, "Issues only.", out["note"])
	require.Equal(t, map[string]any{"method": "GET", "path": "/items"}, out["scope"].(map[string]any)["scope"].([]any)[0])

	res = call(t, h.session(t, "bob"), "describe_source", map[string]any{"name": "issues-api"})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "no such source")
}

func TestRunQueryTriesACall(t *testing.T) {
	h := newHarnessAPI(t)
	s := h.session(t, "alice")
	res := call(t, s, "run_query", map[string]any{"source": "issues-api", "path": "/items", "fields": []any{"title"}})
	require.False(t, res.IsError, text(res))
	require.Contains(t, text(res), "GET /items answered on issues-api")
	require.Equal(t, []any{map[string]any{"title": "first"}, map[string]any{"title": "second"}, map[string]any{"title": "third"}}, res.StructuredContent.(map[string]any)["result"])

	res = call(t, s, "run_query", map[string]any{"source": "issues-api", "method": "POST", "path": "/echo", "query": map[string]any{"a": 1}, "body": map[string]any{"jql": "x"}})
	require.False(t, res.IsError, text(res))
	require.Contains(t, text(res), "POST /echo answered on issues-api")

	res = call(t, s, "run_query", map[string]any{"source": "issues-api", "path": "/items", "params": map[string]any{"a": "1"}})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "written out")

	res = call(t, s, "run_query", map[string]any{"source": "issues-api", "path": "/other"})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "calls GET /other, which your grants on source issues-api do not cover")

	res = call(t, s, "run_query", map[string]any{"source": "issues-api", "path": "/status/500"})
	require.True(t, res.IsError)
	require.Equal(t, "upstream_failed", res.StructuredContent.(map[string]any)["code"])

	for _, both := range []map[string]any{
		{"source": "issues-api", "path": "/items", "sql": "SELECT 1"},
		{"source": "issues-api", "path": "/items", "tool": "whoami"},
	} {
		res = call(t, s, "run_query", both)
		require.True(t, res.IsError)
		require.Contains(t, text(res), "one of sql, tool or path")
	}
	// What belongs to another way of asking is refused, never dropped: a call sent without the
	// args someone gave it would be another call.
	for name, mixed := range map[string]map[string]any{
		"args with a path":   {"source": "issues-api", "method": "POST", "path": "/echo", "args": map[string]any{"q": "x"}},
		"a body with sql":    {"source": "sales", "sql": "SELECT 1 AS one", "body": map[string]any{"q": "x"}},
		"a query with sql":   {"source": "sales", "sql": "SELECT 1 AS one", "query": map[string]any{"a": 1}},
		"fields with a tool": {"source": "issues-api", "tool": "whoami", "fields": []any{"id"}},
		"a method alone":     {"source": "sales", "sql": "SELECT 1 AS one", "method": "POST"},
		"params with a tool": {"source": "issues-api", "tool": "whoami", "params": map[string]any{"q": "x"}},
	} {
		res = call(t, s, "run_query", mixed)
		require.True(t, res.IsError, name)
		require.Regexp(t, "go(es)? with|are for", text(res), name)
	}
	// An empty args, which some clients send with every call, is no argument of another way.
	res = call(t, s, "run_query", map[string]any{"source": "issues-api", "path": "/items", "args": map[string]any{}})
	require.False(t, res.IsError, text(res))
	res = call(t, h.session(t, "bob"), "run_query", map[string]any{"source": "issues-api", "path": "/items"})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "no such source")
}

func TestInstructionsNameAnAPICall(t *testing.T) {
	instr := Instructions(api.InstanceRepr{Platform: api.PlatformRepr{Connectors: api.PlatformConnectorsRepr{Enabled: true}}})
	require.Contains(t, instr, "an API call")
}
