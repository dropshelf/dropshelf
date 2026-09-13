// Package diskcache stores complete objects in a byte-bounded least-recently-used disk cache.
// It knows keys, sizes and optional SHA-256 digests, but nothing about manifests, deploys or buckets.
// Fills land in tmp/ and move atomically into objects/ only after verification. The design is in
// docs/design/2026-09-13-disk-object-cache.md.
//
// Fetch and source read errors are returned unchanged. Failures of the cache itself wrap ErrCache,
// allowing a caller to fall back to reading the source directly.
package diskcache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sync/singleflight"

	"github.com/dropshelf/dropshelf/internal/lru"
)

var (
	// ErrCache marks a failure of the cache itself, rather than of the source.
	ErrCache = errors.New("diskcache: cache failure")
	// ErrMismatch accompanies ErrCache when the fill differs from its expected size or digest.
	ErrMismatch = errors.New("diskcache: bytes do not match the expected size or digest")
)

const (
	objectsDir = "objects"
	tmpDir     = "tmp"
	tmpPrefix  = "put-"
	dirPerm    = 0o755
	filePerm   = 0o644
)

// Cache is one directory of cached objects and the index that bounds it. It is safe for concurrent
// use. Each cache owns its directory exclusively; New clears files left by the previous process.
type Cache struct {
	dir      string
	maxBytes int64
	index    *lru.LRU[int64]
	sf       singleflight.Group
	onError  func(op string, err error)

	// mu couples the disk namespace to the index. Opens, publication and eviction happen under
	// this lock, so a delayed unlink or stale removal cannot affect a newly filled key. Fetching
	// and copying bodies, and calling the error hook, always happen outside it.
	mu             sync.Mutex
	evictionErrors []error // Populated synchronously by index.Add while mu is held.
}

// Option configures a Cache at construction.
type Option func(*Cache)

// OnError registers a hook for every cache-owned failure, with op "fill", "open" or "evict".
// Startup failures use "fill". Hooks may run concurrently and may inspect Stats. Nil disables the
// hook. A failed eviction is also returned from the fill that triggered it, allowing fallback.
func OnError(fn func(op string, err error)) Option { return func(c *Cache) { c.onError = fn } }

// New clears and recreates dir/objects and dir/tmp, then verifies that it can create a scratch
// file. It never removes dir itself, which may be a mount point, or anything outside those two
// subdirectories. Startup errors include ErrCache and the directory an operator needs to fix.
func New(dir string, maxBytes int64, opts ...Option) (*Cache, error) {
	c := &Cache{dir: dir, maxBytes: maxBytes}
	for _, o := range opts {
		o(c)
	}
	if dir == "" {
		return nil, c.failed("fill", fmt.Errorf("%w: directory is required", ErrCache))
	}
	if maxBytes <= 0 {
		return nil, c.failed("fill", fmt.Errorf("%w: %s: max bytes must be positive, got %d", ErrCache, dir, maxBytes))
	}
	for _, sub := range []string{objectsDir, tmpDir} {
		p := filepath.Join(dir, sub)
		if err := os.RemoveAll(p); err != nil {
			return nil, c.failed("fill", fmt.Errorf("%w: clear %s: %w", ErrCache, p, err))
		}
		if err := os.MkdirAll(p, dirPerm); err != nil {
			return nil, c.failed("fill", fmt.Errorf("%w: create %s: %w", ErrCache, p, err))
		}
	}
	probe, err := os.CreateTemp(filepath.Join(dir, tmpDir), tmpPrefix+"probe-*")
	if err != nil {
		return nil, c.failed("fill", fmt.Errorf("%w: %s is not writable: %w", ErrCache, dir, err))
	}
	if err := c.discard(probe); err != nil {
		return nil, err
	}
	c.index = lru.New(maxBytes, func(size int64) int64 { return size },
		lru.WithOnEvict(func(key string, _ int64) {
			if err := os.Remove(c.path(key)); err != nil && !errors.Is(err, os.ErrNotExist) {
				c.evictionErrors = append(c.evictionErrors, fmt.Errorf("%w: unlink %s: %w", ErrCache, key, err))
			}
		}))
	return c, nil
}

