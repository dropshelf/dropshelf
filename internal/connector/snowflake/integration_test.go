package snowflake

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	sf "github.com/snowflakedb/gosnowflake/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/connector/connectortest"
)

// The conformance suite against a real account, which runs only when these are set and skips
// otherwise; make integration-snowflake fails on a skip. The user signs in with the private key
// (its PEM, or a path to it) as ROLE, the read-only role. When SETUP_ROLE is set too, the user
// switches to it first to create the fixture in DATABASE and grant ROLE its part.
var snowflakeEnv = []string{"ACCOUNT", "USER", "ROLE", "WAREHOUSE", "DATABASE", "PRIVATE_KEY"}

func envOf(name string) string { return os.Getenv("DROPSHELF_TEST_SNOWFLAKE_" + name) }

func TestConformance(t *testing.T) {
	for _, n := range snowflakeEnv {
		if envOf(n) == "" {
			t.Skip("DROPSHELF_TEST_SNOWFLAKE_" + n + " is not set")
		}
	}
	key := []byte(envOf("PRIVATE_KEY"))
	if !strings.HasPrefix(strings.TrimSpace(string(key)), "-----") {
		b, err := os.ReadFile(string(key))
		require.NoError(t, err)
		key = b
	}
	c := Config{Account: envOf("ACCOUNT"), User: envOf("USER"), Role: envOf("ROLE"), Warehouse: envOf("WAREHOUSE"), Database: envOf("DATABASE")}
	cfg, err := json.Marshal(c)
	require.NoError(t, err)
	if role := envOf("SETUP_ROLE"); role != "" {
		setUp(t, c, role, key)
	}
	db := strings.ToUpper(c.Database)
	at := time.Date(2026, 10, 26, 8, 0, 0, 0, time.UTC)
	connectortest.Run(t, connectortest.Fixture{
		Driver: Driver(), Config: cfg, Secret: key, Database: db,
		SQL: map[string]string{
			"sleep":       "SELECT SYSTEM$WAIT(2)",
			"viewer_list": "SELECT month, region, revenue FROM sales.revenue_by_region WHERE ARRAY_CONTAINS(region::variant, PARSE_JSON(:viewer_regions)) ORDER BY month",
		},
		Rel: func(schema, name string) connector.Relation {
			return connector.Relation{Database: db, Schema: strings.ToUpper(schema), Name: strings.ToUpper(name)}
		},
		// Snowflake answers unquoted names in upper case. The values are what the driver should
		// hand over; the first run on a real account confirms them (plan Phase 5).
		Types: connectortest.TypesWant{
			Columns: []connector.Column{
				{Name: "T_TEXT", Type: connector.TypeString}, {Name: "T_INT", Type: connector.TypeInt}, {Name: "T_BIG", Type: connector.TypeInt},
				{Name: "T_NUMERIC", Type: connector.TypeNumber}, {Name: "T_NAN", Type: connector.TypeNumber}, {Name: "T_FLOAT", Type: connector.TypeNumber},
				{Name: "T_INF", Type: connector.TypeNumber}, {Name: "T_BOOL", Type: connector.TypeBool}, {Name: "T_DATE", Type: connector.TypeDate},
				{Name: "T_TS", Type: connector.TypeTimestamp}, {Name: "T_JSON", Type: connector.TypeJSON}, {Name: "T_BYTES", Type: connector.TypeBytes},
				{Name: "T_NULL", Type: connector.TypeString},
			},
			Row: []any{"æøå", int64(42), "9007199254740993", "1234.50", "NaN", 1.5, "+Inf", true, "2026-10-26",
				at, json.RawMessage("{\n  \"a\": 1\n}"), []byte{1, 2}, nil},
		},
	})
}

// setUp runs testdata/warehouse-init.sql in the test database as role, one statement at a time.
func setUp(t *testing.T, c Config, role string, key []byte) {
	t.Helper()
	pk, err := parseKey(key)
	require.NoError(t, err)
	c.Role = role
	db := sql.OpenDB(sf.NewConnector(sf.SnowflakeDriver{}, sessionConfig(c, pk, 2*time.Minute)))
	defer func() { _ = db.Close() }()
	script, err := os.ReadFile("testdata/warehouse-init.sql")
	require.NoError(t, err)
	ctx := context.Background()
	for _, stmt := range strings.Split(strings.ReplaceAll(string(script), "{{READER}}", envOf("ROLE")), ";\n") {
		var lines []string
		for _, l := range strings.Split(stmt, "\n") {
			if !strings.HasPrefix(strings.TrimSpace(l), "--") {
				lines = append(lines, l)
			}
		}
		if s := strings.TrimSpace(strings.Join(lines, "\n")); s != "" {
			_, err := db.ExecContext(ctx, s)
			require.NoError(t, err, s)
		}
	}
}
