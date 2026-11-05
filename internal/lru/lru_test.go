package lru

import (
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLRUEvictsOldestByBytes(t *testing.T) {
	c := New[string](10, func(s string) int64 { return int64(len(s)) })
	c.Add("a", "1234")
	c.Add("b", "5678")
	_, ok := c.Get("a") // touch a, so b is now the oldest
	require.True(t, ok)
	c.Add("c", "abc") // 4+4+3 = 11 > 10, evict b
	_, ok = c.Get("b")
	require.False(t, ok)
	_, ok = c.Get("a")
	require.True(t, ok)
	bytes, objects := c.Stats()
	require.Equal(t, int64(7), bytes)
	require.Equal(t, int64(2), objects)
}

func TestLRUSkipsOversizeAndReplaces(t *testing.T) {
	c := New[string](5, func(s string) int64 { return int64(len(s)) })
	c.Add("big", "123456")
	_, ok := c.Get("big")
	require.False(t, ok, "objects larger than the cache are not stored")
	c.Add("k", "ab")
	c.Add("k", "abcd")
	v, _ := c.Get("k")
	require.Equal(t, "abcd", v)
	bytes, objects := c.Stats()
	require.Equal(t, int64(4), bytes)
	require.Equal(t, int64(1), objects)
	c.Remove("k")
	_, ok = c.Get("k")
	require.False(t, ok)
}

// TestLRUByteAccounting pins the arithmetic that keeps the cache inside its bound: every insert past
// the bound evicts in least-recently-used order, and overwriting a key accounts for the difference in
// both directions.
func TestLRUByteAccounting(t *testing.T) {
	sizeOf := func(s string) int64 { return int64(len(s)) }

	t.Run("insert past the bound", func(t *testing.T) {
		c := New[string](10, sizeOf)
		for _, k := range []string{"a", "b", "c", "d", "e"} {
			c.Add(k, strings.Repeat(k, 3)) // 3 bytes each, so the 4th insert evicts
		}
		bytes, objects := c.Stats()
		require.Equal(t, int64(9), bytes)
		require.Equal(t, int64(3), objects)
		for _, evicted := range []string{"a", "b"} {
			_, ok := c.Get(evicted)
			require.False(t, ok, "%s should have been evicted", evicted)
		}
		for _, kept := range []string{"c", "d", "e"} {
			_, ok := c.Get(kept)
			require.True(t, ok, "%s should still be cached", kept)
		}
	})

	t.Run("overwrite with a larger value", func(t *testing.T) {
		c := New[string](10, sizeOf)
		c.Add("a", "12")
		c.Add("b", "34")
		c.Add("a", "123456")
		bytes, objects := c.Stats()
		require.Equal(t, int64(8), bytes, "the replaced value's bytes are given back")
		require.Equal(t, int64(2), objects)
		_, ok := c.Get("b")
		require.True(t, ok, "an overwrite that fits evicts nothing")
	})

	t.Run("overwrite with a smaller value", func(t *testing.T) {
		c := New[string](10, sizeOf)
		c.Add("a", "12345678")
		c.Add("a", "1")
		bytes, objects := c.Stats()
		require.Equal(t, int64(1), bytes)
		require.Equal(t, int64(1), objects)
		// The 7 bytes the overwrite gave back are usable again. Had they leaked, this insert would
		// have pushed the total to 18 and evicted a.
		c.Add("b", "123456789")
		bytes, objects = c.Stats()
		require.Equal(t, int64(10), bytes)
		require.Equal(t, int64(2), objects)
		_, ok := c.Get("a")
		require.True(t, ok)
	})

	t.Run("overwrite that no longer fits evicts others", func(t *testing.T) {
		c := New[string](10, sizeOf)
		c.Add("a", "1234")
		c.Add("b", "5678")
		c.Add("b", "567890123") // 9 bytes, only b fits
		bytes, objects := c.Stats()
		require.Equal(t, int64(9), bytes)
		require.Equal(t, int64(1), objects)
		_, ok := c.Get("a")
		require.False(t, ok)
	})

	t.Run("an oversize overwrite leaves the entry alone", func(t *testing.T) {
		c := New[string](5, sizeOf)
		c.Add("a", "ab")
		c.Add("a", "123456")
		v, ok := c.Get("a")
		require.True(t, ok)
		require.Equal(t, "ab", v, "keys hold immutable content, so the stored value still stands")
		bytes, objects := c.Stats()
		require.Equal(t, int64(2), bytes)
		require.Equal(t, int64(1), objects)
	})

	t.Run("removing an absent key changes nothing", func(t *testing.T) {
		c := New[string](10, sizeOf)
		c.Add("a", "1234")
		c.Remove("gone")
		bytes, objects := c.Stats()
		require.Equal(t, int64(4), bytes)
		require.Equal(t, int64(1), objects)
	})
}

// TestLRUConcurrentAccessStaysBounded runs the cache the way the drop handler does, from many
// goroutines at once, and checks the bound and the accounting afterwards. Run under -race.
func TestLRUConcurrentAccessStaysBounded(t *testing.T) {
	const maxBytes = 1024
	c := New[string](maxBytes, func(s string) int64 { return int64(len(s)) })
	var overBound atomic.Int64
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				k := strconv.Itoa((g*i + i) % 64)
				switch i % 4 {
				case 0, 1:
					c.Add(k, strings.Repeat("x", 1+i%50))
				case 2:
					c.Get(k)
				case 3:
					c.Remove(k)
				}
				if bytes, _ := c.Stats(); bytes > maxBytes {
					overBound.Store(bytes)
				}
			}
		}(g)
	}
	wg.Wait()
	require.Zero(t, overBound.Load(), "the cache went over its byte bound")

	bytes, objects := c.Stats()
	require.LessOrEqual(t, bytes, int64(maxBytes))
	require.GreaterOrEqual(t, bytes, int64(0))
	// Walk what is left and confirm the tracked total is exactly the sum of the stored values.
	var sum, n int64
	for i := 0; i < 64; i++ {
		if v, ok := c.Get(strconv.Itoa(i)); ok {
			sum += int64(len(v))
			n++
		}
	}
	require.Equal(t, sum, bytes, "tracked bytes must equal the sum of the stored values")
	require.Equal(t, n, objects)
}