// path hashes the whole key, keeping user-chosen names out of the filesystem and limiting directory
// fanout to 256 shards regardless of key length or path structure.
func (c *Cache) path(key string) string {
	sum := sha256.Sum256([]byte(key))
	name := hex.EncodeToString(sum[:])
	return filepath.Join(c.dir, objectsDir, name[:2], name)
}

// Stats reports the bytes and object count in the index, excluding in-flight scratch files and
// files whose unlink failed, or whose blocks remain held by a reader after eviction.
func (c *Cache) Stats() (bytes, objects int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.index.Stats()
}

// Open returns a reader positioned at the start and reports whether it was already cached. The caller
// must close it. Concurrent misses for a key share one fetch, but each caller opens its own reader.
// Keys must identify immutable content. Size must be nonnegative, fit the cache and allow size+1
// without overflow. A fill checks the exact size and, if nonempty, sha256hex before publication.
// Fetch and source body errors are returned unchanged. Cache failures, including later reader faults,
// wrap ErrCache and are reported through OnError. A reader fault leaves its entry accounted.
func (c *Cache) Open(ctx context.Context, key string, size int64, sha256hex string,
	fetch func(ctx context.Context) (io.ReadCloser, error)) (io.ReadSeekCloser, bool, error) {
	if size < 0 || size == math.MaxInt64 || size > c.maxBytes {
		return nil, false, c.failed("fill", fmt.Errorf("%w: %s has invalid size %d for cache bound %d", ErrCache, key, size, c.maxBytes))
	}
	if f, err := c.open(key); f != nil {
		return f, true, nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, false, err // The file still occupies its budget; this request must bypass it.
	}
	_, err, _ := c.sf.Do(key, func() (any, error) {
		// A caller can miss the index, then arrive here after an earlier flight has finished.
		// singleflight only collapses overlapping flights, so the second lookup is necessary.
		c.mu.Lock()
		_, ok := c.index.Get(key)
		c.mu.Unlock()
		if ok {
			return nil, nil
		}
		return nil, c.fill(ctx, key, size, sha256hex, fetch)
	})
	if err != nil {
		return nil, false, err
	}
	f, err := c.open(key)
	if err != nil {
		return nil, false, err // open already reported the failure.
	}
	if f == nil {
		// Another key can evict this fill before its caller opens it. The caller falls back.
		return nil, false, c.failed("open", fmt.Errorf("%w: %s was not on disk after its fill", ErrCache, key))
	}
	return f, false, nil
}

// open removes only missing entries under the namespace lock. Other errors leave the file's bytes
// accounted until access recovers or eviction unlinks it. Reporting happens after unlock.
func (c *Cache) open(key string) (io.ReadSeekCloser, error) {
	c.mu.Lock()
	size, ok := c.index.Get(key)
	if !ok {
		c.mu.Unlock()
		return nil, nil
	}
	f, err := os.Open(c.path(key))
	if errors.Is(err, os.ErrNotExist) {
		c.index.Remove(key)
	}
	c.mu.Unlock()
	if err != nil {
		return nil, c.failed("open", fmt.Errorf("%w: open %s: %w", ErrCache, key, err))
	}
	return &reader{file: f, cache: c, key: key, size: size}, nil
}

// fill prepares the destination and scratch file before asking the source for bytes. An unwritable
// cache therefore costs no fetch before the caller falls back to the source.
func (c *Cache) fill(ctx context.Context, key string, size int64, sha256hex string,
	fetch func(ctx context.Context) (io.ReadCloser, error)) (err error) {
	if err := os.MkdirAll(filepath.Dir(c.path(key)), dirPerm); err != nil {
		return c.failed("fill", fmt.Errorf("%w: %w", ErrCache, err))
	}
	tmp, err := os.CreateTemp(filepath.Join(c.dir, tmpDir), tmpPrefix+"*")
	if err != nil {
		return c.failed("fill", fmt.Errorf("%w: %w", ErrCache, err))
	}
	defer func() {
		if err != nil {
			// Cleanup failures are reported, but never replace the primary error, especially an
			// unchanged source failure whose identity controls the caller's fallback behavior.
			_ = c.discard(tmp)
		}
	}()
	body, err := fetch(ctx)
	if err != nil {
		return err
	}
	// This read-only body is either exhausted or abandoned; Close adds no useful source result.
	defer func() { _ = body.Close() }()
	if err := c.store(tmp, key, size, sha256hex, body); err != nil {
		return err
	}
	return c.publish(tmp.Name(), key, size)
}

