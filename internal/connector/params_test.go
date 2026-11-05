package connector

import (
	"github.com/dropshelf/dropshelf/internal/store"

	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParseArgs(t *testing.T) {
	today := "today"
	now := time.Date(2026, 10, 26, 23, 30, 0, 0, time.FixedZone("CET", 3600))
	prep := mustPrepare(t, def("WHERE d >= :from AND d < :to AND n = :n AND x = :x AND f = :flag AND k = :kind AND s = :s AND who = :viewer_email AND at < :at",
		Param{Name: "from", Type: ParamDate}, Param{Name: "to", Type: ParamDate, Default: &today}, Param{Name: "n", Type: ParamInt},
		Param{Name: "x", Type: ParamNumber}, Param{Name: "flag", Type: ParamBool}, Param{Name: "kind", Type: ParamEnum, Values: []string{"web", "app"}},
		Param{Name: "s", Type: ParamString}, Param{Name: "at", Type: ParamTimestamp}))
	ok := url.Values{"from": {"2026-10-01"}, "n": {"-12"}, "x": {"1.5"}, "flag": {"true"}, "kind": {"web"}, "s": {"æøå"}, "at": {"2026-10-26T10:00:00+02:00"}}
	args, err := ParseArgs(prep, ok, now)
	require.NoError(t, err)
	require.Equal(t, []string{"from", "to", "n", "x", "flag", "kind", "s", "viewer_email", "at"}, prep.Binds)
	require.Equal(t, "2026-10-01", args[0])
	require.Equal(t, "2026-10-26", args[1], "today is the UTC date")
	require.Equal(t, int64(-12), args[2])
	require.Equal(t, 1.5, args[3])
	require.Equal(t, true, args[4])
	require.Equal(t, "web", args[5])
	require.Equal(t, "æøå", args[6])
	require.Nil(t, args[7], "viewer slots are filled later")
	require.Equal(t, time.Date(2026, 10, 26, 8, 0, 0, 0, time.UTC), args[8])

	with := func(k, v string) url.Values {
		q := url.Values{}
		for key, vs := range ok {
			q[key] = append([]string(nil), vs...)
		}
		q.Set(k, v)
		return q
	}
	for name, tc := range map[string]struct {
		q    url.Values
		want string
	}{
		"bad date":      {with("from", "2026-13-40"), "from"},
		"exponent int":  {with("n", "1e3"), "n"},
		"word bool":     {with("flag", "yes"), "flag"},
		"enum case":     {with("kind", "Web"), "kind"},
		"nan":           {with("x", "NaN"), "x"},
		"bad timestamp": {with("at", "yesterday"), "at"},
		"long string":   {with("s", strings.Repeat("é", 1001)), "s"},
		"viewer email":  {with("viewer_email", "boss@example.com"), "viewer_email"},
		"unknown":       {with("nope", "1"), "nope"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseArgs(prep, tc.q, now)
			var pe *ParamError
			require.ErrorAs(t, err, &pe)
			require.Equal(t, tc.want, pe.Name)
		})
	}
	repeated := with("n", "1")
	repeated.Add("n", "2")
	_, err = ParseArgs(prep, repeated, now)
	var pe *ParamError
	require.ErrorAs(t, err, &pe)
	require.Equal(t, "n", pe.Name)
	missing := with("n", "1")
	missing.Del("from")
	_, err = ParseArgs(prep, missing, now)
	require.ErrorAs(t, err, &pe)
	require.Equal(t, "from", pe.Name)
	require.Contains(t, pe.Error(), "required")
	_, err = ParseArgs(prep, with("s", strings.Repeat("é", 1000)), now)
	require.NoError(t, err, "1000 characters, not bytes")
}

func TestFillViewer(t *testing.T) {
	q := def("WHERE a = :viewer_email AND g = ANY(:viewer_crews) AND id = :viewer_id AND b = :viewer_email")
	n := mustPrepare(t, q)
	args, err := ParseArgs(n, url.Values{}, time.Now())
	require.NoError(t, err)
	got := FillViewer(n, args, Viewer{UserID: "U1", Email: "kari@example.com", User: &store.User{Groups: []string{"north"}}}, BindNumbered)
	require.Equal(t, []any{"kari@example.com", []string{"north"}, "U1"}, got)

	pos, _, err := Prepare(q, BindPositional, nil)
	require.NoError(t, err)
	args, err = ParseArgs(pos, url.Values{}, time.Now())
	require.NoError(t, err)
	got = FillViewer(pos, args, Viewer{UserID: "U1", Email: "kari@example.com"}, BindPositional)
	require.Equal(t, []any{"kari@example.com", "[]", "U1", "kari@example.com"}, got, "a positional list is a JSON array string")
}
