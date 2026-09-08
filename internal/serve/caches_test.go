package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/blob/fs"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
)

type countingBlob struct {
	blob.Store
	gets atomic.Int32
}

func (c *countingBlob) Get(ctx context.Context, key string, opts blob.GetOptions) (*blob.Object, error) {
	c.gets.Add(1)
	return c.Store.Get(ctx, key, opts)
}

// blockingBlob honours the context it is handed. A Get for a key ending in holdSuffix waits for
// release, or for that context, before it answers. The fs driver ignores context entirely, so a store
// like this one is the only way a test can see whose context a shared fetch is actually running on.
type blockingBlob struct {
	blob.Store
	holdSuffix string
	started    chan struct{}
	release    chan struct{}
	once       sync.Once
	gets       atomic.Int32
}

func (b *blockingBlob) Get(ctx context.Context, key string, opts blob.GetOptions) (*blob.Object, error) {
	b.gets.Add(1)
	if !strings.HasSuffix(key, b.holdSuffix) {
		return b.Store.Get(ctx, key, opts)
	}
	b.once.Do(func() { close(b.started) })
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return b.Store.Get(ctx, key, opts)
}

func newBlockingBlob(inner blob.Store, holdSuffix string) *blockingBlob {
	return &blockingBlob{Store: inner, holdSuffix: holdSuffix,
		started: make(chan struct{}), release: make(chan struct{})}
}

// The leader of a singleflight is whichever caller arrived first, and its request context is not the
// flight's to borrow: a visitor who hangs up mid-fetch would otherwise fail every waiter sharing that
// Get with context canceled, which is a 503 each for a browser that is still there.
func TestManifestCacheSurvivesALeaderThatHangsUp(t *testing.T) {
	inner, err := fs.New(t.TempDir())
	require.NoError(t, err)
	putManifest(t, inner, "S", "D")
	b := newBlockingBlob(inner, "manifest.json")
	c := NewManifestCache(b, 1<<20, nil)

	leadCtx, hangUp := context.WithCancel(context.Background())
	leadDone := make(chan struct{})
	go func() { defer close(leadDone); _, _ = c.Get(leadCtx, "S", "D") }()
	<-b.started

	const waiters = 5
	var ready, done sync.WaitGroup
	ready.Add(waiters)
	done.Add(waiters)
	errs := make(chan error, waiters)
	for i := 0; i < waiters; i++ {
		go func() {
			defer done.Done()
			ready.Done()
			m, err := c.Get(context.Background(), "S", "D")
			if err == nil && m.DeployID != "D" {
				err = errors.New("wrong manifest")
			}
			errs <- err
		}()
	}
	// The waiters are running; the pause gives them time to reach the flight the leader is holding.
	// Missing it would not make the test pass by accident: a waiter outside the flight fetches again,
	// which the Get count below refuses.
	ready.Wait()
	time.Sleep(50 * time.Millisecond)

	hangUp()
	close(b.release)
	done.Wait()
	<-leadDone
	close(errs)
	for err := range errs {
		require.NoError(t, err, "a waiter must not inherit the leader's cancellation")
	}
	require.Equal(t, int32(1), b.gets.Load(), "every waiter shared the leader's fetch")
}

func TestManifestCacheFetchesOnceUnderConcurrency(t *testing.T) {
	inner, err := fs.New(t.TempDir())
	require.NoError(t, err)
	b := &countingBlob{Store: inner}
	m := deploy.Manifest{Version: 1, DeployID: "D", Files: map[string]deploy.FileEntry{"index.html": {Size: 1, SHA256: "x", ContentType: "text/html"}}}
	body, _ := json.Marshal(m)
	require.NoError(t, inner.Put(context.Background(), deploy.ManifestKey("S", "D"), strings.NewReader(string(body)), int64(len(body)), blob.PutOptions{ContentType: "application/json"}))

	c := NewManifestCache(b, 1<<20, nil)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := c.Get(context.Background(), "S", "D")
			require.NoError(t, err)
			require.Equal(t, "x", got.Files["index.html"].SHA256)
		}()
	}
	wg.Wait()
	require.Equal(t, int32(1), b.gets.Load())

	_, err = c.Get(context.Background(), "S", "missing")
	require.ErrorIs(t, err, blob.ErrNotFound)
}