// store verifies the scratch copy and closes it. Cache errors are reported here, while read errors
// return unchanged, so classification does not depend on which sentinels a source error wraps.
func (c *Cache) store(tmp *os.File, key string, size int64, sha256hex string, body io.Reader) error {
	h := sha256.New()
	tw := &tagWriter{w: io.MultiWriter(tmp, h)}
	n, err := io.Copy(tw, io.LimitReader(body, size+1))
	if err != nil {
		if tw.err != nil {
			return c.failed("fill", fmt.Errorf("%w: write %s: %w", ErrCache, key, tw.err))
		}
		return err
	}
	if n != size {
		return c.failed("fill", fmt.Errorf("%w: %w: %s is %d bytes, expected %d", ErrCache, ErrMismatch, key, n, size))
	}
	if got := hex.EncodeToString(h.Sum(nil)); sha256hex != "" && got != sha256hex {
		return c.failed("fill", fmt.Errorf("%w: %w: %s has digest %s, expected %s", ErrCache, ErrMismatch, key, got, sha256hex))
	}
	if err := tmp.Chmod(filePerm); err != nil {
		return c.failed("fill", fmt.Errorf("%w: chmod %s: %w", ErrCache, key, err))
	}
	if err := tmp.Close(); err != nil {
		return c.failed("fill", fmt.Errorf("%w: close %s: %w", ErrCache, key, err))
	}
	return nil
}

// publish holds mu through rename, index insertion and the LRU's synchronous eviction callbacks.
// Failed evictions roll back this publication. Only failed unlinks can leave unindexed bytes.
func (c *Cache) publish(tmp, key string, size int64) error {
	c.mu.Lock()
	err := c.publishLocked(tmp, key, size)
	evictionErrors := c.evictionErrors
	c.evictionErrors = nil
	c.mu.Unlock()
	for _, err := range evictionErrors {
		c.report("evict", err)
	}
	if err != nil {
		c.report("fill", err)
	}
	return errors.Join(append(evictionErrors, err)...)
}

func (c *Cache) publishLocked(tmp, key string, size int64) error {
	if bytes, _ := c.index.Stats(); bytes > math.MaxInt64-size {
		return fmt.Errorf("%w: index size would overflow while adding %s", ErrCache, key)
	}
	if err := os.Rename(tmp, c.path(key)); err != nil {
		return fmt.Errorf("%w: rename %s: %w", ErrCache, key, err)
	}
	c.index.Add(key, size)
	if len(c.evictionErrors) != 0 {
		c.index.Remove(key)
		if err := os.Remove(c.path(key)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: remove failed fill %s: %w", ErrCache, key, err)
		}
	}
	return nil
}

// discard reports every cleanup failure. Already closed or removed scratch files require no work;
// this also handles a failure after store closed the file or publish renamed it into place.
func (c *Cache) discard(tmp *os.File) error {
	var failures []error
	if err := tmp.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		failures = append(failures, c.failed("fill", fmt.Errorf("%w: close scratch %s: %w", ErrCache, tmp.Name(), err)))
	}
	if err := os.Remove(tmp.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
		failures = append(failures, c.failed("fill", fmt.Errorf("%w: remove scratch %s: %w", ErrCache, tmp.Name(), err)))
	}
	return errors.Join(failures...)
}

func (c *Cache) failed(op string, err error) error {
	c.report(op, err)
	return err
}

func (c *Cache) report(op string, err error) {
	if c.onError != nil {
		c.onError(op, err)
	}
}

// tagWriter distinguishes write failures from source read failures returned by io.Copy.
type tagWriter struct {
	w   io.Writer
	err error
}

func (t *tagWriter) Write(p []byte) (int, error) {
	n, err := t.w.Write(p)
	if err != nil {
		t.err = err
	}
	return n, err
}
