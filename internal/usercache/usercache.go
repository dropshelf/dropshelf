// Package usercache is the one cache of user rows a replica keeps. The control plane's session check
// and the drop host's visitor and access checks both read a user row on every request, and both used
// to keep a cache of their own, with different safeguards and two invalidation calls to keep in step.
// One cache means one TTL, one bound and one guard against the race below, and one Invalidate.
package usercache

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dropshelf/dropshelf/internal/lru"
	"github.com/dropshelf/dropshelf/internal/store"
)

// TTL is how long a user row is trusted before it is re-read (spec 9.3 step 6). Disabling a user,
// signing them out or changing the admin flag takes effect within this window everywhere, and at once
// on the replica that made the change, which calls Invalidate.
const TTL = 30 * time.Second

// Max is how many users a row is kept for. The TTL bounds how stale an entry may be, and nothing else
// bounds how many entries a long-lived process accumulates: every user id a drop host has been shown
// is one of them, ghosts and the empty id included. The entries are small, so the cap is about the
// map not growing without end rather than about memory.
const Max = 10000

// entry is a row as it was read at at. A nil u is a row that was not there.
type entry struct {
	u  *store.User
	at time.Time
}

// Users is what the cache reads through: store.UserRepo's Get, and nothing else of it.
type Users interface {
	Get(ctx context.Context, id string) (*store.User, error)
}

// Cache reads user rows through a bounded LRU. A row it hands out is shared by every caller and must
// only be read.
type Cache struct {
	users Users
	now   func() time.Time

	// mu covers gen and orders a read's insert against Invalidate. gen counts invalidations: a read
	// captures it before it goes to the store and only seeds the cache if it has not moved, so a read
	// that started before an Invalidate cannot write its stale row back afterwards.
	mu     sync.Mutex
	gen    uint64
	cached *lru.LRU[entry]
}

func New(users Users, now func() time.Time) *Cache {
	return &Cache{users: users, now: now, cached: lru.New(Max, func(entry) int64 { return 1 })}
}

// Get answers the row, from the cache when it is younger than TTL. store.ErrNotFound when the row is
// not there, which is cached like a row; any other error is the store's and is not cached, so an
// outage is never remembered as a missing user.
func (c *Cache) Get(ctx context.Context, id string) (*store.User, error) {
	if e, ok := c.cached.Get(id); ok && c.now().Sub(e.at) < TTL {
		return e.found()
	}
	return c.Fresh(ctx, id)
}

// Fresh reads the row past the cache, for a decision a stale answer would make permanent, and caches
// what it read under the same guard Get uses.
func (c *Cache) Fresh(ctx context.Context, id string) (*store.User, error) {
	c.mu.Lock()
	gen := c.gen
	c.mu.Unlock()
	now := c.now()
	u, err := c.users.Get(ctx, id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		u = nil
	case err != nil:
		return nil, err
	case u == nil:
		// A nil user with a nil error breaks UserRepo's contract. Treating it as a row would panic
		// on the first field a caller reads, and treating it as missing would cache a fault, so it is
		// an error the caller answers as an outage.
		return nil, errors.New("usercache: user repository answered with no user and no error")
	}
	e := entry{u: u, at: now}
	c.mu.Lock()
	// An Invalidate landed while this read was in flight, so the row in hand may already be stale. This
	// caller uses what it read, which is the best it can know, but it must not seed the cache: the
	// change is meant to be immediate on this replica, and a stale row put back would hold the old
	// state for the whole window.
	if c.gen == gen {
		c.cached.Add(id, e)
	}
	c.mu.Unlock()
	return e.found()
}

// Invalidate drops a user's row so the next read goes to the store, and bumps the generation so reads
// already in flight cannot put it back. One counter for every user costs an extra read for the few
// reads racing an invalidation, which is cheaper than reasoning about per-user counters at an
// authorization boundary.
func (c *Cache) Invalidate(id string) {
	c.mu.Lock()
	c.gen++
	c.cached.Remove(id)
	c.mu.Unlock()
}

// Len is how many rows are held, for the test of the bound.
func (c *Cache) Len() int {
	_, n := c.cached.Stats()
	return int(n)
}

func (e entry) found() (*store.User, error) {
	if e.u == nil {
		return nil, store.ErrNotFound
	}
	return e.u, nil
}
