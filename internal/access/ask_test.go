package access

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/store"
)

var askNow = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)

// askFixture is a restricted drop owned by OWNER, a member KARI who may ask for it, and a second
// member NEW who can take it over.
func askFixture(t *testing.T) (store.Store, *store.Drop) {
	t.Helper()
	db := lifecycletest.Postgres(t)
	ctx := context.Background()
	for _, id := range []string{"OWNER", "KARI", "NEW"} {
		require.NoError(t, db.Users().Create(ctx, &store.User{ID: id, Email: id + "@example.com", Name: id, CreatedAt: askNow, LastLoginAt: askNow}))
	}
	drop := &store.Drop{Type: store.TypeSite, ID: "D", Slug: "d", OwnerID: "OWNER", Visibility: store.VisibilityRestricted, CreatedAt: askNow, UpdatedAt: askNow}
	require.NoError(t, db.Drops().Create(ctx, drop))
	return db, drop
}

// lines lists userID's notifications of kind, newest first.
func lines(t *testing.T, db store.Store, userID, kind string) []store.Notification {
	t.Helper()
	page, err := db.Notifications().List(context.Background(), userID, store.ListOptions{Limit: 50})
	require.NoError(t, err)
	var out []store.Notification
	for _, n := range page.Items {
		if n.Kind == kind {
			out = append(out, n)
		}
	}
	return out
}

func TestAskWritesOneLineToTheOwner(t *testing.T) {
	db, drop := askFixture(t)
	ctx := context.Background()

	wrote, err := Ask(ctx, db.Notifications(), drop, "KARI", askNow)
	require.NoError(t, err)
	require.True(t, wrote)
	got := lines(t, db, "OWNER", store.NotifyAccessRequest)
	require.Len(t, got, 1)
	require.Equal(t, "KARI", got[0].ActorID)
	require.Equal(t, "D", got[0].DropID)
	require.Empty(t, got[0].CommentID)

	wrote, err = Ask(ctx, db.Notifications(), drop, "KARI", askNow.Add(time.Second))
	require.NoError(t, err)
	require.False(t, wrote, "a second ask at once adds nothing")
	require.Len(t, lines(t, db, "OWNER", store.NotifyAccessRequest), 1)

	asked, err := Asked(ctx, db.Notifications(), drop, "KARI", askNow.Add(time.Second))
	require.NoError(t, err)
	require.True(t, asked)
}

func TestAskAgainOnlyAfterItWasReadAndADayPassed(t *testing.T) {
	db, drop := askFixture(t)
	ctx := context.Background()
	n := db.Notifications()

	_, err := Ask(ctx, n, drop, "KARI", askNow)
	require.NoError(t, err)

	// Unread, more than a day later: still asked.
	asked, err := Asked(ctx, n, drop, "KARI", askNow.Add(25*time.Hour))
	require.NoError(t, err)
	require.True(t, asked)
	wrote, err := Ask(ctx, n, drop, "KARI", askNow.Add(25*time.Hour))
	require.NoError(t, err)
	require.False(t, wrote)

	require.NoError(t, n.MarkRead(ctx, "OWNER", nil, askNow.Add(time.Hour)))
	// Read, but less than a day since it was written: still asked.
	asked, err = Asked(ctx, n, drop, "KARI", askNow.Add(23*time.Hour))
	require.NoError(t, err)
	require.True(t, asked)

	// Read and a day old: a new ask writes a second line.
	asked, err = Asked(ctx, n, drop, "KARI", askNow.Add(AskWindow))
	require.NoError(t, err)
	require.False(t, asked)
	wrote, err = Ask(ctx, n, drop, "KARI", askNow.Add(AskWindow))
	require.NoError(t, err)
	require.True(t, wrote)
	require.Len(t, lines(t, db, "OWNER", store.NotifyAccessRequest), 2)
}

