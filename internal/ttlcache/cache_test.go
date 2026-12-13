package ttlcache

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestCacheHitMissExpiryAndDelete(t *testing.T) {
	now := time.Unix(1000, 0)
	c := New[string, int](5*time.Minute, func() time.Time { return now })

	if _, ok := c.Get("a"); ok {
		t.Fatal("expected miss on empty cache")
	}

	c.Set("a", 42)
	if v, ok := c.Get("a"); !ok || v != 42 {
		t.Fatalf("Get(a) = (%d, %v), want (42, true)", v, ok)
	}

	// Just before expiration.
	now = now.Add(5*time.Minute - time.Nanosecond)
	if v, ok := c.Get("a"); !ok || v != 42 {
		t.Fatalf("Get(a) before expiry = (%d, %v), want (42, true)", v, ok)
	}

	// At exact expiration boundary: expired.
	now = now.Add(time.Nanosecond)
	if _, ok := c.Get("a"); ok {
		t.Fatal("expected Get(a) to expire at exact TTL")
	}
	if c.Len() != 0 {
		t.Fatalf("Len() after lazy delete = %d, want 0", c.Len())
	}

	c.Set("b", 7)
	c.Delete("b")
	if _, ok := c.Get("b"); ok {
		t.Fatal("expected deleted key to miss")
	}
}

func TestCacheNonPositiveTTLDisablesCaching(t *testing.T) {
	c := New[string, string](0, nil)
	c.Set("k", "v")
	if _, ok := c.Get("k"); ok {
		t.Fatal("expected ttl<=0 cache to never return entries")
	}
	if c.Len() != 0 {
		t.Fatalf("Len() = %d, want 0", c.Len())
	}

	c.SetTTL(time.Minute)
	c.Set("k", "v")
	if v, ok := c.Get("k"); !ok || v != "v" {
		t.Fatalf("Get(k) after SetTTL = (%q, %v)", v, ok)
	}
	c.SetTTL(0)
	if _, ok := c.Get("k"); ok {
		t.Fatal("SetTTL(0) should clear cache and disable gets")
	}
}

func TestCacheBoundedCapacityEvictsOldestExpiring(t *testing.T) {
	now := time.Unix(1000, 0)
	c := New[string, int](time.Minute, func() time.Time { return now })
	c.SetMaxEntries(2)

	c.Set("first", 1)
	now = now.Add(time.Second)
	c.Set("second", 2)
	now = now.Add(time.Second)
	c.Set("third", 3)

	if c.Len() != 2 {
		t.Fatalf("Len() = %d, want 2", c.Len())
	}
	if _, ok := c.Get("first"); ok {
		t.Fatal("expected earliest expiring entry 'first' to be evicted")
	}
	if v, ok := c.Get("second"); !ok || v != 2 {
		t.Fatalf("Get(second) = (%d, %v), want (2, true)", v, ok)
	}
	if v, ok := c.Get("third"); !ok || v != 3 {
		t.Fatalf("Get(third) = (%d, %v), want (3, true)", v, ok)
	}
}

func TestCacheConcurrentAccess(t *testing.T) {
	c := New[string, int](time.Minute, nil)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 200 {
				k := fmt.Sprintf("k-%d-%d", id%3, i%20)
				c.Set(k, i)
				_, _ = c.Get(k)
				if i%17 == 0 {
					c.Delete(k)
				}
			}
		}(g)
	}
	wg.Wait()
}