// memManifestBlob answers every Get from memory with one manifest body and counts the Gets. See
// memBlob in handler_test.go for why a flight this short is what makes the interleaving below visible.
type memManifestBlob struct {
	blob.Store
	body []byte
	gets atomic.Int32
}

func (m *memManifestBlob) Get(_ context.Context, key string, _ blob.GetOptions) (*blob.Object, error) {
	m.gets.Add(1)
	return &blob.Object{Info: blob.Info{Key: key, Size: int64(len(m.body)), ContentType: "application/json"},
		Body: io.NopCloser(bytes.NewReader(m.body))}, nil
}

// TestManifestCacheFetchesOnceWhenAFlightArrivesLate covers the interleaving the test above cannot
// reach reliably: a caller that misses the cache, is descheduled, and reaches its flight only after an
// earlier flight has finished and cached the deploy. singleflight collapses the callers that overlap
// one flight and nothing more, so the flight itself has to look in the cache before it fetches. Each
// round is a cold deploy id, so the expected count is exact: remove that read from ManifestCache.Get
// and this fails.
func TestManifestCacheFetchesOnceWhenAFlightArrivesLate(t *testing.T) {
	m := deploy.Manifest{Version: 1, DeployID: "D", FileCount: 1, TotalBytes: 1,
		Files: map[string]deploy.FileEntry{"index.html": {Size: 1, SHA256: "x", ContentType: "text/html"}}}
	body, err := json.Marshal(m)
	require.NoError(t, err)
	b := &memManifestBlob{body: body}
	c := NewManifestCache(b, 1<<20, nil)

	const rounds, callers = 200, 24
	for r := 0; r < rounds; r++ {
		deployID := "D" + strconv.Itoa(r)
		// The callers wait on one channel and are released together, which puts them all in the cache
		// read at the same moment and leaves some of them arriving at the flight after it is over.
		release := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < callers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-release
				got, err := c.Get(context.Background(), "S", deployID)
				if err != nil {
					t.Errorf("round %d: %v", r, err)
					return
				}
				if got.Files["index.html"].SHA256 != "x" {
					t.Errorf("round %d: wrong manifest", r)
				}
			}()
		}
		close(release)
		wg.Wait()
	}
	require.Equal(t, int32(rounds), b.gets.Load(), "one bucket Get per deploy, however the callers interleaved")
}

// putManifest writes a manifest for siteID/deployID and returns its encoded length.
func putManifest(t *testing.T, s blob.Store, siteID, deployID string) int64 {
	t.Helper()
	m := deploy.Manifest{Version: 1, DeployID: deployID, FileCount: 1, TotalBytes: 1,
		Files: map[string]deploy.FileEntry{"index.html": {Size: 1, SHA256: "x", ContentType: "text/html"}}}
	body, err := json.Marshal(m)
	require.NoError(t, err)
	require.NoError(t, s.Put(context.Background(), deploy.ManifestKey(siteID, deployID),
		strings.NewReader(string(body)), int64(len(body)), blob.PutOptions{ContentType: "application/json"}))
	return int64(len(body))
}

func TestManifestCacheServesRepeatsFromMemory(t *testing.T) {
	inner, err := fs.New(t.TempDir())
	require.NoError(t, err)
	b := &countingBlob{Store: inner}
	putManifest(t, inner, "S", "D")

	c := NewManifestCache(b, 1<<20, nil)
	for i := 0; i < 5; i++ {
		got, err := c.Get(context.Background(), "S", "D")
		require.NoError(t, err)
		require.Equal(t, "D", got.DeployID)
	}
	require.Equal(t, int32(1), b.gets.Load(), "a cached deploy is fetched once")

	// A failure is never cached, so the next request tries the store again.
	before := b.gets.Load()
	_, err = c.Get(context.Background(), "S", "gone")
	require.ErrorIs(t, err, blob.ErrNotFound)
	_, err = c.Get(context.Background(), "S", "gone")
	require.ErrorIs(t, err, blob.ErrNotFound)
	require.Equal(t, before+2, b.gets.Load())
}

