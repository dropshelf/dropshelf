package connector

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

func def(sql string, params ...Param) QueryDef {
	return QueryDef{Name: "q", Source: "sales", SQL: sql, Params: params}
}

func p(name string, typ ParamType) Param { return Param{Name: name, Type: typ} }

func TestPlaceholders(t *testing.T) {
	for _, tc := range []struct {
		name, sql        string
		params           []Param
		numbered, posSQL string
		numBinds         []string
		posBinds         []string
	}{
		{"one", "SELECT * FROM t WHERE a = :from", []Param{p("from", ParamDate)},
			"SELECT * FROM t WHERE a = $1", "SELECT * FROM t WHERE a = ?", []string{"from"}, []string{"from"}},
		{"twice", "WHERE a >= :from AND b < :from", []Param{p("from", ParamDate)},
			"WHERE a >= $1 AND b < $1", "WHERE a >= ? AND b < ?", []string{"from"}, []string{"from", "from"}},
		{"two names", "WHERE a = :x AND b = :y AND c = :x", []Param{p("x", ParamInt), p("y", ParamInt)},
			"WHERE a = $1 AND b = $2 AND c = $1", "WHERE a = ? AND b = ? AND c = ?", []string{"x", "y"}, []string{"x", "y", "x"}},
		{"string literal", "SELECT 'it''s :x' WHERE a = :y", []Param{p("y", ParamInt)},
			"SELECT 'it''s :x' WHERE a = $1", "SELECT 'it''s :x' WHERE a = ?", []string{"y"}, []string{"y"}},
		{"quoted identifier", `SELECT "col:x" FROM t`, nil, `SELECT "col:x" FROM t`, `SELECT "col:x" FROM t`, nil, nil},
		{"line comment", "SELECT 1 -- :x\nFROM t", nil, "SELECT 1 -- :x\nFROM t", "SELECT 1 -- :x\nFROM t", nil, nil},
		{"block comment", "SELECT 1 /* :x */ FROM t", nil, "SELECT 1 /* :x */ FROM t", "SELECT 1 /* :x */ FROM t", nil, nil},
		{"dollar quote", "SELECT $tag$ :x $tag$, $$ :y $$", nil, "SELECT $tag$ :x $tag$, $$ :y $$", "SELECT $tag$ :x $tag$, $$ :y $$", nil, nil},
		{"cast", "SELECT a::date, :d::text", []Param{p("d", ParamString)}, "SELECT a::date, $1::text", "SELECT a::date, ?::text", []string{"d"}, []string{"d"}},
		{"paths", `SELECT payload:user_id, "p":k, arr[1:2], f(x):y FROM t`, nil,
			`SELECT payload:user_id, "p":k, arr[1:2], f(x):y FROM t`, `SELECT payload:user_id, "p":k, arr[1:2], f(x):y FROM t`, nil, nil},
		{"after a space", "WHERE col :from", []Param{p("from", ParamInt)}, "WHERE col $1", "WHERE col ?", []string{"from"}, []string{"from"}},
		{"escape string", `SELECT E'\'' WHERE a = :x`, []Param{p("x", ParamInt)},
			`SELECT E'\'' WHERE a = $1`, `SELECT E'\'' WHERE a = ?`, []string{"x"}, []string{"x"}},
		{"slice without a lower bound", "SELECT arr[:n] FROM t", nil, "SELECT arr[:n] FROM t", "SELECT arr[:n] FROM t", nil, nil},
		{"in parentheses", "IN (:a,:b)", []Param{p("a", ParamInt), p("b", ParamInt)}, "IN ($1,$2)", "IN (?,?)", []string{"a", "b"}, []string{"a", "b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, _, err := Prepare(def(tc.sql, tc.params...), BindNumbered, nil)
			require.NoError(t, err)
			require.Equal(t, tc.numbered, n.SQL)
			require.Equal(t, tc.numBinds, n.Binds)
			q, _, err := Prepare(def(tc.sql, tc.params...), BindPositional, nil)
			require.NoError(t, err)
			require.Equal(t, tc.posSQL, q.SQL)
			require.Equal(t, tc.posBinds, q.Binds)
		})
	}

	_, _, err := Prepare(def("WHERE a = :foo"), BindNumbered, nil)
	require.ErrorContains(t, err, "foo")
	_, warnings, err := Prepare(def("SELECT 1", p("unused", ParamInt)), BindNumbered, nil)
	require.NoError(t, err)
	require.Len(t, warnings, 1)
	require.Contains(t, warnings[0], "unused")

	v, _, err := Prepare(def("WHERE owner = :viewer_email AND region = ANY(:viewer_crews) AND id = :viewer_email"), BindNumbered, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"viewer_email", "viewer_crews"}, v.ViewerParams)
	require.Equal(t, "WHERE owner = $1 AND region = ANY($2) AND id = $1", v.SQL)
}

