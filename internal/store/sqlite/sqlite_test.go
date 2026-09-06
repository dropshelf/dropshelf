package sqlite

import (
	"context"
	"path/filepath"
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

func TestMigrateIsIdempotent(t *testing.T) {
	db, err := Open("file:" + filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.Migrate(context.Background()))
	require.NoError(t, db.Migrate(context.Background()))
	var n int
	require.NoError(t, db.db.QueryRow("SELECT COUNT(*) FROM schema_migrations").Scan(&n))
	require.Equal(t, 1, n)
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