func TestManifestCacheRejectsUnparseableManifest(t *testing.T) {
	inner, err := fs.New(t.TempDir())
	require.NoError(t, err)
	b := &countingBlob{Store: inner}
	require.NoError(t, inner.Put(context.Background(), deploy.ManifestKey("S", "D"),
		strings.NewReader("{not json"), 9, blob.PutOptions{ContentType: "application/json"}))

	c := NewManifestCache(b, 1<<20, nil)
	_, err = c.Get(context.Background(), "S", "D")
	require.Error(t, err)
	_, err = c.Get(context.Background(), "S", "D")
	require.Error(t, err)
	require.Equal(t, int32(2), b.gets.Load(), "a manifest that will not parse is not cached")
}

func TestManifestCacheStaysWithinItsByteBound(t *testing.T) {
	inner, err := fs.New(t.TempDir())
	require.NoError(t, err)
	b := &countingBlob{Store: inner}
	size := putManifest(t, inner, "S", "D")

	// A cache too small for one manifest still serves it, it just keeps nothing.
	c := NewManifestCache(b, size-1, nil)
	got, err := c.Get(context.Background(), "S", "D")
	require.NoError(t, err)
	require.Equal(t, "D", got.DeployID)
	bytes, objects := c.lru.Stats()
	require.Equal(t, int64(0), bytes)
	require.Equal(t, int64(0), objects)

	_, err = c.Get(context.Background(), "S", "D")
	require.NoError(t, err)
	require.Equal(t, int32(2), b.gets.Load(), "an oversize manifest is fetched every time")
}

func TestManifestCacheReportsMetrics(t *testing.T) {
	inner, err := fs.New(t.TempDir())
	require.NoError(t, err)
	size := putManifest(t, inner, "S", "D")

	metrics := obs.NewMetrics(nil)
	c := NewManifestCache(inner, 1<<20, metrics)
	_, err = c.Get(context.Background(), "S", "D") // miss
	require.NoError(t, err)
	_, err = c.Get(context.Background(), "S", "D") // hit
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body := rec.Body.String()
	require.Contains(t, body, `dropshelf_cache_hits_total{cache="manifest"} 1`)
	require.Contains(t, body, `dropshelf_cache_misses_total{cache="manifest"} 1`)
	require.Contains(t, body, `dropshelf_cache_objects{cache="manifest"} 1`)
	require.Contains(t, body, `dropshelf_cache_bytes{cache="manifest"} `+strconv.FormatInt(size, 10))
}

func TestSlugCacheTTLAndNegatives(t *testing.T) {
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	var calls int32
	lookup := func(ctx context.Context, slug string) (*store.Site, error) {
		atomic.AddInt32(&calls, 1)
		if slug == "nope" {
			return nil, store.ErrNotFound
		}
		return &store.Site{ID: "S", Slug: slug}, nil
	}
	c := NewSlugCache(lookup, 5*time.Second, func() time.Time { return now })
	s, err := c.Get(context.Background(), "a")
	require.NoError(t, err)
	require.Equal(t, "S", s.ID)
	_, _ = c.Get(context.Background(), "a")
	require.Equal(t, int32(1), calls, "second call served from cache")

	_, err = c.Get(context.Background(), "nope")
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = c.Get(context.Background(), "nope")
	require.ErrorIs(t, err, store.ErrNotFound)
	require.Equal(t, int32(2), calls, "negative result is cached")

	now = now.Add(6 * time.Second)
	_, _ = c.Get(context.Background(), "a")
	require.Equal(t, int32(3), calls, "expired after ttl")

	c.Invalidate("a")
	_, _ = c.Get(context.Background(), "a")
	require.Equal(t, int32(4), calls, "invalidate forces a lookup")

	boom := errors.New("db down")
	c2 := NewSlugCache(func(context.Context, string) (*store.Site, error) { return nil, boom }, time.Second, func() time.Time { return now })
	_, err = c2.Get(context.Background(), "x")
	require.ErrorIs(t, err, boom)
	c2Calls := 0
	c3 := NewSlugCache(func(context.Context, string) (*store.Site, error) { c2Calls++; return nil, boom }, time.Second, func() time.Time { return now })
	_, _ = c3.Get(context.Background(), "x")
	_, _ = c3.Get(context.Background(), "x")
	require.Equal(t, 2, c2Calls, "infrastructure errors are not cached")
}

