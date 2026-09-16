package sqlite

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/storetest"
)

func open(t *testing.T) store.Store {
	db, err := Open("file:" + filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	require.NoError(t, db.Migrate(context.Background()))
	return db
}

func TestConformance(t *testing.T) { storetest.Run(t, open) }

// The cursor is client-supplied, so both halves are checked: a decodable but nonsense cursor must
// still be ErrInvalidCursor, which the API layer turns into 400 rather than a 500.
func TestDecodeCursorChecksBothHalves(t *testing.T) {
	const id = "01J9ZQ0000000000000000000A" // 26 characters, like a ULID
	good := encodeCursor(enc(storetest.T), id)
	gotAt, gotID, err := decodeCursor(good)
	require.NoError(t, err)
	require.Equal(t, enc(storetest.T), gotAt)
	require.Equal(t, id, gotID)

	at, gotID, err := decodeCursor("")
	require.NoError(t, err, "an empty cursor starts at the newest row")
	require.Empty(t, at)
	require.Empty(t, gotID)

	for name, bad := range map[string]string{
		"not base64":                "not-base64!!",
		"no separator":              base64.RawURLEncoding.EncodeToString([]byte(enc(storetest.T) + id)),
		"unparsed time":             encodeCursor("2026-13-45T99:99:99.000Z", id),
		"right length, wrong shape": encodeCursor(strings.Repeat("x", len(layout)), id),
		"short id":                  encodeCursor(enc(storetest.T), "tooshort"),
		"long id":                   encodeCursor(enc(storetest.T), id+"X"),
	} {
		_, _, err := decodeCursor(bad)
		require.ErrorIs(t, err, store.ErrInvalidCursor, name)
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	db, err := Open("file:" + filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.Migrate(context.Background()))
	require.NoError(t, db.Migrate(context.Background()))
	// Counted against the embedded files rather than a literal, so the assertion stays "each
	// migration is recorded exactly once" as migrations are added instead of pinning how many exist.
	entries, err := migrationFS.ReadDir("migrations")
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	var n int
	require.NoError(t, db.db.QueryRow("SELECT COUNT(*) FROM schema_migrations").Scan(&n))
	require.Equal(t, len(entries), n)
}

// TestTheEmailIndexMigrationRefusesExistingDuplicates pins the one thing that can go wrong when the
// lowercased unique index meets a database written before it: a users table already holding two
// addresses that differ only in case. SQLite will not build a unique index over that, so the
// migration fails inside its transaction and the operator has to resolve the duplicate. Nothing is
// dropped and no two accounts are merged behind their back.
//
// The migrations are applied by hand because Migrate has no way to stop part way, and stopping part
// way is exactly the state this has to reproduce.
func TestTheEmailIndexMigrationRefusesExistingDuplicates(t *testing.T) {
	db, err := Open("file:" + filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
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
		// The column list is spelled out rather than taken from userCols: this test is about the
		// email index alone, and every column a later migration adds to users would otherwise have
		// to be given a value here.
		_, err := db.db.ExecContext(ctx, `INSERT INTO users (id, email, name, picture, is_admin, disabled_at, created_at, last_login_at) VALUES (?, ?, '', '', 0, NULL, ?, ?)`,
			email, email, enc(storetest.T), enc(storetest.T))
		require.NoError(t, err, "byte-exact uniqueness admits both of these, which is the defect")
	}

	_, err = db.db.ExecContext(ctx, index)
	require.Error(t, err, "the migration has to refuse a table it cannot make unique")
	require.Contains(t, err.Error(), "UNIQUE constraint failed")

	// Both rows survive: which address stays is the operator's decision, not the migration's.
	var n int
	require.NoError(t, db.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&n))
	require.Equal(t, 2, n)
}

// A panicking callback must roll back on the way out, so its connection goes back to the pool
// and its write lock is released. An unrolled-back transaction blocks the next writer and, once
// four have leaked, exhausts the pool. Six panics is more than the pool holds.
func TestTxPanicRollsBackAndKeepsTheStoreUsable(t *testing.T) {
	s := open(t)
	defer s.Close()
	// Bounded so a leak fails the test instead of blocking on a checked-out connection forever.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	for range 6 {
		func() {
			defer func() {
				require.Equal(t, "boom", recover(), "the panic reaches the caller unchanged")
			}()
			_ = s.Tx(ctx, func(store.Store) error { panic("boom") })
		}()
	}

	require.NoError(t, s.Ping(ctx), "the store still works after the panics")
	u := &store.User{ID: "01PANIC", Email: "panic@example.com", CreatedAt: storetest.T, LastLoginAt: storetest.T}
	require.NoError(t, s.Users().Create(ctx, u), "and still accepts writes")
}

// Foreign keys are on, so the purge path has to delete a site's deploys before the site itself.
// DeleteBySite is what makes that ordering possible, and it is not an error when there is nothing left.
func TestHardDeleteNeedsTheDeploysGoneFirst(t *testing.T) {
	s := open(t)
	defer s.Close()
	ctx := context.Background()
	u := &store.User{ID: "01USER", Email: "purge@example.com", CreatedAt: storetest.T, LastLoginAt: storetest.T}
	require.NoError(t, s.Users().Create(ctx, u))
	st := &store.Site{ID: "01SITE", Slug: "purge", OwnerID: u.ID, CreatedAt: storetest.T, UpdatedAt: storetest.T}
	require.NoError(t, s.Sites().Create(ctx, st))
	d := &store.Deploy{ID: "01DEPLOY", SiteID: st.ID, Status: store.DeployLive, Source: "api", CreatedBy: u.ID, CreatedAt: storetest.T}
	require.NoError(t, s.Deploys().Create(ctx, d))

	require.Error(t, s.Sites().HardDelete(ctx, st.ID), "the deploy rows still reference the site")

	require.NoError(t, s.Deploys().DeleteBySite(ctx, st.ID))
	require.NoError(t, s.Sites().HardDelete(ctx, st.ID))
	require.NoError(t, s.Deploys().DeleteBySite(ctx, st.ID), "deleting nothing is not an error")
}

func TestPragmas(t *testing.T) {
	db, err := Open("file:" + filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	defer db.Close()
	var mode string
	require.NoError(t, db.db.QueryRow("PRAGMA journal_mode").Scan(&mode))
	require.Equal(t, "wal", mode)
	var fk int
	require.NoError(t, db.db.QueryRow("PRAGMA foreign_keys").Scan(&fk))
	require.Equal(t, 1, fk)
}

func TestBackupWritesAConsistentCopy(t *testing.T) {
	dir := t.TempDir()
	db, err := Open("file:" + filepath.Join(dir, "live.db"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	require.NoError(t, db.Migrate(ctx))
	now := time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)
	require.NoError(t, db.Users().Create(ctx, &store.User{ID: "U", Email: "u@example.com", CreatedAt: now, LastLoginAt: now}))

	out := filepath.Join(dir, "copy.db")
	require.NoError(t, db.Backup(ctx, out))
	copyDB, err := Open("file:" + out)
	require.NoError(t, err)
	defer copyDB.Close()
	u, err := copyDB.Users().Get(ctx, "U")
	require.NoError(t, err)
	require.Equal(t, "u@example.com", u.Email)

	require.Error(t, db.Backup(ctx, out), "VACUUM INTO refuses to overwrite")
	require.Error(t, db.Backup(ctx, filepath.Join(dir, "missing", "x.db")))
}
