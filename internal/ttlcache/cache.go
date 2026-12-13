// Package ttlcache provides a generic, thread-safe in-memory cache with
// configurable per-entry time-to-live and optional bounded capacity.
package ttlcache

import (
	"sync"
	"time"
)

type entry[V any] struct {
	val     V
	expires time.Time
}

// Cache stores key/value pairs that expire after a fixed TTL.
// A non-positive TTL disables caching without error.
type Cache[K comparable, V any] struct {
	mu      sync.Mutex
	ttl     time.Duration
	maxSize int
	now     func() time.Time
	items   map[K]entry[V]
}

// New returns a Cache using ttl and clock now (defaulting to time.Now).
func New[K comparable, V any](ttl time.Duration, now func() time.Time) *Cache[K, V] {
	if now == nil {
		now = time.Now
	}
	return &Cache[K, V]{
		ttl:   ttl,
		now:   now,
		items: make(map[K]entry[V]),
	}
}

// SetMaxEntries caps the number of stored entries (<= 0 means unbounded).
func (c *Cache[K, V]) SetMaxEntries(maxEntries int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maxSize = maxEntries
	if maxEntries > 0 {
		c.evictExcessLocked(c.now())
	}
}

// SetTTL updates the TTL used for future entries (<= 0 disables caching and clears entries).
func (c *Cache[K, V]) SetTTL(ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ttl = ttl
	if ttl <= 0 {
		clear(c.items)
	}
}

// SetClock overrides the clock used for expiration checks.
func (c *Cache[K, V]) SetClock(now func() time.Time) {
	if now == nil {
		return
	}
	c.mu.Lock()
	c.now = now
	c.mu.Unlock()
}

// Get returns the non-expired value for key, or the zero value and false.
func (c *Cache[K, V]) Get(key K) (V, bool) {
	var zero V
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.ttl <= 0 {
		return zero, false
	}
	e, ok := c.items[key]
	if !ok {
		return zero, false
	}
	if !c.now().Before(e.expires) {
		delete(c.items, key)
		return zero, false
	}
	return e.val, true
}

// Set inserts or updates key with val using the configured TTL.
// If TTL <= 0, Set is a no-op.
func (c *Cache[K, V]) Set(key K, val V) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.ttl <= 0 {
		return
	}
	now := c.now()
	if _, exists := c.items[key]; !exists && c.maxSize > 0 && len(c.items) >= c.maxSize {
		c.pruneExpiredLocked(now)
		for len(c.items) >= c.maxSize {
			c.evictSoonestLocked()
		}
	}
	c.items[key] = entry[V]{
		val:     val,
		expires: now.Add(c.ttl),
	}
}

// Delete removes key from the cache.
func (c *Cache[K, V]) Delete(key K) {
	c.mu.Lock()
	delete(c.items, key)
	c.mu.Unlock()
}

// Clear empties the cache.
func (c *Cache[K, V]) Clear() {
	c.mu.Lock()
	clear(c.items)
	c.mu.Unlock()
}

// Len returns the current number of stored (possibly expired) entries.
func (c *Cache[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}

func (c *Cache[K, V]) pruneExpiredLocked(now time.Time) {
	for k, e := range c.items {
		if !now.Before(e.expires) {
			delete(c.items, k)
		}
	}
}

func (c *Cache[K, V]) evictExcessLocked(now time.Time) {
	if len(c.items) <= c.maxSize {
		return
	}
	c.pruneExpiredLocked(now)
	for len(c.items) > c.maxSize {
		c.evictSoonestLocked()
	}
}

func (c *Cache[K, V]) evictSoonestLocked() {
	var (
		victim    K
		earliest  time.Time
		haveFirst bool
	)
	for k, e := range c.items {
		if !haveFirst || e.expires.Before(earliest) {
			victim = k
			earliest = e.expires
			haveFirst = true
		}
	}
	if haveFirst {
		delete(c.items, victim)
	}
}
