package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/connector/connectortest"
)

const fixtureDB = connectortest.PostgresFixtureDB

func fixture(t *testing.T) *url.URL { return connectortest.PostgresFixture(t) }

func configFor(t *testing.T, u *url.URL, user string) json.RawMessage {
	return connectortest.PostgresConfig(t, u, user)
}

func TestConformance(t *testing.T) {
	u := fixture(t)
	ts := time.Date(2026, 10, 26, 8, 0, 0, 0, time.UTC)
	connectortest.Run(t, connectortest.Fixture{
		Driver: Driver(),
		Config: configFor(t, u, "dropshelf_reader"),
		Secret: []byte("reader"),
		SQL: map[string]string{
			"sleep":       "SELECT pg_sleep(2)",
			"viewer_list": "SELECT month, region, revenue FROM sales.revenue_by_region WHERE region = ANY(:viewer_regions) ORDER BY month",
		},
		Rel: func(schema, name string) connector.Relation { return connector.Relation{Schema: schema, Name: name} },
		Types: connectortest.TypesWant{
			Columns: []connector.Column{
				{Name: "t_text", Type: connector.TypeString}, {Name: "t_int", Type: connector.TypeInt}, {Name: "t_big", Type: connector.TypeInt},
				{Name: "t_numeric", Type: connector.TypeNumber}, {Name: "t_nan", Type: connector.TypeNumber}, {Name: "t_float", Type: connector.TypeNumber},
				{Name: "t_inf", Type: connector.TypeNumber}, {Name: "t_bool", Type: connector.TypeBool}, {Name: "t_date", Type: connector.TypeDate},
				{Name: "t_ts", Type: connector.TypeTimestamp}, {Name: "t_json", Type: connector.TypeJSON}, {Name: "t_bytes", Type: connector.TypeBytes},
				{Name: "t_null", Type: connector.TypeString},
			},
			Row: []any{"æøå", int64(42), "9007199254740993", "123456789012345678901234567890", "NaN", 1.5, "Infinity", true, "2026-10-26",
				ts, json.RawMessage(`{"a": 1}`), []byte{1, 2}, nil},
		},
		OpenConnections: func(ctx context.Context) (int, error) {
			conn, err := pgx.Connect(ctx, u.String())
			if err != nil {
				return 0, err
			}
			defer conn.Close(ctx)
			var n int
			err = conn.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE usename = 'dropshelf_reader' AND datname = $1`, fixtureDB).Scan(&n)
			return n, err
		},
	})
}

// The role is the first limit and the transaction the second: even signed in as the database's
// owner, a run cannot write.
func TestARunCannotWrite(t *testing.T) {
	u := fixture(t)
	user := u.User.Username()
	pass, _ := u.User.Password()
	ctx := context.Background()
	src, err := Driver().Open(ctx, configFor(t, u, user), []byte(pass), connector.OpenOptions{MaxConns: 1, Timeout: 10 * time.Second})
	require.NoError(t, err)
	defer src.Close()
	err = src.Run(ctx, connector.Prepared{SQL: "SELECT marketing.write_something()"}, nil,
		connector.Limits{MaxRows: 10, MaxBytes: 1 << 20, Timeout: 10 * time.Second}, connector.RunInfo{}, &connectortest.Collector{})
	var se *connector.SourceError
	require.True(t, errors.As(err, &se), "got %v", err)
	require.Contains(t, se.Msg, "read-only")
	db, err := pgx.Connect(ctx, u.String())
	require.NoError(t, err)
	defer db.Close(ctx)
	var n int
	require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM marketing.daily_signups WHERE channel = 'evil'`).Scan(&n))
	require.Zero(t, n)
}

// Servers before 16 have no GENERIC_PLAN; the fallback must report the same relations.
func TestLegacyExplainAgrees(t *testing.T) {
	u := fixture(t)
	ctx := context.Background()
	modern, err := Driver().Open(ctx, configFor(t, u, "dropshelf_reader"), []byte("reader"), connector.OpenOptions{MaxConns: 1, Timeout: 10 * time.Second})
	require.NoError(t, err)
	defer modern.Close()
	legacy, err := (&driver{forceLegacyExplain: true}).Open(ctx, configFor(t, u, "dropshelf_reader"), []byte("reader"), connector.OpenOptions{MaxConns: 1, Timeout: 10 * time.Second})
	require.NoError(t, err)
	defer legacy.Close()
	for _, sql := range []string{
		"SELECT * FROM marketing.signups_by_channel",
		"SELECT r.month FROM sales.revenue_by_region r JOIN sales.region_owners o ON o.region = r.region WHERE r.month >= :from AND o.email = :viewer_email",
	} {
		p, _, err := connector.Prepare(connector.QueryDef{Name: "q", SQL: sql, Params: []connector.Param{{Name: "from", Type: connector.ParamDate}}}, connector.BindNumbered, nil)
		require.NoError(t, err)
		a, err := modern.Check(ctx, p)
		require.NoError(t, err)
		b, err := legacy.Check(ctx, p)
		require.NoError(t, err)
		require.ElementsMatch(t, a, b, sql)
	}
	_, err = legacy.Check(ctx, connector.Prepared{SQL: "WITH x AS (DELETE FROM marketing.daily_signups RETURNING *) SELECT count(*) FROM x"})
	require.ErrorIs(t, err, connector.ErrNotReadOnly)
}

func TestPlanWalk(t *testing.T) {
	b, err := os.ReadFile("testdata/plan_view.json")
	require.NoError(t, err)
	rels, err := relationsOf(b, Driver().DeniedFunctions())
	require.NoError(t, err)
	require.Equal(t, connector.Relations{{Schema: "marketing", Name: "daily_signups"}}, rels)

	b, err = os.ReadFile("testdata/plan_cte_delete.json")
	require.NoError(t, err)
	_, err = relationsOf(b, Driver().DeniedFunctions())
	require.ErrorIs(t, err, connector.ErrNotReadOnly, "a write anywhere in the plan")
}

func TestDriverRules(t *testing.T) {
	d := Driver()
	require.Equal(t, "postgres", d.Name())
	require.Equal(t, "sql", d.Kind())
	require.Equal(t, connector.BindNumbered, d.Bind())
	require.Error(t, d.ValidateSecret(nil))
	require.NoError(t, d.ValidateConfig(json.RawMessage(`{"host":"db","database":"w","user":"r"}`)))
	for _, bad := range []string{`{}`, `{"host":"db","user":"r"}`, `{"host":"db","database":"w"}`, `{"host":"db","database":"w","user":"r","sslmode":"sometimes"}`,
		`{"host":"db","database":"w","user":"r","port":70000}`, `{"host":"db","database":"w","user":"r","nope":1}`, `{"host":"db","database":"w","user":"r","rootCert":"not pem"}`} {
		require.Error(t, d.ValidateConfig(json.RawMessage(bad)), bad)
	}
	for _, f := range []string{"query_to_xml", "dblink_exec", "lo_import", "pg_read_file", "current_setting", "table_to_xml", "schema_to_xml", "database_to_xml", "cursor_to_xml"} {
		denied := false
		for _, r := range d.DeniedFunctions() {
			denied = denied || r.Matches(f)
		}
		require.True(t, denied, f)
	}
	_, ok := connector.LookupDriver("postgres")
	require.True(t, ok, "registered")
}

// The plan is the second net under the lexer: a denied call the lexer missed is still in the
// plan's expressions.
func TestThePlanCatchesADeniedCall(t *testing.T) {
	u := fixture(t)
	ctx := context.Background()
	src, err := Driver().Open(ctx, configFor(t, u, "dropshelf_reader"), []byte("reader"), connector.OpenOptions{MaxConns: 1, Timeout: 10 * time.Second})
	require.NoError(t, err)
	defer src.Close()
	for _, sql := range []string{
		"SELECT query_to_xml('SELECT email FROM sales.region_owners', true, false, '')",
		"SELECT * FROM marketing.daily_signups WHERE current_setting('search_path') <> ''",
		"SELECT x FROM query_to_xml('SELECT 1', true, false, '') AS x",
	} {
		_, err := src.Check(ctx, connector.Prepared{SQL: sql})
		var denied *connector.DeniedFunctionError
		require.ErrorAs(t, err, &denied, sql)
	}
}

// Every run reads strings and bytes the way the lexer and the value conversion expect, whatever the
// source database's own defaults are.
func TestTheSessionSettings(t *testing.T) {
	u := fixture(t)
	ctx := context.Background()
	src, err := Driver().Open(ctx, configFor(t, u, "dropshelf_reader"), []byte("reader"), connector.OpenOptions{MaxConns: 1, Timeout: 10 * time.Second})
	require.NoError(t, err)
	defer src.Close()
	c := &connectortest.Collector{}
	err = src.Run(ctx, connector.Prepared{SQL: "SELECT current_setting('standard_conforming_strings') AS s, current_setting('bytea_output') AS b"}, nil,
		connector.Limits{MaxRows: 1, MaxBytes: 1 << 20, Timeout: 5 * time.Second}, connector.RunInfo{}, c)
	require.NoError(t, err)
	require.Equal(t, []any{"on", "hex"}, c.Rows[0])
}

// A table the role reads through column grants is a table it reads: the catalog lists it with the
// columns it may read, so the view rule sees it when a query names it (final review, Fable 2).
func TestTheCatalogListsTablesReadThroughColumnGrants(t *testing.T) {
	u := fixture(t)
	ctx := context.Background()
	src, err := Driver().Open(ctx, configFor(t, u, "dropshelf_reader"), []byte("reader"), connector.OpenOptions{MaxConns: 1, Timeout: 10 * time.Second})
	require.NoError(t, err)
	defer func() { _ = src.Close() }()
	cat, err := src.Catalog(ctx)
	require.NoError(t, err)
	var cols []string
	found := false
	for _, r := range cat.Relations {
		if r.Schema == "sales" && r.Name == "region_targets" {
			found = true
			for _, c := range r.Columns {
				cols = append(cols, c.Name)
			}
		}
	}
	require.True(t, found, "a table read through column grants is in the catalog")
	require.Equal(t, []string{"region", "target"}, cols, "with only the columns the role may read")
}
