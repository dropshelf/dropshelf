package cli

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
	"github.com/dropshelf/dropshelf/internal/client"
	srvconfig "github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/connector/httpkind"
	"github.com/dropshelf/dropshelf/internal/connector/httpkind/apitest"
	"github.com/dropshelf/dropshelf/internal/store"
)

// apiServer is a real instance with a source named issues over a test API. Alice's grant admits
// GET /items, GET /status/* and POST /echo; no grant names bob.
func apiServer(t *testing.T) (*realServer, *apitest.API) {
	t.Helper()
	secrets := []string{"0123456789abcdef0123456789abcdef"}
	s := newRealServer(t, func(c *srvconfig.Config) {
		c.Connectors.Enabled = true
		c.Connectors.Secrets = secrets
		c.Connectors.HTTP.AllowHTTP = true
	})
	api := apitest.New(t)
	sealer, err := connector.NewSealer(secrets)
	require.NoError(t, err)
	// The test API listens on this machine, which the instance's own rule never lets a call reach.
	httpkind.Setup(httpkind.Options{Sealer: sealer, Client: &httpkind.Client{Rule: apitest.Rule{}, AllowHTTP: true, AllowPrivate: true, MaxResponseBytes: 64 << 10, Version: "test"}})
	t.Cleanup(func() { httpkind.Setup(httpkind.Options{}) })
	sealed, err := sealer.Seal([]byte("mark-token-mark-token"))
	require.NoError(t, err)
	cfg, err := json.Marshal(map[string]any{"baseUrl": api.URL, "auth": "bearer", "private": true, "note": "Issues only.", "docs": "https://docs.example.com/api"})
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, s.st.Connectors().CreateSource(context.Background(), &store.ConnectorSource{ID: ulid.Make().String(), Name: "issues",
		Kind: httpkind.Kind, Driver: httpkind.Driver, Config: cfg, SecretSealed: sealed,
		Grants: []store.SourceGrant{{ID: ulid.Make().String(), Kind: store.GrantEmail, Value: "alice@example.com", Scope: []store.ScopeEntry{
			{Method: "GET", Path: "/items"}, {Method: "GET", Path: "/status/*"}, {Method: "POST", Path: "/echo"}}}},
		CacheDefault: 15 * time.Minute, CacheMin: time.Minute, Timeout: 10 * time.Second, MaxRows: 1000, MaxConcurrent: 2, MaxBytes: 1 << 20, CreatedAt: now, UpdatedAt: now}))
	return s, api
}

func TestSourcesListsAnHTTPSource(t *testing.T) {
	s, api := apiServer(t)
	e := newTEnv(t)
	s.signIn(e, s.alice())
	require.Contains(t, e.out.String(), "1 data source a drop may read here")
	require.NotContains(t, e.out.String(), "needs you to connect", "nobody connects to an API: it has a credential of its own")
	e.out.Reset()

	require.Equal(t, ExitOK, e.run("sources"), e.err.String())
	out := e.out.String()
	require.Regexp(t, `issues\s+HTTP API\s+granted\s+`, out)
	require.Contains(t, out, api.URL)
	require.Contains(t, out, "GET /items, GET /status/*, POST /echo")
	require.NotContains(t, out, "Not connected to issues")
	require.NotContains(t, out, "mark-token")

	b := newTEnv(t)
	s.signIn(b, s.bob())
	b.out.Reset()
	require.Equal(t, ExitOK, b.run("sources"), b.err.String())
	require.NotContains(t, b.out.String(), "issues", "a source no grant names them on is not listed")
}

func TestSourcesShowHTTP(t *testing.T) {
	s, api := apiServer(t)
	e := newTEnv(t)
	s.signIn(e, s.alice())
	e.out.Reset()

	require.Equal(t, ExitOK, e.run("sources", "show", "issues"), e.err.String())
	out := e.out.String()
	require.Contains(t, out, "issues is an API at "+api.URL+".")
	require.Contains(t, out, "Issues only.")
	require.Contains(t, out, "Its documentation: https://docs.example.com/api")
	require.Regexp(t, `GET\s+/items`, out)
	require.Regexp(t, `GET\s+/status/\*`, out)
	require.Regexp(t, `POST\s+/echo`, out)
	require.Contains(t, out, "Answers are cached for 15m")
	require.Contains(t, out, "queries:\n  items:\n    source: issues\n    path: /items\n")
	require.Contains(t, out, "dropshelf.connect(\"issues\").run(\"items\")")
	require.Contains(t, out, "dropshelf sources run issues --path /items")
	require.NotContains(t, out, "mark-token")

	e.out.Reset()
	require.Equal(t, ExitOK, e.run("sources", "show", "issues", "--json"), e.err.String())
	var d struct {
		Kind, BaseURL, Note, Docs, QueriesYAML string
		Paths                                  []struct{ Method, Path string }
	}
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &d), e.out.String())
	require.Equal(t, "http", d.Kind)
	require.Equal(t, api.URL, d.BaseURL)
	require.Len(t, d.Paths, 3)
	require.Contains(t, d.QueriesYAML, "path: /items")

	require.Equal(t, ExitUsage, e.run("sources", "show", "issues", "items"), "an API has no tool or table to name")
	require.Contains(t, e.err.String(), "an API has neither tools nor tables")
}

