package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/storetest"
)

// open returns a migrated store in a schema of its own, so every subtest starts empty and the
// suite can run in parallel with itself. The schema is dropped when the test ends.
func open(t *testing.T) store.Store {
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
	require.NoError(t, db.Migrate(context.Background()))
	return db
}

func TestConformance(t *testing.T) { storetest.Run(t, open) }

func TestMigrateIsIdempotentAndSerialised(t *testing.T) {
	s := open(t)
	defer s.Close()
	ctx := context.Background()
	// Two concurrent migrators against one schema: the advisory lock serialises them and the second
	// finds every version already applied.
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { errs <- s.Migrate(ctx) }()
	}
	require.NoError(t, <-errs)
	require.NoError(t, <-errs)
	var n int
	require.NoError(t, s.(*DB).db.QueryRowContext(ctx, "SELECT COUNT(*) FROM schema_migrations").Scan(&n))
	require.Equal(t, 1, n)
}

func TestBackupPointsAtPgDump(t *testing.T) {
	s := open(t)
	defer s.Close()
	err := s.(*DB).Backup(context.Background(), t.TempDir()+"/x")
	require.ErrorContains(t, err, "pg_dump")
}