// TestOnEvictFiresForBoundEvictionsOnly pins the contract the disk cache builds on: the callback is
// the cache saying "I dropped this to stay inside my bound", so it must fire for exactly those
// entries, in least-recently-used order, and never for a Remove or an overwrite the caller made
// itself. An overwrite that fired it would have the disk cache unlink the file it had just renamed
// into place.
func TestOnEvictFiresForBoundEvictionsOnly(t *testing.T) {
	var evicted []string
	c := New[string](10, func(s string) int64 { return int64(len(s)) },
		WithOnEvict(func(k string, _ string) { evicted = append(evicted, k) }))
	c.Add("a", "1234")
	c.Add("b", "5678")
	c.Add("a", "12") // an overwrite is not an eviction
	c.Remove("b")    // nor is a Remove
	require.Empty(t, evicted)

	c.Add("c", "123456") // 2+6 = 8
	c.Add("d", "1234")   // 12 > 10: a, the oldest, goes
	require.Equal(t, []string{"a"}, evicted)

	c.Add("e", "12345678") // 6+4+8 = 18: c goes, then d
	require.Equal(t, []string{"a", "c", "d"}, evicted, "in least-recently-used order")
	bytes, objects := c.Stats()
	require.Equal(t, int64(8), bytes)
	require.Equal(t, int64(1), objects)
}

// An eviction callback may inspect or modify the cache, which requires Add to release its lock
// before invoking the callback. The callback must also receive the value that was evicted.
func TestOnEvictCanReenterCache(t *testing.T) {
	var c *LRU[string]
	var evictedKey, evictedValue string
	var bytes, objects int64
	c = New[string](4, func(s string) int64 { return int64(len(s)) },
		WithOnEvict(func(k string, v string) {
			evictedKey, evictedValue = k, v
			bytes, objects = c.Stats()
			c.Remove("b")
		}))
	c.Add("a", "1234")
	done := make(chan struct{})
	go func() {
		c.Add("b", "5678")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("eviction callback could not reenter the cache")
	}
	require.Equal(t, "a", evictedKey)
	require.Equal(t, "1234", evictedValue)
	require.Equal(t, int64(4), bytes)
	require.Equal(t, int64(1), objects)
	bytes, objects = c.Stats()
	require.Zero(t, bytes)
	require.Zero(t, objects)
}
