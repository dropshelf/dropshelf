package serve

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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

// slugCacheMax is how many slugs the cache holds. Entries are a few hundred bytes each, so the cap is
// about memory only in the smallest way: what it really bounds is the work done under the lock that
// every request's slug lookup needs.
const slugCacheMax = 10000

// SlugCache memoises slug lookups, including not-found, for a short TTL. Infrastructure errors are not cached.
//
// The store is the LRU, with every entry counting as one: a flood of distinct slugs inside one TTL
// window evicts the coldest entries in constant time rather than growing without bound and scanning
// the whole map on each insert to find nothing expired.
type SlugCache struct {
	ttl     time.Duration
	now     func() time.Time
	lookup  func(ctx context.Context, slug string) (*store.Site, error)
	entries *LRU[slugEntry]
}

type slugEntry struct {
	site *store.Site
	err  error
	at   time.Time
}

func NewSlugCache(lookup func(ctx context.Context, slug string) (*store.Site, error), ttl time.Duration, now func() time.Time) *SlugCache {
	return &SlugCache{ttl: ttl, now: now, lookup: lookup,
		entries: NewLRU(slugCacheMax, func(slugEntry) int64 { return 1 })}
}

func (c *SlugCache) Get(ctx context.Context, slug string) (*store.Site, error) {
	now := c.now()
	if e, ok := c.entries.Get(slug); ok && now.Sub(e.at) < c.ttl {
		return e.site, e.err
	}
	site, err := c.lookup(ctx, slug)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	// An entry found expired above is replaced here rather than deleted there: the lookup that
	// refreshes it is the only reason to have looked.
	c.entries.Add(slug, slugEntry{site: site, err: err, at: now})
	return site, err
}

func (c *SlugCache) Invalidate(slug string) { c.entries.Remove(slug) }