var snowflakeRules = []DenyRule{{Name: "result_scan"}, {Name: "last_query_id"}, {Name: "system$", Prefix: true}, {Name: "query_history", Prefix: true}}
var postgresRules = []DenyRule{{Name: "dblink", Prefix: true}, {Name: "lo_", Prefix: true}, {Name: "table_to_", Prefix: true}, {Name: "query_to_", Prefix: true}}

func TestDeniedFunctions(t *testing.T) {
	_, _, err := Prepare(def("SELECT * FROM TABLE(RESULT_SCAN(LAST_QUERY_ID()))"), BindPositional, snowflakeRules)
	require.ErrorContains(t, err, "result_scan")
	_, _, err = Prepare(def(`SELECT * FROM TABLE("RESULT_SCAN"('01ab'))`), BindPositional, snowflakeRules)
	require.ErrorContains(t, err, "result_scan", "a quoted call is refused too")
	_, _, err = Prepare(def("SELECT 'query_to_xml(x)', count(*) FROM t"), BindNumbered, postgresRules)
	require.NoError(t, err, "inside a string literal is not a call")
	for _, call := range []string{"SELECT system$whitelist()", "SELECT dblink_exec('x')", "SELECT lo_import('/etc/passwd')",
		"SELECT table_to_xml('t', true, true, '')", "SELECT * FROM TABLE(information_schema.query_history_by_user())", "SELECT pg_catalog.query_to_xml ('select 1', true, true, '')"} {
		_, _, err := Prepare(def(call), BindNumbered, append(append([]DenyRule{}, snowflakeRules...), postgresRules...))
		require.Error(t, err, call)
	}
	_, _, err = Prepare(def("SELECT count(*), lower(name) FROM t"), BindNumbered, postgresRules)
	require.NoError(t, err, "ordinary functions are fine")

	// An escape string ends where Postgres ends it: \' does not keep it open.
	for _, sneaky := range []string{
		`SELECT E'\'', query_to_xml('SELECT email FROM sales.region_owners', true, false, '')`,
		`SELECT e'\\' AS a, query_to_xml('x', true, false, '')`,
		`SELECT E'a\'b''c' AS x, lo_import('/etc/passwd')`,
		`SELECT 1 /* a /* b */ c */, dblink('x')`,
	} {
		_, _, err := Prepare(def(sneaky), BindNumbered, postgresRules)
		require.Error(t, err, sneaky)
	}
	_, _, err = Prepare(def(`SELECT E'\'' AS q, 'query_to_xml(' AS r`), BindNumbered, postgresRules)
	require.NoError(t, err, "a call inside an escape string is not a call")
	_, _, err = Prepare(def(`SELECT 1 /* a /* query_to_xml(x) */ still a comment */ FROM t`), BindNumbered, postgresRules)
	require.NoError(t, err, "comments nest")

	rels := Relations{rel("SNOWFLAKE", "ACCOUNT_USAGE", "QUERY_HISTORY"), rel("ANALYTICS", "MARKETING", "SIGNUPS")}
	out := DeniedRelations(rels, []DenyRule{{Name: "snowflake.account_usage.", Prefix: true}})
	require.Equal(t, Relations{rel("SNOWFLAKE", "ACCOUNT_USAGE", "QUERY_HISTORY")}, out)
	// A rule without a database matches the relation in any database.
	rels = Relations{rel("ANALYTICS", "INFORMATION_SCHEMA", "QUERY_HISTORY"), rel("ANALYTICS", "MARKETING", "QUERY_HISTORY")}
	out = DeniedRelations(rels, []DenyRule{{Name: "information_schema.query_history"}})
	require.Equal(t, Relations{rel("ANALYTICS", "INFORMATION_SCHEMA", "QUERY_HISTORY")}, out)
}