// An entry for a path with a part a grant leaves open declares it as a parameter.
func TestHTTPEntryTurnsAnOpenSegmentIntoAParameter(t *testing.T) {
	entry, name, path, params := httpEntry("issues", []scopePath{{Method: "GET", Path: "/repos/*/issues"}})
	require.Equal(t, "issues", name)
	require.Equal(t, "/repos/{{part}}/issues", path)
	require.Equal(t, []string{"part"}, params)
	require.Equal(t, "queries:\n  issues:\n    source: issues\n    path: /repos/{{part}}/issues\n    params:\n      part: { type: string }\n", entry)

	entry, _, path, _ = httpEntry("gl", []scopePath{{Method: "POST", Path: "/search"}, {Method: "GET", Path: "/projects/*/merge_requests/*/notes/**"}})
	require.Equal(t, "/projects/{{part}}/merge_requests/{{part2}}/notes", path, "the first GET, and what ** leaves open is left off")
	require.Contains(t, entry, "      part: { type: string }\n      part2: { type: string }\n")

	entry, name, _, _ = httpEntry("gl", nil)
	require.Equal(t, "items", name)
	require.Contains(t, entry, "    path: /items\n", "with every GET open, a path to replace")
}

func TestSourcesRunCall(t *testing.T) {
	s, api := apiServer(t)
	e := newTEnv(t)
	s.signIn(e, s.alice())
	e.out.Reset()

	require.Equal(t, ExitOK, e.run("sources", "run", "issues", "--path", "/items", "--fields", "id,title"), e.err.String())
	require.Equal(t, "GET", api.Last().Method)
	require.Equal(t, "/items", api.Last().Path)
	var got []map[string]any
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &got), e.out.String())
	require.Equal(t, []map[string]any{{"id": float64(1), "title": "first"}, {"id": float64(2), "title": "second"}, {"id": float64(3), "title": "third"}}, got)

	e.out.Reset()
	require.Equal(t, ExitOK, e.run("sources", "run", "issues", "--path", "/echo", "--method", "POST", "--body", `{"a":1}`, "--query", "a=1", "--query", "a=2", "--query", "state=open"), e.err.String())
	require.Equal(t, "POST", api.Last().Method)
	require.JSONEq(t, `{"a":1}`, api.Last().Body)
	require.Equal(t, "a=1&a=2&state=open", api.Last().RawQuery, "a name given twice is sent twice")

	e.out.Reset()
	require.Equal(t, ExitOK, e.run("sources", "run", "issues", "--path", "/items", "--json"), e.err.String())
	var ans struct {
		Result    []map[string]any
		FetchedAt string
	}
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &ans), e.out.String())
	require.Len(t, ans.Result, 3)
	require.NotEmpty(t, ans.FetchedAt)

	// A path no grant covers, and an API that fails: each said as the instance says it.
	require.Equal(t, ExitFailure, e.run("sources", "run", "issues", "--path", "/other"))
	require.Contains(t, e.err.String(), "calls GET /other, which your grants on source issues do not cover")
	e.err.Reset()
	require.Equal(t, ExitFailure, e.run("sources", "run", "issues", "--path", "/status/404"))
	require.Contains(t, e.err.String(), "refused the call (404)")
	require.Contains(t, e.err.String(), "the api says no", "the person trying reads what the API said")

	b := newTEnv(t)
	s.signIn(b, s.bob())
	require.Equal(t, ExitFailure, b.run("sources", "run", "issues", "--path", "/items"))
	require.Contains(t, b.err.String(), "no source issues that you may use")
}

