package usercache

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

var t0 = time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)

// users is a UserRepo over a map, counting reads. gate, when set, parks every read after it has
// taken its copy of the row, so a test can act in the gap between the read and its insert.
type users struct {
	store.UserRepo
	mu    sync.Mutex
	rows  map[string]store.User
	err   error
	reads atomic.Int64
	gate  chan struct{}
	taken chan struct{}
}

func (u *users) Get(_ context.Context, id string) (*store.User, error) {
	u.reads.Add(1)
	u.mu.Lock()
	row, ok := u.rows[id]
	err := u.err
	u.mu.Unlock()
	if u.gate != nil {
		u.taken <- struct{}{}
		<-u.gate
	}
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, store.ErrNotFound
	}
	return &row, nil
}

func (u *users) set(row store.User) {
	u.mu.Lock()
	u.rows[row.ID] = row
	u.mu.Unlock()
}

func fixture() (*Cache, *users, *time.Time) {
	repo := &users{rows: map[string]store.User{"U": {ID: "U", IsAdmin: true}}}
	now := t0
	return New(repo, func() time.Time { return now }), repo, &now
}

func TestGetCachesForTheTTL(t *testing.T) {
	c, repo, now := fixture()
	ctx := context.Background()
	u, err := c.Get(ctx, "U")
	require.NoError(t, err)
	require.True(t, u.IsAdmin)
	repo.set(store.User{ID: "U"})
	*now = t0.Add(TTL - time.Nanosecond)
	u, _ = c.Get(ctx, "U")
	require.True(t, u.IsAdmin, "inside the window the cached row answers")
	require.EqualValues(t, 1, repo.reads.Load())
	*now = t0.Add(TTL)
	u, _ = c.Get(ctx, "U")
	require.False(t, u.IsAdmin, "at the window's end the row is read again")
}

func TestAMissingRowIsCachedAndAnOutageIsNot(t *testing.T) {
	c, repo, _ := fixture()
	ctx := context.Background()
	_, err := c.Get(ctx, "ghost")
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = c.Get(ctx, "ghost")
	require.ErrorIs(t, err, store.ErrNotFound)
	require.EqualValues(t, 1, repo.reads.Load(), "a missing row is remembered like a row")

	repo.err = errors.New("store down")
	_, err = c.Get(ctx, "U")
	require.ErrorIs(t, err, repo.err)
	repo.err = nil
	_, err = c.Get(ctx, "U")
	require.NoError(t, err, "the outage was not cached")
}

func TestInvalidateAndFresh(t *testing.T) {
	c, repo, _ := fixture()
	ctx := context.Background()
	_, _ = c.Get(ctx, "U")
	repo.set(store.User{ID: "U"})
	c.Invalidate("U")
	u, _ := c.Get(ctx, "U")
	require.False(t, u.IsAdmin, "an invalidated row is read again at once")

	repo.set(store.User{ID: "U", IsAdmin: true})
	u, _ = c.Fresh(ctx, "U")
	require.True(t, u.IsAdmin, "Fresh reads past the cache")
	u, _ = c.Get(ctx, "U")
	require.True(t, u.IsAdmin, "and caches what it read")
	require.EqualValues(t, 3, repo.reads.Load())
}

// A read that began before an Invalidate must not seed the cache with the row it is holding, or the
// change an admin just made is undone on this replica for the rest of the window.
func TestAReadRacingAnInvalidateDoesNotSeedTheCache(t *testing.T) {
	for _, name := range []string{"Get", "Fresh"} {
		t.Run(name, func(t *testing.T) {
			c, repo, _ := fixture()
			ctx := context.Background()
			repo.gate, repo.taken = make(chan struct{}), make(chan struct{})
			done := make(chan *store.User)
			go func() {
				var u *store.User
				if name == "Get" {
					u, _ = c.Get(ctx, "U")
				} else {
					u, _ = c.Fresh(ctx, "U")
				}
				done <- u
			}()
			<-repo.taken // the row is read; the caller is parked holding it
			repo.set(store.User{ID: "U"})
			c.Invalidate("U")
			close(repo.gate)
			require.True(t, (<-done).IsAdmin, "the parked caller answers from what it read")

			repo.gate = nil
			u, err := c.Get(ctx, "U")
			require.NoError(t, err)
			require.False(t, u.IsAdmin, "but that row was not cached")
		})
	}
}

func TestTheCacheIsBounded(t *testing.T) {
	c, _, _ := fixture()
	ctx := context.Background()
	for i := 0; i < Max+500; i++ {
		_, _ = c.Get(ctx, fmt.Sprintf("ghost-%d", i))
	}
	require.Equal(t, Max, c.Len(), "the coldest ids are evicted rather than kept forever")
}