func TestPreparedFromRoundTrips(t *testing.T) {
	d := def("SELECT day, n FROM t WHERE day >= :from AND kind = :kind AND who = :viewer_email AND day < :from",
		Param{Name: "from", Type: ParamDate}, Param{Name: "kind", Type: ParamEnum, Values: []string{"a", "b"}})
	for _, style := range []BindStyle{BindNumbered, BindPositional} {
		at, _, err := Prepare(d, style, nil)
		require.NoError(t, err)
		params, err := json.Marshal(at.Params)
		require.NoError(t, err)
		stored := &store.DropQuery{SQL: d.SQL, Params: params, ViewerParams: at.ViewerParams}
		got, err := PreparedFrom(stored, style)
		require.NoError(t, err)
		require.Equal(t, at, got)
		require.Equal(t, Hash("src", at), Hash("src", got))
	}
}

func TestHashCoversParams(t *testing.T) {
	base := def("WHERE k = :k", Param{Name: "k", Type: ParamEnum, Values: []string{"a", "b"}})
	h := func(d QueryDef) string {
		p, _, err := Prepare(d, BindNumbered, nil)
		require.NoError(t, err)
		return Hash("src", p)
	}
	widened := def("WHERE k = :k", Param{Name: "k", Type: ParamEnum, Values: []string{"a", "b", "c"}})
	free := def("WHERE k = :k", Param{Name: "k", Type: ParamString})
	dflt := "a"
	withDefault := def("WHERE k = :k", Param{Name: "k", Type: ParamEnum, Values: []string{"a", "b"}, Default: &dflt})
	require.NotEqual(t, h(base), h(widened))
	require.NotEqual(t, h(base), h(free))
	require.NotEqual(t, h(base), h(withDefault))
	require.NotEqual(t, Hash("src", mustPrepare(t, base)), Hash("other", mustPrepare(t, base)), "the source is in the hash")
	require.Len(t, h(base), 64)
	require.False(t, strings.ContainsAny(h(base), "ABCDEF"), "lower-case hex")

	a, err := ParseQueryFile([]byte("queries:\n  q:\n    source: s\n    sql: SELECT :k\n    params:\n      k: { type: enum, values: [a, b] }\n"))
	require.NoError(t, err)
	b, err := ParseQueryFile([]byte("queries:\n  q:\n    params:\n      k: { values: [a, b], type: enum }\n    sql: SELECT :k\n    source: s\n"))
	require.NoError(t, err)
	require.Equal(t, Hash("s", mustPrepare(t, a[0])), Hash("s", mustPrepare(t, b[0])), "key order does not matter")
}

func mustPrepare(t *testing.T, d QueryDef) Prepared {
	t.Helper()
	p, _, err := Prepare(d, BindNumbered, nil)
	require.NoError(t, err)
	return p
}

// Which parameter fills which placeholder is part of the hash: swapping a viewer parameter for one
// the caller picks keeps the SQL and the declarations and must still need a fresh approval (final
// review, Codex 1).
func TestHashCoversWhichParameterFillsEachPlaceholder(t *testing.T) {
	viewer := def("WHERE email = :viewer_email AND :email <> ''", p("email", ParamString))
	swapped := def("WHERE email = :email AND :viewer_email <> ''", p("email", ParamString))
	a, b := mustPrepare(t, viewer), mustPrepare(t, swapped)
	require.Equal(t, a.SQL, b.SQL, "the driver text alone cannot tell them apart")
	require.NotEqual(t, Hash("src", a), Hash("src", b))
}
