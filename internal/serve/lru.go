package serve

import (
	"container/list"
	"sync"
)

// LRU is a byte-bounded least-recently-used cache. Safe for concurrent use.
type LRU[V any] struct {
	mu     sync.Mutex
	max    int64
	size   int64
	ll     *list.List
	items  map[string]*list.Element
	sizeOf func(V) int64
}

type lruEntry[V any] struct {
	key  string
	val  V
	size int64
}

func NewLRU[V any](maxBytes int64, sizeOf func(V) int64) *LRU[V] {
	return &LRU[V]{max: maxBytes, ll: list.New(), items: make(map[string]*list.Element), sizeOf: sizeOf}
}

func (c *LRU[V]) Get(key string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.ll.MoveToFront(el)
		return el.Value.(*lruEntry[V]).val, true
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
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.removeElement(el)
	}
	el := c.ll.PushFront(&lruEntry[V]{key: key, val: v, size: sz})
	c.items[key] = el
	c.size += sz
	for c.size > c.max {
		c.removeElement(c.ll.Back())
	}
}

func (c *LRU[V]) Remove(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.removeElement(el)
	}
}

func (c *LRU[V]) removeElement(el *list.Element) {
	e := el.Value.(*lruEntry[V])
	c.ll.Remove(el)
	delete(c.items, e.key)
	c.size -= e.size
}

func (c *LRU[V]) Stats() (bytes, objects int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.size, int64(c.ll.Len())
}
