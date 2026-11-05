package docfilter

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

func j(s string) json.RawMessage { return json.RawMessage(s) }

func TestParseTurnsWhereIntoTypedConditions(t *testing.T) {
	conds, err := Parse([]string{"place:eq:Taco Truck", "score:gte:3", "open:eq:true", "note:eq:null", "tag:in:[\"a\",\"b\"]", "createdBy:eq:01J8", "rev:gt:10", "createdAt:lt:2026-09-29T10:00:00Z"})
	require.NoError(t, err)
	require.Len(t, conds, 8)
	require.Equal(t, store.DocCond{Field: "place", Op: "eq", Value: j(`"Taco Truck"`)}, conds[0], "a value that is not a JSON literal is a string")
	require.Equal(t, j(`3`), conds[1].Value)
	require.Equal(t, j(`true`), conds[2].Value)
	require.Equal(t, j(`null`), conds[3].Value)
	require.Equal(t, "in", conds[4].Op)
	require.Equal(t, j(`"2026-09-29T10:00:00.000Z"`), conds[7].Value, "a timestamp stays a string, normalised to UTC milliseconds so code-point order is chronological")

	for _, bad := range []string{"place", "place:like:x", "1st:eq:x", "x:eq:{\"a\":1}", "x:eq:[1]", "x:in:1", "x:in:[{}]", "id:gt:x", "createdBy:lt:x", "createdAt:eq:not-a-time", "rev:eq:x", "createdAt:eq:\"2026-09-29T10:00:00Z\"", "x:in:null", "x:eq:1e999999", "x:gt:1e-999999", "x:in:[1E+401]"} {
		_, err := Parse([]string{bad})
		var e *Error
		require.ErrorAs(t, err, &e, bad)
	}
	_, err = Parse(make([]string, MaxConds+1))
	require.Error(t, err, "at most eight")
	// "x:eq:a:b" keeps the colons in the value.
	conds, err = Parse([]string{"x:eq:a:b"})
	require.NoError(t, err)
	require.Equal(t, j(`"a:b"`), conds[0].Value)
}

func TestParseOrder(t *testing.T) {
	f, desc, err := ParseOrder("", "")
	require.NoError(t, err)
	require.Equal(t, "createdAt", f)
	require.False(t, desc)
	f, desc, err = ParseOrder("score", "desc")
	require.NoError(t, err)
	require.Equal(t, "score", f)
	require.True(t, desc)
	_, _, err = ParseOrder("createdBy", "")
	require.Error(t, err, "not an order")
	_, _, err = ParseOrder("score", "sideways")
	require.Error(t, err)
}

// The order of section 5.4: rank, then numbers numerically, strings by code point, and the rest by
// canonical text. This table is shared with the SQL side's parity test in internal/store/postgres.
func TestCompareIsTheTotalOrder(t *testing.T) {
	ordered := []string{`null`, `false`, `true`, `-1`, `0`, `0.5`, `1`, `1e3`, `"B"`, `"a"`, `"b"`, `"ä"`, `["a"]`, `[]`, `{}`} // compound values by canonical text: `"` sorts before `]`
	for i := range ordered {
		for k := range ordered {
			got := Compare(j(ordered[i]), j(ordered[k]))
			switch {
			case i < k:
				require.Negative(t, got, "%s < %s", ordered[i], ordered[k])
			case i > k:
				require.Positive(t, got, "%s > %s", ordered[i], ordered[k])
			default:
				require.Zero(t, got, ordered[i])
			}
		}
	}
	require.Zero(t, Compare(j(`1.0`), j(`1`)), "numbers compare numerically")
	require.Zero(t, Compare(j(` "a" `), j(`"a"`)), "whitespace is not part of a value")
}

