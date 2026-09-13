// Package lru is a byte-bounded least-recently-used cache with an in-memory index. It began in
// internal/serve, where the slug cache and the manifest cache still use it, and moved here when the
// disk object cache (internal/diskcache) needed it from a package that serve imports.
package lru

import (
	"container/list"
	"sync"
)

// LRU is a byte-bounded least-recently-used cache. Safe for concurrent use.
type LRU[V any] struct {
	mu      sync.Mutex
	max     int64
	size    int64
	ll      *list.List
	items   map[string]*list.Element
	sizeOf  func(V) int64
	onEvict func(key string, v V)
}

type entry[V any] struct {
	key  string
	val  V
	size int64
}

// Option configures an LRU at construction.
type Option[V any] func(*LRU[V])

// WithOnEvict registers fn for every entry the cache removes on its own to stay inside its bound. It
// runs after the cache's lock is released, in least-recently-used order, so it may do slow work such
// as unlinking a file and may call back into the cache. Remove and an overwrite of an existing key do
// not call it: the caller asked for those and knows what it replaced.
func WithOnEvict[V any](fn func(key string, v V)) Option[V] {
	return func(c *LRU[V]) { c.onEvict = fn }
}

// New returns an empty cache bounded at maxBytes, measuring every value with sizeOf.
func New[V any](maxBytes int64, sizeOf func(V) int64, opts ...Option[V]) *LRU[V] {
	c := &LRU[V]{max: maxBytes, ll: list.New(), items: make(map[string]*list.Element), sizeOf: sizeOf}
	for _, o := range opts {
		o(c)
	}
	return c
}

// Get returns the value stored under key and marks it most recently used.
func (c *LRU[V]) Get(key string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.ll.MoveToFront(el)
		return el.Value.(*entry[V]).val, true
	}
	var zero V
	return zero, false
}

// Add stores v under key, evicting least-recently-used entries until the total is back inside the
// bound. A value larger than the whole cache is not stored, and leaves any existing entry alone:
// a key names immutable content here, so what is already cached is still correct.
func (c *LRU[V]) Add(key string, v V) {
	sz := c.sizeOf(v)
	if sz > c.max {
		return
	}
	c.mu.Lock()
	if el, ok := c.items[key]; ok {
		c.removeElement(el)
	}
	el := c.ll.PushFront(&entry[V]{key: key, val: v, size: sz})
	c.items[key] = el
	c.size += sz
	var evicted []*entry[V]
	for c.size > c.max {
		back := c.ll.Back()
		evicted = append(evicted, back.Value.(*entry[V]))
		c.removeElement(back)
	}
	c.mu.Unlock()
	if c.onEvict != nil {
		for _, e := range evicted {
			c.onEvict(e.key, e.val)
		}
	}
}

// Remove drops key if present. It does not call the eviction callback.
func (c *LRU[V]) Remove(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.removeElement(el)
	}
}

func (c *LRU[V]) removeElement(el *list.Element) {
	e := el.Value.(*entry[V])
	c.ll.Remove(el)
	delete(c.items, e.key)
	c.size -= e.size
}

// Stats reports the bytes and the entry count the cache holds.
func (c *LRU[V]) Stats() (bytes, objects int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.size, int64(c.ll.Len())
}
