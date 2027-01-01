package connector

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func one(t *testing.T, file string) QueryDef {
	t.Helper()
	defs, err := ParseQueryFile([]byte(file))
	require.NoError(t, err)
	require.Len(t, defs, 1)
	return defs[0]
}

func refused(t *testing.T, file, want string) {
	t.Helper()
	_, err := ParseQueryFile([]byte(file))
	require.Error(t, err, file)
	require.Contains(t, err.Error(), want, file)
}

func TestParseHTTPCall(t *testing.T) {
	d := one(t, `
queries:
  search_issues:
    source: jira
    method: POST
    path: /rest/api/3/search
    body:
      maxResults: 100
      jql: 'project = {{project}} AND status = "{{status}}"'
      fields: [summary, status, assignee]
    pick: issues
    as: everyone
    params:
      project: { type: enum, values: [OPS, WEB] }
      status:  { type: enum, values: [Open, Done], default: Open }
    cache: 10m
`)
	require.NotNil(t, d.HTTP)
	require.Equal(t, "jira", d.Source)
	require.Equal(t, "POST", d.HTTP.Method)
	require.Equal(t, "/rest/api/3/search", d.HTTP.Path)
	require.Equal(t, `{"fields":["summary","status","assignee"],"jql":"project = {{project}} AND status = \"{{status}}\"","maxResults":100}`, string(d.HTTP.Body), "canonical: keys sorted")
	require.Nil(t, d.HTTP.Query)
	require.Equal(t, "issues", d.HTTP.Pick)
	require.Equal(t, "everyone", d.As)
	require.Len(t, d.Params, 2)
	require.Empty(t, d.SQL)
	require.Empty(t, d.Tool)
	require.Nil(t, d.Docs)
}

func TestParseHTTPCallDefaults(t *testing.T) {
	d := one(t, "queries:\n  open_issues:\n    source: gitlab\n    path: /projects/{{project}}/issues\n    query: { state: opened, per_page: 100, labels: [bug, \"{{label}}\"] }\n    fields: [title, web_url]\n    params:\n      project: { type: int }\n      label: { type: string }\n")
	require.Equal(t, "GET", d.HTTP.Method, "GET when left out")
	require.Equal(t, `{"labels":["bug","{{label}}"],"per_page":100,"state":"opened"}`, string(d.HTTP.Query))
	require.Nil(t, d.HTTP.Body)
	require.Equal(t, []string{"title", "web_url"}, d.HTTP.Fields, "fields on a call keeps keys of the answer, and is no collection query's")
}

func TestParseHTTPCallRefuses(t *testing.T) {
	call := func(extra string) string { return "queries:\n  q:\n    source: api\n    path: /items\n" + extra }
	for want, file := range map[string]string{
		"method is GET or POST":                     call("    method: get\n"),
		"method is GET or POST, not DELETE":         call("    method: DELETE\n"),
		"a body is sent with POST":                  call("    body: { a: 1 }\n"),
		"has a path beside sql or tool":             call("    sql: SELECT 1\n"),
		"has a path beside sql or tool ":            call("    tool: whoami\n"),
		"has args, which are for a tool call":       call("    args: { a: 1 }\n"),
		"query must be a mapping":                   call("    query: [a, b]\n"),
		"query value a must be a scalar or a list":  call("    query: { a: { b: 1 } }\n"),
		"query value a must be a scalar or a list ": call("    query: { a: [[1]] }\n"),
		"body must be a mapping":                    call("    method: POST\n    body: [1]\n"),
		"fields must be a list of keys":             call("    fields: title\n"),
		"fields must be a list of keys ":            call("    fields: [title, [a]]\n"),
		"an anchor or an alias is not allowed":      call("    method: POST\n    body: { a: &x 1, b: *x }\n"),
		"names a collection and a path":             "queries:\n  q:\n    collection: votes\n    path: /items\n",
	} {
		refused(t, file, strings.TrimSpace(want))
	}
	big := strings.Repeat("x", MaxArgsBytes)
	refused(t, call("    method: POST\n    body: { a: \""+big+"\" }\n"), "at most 64 KiB")

	for _, key := range []string{"method: GET", "query: { a: 1 }", "body: { a: 1 }", "pick: items"} {
		refused(t, "queries:\n  q:\n    source: db\n    sql: SELECT 1\n    "+key+"\n", strings.SplitN(key, ":", 2)[0]+" is for a call")
	}
}

