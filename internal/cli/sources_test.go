package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/client"
	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/connector/mcpkind"
)

// sourcesServer is mcpServer with company-mcp allowing every tool that says it only reads, as a
// source does by default.
func sourcesServer(t *testing.T) *realServer {
	t.Helper()
	s, fake := mcpServer(t)
	ctx := context.Background()
	src, err := s.st.Connectors().GetSourceByName(ctx, "company-mcp")
	require.NoError(t, err)
	cfg, err := json.Marshal(mcpkind.Config{URL: fake.URL(), Auth: mcpkind.AuthToken, Allow: mcpkind.AllowReadOnly})
	require.NoError(t, err)
	src.Config, src.UpdatedAt = cfg, time.Now()
	require.NoError(t, s.st.Connectors().UpdateSource(ctx, src))
	return s
}

// An agent finds the source, is told to connect, reads its tools, gets a queries.yaml entry and
// tries a call, all from the CLI.
func TestSourcesListShowAndRun(t *testing.T) {
	s := sourcesServer(t)
	e := newTEnv(t)
	s.signIn(e, s.alice())
	require.Contains(t, e.out.String(), "1 data source a drop may read here, company-mcp needs you to connect: dropshelf sources lists them.")

	require.Equal(t, ExitOK, e.run("sources"), e.err.String())
	require.Contains(t, e.out.String(), "company-mcp")
	require.Contains(t, e.out.String(), "MCP server")
	require.Contains(t, e.out.String(), "every read-only tool")
	// How the server signs a member in is said wherever connecting is the next step: this one takes
	// a token, which only the person can paste.
	require.Contains(t, e.out.String(), "not connected, takes a token")
	require.Contains(t, e.out.String(), "Not connected to company-mcp: it takes a token the server issued you. Run dropshelf connections connect company-mcp --token in your own terminal")

	require.Equal(t, ExitOK, e.run("whoami"), e.err.String())
	require.Contains(t, e.out.String(), ", company-mcp needs you to connect: dropshelf sources lists them.")

	require.Equal(t, ExitOK, e.run("connections"), e.err.String())
	require.Contains(t, e.out.String(), "company-mcp  not connected  takes a token")

	// Not connected: the way forward, and not exit 4, which says to pull.
	require.Equal(t, ExitFailure, e.run("sources", "show", "company-mcp"))
	require.Contains(t, e.err.String(), "so its tools cannot be listed or called yet")
	require.Contains(t, e.err.String(), "dropshelf connections connect company-mcp --token")
	require.Equal(t, ExitFailure, e.run("sources", "show", "company-mcp", "--json"))
	var fail struct {
		Error struct{ Details map[string]any }
	}
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &fail), e.out.String())
	require.Equal(t, "connect_required", fail.Error.Details["code"])
	require.Equal(t, "token", fail.Error.Details["auth"])

	// Without --token, a server that takes one is a token to paste on the page, not a sign-in.
	require.Equal(t, ExitOK, e.run("connections", "connect", "company-mcp"), e.err.String())
	require.Contains(t, e.out.String(), "Paste the token company-mcp issued you on the Connections page: ")
	require.NotContains(t, e.out.String(), "Sign in")

	// -h on a subcommand says what it does, not only its flags.
	require.Equal(t, ExitOK, e.run("connections", "connect", "-h"))
	require.Contains(t, e.err.String(), "opened in a browser when run in a terminal")

	e.stdin = "tok-alice\n"
	require.Equal(t, ExitOK, e.run("connections", "connect", "company-mcp", "--token"), e.err.String())
	e.stdin = ""

	require.Equal(t, ExitOK, e.run("sources"), e.err.String())
	require.NotContains(t, e.out.String(), "Not connected")
	require.Contains(t, e.out.String(), "connected")

	require.Equal(t, ExitOK, e.run("sources", "show", "company-mcp"), e.err.String())
	require.Contains(t, e.out.String(), "sales_by_day")
	require.Contains(t, e.out.String(), "args: day? string, op? string")
	require.NotContains(t, e.out.String(), "create_note", "a member sees only the tools a drop may call")
	require.Contains(t, e.out.String(), "Answers are cached for 15m unless a query's cache: says otherwise, and a query may ask for no less than 1m.",
		"the source's cache rules are said where a query is written")

	require.Equal(t, ExitOK, e.run("sources", "show", "company-mcp", "sales_by_day", "--json"), e.err.String())
	var shown struct {
		Tool        client.SourceTool
		QueriesYAML string
		PageJS      string
	}
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &shown), e.out.String())
	require.Equal(t, "sales_by_day", shown.Tool.Name)
	require.Contains(t, shown.PageJS, "import dropshelf from '/_dropshelf/dropshelf.js'")
	require.Contains(t, shown.PageJS, `dropshelf.connect("company-mcp").run("sales_by_day")`)
	require.Contains(t, shown.PageJS, "res.result is what the tool returned")
	require.NotContains(t, shown.PageJS, "from:", "a tool takes its arguments from args, not a statement's date")
	require.Contains(t, shown.PageJS, `write it as "{{team}}" in args`)
	defs, err := connector.ParseQueryFile([]byte(shown.QueriesYAML))
	require.NoError(t, err, "the entry is a queries file the deploy reads:\n%s", shown.QueriesYAML)
	require.Len(t, defs, 1)

	require.Equal(t, ExitFailure, e.run("sources", "show", "company-mcp", "no_such_tool"))
	require.Contains(t, e.err.String(), "sales_by_day")

	require.Equal(t, ExitOK, e.run("sources", "run", "company-mcp", "whoami"), e.err.String())
	require.Contains(t, e.out.String(), `"subject": "alice"`, "a call runs with the member's own connection")
	require.Equal(t, ExitOK, e.run("sources", "run", "company-mcp", "sales_by_day", "--args", `{"day":"2026-11-01"}`, "--json"), e.err.String())
	var ans client.QueryAnswer
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &ans), e.out.String())
	require.Contains(t, string(ans.Result), "2026-11-01")

	require.Equal(t, ExitFailure, e.run("sources", "run", "company-mcp", "create_note"))
	require.Contains(t, e.err.String(), "An admin decides which tools a drop may call")
	require.Equal(t, ExitUsage, e.run("sources", "run", "company-mcp", "whoami", "--args", "not json"))
	require.Equal(t, ExitUsage, e.run("sources", "run", "company-mcp", "whoami", "--args", "null"), "args is an object, never null")
	require.Equal(t, ExitUsage, e.run("sources", "run", "company-mcp", "whoami", "--args", "[1]"))
	require.Equal(t, ExitUsage, e.run("sources", "run", "company-mcp", "whoami", "--param", "a=b"), "a tool takes no --param")
	require.Equal(t, ExitUsage, e.run("sources", "run", "company-mcp"))

	require.Equal(t, ExitFailure, e.run("sources", "show", "no-such-source"))
	require.Contains(t, e.err.String(), "no source no-such-source that you may use")
}