func TestSourcesRunCallRefusals(t *testing.T) {
	s, api := apiServer(t)
	e := newTEnv(t)
	s.signIn(e, s.alice())
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--path", "/items", "--sql", "SELECT 1"}, "give one of a tool, --sql or --path"},
		{[]string{"whoami", "--path", "/items"}, "give one of a tool, --sql or --path"},
		{[]string{"--path", "/echo", "--body", `{"a":1}`}, "--body goes with --method POST"},
		{[]string{"--path", "/echo", "--method", "POST", "--body", "not json"}, "--body is a JSON object"},
		{[]string{"--path", "/echo", "--method", "POST", "--body", `[1]`}, "--body is a JSON object"},
		{[]string{"--path", "/items", "--method", "DELETE"}, "--method is GET or POST"},
		{[]string{"--path", "/items", "--query", "novalue"}, "--query is name=value"},
		{[]string{"--path", "/items", "--param", "a=1"}, "--param is for --sql"},
		{[]string{"--path", "/items", "--args", "{}"}, "--args is for a tool"},
		{[]string{"--sql", "SELECT 1", "--query", "a=1"}, "--query is for --path"},
		{[]string{"--sql", "SELECT 1", "--fields", "a"}, "--fields is for --path"},
	} {
		e.err.Reset()
		require.Equal(t, ExitUsage, e.run(append([]string{"sources", "run", "issues"}, c.args...)...), "%v", c.args)
		require.Contains(t, e.err.String(), c.want, "%v", c.args)
	}
	require.Zero(t, api.Count(), "none of them was sent")
}

func TestListedKindNamesAnAPI(t *testing.T) {
	require.Equal(t, "API", listedKind(client.ListedQuery{Kind: "http"}))
	require.Equal(t, "MCP server", listedKind(client.ListedQuery{Kind: "mcp"}))
}

// Whatever a grant's pattern is, the entry printed for it is one the queries file takes and the
// grant covers: an agent pastes it as it is.
func TestHTTPEntryIsAlwaysOneThatPublishes(t *testing.T) {
	for _, c := range []scopePath{
		{"GET", "/items"}, {"GET", "/"}, {"GET", "/**"}, {"GET", "/*"}, {"GET", "/items/"}, {"GET", "/a/*/"}, {"GET", "/a/*/b/**"}, {"GET", "/v1/*/*/*"},
		{"GET", "/foo:"}, {"GET", "/null"}, {"GET", "/true"}, {"GET", "/@me"}, {"GET", "/_search"}, {"GET", "/a b"}, {"POST", "/search"}, {"POST", "/graphql/**"},
	} {
		entry, name, path, _ := httpEntry("api", []scopePath{c})
		defs, err := connector.ParseQueryFile([]byte(entry))
		require.NoError(t, err, "%s %s:\n%s", c.Method, c.Path, entry)
		require.Len(t, defs, 1, "%s %s:\n%s", c.Method, c.Path, entry)
		require.Equal(t, name, defs[0].Name)
		require.NotNil(t, defs[0].HTTP, entry)
		require.Equal(t, c.Method, defs[0].HTTP.Method, entry)
		require.Equal(t, path, defs[0].HTTP.Path, entry)
		pat, err := httpkind.ParsePattern(c.Path)
		if err != nil {
			continue // not a pattern a grant can hold
		}
		call, err := httpkind.ParseCallPath(defs[0].HTTP.Path)
		require.NoError(t, err, entry)
		require.True(t, pat.Covers(call), "%s does not cover the entry's %s", c.Path, path)
	}
	// With only a POST to go by, the entry is that POST.
	entry, _, _, _ := httpEntry("api", []scopePath{{"POST", "/search"}})
	require.Contains(t, entry, "    method: POST\n    path: /search\n")
}

func TestSourcesShowHTTPWithOnlyAPost(t *testing.T) {
	s, _ := apiServer(t)
	ctx := context.Background()
	src, err := s.st.Connectors().GetSourceByName(ctx, "issues")
	require.NoError(t, err)
	_, err = s.st.Connectors().SetGrants(ctx, src.ID, []store.SourceGrant{{ID: ulid.Make().String(), Kind: store.GrantEmail, Value: "alice@example.com",
		Scope: []store.ScopeEntry{{Method: "POST", Path: "/echo"}}}}, src.GrantsVersion)
	require.NoError(t, err)
	e := newTEnv(t)
	s.signIn(e, s.alice())
	e.out.Reset()
	require.Equal(t, ExitOK, e.run("sources", "show", "issues"), e.err.String())
	require.Contains(t, e.out.String(), "    method: POST\n    path: /echo\n")
	require.Contains(t, e.out.String(), "dropshelf sources run issues --path /echo --method POST")
}