func TestACollectionQueryKeepsItsFields(t *testing.T) {
	d := one(t, "queries:\n  q:\n    collection: votes\n    fields: [name]\n")
	require.NotNil(t, d.Docs)
	require.Nil(t, d.HTTP)
	refused(t, "queries:\n  q:\n    source: db\n    sql: SELECT 1\n    fields: [name]\n", "fields is for a collection query")
}

func TestOtherKindsRefuseACall(t *testing.T) {
	def := QueryDef{Name: "q", Source: "db", HTTP: &HTTPDef{Method: "GET", Path: "/items"}}
	err := sqlKind{}.ValidateDef(def)
	require.ErrorContains(t, err, "query q has a path, and its source db does not call an api")
}

// A key written with nothing under it is not a key left out: a call's path, method and pick say
// what they are or are not there.
func TestParseHTTPCallRefusesEmptyKeys(t *testing.T) {
	refused(t, "queries:\n  q:\n    source: db\n    sql: SELECT 1\n    path:\n", "path")
	refused(t, "queries:\n  q:\n    source: api\n    path:\n", "path is a path under the source's base address")
	refused(t, "queries:\n  q:\n    source: api\n    path: \"\"\n", "path is a path under the source's base address")
	refused(t, "queries:\n  q:\n    source: api\n    path: [a]\n", "path is a path under the source's base address")
	refused(t, "queries:\n  q:\n    source: api\n    path: /items\n    method:\n", "method is GET or POST")
	refused(t, "queries:\n  q:\n    source: api\n    path: /items\n    pick:\n", "pick")
	refused(t, "queries:\n  q:\n    source: api\n    path: /items\n    query: { a: null }\n", "query value a may not be empty")
	refused(t, "queries:\n  q:\n    source: api\n    path: /items\n    query: { a: [1, null] }\n", "query value a may not be empty")
	refused(t, "queries:\n  q:\n    source: api\n    path: /items\n    fields: [title, 1]\n", "fields must be a list of keys")
	refused(t, "queries:\n  q:\n    source: api\n    path: /items\n    fields: [~]\n", "fields must be a list of keys")
	refused(t, "queries:\n  q:\n    source: api\n    path: /items\n    fields: [&x title]\n", "fields must be a list of keys")
}

func TestParseHTTPCallNamesItsOwnMapping(t *testing.T) {
	deep := strings.Repeat("{ a: ", 40) + "1" + strings.Repeat(" }", 40)
	_, err := ParseQueryFile([]byte("queries:\n  q:\n    source: api\n    method: POST\n    path: /items\n    body: " + deep + "\n"))
	require.Error(t, err)
	require.Contains(t, err.Error(), "body")
	require.NotContains(t, err.Error(), "args")
	_, err = ParseQueryFile([]byte("queries:\n  q:\n    source: api\n    path: /items\n    query: { a: &x 1, b: *x }\n"))
	require.Error(t, err)
	require.Contains(t, err.Error(), "query")
	require.NotContains(t, err.Error(), "args")
	big := strings.Repeat("x", MaxArgsBytes)
	_, err = ParseQueryFile([]byte("queries:\n  q:\n    source: api\n    path: /items\n    query: { a: \"" + big + "\" }\n"))
	require.ErrorContains(t, err, "at most 64 KiB")
}

// A call keeps at most so many keys: the list is matched against every item of an answer.
func TestCheckCallHoldsFieldsToACount(t *testing.T) {
	many := make([]string, MaxFields+1)
	for i := range many {
		many[i] = fmt.Sprintf("f%d", i)
	}
	require.ErrorContains(t, CheckCall(HTTPDef{Method: MethodGet, Path: "/a", Fields: many}), "fields")
	require.NoError(t, CheckCall(HTTPDef{Method: MethodGet, Path: "/a", Fields: many[:MaxFields]}))
}
