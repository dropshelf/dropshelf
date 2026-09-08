package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/storetest"
)

// newSchema returns a store on a schema of its own with nothing applied to it, so every subtest
// starts empty and the suite can run in parallel with itself. The schema is dropped when the test
// ends. Migrating is the caller's, because one test drives Migrate itself.
func newSchema(t *testing.T) *DB {
	base := os.Getenv("DROPSHELF_TEST_POSTGRES_URL")
	if base == "" {
		t.Skip("DROPSHELF_TEST_POSTGRES_URL is not set")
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
	db, err := Open(fmt.Sprintf("%s%ssearch_path=%s", base, sep, schema))
	require.NoError(t, err)
	return db
}

// open returns a migrated store in a schema of its own.
func open(t *testing.T) store.Store {
	db := newSchema(t)
	require.NoError(t, db.Migrate(context.Background()))
	return db
}

// migrationCount is how many migration files this driver embeds. Assertions count against it rather
// than a literal, so they stay "each migration is recorded exactly once" as migrations are added.
func migrationCount(t *testing.T) int {
	t.Helper()
	entries, err := migrationFS.ReadDir("migrations")
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	return len(entries)
}

func TestConformance(t *testing.T) { storetest.Run(t, open) }

func TestMigrateIsIdempotentAndSerialised(t *testing.T) {
	s := open(t)
	defer s.Close()
	ctx := context.Background()
	// Two concurrent migrators against one schema: the advisory lock serialises them and the second
	// finds every version already applied. This starts from a migrated schema, so what it pins is
	// idempotence; TestConcurrentMigratorsRaceFromAnEmptySchema below is the concurrency case.
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { errs <- s.Migrate(ctx) }()
	}
	require.NoError(t, <-errs)
	require.NoError(t, <-errs)
	var n int
	require.NoError(t, s.(*DB).db.QueryRowContext(ctx, "SELECT COUNT(*) FROM schema_migrations").Scan(&n))
	require.Equal(t, migrationCount(t), n)
}

// TestConcurrentMigratorsRaceFromAnEmptySchema is the race pg_advisory_xact_lock exists for: several
// replicas rolling out at once, all reaching an unmigrated database together. The idempotence test
// above cannot see it, because open has already migrated before its migrators start, so every one of
// them finds nothing to do and never runs a migration at all. This one has them all contend to be
// the first, which is the only path that can apply a file twice or two files at once.
//
// It is worth its own test because the lock was rewritten during Plan 2: a session lock plus a
// best-effort unlock became one pg_advisory_xact_lock inside the transaction that applies the
// migrations, and only a hand-run probe ever exercised the concurrent path.
func TestConcurrentMigratorsRaceFromAnEmptySchema(t *testing.T) {
	db := newSchema(t)
	defer db.Close()
	// A deadline on the migrators, so a lock that blocks rather than queues fails this test instead
	// of hanging the package until the go test timeout kills it.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Below the pool's 16 connections, so a migrator queues on the advisory lock and never on the
	// pool: waiting for a connection would serialise them for the wrong reason.
	const migrators = 6
	start := make(chan struct{})
	errs := make(chan error, migrators)
	for range migrators {
		go func() {
			<-start // released together, so they arrive at the lock at once
			errs <- db.Migrate(ctx)
		}()
	}
	close(start)
	for i := range migrators {
		require.NoError(t, <-errs, "migrator %d", i)
	}

	// Every version recorded exactly once. A lock that stopped serialising shows up here as a
	// duplicate-key failure above, or as a second row for one version.
	var rows, versions int
	require.NoError(t, db.db.QueryRowContext(ctx, "SELECT COUNT(*), COUNT(DISTINCT version) FROM schema_migrations").Scan(&rows, &versions))
	require.Equal(t, migrationCount(t), rows, "each migration recorded exactly once")
	require.Equal(t, rows, versions)

	// And the schema the race left behind is the right one: a table from the first migration and the
	// unique index from the last one both have to be there and working.
	u := &store.User{ID: ulid.Make().String(), Email: "concurrent@example.com", CreatedAt: storetest.T, LastLoginAt: storetest.T}
	require.NoError(t, db.Users().Create(ctx, u))
	got, err := db.Users().GetByEmail(ctx, "CONCURRENT@Example.com")
	require.NoError(t, err)
	require.Equal(t, u.ID, got.ID)
	dup := &store.User{ID: ulid.Make().String(), Email: "Concurrent@example.com", CreatedAt: storetest.T, LastLoginAt: storetest.T}
	require.ErrorIs(t, db.Users().Create(ctx, dup), store.ErrConflict, "the lowercased unique index landed")
}

// TestTheEmailIndexMigrationRefusesExistingDuplicates is the sqlite driver's test of the same name,
// against the driver where it matters more: a users table already holding two addresses that differ
// only in case. Postgres will not build a unique index over that, so the migration fails, and
// because Migrate runs every migration inside one transaction the whole run rolls back. Nothing is
// dropped and no two accounts are merged behind the operator's back.
//
// The migrations are applied by hand because Migrate has no way to stop part way, and stopping part
// way is exactly the state this has to reproduce.
func TestTheEmailIndexMigrationRefusesExistingDuplicates(t *testing.T) {
	db := newSchema(t)
	defer db.Close()
	ctx := context.Background()

	// Everything except the lowercased index, in version order (ReadDir sorts by name).
	entries, err := migrationFS.ReadDir("migrations")
	require.NoError(t, err)
	var index string
	for _, e := range entries {
		body, err := migrationFS.ReadFile("migrations/" + e.Name())
		require.NoError(t, err)
		if strings.Contains(e.Name(), "users_email_ci") {
			index = string(body)
			continue
		}
		_, err = db.db.ExecContext(ctx, string(body))
		require.NoError(t, err, e.Name())
	}
	require.NotEmpty(t, index, "the migration this test is about has to exist")

	for _, email := range []string{"a@example.com", "A@Example.com"} {
		_, err := db.db.ExecContext(ctx, `INSERT INTO users (`+userCols+`) VALUES ($1, $2, '', '', FALSE, NULL, $3, $4)`,
			email, email, ms(storetest.T), ms(storetest.T))
		require.NoError(t, err, "byte-exact uniqueness admits both of these, which is the defect")
	}

	_, err = db.db.ExecContext(ctx, index)
	require.Error(t, err, "the migration has to refuse a table it cannot make unique")
	require.ErrorContains(t, err, "users_email_lower")

	// Both rows survive: which address stays is the operator's decision, not the migration's.
	var n int
	require.NoError(t, db.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&n))
	require.Equal(t, 2, n)
}

func TestBackupPointsAtPgDump(t *testing.T) {
	s := open(t)
	defer s.Close()
	err := s.(*DB).Backup(context.Background(), t.TempDir()+"/x")
	require.ErrorContains(t, err, "pg_dump")
}