func TestSourcesRunCallKeepsABodyAsWritten(t *testing.T) {
	s, api := apiServer(t)
	e := newTEnv(t)
	s.signIn(e, s.alice())
	require.Equal(t, ExitOK, e.run("sources", "run", "issues", "--path", "/echo", "--method", "POST", "--body", `{"id":12345678901234567,"html":"<b>"}`, "--pick", "method"), e.err.String())
	require.JSONEq(t, `{"id":12345678901234567,"html":"<b>"}`, api.Last().Body)
	require.Contains(t, api.Last().Body, "12345678901234567", "a wide number is sent as it was typed")
	require.Contains(t, e.out.String(), "POST", "--pick kept one part of the answer")
	require.NotContains(t, e.out.String(), "headers")
}

func TestSourcesRunCallSaysWhatToTypeInstead(t *testing.T) {
	s, api := apiServer(t)
	e := newTEnv(t)
	s.signIn(e, s.alice())
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--path", "/items?state=open"}, "--query state=open"},
		{[]string{"--path", "/items#top"}, "a path has no #"},
		{[]string{"--path", "items"}, "starts with /"},
		{[]string{"--path", "/items/{{id}}"}, "write the value out"},
		{[]string{"--path", "/items/<id>"}, "write the value out"},
		{[]string{"--path", "/items", "--fields", ","}, "--fields names at least one key"},
		{[]string{"--path", "/items", "--pick", "a", "--param", "x=1", "--args", "{}"}, "--param is for --sql"},
	} {
		e.err.Reset()
		require.Equal(t, ExitUsage, e.run(append([]string{"sources", "run", "issues"}, c.args...)...), "%v", c.args)
		require.Contains(t, e.err.String(), c.want, "%v", c.args)
	}
	require.Zero(t, api.Count())

	// The wrong way to try a source is answered with the right one, in the CLI's own flags.
	e.err.Reset()
	require.Equal(t, ExitUsage, e.run("sources", "run", "issues", "--sql", "SELECT 1"))
	require.Contains(t, e.err.String(), "issues is an API: try it with --path")
	e.err.Reset()
	require.Equal(t, ExitUsage, e.run("sources", "run", "issues", "whoami"))
	require.Contains(t, e.err.String(), "issues is an API: try it with --path")
}

// An API answers for neither a database nor an MCP server when a page's connector is matched to a
// source: it is not asked for tools, and not reported as a kind this CLI does not know.
func TestScanLeavesAnAPIOutOfMatching(t *testing.T) {
	s := clitest.New(t)
	e := newTEnv(t)
	e.signedIn(s)
	exported(t, e, "issuedesk")
	s.Sources = []clitest.Source{{Name: "issues", Kind: "http"}}
	require.Equal(t, ExitOK, e.run("migrate", "claude", "scan", "page"), e.err.String())
	out := e.out.String() + e.err.String()
	require.NotContains(t, out, "cannot tell what issues has")
	require.NotContains(t, out, "does not know")
	require.NotContains(t, out, "connections connect issues")
}

// The page's call passes a value for every part of the path the entry made a parameter, so the two
// copied together run.
func TestSourcesShowHTTPPassesThePathsParameters(t *testing.T) {
	s, _ := apiServer(t)
	ctx := context.Background()
	src, err := s.st.Connectors().GetSourceByName(ctx, "issues")
	require.NoError(t, err)
	_, err = s.st.Connectors().SetGrants(ctx, src.ID, []store.SourceGrant{{ID: ulid.Make().String(), Kind: store.GrantEmail, Value: "alice@example.com",
		Scope: []store.ScopeEntry{{Method: "GET", Path: "/teams/*/status/*"}}}}, src.GrantsVersion)
	require.NoError(t, err)
	e := newTEnv(t)
	s.signIn(e, s.alice())
	e.out.Reset()
	require.Equal(t, ExitOK, e.run("sources", "show", "issues"), e.err.String())
	out := e.out.String()
	require.Contains(t, out, "    path: /teams/{{part}}/status/{{part2}}\n")
	require.Contains(t, out, `dropshelf.connect("issues").run("status", { part: '...', part2: '...' })`)
	require.Contains(t, out, "// part and part2 fill the path: pass a real value for each.")

	e.out.Reset()
	require.Equal(t, ExitOK, e.run("sources", "show", "issues", "--json"), e.err.String())
	var d struct{ PageJS string }
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &d), e.out.String())
	require.Contains(t, d.PageJS, `.run("status", { part: '...', part2: '...' })`)
}