// An admin sees every tool the server has, so the ones a drop may not call are marked, and show
// gives no queries.yaml entry for them.
func TestSourcesMarkToolsADropMayNotCall(t *testing.T) {
	s := sourcesServer(t)
	e := newTEnv(t)
	tok := s.alice()
	// An admin is a member whose row says so, as a sign-in under auth.admins writes it.
	ctx := context.Background()
	u, err := s.st.Users().GetByEmail(ctx, "alice@example.com")
	require.NoError(t, err)
	u.IsAdmin = true
	require.NoError(t, s.st.Users().UpdateProfile(ctx, u))
	s.signIn(e, tok)
	e.stdin = "tok-alice\n"
	require.Equal(t, ExitOK, e.run("connections", "connect", "company-mcp", "--token"), e.err.String())
	e.stdin = ""

	require.Equal(t, ExitOK, e.run("sources", "show", "company-mcp"), e.err.String())
	require.Contains(t, e.out.String(), "create_note  (a drop may not call it)")
	require.Contains(t, e.out.String(), "unlabelled  (a drop may not call it)")
	require.NotContains(t, e.out.String(), "sales_by_day  (a drop may not call it)")
	require.Contains(t, e.out.String(), "because you are an admin")

	require.Equal(t, ExitOK, e.run("sources", "show", "company-mcp", "--json"), e.err.String())
	var d sourceDetail
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &d), e.out.String())
	require.ElementsMatch(t, []string{"create_note", "unlabelled"}, d.Blocked)

	require.Equal(t, ExitFailure, e.run("sources", "show", "company-mcp", "create_note"))
	require.Contains(t, e.err.String(), "does not let a drop call create_note")
	require.NotContains(t, e.out.String(), "queries:")
	require.Equal(t, ExitOK, e.run("sources", "show", "company-mcp", "sales_by_day"), e.err.String())
	require.Contains(t, e.out.String(), "queries:")
}

