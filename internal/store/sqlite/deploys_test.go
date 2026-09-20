package sqlite

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

func ptr[T any](v T) *T { return &v }

// seedUserAndSite creates the two rows a deploy references, through the store, so the fixture goes
// through the same writes production does rather than through SQL of its own.
func seedUserAndSite(t *testing.T, s store.Store) (*store.User, *store.Site) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	u := &store.User{ID: "U-1", Email: "two-indexes@example.com", CreatedAt: now, LastLoginAt: now}
	require.NoError(t, s.Users().Create(ctx, u))
	site := &store.Site{ID: "S-1", Slug: "two-indexes", OwnerID: u.ID, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, s.Sites().Create(ctx, site))
	return u, site
}

// The two indexes must not collapse into one error. Both halves use errors the database really
// produced, because the whole risk is that a driver's own message or SQLSTATE does not look the way
// the classifier assumes.
func TestCreateTellsTheTwoUniqueIndexesApart(t *testing.T) {
	ctx := context.Background()
	// open(t) is declared in this package and returns store.Store; the concrete type is *DB, whose
	// unexported db field is reachable from inside the package.
	st := open(t)
	// open(t) in this package does not register cleanup, unlike storetest's openStore, so the pool
	// would stay open for the rest of the package's tests.
	t.Cleanup(func() { require.NoError(t, st.Close()) })
	d := st.(*DB)
	u, site := seedUserAndSite(t, st)

	first := &store.Deploy{ID: "D-1", SiteID: site.ID, Status: store.DeployPending, Source: "api",
		CreatedBy: u.ID, CreatedAt: time.Now().UTC(), LeaseUntil: ptr(time.Now().UTC().Add(time.Minute))}
	require.NoError(t, st.Deploys().Create(ctx, first))
	require.Equal(t, 1, first.Version)

	// A real pending collision, translated: still the 409 an author can act on.
	second := *first
	second.ID = "D-2"
	require.ErrorIs(t, st.Deploys().Create(ctx, &second), store.ErrConflict)

	// A real version collision, captured raw from the database and put through the same translation
	// Create uses. Raw SQL because Create assigns the number itself, so only a direct insert can
	// name one that is already taken.
	_, raw := d.db.ExecContext(ctx, `INSERT INTO deploys (id, site_id, status, file_count, total_bytes,
		source, created_by, error, created_at, finished_at, superseded_at, purged_at, lease_until, version)
		VALUES ('D-3', ?, 'failed', 0, 0, 'api', ?, NULL, ?, NULL, NULL, NULL, NULL, 1)`,
		site.ID, u.ID, enc(time.Now().UTC()))
	require.Error(t, raw)

	got := createDeployErr(raw, site.ID)
	require.ErrorContains(t, got, "deploy version conflict", "the raw insert has to be the version index firing, or this test proves nothing")
	require.Error(t, got)
	require.NotErrorIs(t, got, store.ErrConflict,
		"a broken version invariant must not be reported as a deploy already in progress")
	require.ErrorIs(t, got, raw, "and the database's own error is kept for the log")

	// The same real error through the retry, which is the other half of what Create does with it.
	// An attempt that loses once and then succeeds is a lost race, and the caller never sees it.
	//
	// The retry is exercised here rather than through Create, because this driver cannot reach it
	// through Create: the insert runs under the write lock, so no second writer can take the number
	// between its MAX and its index check. The Postgres driver, where the race is real, has
	// TestCreateRetriesTheVersionItLost driving the whole of Create through it.
	attempts := 0
	require.NoError(t, retryOnVersionConflict(func() error {
		attempts++
		if attempts == 1 {
			return raw
		}
		return nil
	}))
	require.Equal(t, 2, attempts, "the statement is re-run once, under a snapshot that sees the winner")

	// Twice is where it stops. A number still taken after a fresh read is the invariant rather than
	// a race, and a loop would hide it instead of reporting it.
	attempts = 0
	require.ErrorIs(t, retryOnVersionConflict(func() error { attempts++; return raw }), raw)
	require.Equal(t, 2, attempts)
}

// TestAFailedInsertLeavesTheTransactionUsable is this driver's half of the asymmetry documented on
// retryOnVersionConflict: the Postgres twin wraps each attempt in a savepoint, because a failed
// statement aborts a Postgres transaction and the retry would report 25P02 instead of the
// constraint that fired. This driver needs no boundary, and that is verified here rather than
// assumed, because it is the only thing the asymmetry rests on.
//
// Both attempts are made to collide on purpose. The insert names version 1, which the deploy above
// already holds, so it can only ever fail on the version index, and what is under test is the error
// the second attempt produces after the first has already failed on the same transaction.
func TestAFailedInsertLeavesTheTransactionUsable(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	t.Cleanup(func() { require.NoError(t, st.Close()) })
	d := st.(*DB)
	u, site := seedUserAndSite(t, st)

	// Failed rather than pending, so deploys_one_pending is free and the version index is the only
	// one the attempts below can trip.
	first := &store.Deploy{ID: "D-1", SiteID: site.ID, Status: store.DeployFailed, Source: "api",
		CreatedBy: u.ID, CreatedAt: time.Now().UTC()}
	require.NoError(t, st.Deploys().Create(ctx, first))
	require.Equal(t, 1, first.Version)

	tx, err := d.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	attempts := 0
	err = retryOnVersionConflict(func() error {
		attempts++
		_, err := tx.ExecContext(ctx, `INSERT INTO deploys (id, site_id, status, file_count, total_bytes,
			source, created_by, error, created_at, finished_at, superseded_at, purged_at, lease_until, version)
			VALUES (?, ?, 'failed', 0, 0, 'api', ?, NULL, ?, NULL, NULL, NULL, NULL, 1)`,
			fmt.Sprintf("D-retry-%d", attempts), site.ID, u.ID, enc(time.Now().UTC()))
		return err
	})
	require.Equal(t, 2, attempts)
	require.True(t, isVersionConflict(err),
		"the second attempt on the same transaction still reports the constraint that fired")

	var n int
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT count(*) FROM deploys WHERE site_id = ?`, site.ID).Scan(&n))
	require.Equal(t, 1, n, "and the transaction is still usable, which is why this driver needs no savepoint")
}