// TestSlugCacheNegativeEntryExpires is the other half of negative caching: a site created just after
// somebody asked for its slug must become visible when the TTL runs out, and no later.
func TestSlugCacheNegativeEntryExpires(t *testing.T) {
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	var exists atomic.Bool
	var calls atomic.Int32
	c := NewSlugCache(func(ctx context.Context, slug string) (*store.Site, error) {
		calls.Add(1)
		if !exists.Load() {
			return nil, store.ErrNotFound
		}
		return &store.Site{ID: "S", Slug: slug}, nil
	}, 5*time.Second, func() time.Time { return now })

	_, err := c.Get(context.Background(), "new")
	require.ErrorIs(t, err, store.ErrNotFound)

	exists.Store(true)
	now = now.Add(4 * time.Second)
	_, err = c.Get(context.Background(), "new")
	require.ErrorIs(t, err, store.ErrNotFound, "the negative entry holds for the whole ttl")
	require.Equal(t, int32(1), calls.Load())

	now = now.Add(time.Second)
	s, err := c.Get(context.Background(), "new")
	require.NoError(t, err, "the negative entry expires exactly at the ttl")
	require.Equal(t, "S", s.ID)
	require.Equal(t, int32(2), calls.Load())

	// The now-positive entry is what gets served from here on.
	_, err = c.Get(context.Background(), "new")
	require.NoError(t, err)
	require.Equal(t, int32(2), calls.Load())
}

// A flood of distinct slugs inside one TTL window is the case the old sweep could not handle: nothing
// was expired, so nothing was removed and the map grew for as long as the flood lasted. The cap holds
// whatever arrives.
func TestSlugCacheStopsAtItsCap(t *testing.T) {
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	c := NewSlugCache(func(ctx context.Context, slug string) (*store.Site, error) {
		return &store.Site{ID: "S" + slug, Slug: slug}, nil
	}, time.Hour, func() time.Time { return now })

	for i := 0; i < slugCacheMax*3; i++ {
		_, err := c.Get(context.Background(), "flood"+strconv.Itoa(i))
		require.NoError(t, err)
	}
	_, n := c.entries.Stats()
	require.Equal(t, int64(slugCacheMax), n, "the cache never holds more than its cap")

	// The most recent slug is still there, the first one was evicted long ago.
	_, ok := c.entries.Get("flood" + strconv.Itoa(slugCacheMax*3-1))
	require.True(t, ok)
	_, ok = c.entries.Get("flood0")
	require.False(t, ok)
}

// TestSlugCacheConcurrentAccess exercises the map from many goroutines, including invalidation. Run
// under -race.
func TestSlugCacheConcurrentAccess(t *testing.T) {
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex // guards now, which the goroutines read through the clock function
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	c := NewSlugCache(func(ctx context.Context, slug string) (*store.Site, error) {
		if strings.HasPrefix(slug, "missing") {
			return nil, store.ErrNotFound
		}
		return &store.Site{ID: "S" + slug, Slug: slug}, nil
	}, time.Second, clock)

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				slug := "site"
				if i%3 == 0 {
					slug = "missing"
				}
				site, err := c.Get(context.Background(), slug)
				if slug == "missing" {
					if !errors.Is(err, store.ErrNotFound) {
						t.Errorf("missing slug: got %v", err)
					}
				} else if err != nil || site == nil || site.ID != "Ssite" {
					t.Errorf("site slug: got %v, %v", site, err)
				}
				if i%7 == 0 {
					c.Invalidate(slug)
				}
				if i%11 == 0 {
					mu.Lock()
					now = now.Add(500 * time.Millisecond)
					mu.Unlock()
				}
			}
		}(g)
	}
	wg.Wait()
}
