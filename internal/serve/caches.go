package serve

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
)

// ManifestCache keeps parsed manifests keyed by deploy id. Deploys are immutable, so entries never expire.
type ManifestCache struct {
	blob    blob.Store
	lru     *LRU[*sizedManifest]
	sf      singleflight.Group
	metrics *obs.Metrics
}

type sizedManifest struct {
	m    *deploy.Manifest
	size int64
}

func NewManifestCache(b blob.Store, maxBytes int64, m *obs.Metrics) *ManifestCache {
	return &ManifestCache{blob: b, lru: NewLRU(maxBytes, func(s *sizedManifest) int64 { return s.size }), metrics: m}
}

// Get returns the deploy's manifest, loading it from the object store once for all concurrent
// callers. The returned manifest is shared by every caller and must be treated as read only.
func (c *ManifestCache) Get(ctx context.Context, siteID, deployID string) (*deploy.Manifest, error) {
	if v, ok := c.lru.Get(deployID); ok {
		c.hit("manifest")
		return v.m, nil
	}
	c.miss("manifest")
	v, err, _ := c.sf.Do(deployID, func() (any, error) {
		start := time.Now()
		obj, err := c.blob.Get(ctx, deploy.ManifestKey(siteID, deployID), blob.GetOptions{})
		if c.metrics != nil {
			c.metrics.ObserveBlob("get", time.Since(start), err)
		}
		if err != nil {
			return nil, err
		}
		defer obj.Body.Close()
		body, err := io.ReadAll(obj.Body)
		if err != nil {
			return nil, err
		}
		var m deploy.Manifest
		if err := json.Unmarshal(body, &m); err != nil {
			return nil, err
		}
		sm := &sizedManifest{m: &m, size: int64(len(body))}
		c.lru.Add(deployID, sm)
		c.report("manifest", c.lru)
		return sm, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*sizedManifest).m, nil
}

func (c *ManifestCache) hit(name string) {
	if c.metrics != nil {
		c.metrics.CacheHit(name)
	}
}
func (c *ManifestCache) miss(name string) {
	if c.metrics != nil {
		c.metrics.CacheMiss(name)
	}
}
func (c *ManifestCache) report(name string, l *LRU[*sizedManifest]) {
	if c.metrics != nil {
		b, n := l.Stats()
		c.metrics.SetCacheSize(name, b, n)
	}
}

// SlugCache memoises slug lookups, including not-found, for a short TTL. Infrastructure errors are not cached.
type SlugCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	now     func() time.Time
	lookup  func(ctx context.Context, slug string) (*store.Site, error)
	entries map[string]slugEntry
}

type slugEntry struct {
	site *store.Site
	err  error
	at   time.Time
}

func NewSlugCache(lookup func(ctx context.Context, slug string) (*store.Site, error), ttl time.Duration, now func() time.Time) *SlugCache {
	return &SlugCache{ttl: ttl, now: now, lookup: lookup, entries: make(map[string]slugEntry)}
}

func (c *SlugCache) Get(ctx context.Context, slug string) (*store.Site, error) {
	now := c.now()
	c.mu.Lock()
	if e, ok := c.entries[slug]; ok && now.Sub(e.at) < c.ttl {
		c.mu.Unlock()
		return e.site, e.err
	}
	c.mu.Unlock()
	site, err := c.lookup(ctx, slug)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	c.mu.Lock()
	c.entries[slug] = slugEntry{site: site, err: err, at: now}
	if len(c.entries) > 10000 {
		for k, e := range c.entries {
			if now.Sub(e.at) >= c.ttl {
				delete(c.entries, k)
			}
		}
	}
	c.mu.Unlock()
	return site, err
}

func (c *SlugCache) Invalidate(slug string) {
	c.mu.Lock()
	delete(c.entries, slug)
	c.mu.Unlock()
}