// A source that lists its tools refuses an unlisted one as the source's rule, with the admin hint.
func TestSourcesRunUnlistedTool(t *testing.T) {
	s, _ := mcpServer(t) // allows only whoami
	e := newTEnv(t)
	s.signIn(e, s.alice())
	e.stdin = "tok-alice\n"
	require.Equal(t, ExitOK, e.run("connections", "connect", "company-mcp", "--token"), e.err.String())
	e.stdin = ""
	require.Equal(t, ExitFailure, e.run("sources", "run", "company-mcp", "words"))
	require.Contains(t, e.err.String(), "tool words is not one source company-mcp allows")
	require.Contains(t, e.err.String(), "An admin decides which tools a drop may call")
}

// The hint names one or two servers to connect, so the next command needs no lookup, and counts more.
func TestSourcesHintNamesWhatToConnect(t *testing.T) {
	require.Equal(t, "1 data source a drop may read here, crm needs you to connect: dropshelf sources lists them.", hintLine(1, []string{"crm"}))
	require.Equal(t, "2 data sources a drop may read here, crm and wiki need you to connect: dropshelf sources lists them.", hintLine(2, []string{"crm", "wiki"}))
	require.Equal(t, "4 data sources a drop may read here, 3 need you to connect: dropshelf sources lists them.", hintLine(4, []string{"a", "b", "c"}))
	require.Equal(t, "2 data sources a drop may read here: dropshelf sources lists them.", hintLine(2, nil))
}

// status says when the folder's queries call a server the member is not connected to.
func TestStatusNamesUnconnectedCalls(t *testing.T) {
	s := sourcesServer(t)
	e := newTEnv(t)
	s.signIn(e, s.alice())
	write(t, e.dir, map[string]string{"index.html": "<h1>sales</h1>",
		"_dropshelf/queries.yaml": "queries:\n  me: { source: company-mcp, tool: whoami }\n"})
	require.Equal(t, ExitOK, e.run("push", "--type", "site", "--slug", "sales", "--note", "first"), e.err.String())

	require.Equal(t, ExitOK, e.run("status"), e.err.String())
	require.Contains(t, e.out.String(), "_dropshelf/queries.yaml calls company-mcp, which you are not connected to")
	require.Contains(t, e.out.String(), "dropshelf sources lists them")

	e.stdin = "tok-alice\n"
	require.Equal(t, ExitOK, e.run("connections", "connect", "company-mcp", "--token"), e.err.String())
	e.stdin = ""
	require.Equal(t, ExitOK, e.run("status"), e.err.String())
	require.NotContains(t, e.out.String(), "not connected")
}

// With connectors off there is no source and no hint, and sources says the feature is off.
func TestSourcesWithConnectorsOff(t *testing.T) {
	s := newRealServer(t)
	e := newTEnv(t)
	s.signIn(e, s.alice())
	require.NotContains(t, e.out.String(), "data source")
	require.Equal(t, ExitOK, e.run("whoami"), e.err.String())
	require.NotContains(t, e.out.String(), "data source")
	require.Equal(t, ExitFeatureOff, e.run("sources"), e.err.String())
}

// A database source is listed with the scope its grants give, and its table entry parses.
func TestSourcesTableEntry(t *testing.T) {
	d := sourceDetail{Name: "sales", Driver: "postgres", Relations: []client.CatalogRelation{{Schema: "marketing", Name: "Daily Signups",
		Columns: []client.CatalogRelationColumns{{Name: "day", Type: "date"}, {Name: "signups", Type: "int"}}}}}
	e := newTEnv(t)
	a := &app{env: e.envFor(), ctx: context.Background(), json: true}
	require.NoError(t, a.showTable(d, "marketing.Daily Signups"))
	var shown struct{ QueriesYAML string }
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &shown), e.out.String())
	defs, err := connector.ParseQueryFile([]byte(shown.QueriesYAML))
	require.NoError(t, err, shown.QueriesYAML)
	require.Equal(t, "daily_signups", defs[0].Name)
	require.Contains(t, defs[0].SQL, `SELECT "day", "signups"`)
	require.Contains(t, defs[0].SQL, `FROM "marketing"."Daily Signups"`, "a name with capitals or a space is quoted, so it is the table's own")
	require.NotContains(t, defs[0].SQL, "LIMIT", "a limit would cut the page's data short with nothing to say so")
	var page struct{ PageJS string }
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &page))
	require.Contains(t, page.PageJS, `dropshelf.connect("sales").run("daily_signups")`, "the page's call runs the entry by its name")
	require.Contains(t, page.PageJS, "res.objects() is the rows as objects: [{ day, signups }, ...]")
	require.Contains(t, page.PageJS, "write :from in the SQL")
	require.Contains(t, shown.QueriesYAML, "Bound it with a WHERE on params")
}

