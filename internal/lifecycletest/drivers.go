package lifecycletest

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/postgres"
	"github.com/dropshelf/dropshelf/internal/store/sqlite"
)

// PostgresURLEnv names the live backend. A test that needs the second driver skips without it, the
// way internal/store/postgres and internal/blob/s3 already do, so make test stays hermetic and the
// interleavings run under make test-integration.
const PostgresURLEnv = "DROPSHELF_TEST_POSTGRES_URL"

// Postgres opens a migrated store on a schema of its own, and skips the test when the backend is not
// configured. A schema per test is what lets these run beside each other, and beside the driver
// conformance suite, without seeing each other's rows; it is dropped when the test ends.
//
// This is the driver every finding of the transactional class needs. Its transactions are READ
// COMMITTED, so a re-read inside one takes no row lock and the gap between a read and the write it
// feeds is real. SQLite closes that gap by opening every transaction BEGIN IMMEDIATE, which is
// exactly why a suite that only ever ran on SQLite could not observe any of this.
func Postgres(t *testing.T) store.Store {
	t.Helper()
	base := os.Getenv(PostgresURLEnv)
	if base == "" {
		t.Skip(PostgresURLEnv + " is not set")
	}
	schema := "test_" + strings.ToLower(ulid.Make().String())
	admin, err := sql.Open("pgx", base)
	require.NoError(t, err)
	_, err = admin.ExecContext(context.Background(), "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		_ = admin.Close()
	})
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	db, err := postgres.Open(fmt.Sprintf("%s%ssearch_path=%s", base, sep, schema))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.Migrate(context.Background()))
	return db
}

// SQLite opens a migrated store in the test's own temporary directory. It is here so that a test
// which is about logic rather than about a driver can say which it is by which of these it calls.
func SQLite(t *testing.T) store.Store {
	t.Helper()
	db, err := sqlite.Open("file:" + filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.Migrate(context.Background()))
	return db
}