func TestMatchFollowsTheOrderAndTreatsMissingAsNull(t *testing.T) {
	d := &store.Doc{ID: "d", Rev: 7, Data: j(`{"place":"Taco Truck","score":3,"tags":["x"],"gone":null}`), CreatedBy: "U", CreatedAt: time.Date(2026, 9, 29, 10, 0, 0, 0, time.UTC), UpdatedAt: time.Date(2026, 9, 29, 11, 0, 0, 0, time.UTC)}
	yes := [][]string{{"place:eq:Taco Truck"}, {"score:gte:3", "score:lt:4"}, {"missing:eq:null"}, {"gone:eq:null"}, {"place:in:[\"Taco Truck\",\"Other\"]"}, {"score:lt:\"a\""}, {"createdBy:eq:U"}, {"rev:gte:7"}, {"createdAt:gte:2026-09-29T10:00:00Z", "updatedAt:lt:2026-09-29T12:00:00Z"}, {"id:in:[\"d\",\"e\"]"}}
	no := [][]string{{"place:eq:Other"}, {"score:gt:3"}, {"missing:ne:null"}, {"score:in:[1,2]"}, {"place:lt:\"B\""}, {"createdBy:ne:U"}, {"rev:lt:7"}, {"createdAt:lt:2026-09-29T10:00:00Z"}}
	for _, w := range yes {
		conds, err := Parse(w)
		require.NoError(t, err)
		ok, err := Match(d, conds)
		require.NoError(t, err)
		require.True(t, ok, w)
	}
	for _, w := range no {
		conds, err := Parse(w)
		require.NoError(t, err)
		ok, err := Match(d, conds)
		require.NoError(t, err)
		require.False(t, ok, w)
	}
	_, err := Match(&store.Doc{Data: j(`[1]`)}, nil)
	require.Error(t, err, "data that is not an object is a fault")
}

// Compound values order by jsonb's own text form (design section 5.4): numbers as numeric renders
// them, strings escaped the way Postgres escapes them and no further, keys by length then bytes.
func TestCompareCompoundValuesByJSONBText(t *testing.T) {
	require.Zero(t, Compare(j(`[1e3]`), j(`[1000]`)), "jsonb renders 1e3 as 1000")
	require.Zero(t, Compare(j(`[1.5e1]`), j(`[15]`)))
	require.Zero(t, Compare(j(`[-0.0]`), j(`[0.0]`)), "numeric has no negative zero")
	require.Zero(t, Compare(j(`[1E-3]`), j(`[0.001]`)))
	require.Negative(t, Compare(j(`[1.50]`), j(`[1.5]`)), "numeric keeps the scale: [1.50] against [1.5]")
	require.Negative(t, Compare(j(`["<"]`), j(`["="]`)), "no HTML escaping: < is 0x3C, = is 0x3D")
	require.Negative(t, Compare(j(`["\u2028"]`), j(`["\u2029"]`)), "U+2028 is written as itself")
	require.Zero(t, Compare(j(`{"bb":1,"a":2}`), j(`{"a":2,"bb":1}`)), "keys by length then bytes")
	require.Equal(t, `["a\"\\\b\f\n\r\t\u0001<", 1000, 0.001, {"a": 1.50, "bb": null}]`, canonical(j(`["a\"\\\b\f\n\r\t\u0001<",1e3,1E-3,{"bb":null,"a":1.50}]`)))
}

// An in list is bounded: SQL compares every row against every item and a stream every change, so an
// unbounded list is one request that stalls a replica.
func TestInIsBounded(t *testing.T) {
	items := make([]string, MaxInItems)
	for i := range items {
		items[i] = fmt.Sprint(i)
	}
	_, err := Parse([]string{"x:in:[" + strings.Join(items, ",") + "]"})
	require.NoError(t, err, "the cap itself is allowed")
	_, err = Parse([]string{"x:in:[" + strings.Join(append(items, "0"), ",") + "]"})
	var e *Error
	require.ErrorAs(t, err, &e)
	require.Contains(t, e.Msg, fmt.Sprint(MaxInItems))
}
