package connectortest

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/store"
)

var lim = connector.Limits{MaxRows: 10000, MaxBytes: 5 << 20, Timeout: 30 * time.Second}

func open(t *testing.T, f Fixture, maxConns int) connector.Source {
	t.Helper()
	require.NoError(t, f.Driver.ValidateConfig(f.Config))
	require.NoError(t, f.Driver.ValidateSecret(f.Secret))
	src, err := f.Driver.Open(context.Background(), f.Config, f.Secret, connector.OpenOptions{MaxConns: maxConns, Timeout: 30 * time.Second})
	require.NoError(t, err)
	t.Cleanup(func() {
		if err := src.Close(); err != nil {
			t.Errorf("closing the source: %v", err)
		}
	})
	return src
}

func prepare(t *testing.T, f Fixture, sql string, params ...connector.Param) connector.Prepared {
	t.Helper()
	p, _, err := connector.Prepare(connector.QueryDef{Name: "q", SQL: sql, Params: params}, f.Driver.Bind(), f.Driver.DeniedFunctions())
	require.NoError(t, err)
	return p
}

func run(t *testing.T, src connector.Source, p connector.Prepared, args []any, l connector.Limits) (*Collector, error) {
	t.Helper()
	c := &Collector{}
	err := src.Run(context.Background(), p, args, l, connector.RunInfo{DropSlug: "suite", Query: "q"}, c)
	return c, err
}

func hasRel(rels connector.Relations, r connector.Relation) bool {
	for _, x := range rels {
		if x == r {
			return true
		}
	}
	return false
}

