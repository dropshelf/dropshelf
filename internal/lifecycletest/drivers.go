package lifecycletest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/postgres"
)

// PostgresURLEnv names the database every store-backed test runs on. make test sets it to the
// Compose stack's Postgres when it is unset, so a laptop with the stack up needs nothing else; a
// test binary run without it fails on the first test that needs the store, and says what to run.
// It does not skip: a skip would let make test pass having proved nothing.
const PostgresURLEnv = "DROPSHELF_TEST_POSTGRES_URL"

// staleAfter is how old a test_* schema has to be before the sweep in checkBackend drops it. The
// schemas carry a ULID, so their age is in their name. An hour is longer than any run of the suite
// and shorter than anyone waits before wondering why the Compose database is full of schemas.
const staleAfter = time.Hour

var (
	checkOnce sync.Once
	checkErr  error
)

func base() string { return os.Getenv(PostgresURLEnv) }

// checkBackend dials the database once per test binary, and on the first success sweeps the
// schemas earlier runs left behind. Every helper below calls it, so the message is the first thing
// a developer without the stack sees, once, rather than 470 dial errors.
func checkBackend() error {
	checkOnce.Do(func() {
		checkErr = check(base())
		if checkErr != nil {
			return
		}
		admin, err := sql.Open("pgx", base())
		if err != nil {
			checkErr = err
			return
		}
		defer func() { _ = admin.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		checkErr = sweepStaleSchemas(ctx, admin, time.Now())
	})
	return checkErr
}

// check is the dial and the two messages, kept apart from the Once so a test can exercise both.
func check(base string) error {
	if base == "" {
		return errors.New(PostgresURLEnv + " is not set: run make test, which points it at the Compose stack, or set it to a Postgres you can create schemas in")
	}
	db, err := sql.Open("pgx", base)
	if err != nil {
		return fmt.Errorf("%s: %w", PostgresURLEnv, err)
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		host := base
		if u, perr := url.Parse(base); perr == nil && u.Host != "" {
			host = u.Host
		}
		return fmt.Errorf("cannot reach Postgres at %s: run make compose-backends (%w)", host, err)
	}
	return nil
}

// sweepStaleSchemas drops every test_<ulid> schema whose ULID is older than staleAfter before now.
// A schema younger than that may belong to a binary that is still running, in this package or
// another, and is left alone.
func sweepStaleSchemas(ctx context.Context, admin *sql.DB, now time.Time) error {
	rows, err := admin.QueryContext(ctx, `SELECT nspname FROM pg_namespace WHERE nspname LIKE 'test\_%'`)
	if err != nil {
		return fmt.Errorf("listing test schemas: %w", err)
	}
	var stale []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return err
		}
		id, err := ulid.ParseStrict(strings.ToUpper(strings.TrimPrefix(name, "test_")))
		if err != nil {
			continue // not one of ours
		}
		if now.Sub(ulid.Time(id.Time())) > staleAfter {
			stale = append(stale, name)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("listing test schemas: %w", err)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, name := range stale {
		if _, err := admin.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+name+" CASCADE"); err != nil {
			return fmt.Errorf("dropping stale schema %s: %w", name, err)
		}
	}
	return nil
}

func lowerULID(id ulid.ULID) string { return strings.ToLower(id.String()) }

// adminExec runs one statement on a pool of its own and closes it again. newSchema holds no
// connection for the life of a test, because every store-backed test in every package binary runs
// at once against one Postgres, and max_connections defaults to 100.
func adminExec(stmt string) error {
	admin, err := sql.Open("pgx", base())
	if err != nil {
		return err
	}
	_, err = admin.ExecContext(context.Background(), stmt)
	return errors.Join(err, admin.Close())
}

// newSchema creates a schema of the test's own on the database PostgresURLEnv names, drops it when
// the test ends, and answers the URL that selects it through search_path. A schema per test is what
// lets tests run beside each other without seeing each other's rows. Two things stay database-wide
// and are known: Migrate serialises on one advisory lock across every test binary, and a NOTIFY
// channel is shared by every schema, which is why nothing may listen on a bare channel name.
func newSchema(t *testing.T) string {
	t.Helper()
	if err := checkBackend(); err != nil {
		t.Fatal(err)
	}
	schema := "test_" + lowerULID(ulid.Make())
	require.NoError(t, adminExec("CREATE SCHEMA "+schema))
	t.Cleanup(func() { _ = adminExec("DROP SCHEMA " + schema + " CASCADE") })
	sep := "?"
	if strings.Contains(base(), "?") {
		sep = "&"
	}
	return fmt.Sprintf("%s%ssearch_path=%s", base(), sep, schema)
}

// Postgres opens a migrated store on a schema of its own. It is the store every test that is about
// logic rather than about a driver uses.
func Postgres(t *testing.T) store.Store {
	t.Helper()
	db, err := postgres.Open(newSchema(t))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.Migrate(context.Background()))
	return db
}

// PostgresURL is Postgres for a test that needs a database inside a configuration file rather than
// a store.Store: the schema is migrated and the URL is handed back.
func PostgresURL(t *testing.T) string {
	t.Helper()
	u := newSchema(t)
	db, err := postgres.Open(u)
	require.NoError(t, err)
	require.NoError(t, db.Migrate(context.Background()))
	require.NoError(t, db.Close())
	return u
}

// PostgresBare is a schema with nothing in it, not even the migrations table, for a test about a
// database the server has never touched.
func PostgresBare(t *testing.T) string {
	t.Helper()
	return newSchema(t)
}

// migrationsDir locates the Postgres driver's migration files from this file's own position, so the
// answer does not depend on which package's directory the test binary runs in.
func migrationsDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	return filepath.Join(filepath.Dir(thisFile), "..", "store", "postgres", "migrations")
}

// PostgresMigratedTo is a schema with only the first applied migrations applied, recorded the way
// Migrate records them, and the number of migrations the driver embeds. The files are applied by
// hand because Migrate has no way to stop part way, and stopping part way is the state a test of the
// toolbox's schema refusal is about.
func PostgresMigratedTo(t *testing.T, applied int) (url string, known int) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(migrationsDir(t), "*.sql"))
	require.NoError(t, err)
	require.Greater(t, len(files), applied)
	url = newSchema(t)
	raw, err := sql.Open("pgx", url)
	require.NoError(t, err)
	defer func() { require.NoError(t, raw.Close()) }()
	ctx := context.Background()
	_, err = raw.ExecContext(ctx, `CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL)`)
	require.NoError(t, err)
	for i, f := range files[:applied] { // Glob sorts, and the names begin with their version
		body, err := os.ReadFile(f)
		require.NoError(t, err)
		_, err = raw.ExecContext(ctx, string(body))
		require.NoError(t, err, f)
		_, err = raw.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES ($1, now())`, i+1)
		require.NoError(t, err)
	}
	return url, len(files)
}