// On Snowflake an upper-case column is aliased to the lower-case name the page reads, and a
// reserved word or a quote in a name stays a name.
func TestSelectSQL(t *testing.T) {
	db := "ANALYTICS"
	sel, from := selectSQL("snowflake", client.CatalogRelation{Database: &db, Schema: "PUBLIC", Name: "ORDERS",
		Columns: []client.CatalogRelationColumns{{Name: "DAY"}, {Name: "total"}, {Name: `we"ird`}}})
	require.Equal(t, `"DAY" AS "day", "total", "we""ird"`, sel)
	require.Equal(t, `"ANALYTICS"."PUBLIC"."ORDERS"`, from)
	sel, _ = selectSQL("postgres", client.CatalogRelation{Schema: "public", Name: "t", Columns: []client.CatalogRelationColumns{{Name: "Order"}}})
	require.Equal(t, `"Order"`, sel, "Postgres keeps the name as stored, unaliased")
}

func TestShellQuote(t *testing.T) {
	require.Equal(t, "company-mcp", shellQuote("company-mcp"))
	require.Equal(t, `'{"state":"won'\''t fix"}'`, shellQuote(`{"state":"won't fix"}`))
	require.Equal(t, `'SELECT "a" FROM "s"."t"'`, shellQuote(`SELECT "a" FROM "s"."t"`))
}

func TestToolEntryAndArgs(t *testing.T) {
	schemaJSON := json.RawMessage(`{"type":"object","required":["status","team-id"],"properties":{
		"status":{"type":"string","enum":["open","closed"]},
		"team-id":{"type":"integer","description":"The team.\nMore."},
		"limit":{"type":["integer","null"],"default":50},
		"labels":{"type":"array","items":{"type":"string"}}}}`)
	require.Equal(t, "status string (open|closed), team-id integer, labels? array of string, limit? integer or null", argsSummary(schemaJSON))
	require.Equal(t, `{"status":"open","team-id":0}`, exampleArgsJSON(schemaJSON))
	entry := toolEntry("tracker", client.SourceTool{Name: "List-Issues", InputSchema: schemaJSON})
	require.Contains(t, entry, "  list_issues:\n")
	require.Contains(t, entry, `      # limit: 50   # optional`)
	defs, err := connector.ParseQueryFile([]byte(entry))
	require.NoError(t, err, entry)
	require.Equal(t, "list_issues", defs[0].Name)
	require.JSONEq(t, `{"status":"open","team-id":0}`, string(defs[0].Args))

	// A required name the schema does not describe leaves args an empty mapping, not null.
	odd := toolEntry("tracker", client.SourceTool{Name: "search", InputSchema: json.RawMessage(`{"required":["q"],"properties":{"limit":{"type":"integer"}}}`)})
	defs, err = connector.ParseQueryFile([]byte(odd))
	require.NoError(t, err, odd)
	require.JSONEq(t, `{}`, string(defs[0].Args))

	// With every argument optional the entry deploys as printed, and still when one is uncommented.
	opt := toolEntry("tracker", client.SourceTool{Name: "list_issues", InputSchema: json.RawMessage(`{"properties":{"status":{"type":"string"},"team":{"type":"string"}}}`)})
	defs, err = connector.ParseQueryFile([]byte(opt))
	require.NoError(t, err, opt)
	require.JSONEq(t, `{}`, string(defs[0].Args))
	uncommented := strings.Replace(opt, `# status: ""   # optional`, `status: "open"`, 1)
	require.NotEqual(t, opt, uncommented)
	defs, err = connector.ParseQueryFile([]byte(uncommented))
	require.NoError(t, err, uncommented)
	require.JSONEq(t, `{"status":"open"}`, string(defs[0].Args))

	require.Equal(t, "none", argsSummary(nil))
	require.Equal(t, "data", queryName("--"))
	require.Equal(t, "a_b", queryName("A.B"))
}