// Run is the suite. Each subtest opens its own source.
func Run(t *testing.T, f Fixture) {
	ctx := context.Background()
	signups := f.Rel("marketing", "daily_signups")

	t.Run("ping", func(t *testing.T) {
		require.NoError(t, open(t, f, 2).Ping(ctx))
	})

	t.Run("catalog lists only what the role can read", func(t *testing.T) {
		cat, err := open(t, f, 2).Catalog(ctx)
		require.NoError(t, err)
		byRel := map[connector.Relation]connector.CatalogRelation{}
		for _, r := range cat.Relations {
			byRel[r.Relation] = r
		}
		for _, want := range []connector.Relation{signups, f.Rel("sales", "revenue_by_region"), f.Rel("sales", "region_owners")} {
			require.Contains(t, byRel, want)
		}
		require.NotContains(t, byRel, f.Rel("sales", "secret_costs"), "never granted")
		view, ok := byRel[f.Rel("marketing", "signups_by_channel")]
		require.True(t, ok)
		require.True(t, view.View)
		require.Contains(t, view.DependsOn, signups)
		var cols []string
		for _, c := range byRel[signups].Columns {
			cols = append(cols, strings.ToLower(c.Name))
		}
		require.Equal(t, []string{"day", "channel", "signups"}, cols)
		require.Equal(t, connector.TypeDate, byRel[signups].Columns[0].Type)
		require.Equal(t, connector.TypeInt, byRel[signups].Columns[2].Type)
	})

	t.Run("check accepts reads and reports relations", func(t *testing.T) {
		src := open(t, f, 2)
		for name, tc := range map[string]struct {
			sql  string
			want []connector.Relation
		}{
			"plain":    {"SELECT day, signups FROM marketing.daily_signups", []connector.Relation{signups}},
			"cte":      {"WITH x AS (SELECT * FROM marketing.daily_signups) SELECT count(*) FROM x", []connector.Relation{signups}},
			"subquery": {"SELECT * FROM (SELECT channel FROM marketing.daily_signups) s", []connector.Relation{signups}},
			"join": {"SELECT r.month, r.revenue FROM sales.revenue_by_region r JOIN sales.region_owners o ON o.region = r.region",
				[]connector.Relation{f.Rel("sales", "revenue_by_region"), f.Rel("sales", "region_owners")}},
			"the view": {"SELECT * FROM marketing.signups_by_channel", []connector.Relation{signups}},
		} {
			t.Run(name, func(t *testing.T) {
				rels, err := src.Check(ctx, prepare(t, f, tc.sql))
				require.NoError(t, err)
				for _, w := range tc.want {
					require.True(t, hasRel(rels, w), "%s reports %s, got %v", name, w, rels)
				}
			})
		}
	})

	t.Run("check refuses writes", func(t *testing.T) {
		src := open(t, f, 2)
		for _, sql := range []string{
			"INSERT INTO marketing.daily_signups VALUES ('2026-01-01', 'x', 1)",
			"UPDATE marketing.daily_signups SET signups = 0 RETURNING day",
			"WITH x AS (DELETE FROM marketing.daily_signups RETURNING *) SELECT count(*) FROM x",
			"SELECT 1; SELECT 2",
			"CREATE TABLE marketing.copy AS SELECT * FROM marketing.daily_signups",
		} {
			_, err := src.Check(ctx, connector.Prepared{SQL: sql})
			require.ErrorIs(t, err, connector.ErrNotReadOnly, sql)
		}
	})

	t.Run("describe", func(t *testing.T) {
		cols, err := open(t, f, 2).Describe(ctx, prepare(t, f, "SELECT day, channel, signups FROM marketing.daily_signups WHERE day >= :from",
			connector.Param{Name: "from", Type: connector.ParamDate}))
		require.NoError(t, err)
		require.Len(t, cols, 3)
		c := &Collector{Cols: cols}
		require.Equal(t, []string{"day", "channel", "signups"}, c.names())
		require.Equal(t, []connector.ColumnType{connector.TypeDate, connector.TypeString, connector.TypeInt}, []connector.ColumnType{cols[0].Type, cols[1].Type, cols[2].Type})
	})

	t.Run("types", func(t *testing.T) {
		c, err := run(t, open(t, f, 2), prepare(t, f, "SELECT * FROM marketing.all_types"), nil, lim)
		require.NoError(t, err)
		require.Equal(t, f.Types.Columns, c.Cols)
		require.Len(t, c.Rows, 1)
		require.Equal(t, f.Types.Row, c.Rows[0])
	})

	t.Run("parameters bind", func(t *testing.T) {
		p := prepare(t, f, "SELECT count(*) AS n FROM marketing.daily_signups WHERE day >= :from AND channel = :channel",
			connector.Param{Name: "from", Type: connector.ParamDate}, connector.Param{Name: "channel", Type: connector.ParamString})
		// The seed's days move with the calendar, so the values are chosen to find every day or none:
		// what is checked is that each value reaches its own placeholder.
		count := func(from, channel string) int64 {
			args := make([]any, len(p.Binds))
			for i, b := range p.Binds {
				args[i] = map[string]any{"from": from, "channel": channel}[b]
			}
			c, err := run(t, open(t, f, 2), p, args, lim)
			require.NoError(t, err)
			n, ok := c.Rows[0][0].(int64)
			require.True(t, ok, "%T", c.Rows[0][0])
			return n
		}
		require.Positive(t, count("2000-01-01", "web"), "every day on the web channel")
		require.Zero(t, count("2999-01-01", "web"), "from binds to the date: no day after it")
		require.Zero(t, count("2000-01-01", "nobody"), "channel binds to the channel")
	})

	t.Run("empty result keeps columns", func(t *testing.T) {
		c, err := run(t, open(t, f, 2), prepare(t, f, "SELECT day, channel FROM marketing.daily_signups WHERE 1 = 0"), nil, lim)
		require.NoError(t, err)
		require.Equal(t, []string{"day", "channel"}, c.names())
		require.Empty(t, c.Rows)
	})

	t.Run("max rows", func(t *testing.T) {
		l := lim
		l.MaxRows = 3
		_, err := run(t, open(t, f, 2), prepare(t, f, "SELECT day FROM marketing.daily_signups ORDER BY day LIMIT 4"), nil, l)
		require.ErrorIs(t, err, connector.ErrTooManyRows)
		l.MaxRows = 4
		c, err := run(t, open(t, f, 2), prepare(t, f, "SELECT day FROM marketing.daily_signups ORDER BY day LIMIT 4"), nil, l)
		require.NoError(t, err, "exactly the limit is fine")
		require.Len(t, c.Rows, 4)
	})

	t.Run("a writer's error stops the run", func(t *testing.T) {
		c := &Collector{Budget: 200}
		err := open(t, f, 2).Run(ctx, prepare(t, f, "SELECT * FROM marketing.daily_signups"), nil, lim, connector.RunInfo{DropSlug: "suite", Query: "q"}, c)
		require.ErrorIs(t, err, connector.ErrTooLarge)
		require.Less(t, len(c.Rows), 20, "the driver stopped reading")
	})

	t.Run("timeout", func(t *testing.T) {
		l := lim
		l.Timeout = 200 * time.Millisecond
		start := time.Now()
		// Prepared without the denylist: Snowflake's sleep is SYSTEM$WAIT, which a deploy refuses.
		sleep, _, err := connector.Prepare(connector.QueryDef{Name: "q", SQL: f.SQL["sleep"]}, f.Driver.Bind(), nil)
		require.NoError(t, err)
		_, err = run(t, open(t, f, 2), sleep, nil, l)
		require.ErrorIs(t, err, connector.ErrTimeout)
		require.Less(t, time.Since(start), 5*time.Second)
	})

	t.Run("a list visitor parameter binds", func(t *testing.T) {
		registerRegions()
		p := prepare(t, f, f.SQL["viewer_list"])
		north := connector.Viewer{UserID: "U1", Email: "user@example.com", User: &store.User{ID: "U1", Name: "north"}}
		args := connector.FillViewer(p, make([]any, len(p.Binds)), north, f.Driver.Bind())
		c, err := run(t, open(t, f, 2), p, args, lim)
		require.NoError(t, err)
		require.NotEmpty(t, c.Rows)
		for _, row := range c.Rows {
			require.Equal(t, "north", row[1])
		}
		args = connector.FillViewer(p, make([]any, len(p.Binds)), connector.Viewer{UserID: "U1", Email: "user@example.com"}, f.Driver.Bind())
		c, err = run(t, open(t, f, 2), p, args, lim)
		require.NoError(t, err)
		require.Empty(t, c.Rows, "an empty list, no rows")
	})

	t.Run("a source error is a SourceError", func(t *testing.T) {
		_, err := run(t, open(t, f, 2), prepare(t, f, "SELECT no_such_column FROM marketing.daily_signups"), nil, lim)
		var se *connector.SourceError
		require.True(t, errors.As(err, &se), "got %v", err)
		require.NotEmpty(t, se.Msg)
	})

	if f.OpenConnections != nil {
		t.Run("connections reused", func(t *testing.T) {
			src := open(t, f, 2)
			p := prepare(t, f, "SELECT 1 AS one")
			for i := 0; i < 50; i++ {
				_, err := run(t, src, p, nil, lim)
				require.NoError(t, err)
			}
			n, err := f.OpenConnections(ctx)
			require.NoError(t, err)
			require.LessOrEqual(t, n, 2)
		})
	}
}

var regionsOnce sync.Once

// registerRegions adds :viewer_regions, a list-valued visitor parameter: the visitor's name as a
// one-item list, or the empty list for a visitor without a row. It exercises how each driver binds a
// list, which is the part a list parameter needs from the driver.
func registerRegions() {
	regionsOnce.Do(func() {
		connector.RegisterViewerParam(connector.ViewerParam{Name: "viewer_regions", List: true, Value: func(v connector.Viewer) any {
			if v.User == nil {
				return []string{}
			}
			return []string{v.User.Name}
		}})
	})
}
