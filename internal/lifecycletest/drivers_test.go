package lifecycletest

import (
	"context"
	"database/sql"
	"net/url"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store/postgres"
)

// searchPath reads the search_path a helper appended, which is the schema the caller was given.
func searchPath(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	require.NoError(t, err)
	sp := u.Query().Get("search_path")
	require.NotEmpty(t, sp)
	return sp
}

func TestPostgresURLIsAMigratedSchemaOfItsOwn(t *testing.T) {
	a := PostgresURL(t)
	b := PostgresURL(t)
	require.NotEqual(t, searchPath(t, a), searchPath(t, b), "two calls are two schemas")
	db, err := postgres.Open(a)
	require.NoError(t, err)
	defer db.Close()
	applied, known, err := db.SchemaVersion(context.Background())
	require.NoError(t, err)
	require.Equal(t, known, applied, "the schema is fully migrated")
}

func TestPostgresBareHasNoTables(t *testing.T) {
	db, err := postgres.Open(PostgresBare(t))
	require.NoError(t, err)
	defer db.Close()
	applied, _, err := db.SchemaVersion(context.Background())
	require.NoError(t, err)
	require.Zero(t, applied)
	var exists bool
	require.NoError(t, db.DB().QueryRowContext(context.Background(), `SELECT to_regclass('schema_migrations') IS NOT NULL`).Scan(&exists))
	require.False(t, exists, "not even the migrations table")
}

func TestPostgresMigratedToStopsShort(t *testing.T) {
	// One short of the binary, whatever the binary embeds: with a single migration that is the
	// migrations table with nothing recorded in it.
	_, known := PostgresMigratedTo(t, 0)
	u, _ := PostgresMigratedTo(t, known-1)
	db, err := postgres.Open(u)
	require.NoError(t, err)
	defer db.Close()
	applied, gotKnown, err := db.SchemaVersion(context.Background())
	require.NoError(t, err)
	require.Equal(t, known-1, applied)
	require.Equal(t, known, gotKnown, "known is what the driver embeds")
}

// A schema a killed run left behind an hour ago is swept; one a running binary made a minute ago is
// not, or parallel packages would delete each other's schemas.
func TestStaleSchemasAreSwept(t *testing.T) {
	require.NoError(t, checkBackend())
	admin, err := sql.Open("pgx", base())
	require.NoError(t, err)
	// A cleanup rather than a defer, and registered first so it runs last: the drops below are
	// cleanups too, and a defer would close the pool before they ran.
	t.Cleanup(func() { _ = admin.Close() })
	ctx := context.Background()
	old := "test_" + lowerULID(ulid.MustNew(ulid.Timestamp(time.Now().Add(-2*time.Hour)), nil))
	fresh := "test_" + lowerULID(ulid.MustNew(ulid.Timestamp(time.Now().Add(-time.Minute)), nil))
	for _, s := range []string{old, fresh} {
		_, err := admin.ExecContext(ctx, "CREATE SCHEMA "+s)
		require.NoError(t, err)
		t.Cleanup(func() { _, _ = admin.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+s+" CASCADE") })
	}
	require.NoError(t, sweepStaleSchemas(ctx, admin, time.Now()))
	var n int
	require.NoError(t, admin.QueryRowContext(ctx, `SELECT COUNT(*) FROM pg_namespace WHERE nspname = $1`, old).Scan(&n))
	require.Zero(t, n, "the old schema is gone")
	require.NoError(t, admin.QueryRowContext(ctx, `SELECT COUNT(*) FROM pg_namespace WHERE nspname = $1`, fresh).Scan(&n))
	require.Equal(t, 1, n, "the fresh one stays")
}

func TestCheckExplainsAMissingOrUnreachableBackend(t *testing.T) {
	require.EqualError(t, check(""),
		"DROPSHELF_TEST_POSTGRES_URL is not set: run make test, which points it at the Compose stack, or set it to a Postgres you can create schemas in")
	err := check("postgres://nobody@127.0.0.1:1/nothing?sslmode=disable&connect_timeout=1")
	require.ErrorContains(t, err, "cannot reach Postgres at 127.0.0.1:1: run make compose-backends")
}
