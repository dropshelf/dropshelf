package connector

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const specExample = `queries:
  daily_signups:
    source: sales
    sql: |
      SELECT day, channel, signups
      FROM marketing.daily_signups
      WHERE day >= :from AND day < :to
      ORDER BY day
    params:
      from: { type: date }
      to:   { type: date, default: today }
    cache: 1h

  my_region_revenue:
    source: sales
    sql: |
      SELECT month, revenue FROM sales.revenue_by_region
      WHERE region IN (SELECT region FROM sales.region_owners WHERE email = :viewer_email)
    params: {}
`

func TestParseQueryFile(t *testing.T) {
	qs, err := ParseQueryFile([]byte(specExample))
	require.NoError(t, err)
	require.Len(t, qs, 2)
	require.Equal(t, "daily_signups", qs[0].Name, "sorted by name")
	require.Equal(t, "sales", qs[0].Source)
	require.Equal(t, time.Hour, qs[0].Cache)
	today := "today"
	require.Equal(t, []Param{{Name: "from", Type: ParamDate}, {Name: "to", Type: ParamDate, Default: &today}}, qs[0].Params)
	require.Equal(t, "my_region_revenue", qs[1].Name)
	require.Zero(t, qs[1].Cache, "the source's default")
	require.Empty(t, qs[1].Params)

	none, err := ParseQueryFile([]byte("queries: {}\n"))
	require.NoError(t, err)
	require.Empty(t, none)

	many := &strings.Builder{}
	many.WriteString("queries:\n")
	for i := 0; i < 101; i++ {
		fmt.Fprintf(many, "  q%d: { source: s, sql: SELECT 1 }\n", i)
	}
	big := "queries:\n  q: { source: s, sql: '" + strings.Repeat("x", 257<<10) + "' }\n"
	for name, tc := range map[string]struct{ doc, want string }{
		"bad name":            {"queries:\n  Bad-Name: { source: s, sql: SELECT 1 }\n", "Bad-Name"},
		"101 queries":         {many.String(), "100"},
		"a 257 KiB file":      {big, "256 KiB"},
		"viewer param":        {"queries:\n  q: { source: s, sql: 'SELECT :viewer_email', params: { viewer_email: { type: string } } }\n", "query q"},
		"unknown type":        {"queries:\n  q: { source: s, sql: 'SELECT :a', params: { a: { type: money } } }\n", "query q"},
		"enum without values": {"queries:\n  q: { source: s, sql: 'SELECT :a', params: { a: { type: enum } } }\n", "query q"},
		"today on an int":     {"queries:\n  q: { source: s, sql: 'SELECT :a', params: { a: { type: int, default: today } } }\n", "query q"},
		"bad default":         {"queries:\n  q: { source: s, sql: 'SELECT :a', params: { a: { type: int, default: 1.5 } } }\n", "query q"},
		"enum default":        {"queries:\n  q: { source: s, sql: 'SELECT :a', params: { a: { type: enum, values: [x], default: y } } }\n", "query q"},
		"unknown key":         {"queries:\n  q: { source: s, sql: SELECT 1, cahce: 1h }\n", "cahce"},
		"no source":           {"queries:\n  q: { sql: SELECT 1 }\n", "query q"},
		"no sql":              {"queries:\n  q: { source: s }\n", "query q"},
		"bad cache":           {"queries:\n  q: { source: s, sql: SELECT 1, cache: soon }\n", "query q"},
		"bad param name":      {"queries:\n  q: { source: s, sql: 'SELECT 1', params: { 'a-b': { type: int } } }\n", "query q"},
		"not yaml":            {"queries: [\n", "queries.yaml"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseQueryFile([]byte(tc.doc))
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestAnEmptyQueriesFileIsNoQueries(t *testing.T) {
	qs, err := ParseQueryFile(nil)
	require.NoError(t, err)
	require.Empty(t, qs)
}

// as: names the grant a query runs under: a kind and a value, everyone, or role.
func TestQueryFileAs(t *testing.T) {
	doc := func(as string) []byte {
		return []byte("queries:\n  q:\n    source: s\n    sql: SELECT 1\n    as: \"" + as + "\"\n")
	}
	for as, want := range map[string]string{
		"crew:sales":             "crew:sales",
		"email:Kari@Example.com": "email:kari@example.com",
		"everyone":               "everyone",
		"role":                   "role",
		"crew: sales":            "crew:sales",
	} {
		defs, err := ParseQueryFile(doc(as))
		require.NoError(t, err, as)
		require.Equal(t, want, defs[0].As, as)
	}
	for _, bad := range []string{"team:sales", "crew:", "email:", "everyone:x", "role:x"} {
		_, err := ParseQueryFile(doc(bad))
		require.ErrorContains(t, err, "query q", bad)
	}
}