func TestAskAfterATransferGoesToTheNewOwner(t *testing.T) {
	db, drop := askFixture(t)
	ctx := context.Background()
	n := db.Notifications()

	_, err := Ask(ctx, n, drop, "KARI", askNow)
	require.NoError(t, err)
	moved := *drop
	moved.OwnerID = "NEW"

	asked, err := Asked(ctx, n, &moved, "KARI", askNow.Add(time.Minute))
	require.NoError(t, err)
	require.False(t, asked, "the new owner was never asked")
	wrote, err := Ask(ctx, n, &moved, "KARI", askNow.Add(time.Minute))
	require.NoError(t, err)
	require.True(t, wrote)
	require.Len(t, lines(t, db, "NEW", store.NotifyAccessRequest), 1)

	require.NoError(t, NotifyAdded(ctx, n, &moved, "KARI", "NEW", askNow.Add(time.Hour)))
	for _, owner := range []string{"OWNER", "NEW"} {
		for _, l := range lines(t, db, owner, store.NotifyAccessRequest) {
			require.NotNil(t, l.ReadAt, "%s's ask line is answered", owner)
		}
	}
}

func TestAskRefusesTheOwnerAndNobody(t *testing.T) {
	db, drop := askFixture(t)
	ctx := context.Background()
	for _, who := range []string{"OWNER", ""} {
		wrote, err := Ask(ctx, db.Notifications(), drop, who, askNow)
		require.NoError(t, err)
		require.False(t, wrote, "%q", who)
	}
	require.Empty(t, lines(t, db, "OWNER", store.NotifyAccessRequest))
}

func TestNotifyAdded(t *testing.T) {
	db, drop := askFixture(t)
	ctx := context.Background()
	n := db.Notifications()

	require.NoError(t, NotifyAdded(ctx, n, drop, "KARI", "OWNER", askNow))
	got := lines(t, db, "KARI", store.NotifyAccessAdded)
	require.Len(t, got, 1)
	require.Equal(t, "OWNER", got[0].ActorID)
	require.Empty(t, got[0].CommentID)

	// Adding yourself, or an address with no account, tells nobody.
	require.NoError(t, NotifyAdded(ctx, n, drop, "OWNER", "OWNER", askNow))
	require.NoError(t, NotifyAdded(ctx, n, drop, "", "OWNER", askNow))
	require.Empty(t, lines(t, db, "OWNER", store.NotifyAccessAdded))

	// Removed and added again: told again.
	require.NoError(t, NotifyAdded(ctx, n, drop, "KARI", "OWNER", askNow.Add(time.Hour)))
	require.Len(t, lines(t, db, "KARI", store.NotifyAccessAdded), 2)
}

// barrierRepo holds every LatestFrom until n of them have read, so n asks all see "not asked" before
// any of them writes: the race a double click makes, every time rather than now and then.
type barrierRepo struct {
	store.NotificationRepo
	wg *sync.WaitGroup
}

func (b barrierRepo) LatestFrom(ctx context.Context, userID, kind, dropID, actorID string) (*store.Notification, error) {
	got, err := b.NotificationRepo.LatestFrom(ctx, userID, kind, dropID, actorID)
	b.wg.Done()
	b.wg.Wait()
	return got, err
}

// A double click sends two asks that land together. Exactly one writes a line, and neither fails.
func TestTwoAsksAtOnceWriteOneLine(t *testing.T) {
	db, drop := askFixture(t)
	ctx := context.Background()
	const n = 4
	var read, done sync.WaitGroup
	read.Add(n)
	repo := barrierRepo{NotificationRepo: db.Notifications(), wg: &read}
	wrote := make([]bool, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		done.Add(1)
		go func(i int) {
			defer done.Done()
			wrote[i], errs[i] = Ask(ctx, repo, drop, "KARI", askNow)
		}(i)
	}
	done.Wait()
	count := 0
	for i := 0; i < n; i++ {
		require.NoError(t, errs[i])
		if wrote[i] {
			count++
		}
	}
	require.Equal(t, 1, count)
	require.Len(t, lines(t, db, "OWNER", store.NotifyAccessRequest), 1)
}
