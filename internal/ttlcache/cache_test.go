// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package ttlcache

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestCacheLRUEvictionAndPromotion(t *testing.T) {
	c := New[string, int](3, 0)
	c.Set("a", 1)
	c.Set("b", 2)
	c.Set("c", 3)
	if c.Len() != 3 {
		t.Fatalf("Len() = %d, want 3", c.Len())
	}

	// Promote "a" so "b" becomes LRU.
	if v, ok := c.Get("a"); !ok || v != 1 {
		t.Fatalf("Get(a) = (%d, %v), want (1, true)", v, ok)
	}
	c.Set("d", 4)
	if c.Len() != 3 {
		t.Fatalf("Len() = %d, want 3", c.Len())
	}
	if _, ok := c.Get("b"); ok {
		t.Fatal("expected LRU entry b to be evicted")
	}
	for k, want := range map[string]int{"a": 1, "c": 3, "d": 4} {
		if got, ok := c.Get(k); !ok || got != want {
			t.Fatalf("Get(%q) = (%d, %v), want (%d, true)", k, got, ok, want)
		}
	}

	// Updating an existing key replaces value and promotes without evicting.
	c.Set("a", 10)
	if v, ok := c.Get("a"); !ok || v != 10 || c.Len() != 3 {
		t.Fatalf("after update: Get(a)=(%d,%v) Len=%d", v, ok, c.Len())
	}
}

func TestCacheDefaultAndPerEntryTTL(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	c := NewWithClock[string, string](10, 5*time.Minute, func() time.Time { return now })

	c.Set("default", "v1")
	c.SetWithTTL("short", "v2", 1*time.Minute)
	c.SetWithTTL("forever", "v3", 0)

	now = now.Add(30 * time.Second)
	for _, k := range []string{"default", "short", "forever"} {
		if _, ok := c.Get(k); !ok {
			t.Fatalf("expected %q to still be valid at +30s", k)
		}
	}

	// Exactly at TTL boundary: expired.
	now = now.Add(30 * time.Second)
	if _, ok := c.Get("short"); ok {
		t.Fatal("expected short to expire at +1m")
	}
	if _, ok := c.Get("default"); !ok {
		t.Fatal("expected default to remain valid at +1m")
	}

	now = now.Add(5 * time.Minute)
	if _, ok := c.Get("default"); ok {
		t.Fatal("expected default to expire at +6m")
	}
	if v, ok := c.Get("forever"); !ok || v != "v3" {
		t.Fatalf("Get(forever) = (%q, %v), want (v3, true)", v, ok)
	}
	if c.Len() != 1 {
		t.Fatalf("Len() after expirations = %d, want 1", c.Len())
	}
}

func TestCacheGetOrSetDeleteClearAndNilValue(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	c := NewWithClock[string, *int](4, time.Minute, func() time.Time { return now })

	// Nil pointer values can be cached (negative caching).
	c.Set("miss", nil)
	if v, ok := c.Get("miss"); !ok || v != nil {
		t.Fatalf("Get(miss) = (%v, %v), want (nil, true)", v, ok)
	}

	v1 := 42
	v2 := 99
	got, loaded := c.GetOrSet("k", &v1)
	if loaded || got != &v1 {
		t.Fatalf("first GetOrSet = (%p, %v), want (%p, false)", got, loaded, &v1)
	}
	got, loaded = c.GetOrSet("k", &v2)
	if !loaded || got != &v1 {
		t.Fatalf("second GetOrSet = (%p, %v), want (%p, true)", got, loaded, &v1)
	}

	// After expiry, GetOrSet replaces with the new value.
	now = now.Add(2 * time.Minute)
	got, loaded = c.GetOrSet("k", &v2)
	if loaded || got != &v2 {
		t.Fatalf("post-expiry GetOrSet = (%p, %v), want (%p, false)", got, loaded, &v2)
	}

	if !c.Delete("k") || c.Delete("k") {
		t.Fatal("Delete return values unexpected")
	}
	c.Clear()
	if c.Len() != 0 {
		t.Fatalf("Len() after Clear = %d, want 0", c.Len())
	}
}

func TestCacheNilReceiverSafe(t *testing.T) {
	var c *Cache[string, int]
	if v, ok := c.Get("x"); ok || v != 0 {
		t.Fatalf("nil Get = (%d, %v)", v, ok)
	}
	c.Set("x", 1)
	c.SetWithTTL("x", 1, time.Second)
	if v, loaded := c.GetOrSet("x", 7); loaded || v != 7 {
		t.Fatalf("nil GetOrSet = (%d, %v)", v, loaded)
	}
	if c.Delete("x") {
		t.Fatal("nil Delete returned true")
	}
	c.Clear()
	if c.Len() != 0 {
		t.Fatalf("nil Len = %d", c.Len())
	}
}

func TestCacheConcurrentAccess(t *testing.T) {
	c := New[string, int](64, 100*time.Millisecond)
	var wg sync.WaitGroup
	for g := range 16 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 200 {
				k := fmt.Sprintf("k-%d", (id*31+i)%128)
				c.Set(k, i)
				_, _ = c.Get(k)
				_, _ = c.GetOrSet(k, i)
				if i%17 == 0 {
					c.Delete(k)
				}
			}
		}(g)
	}
	wg.Wait()
	if c.Len() > 64 {
		t.Fatalf("Len() = %d exceeded capacity 64", c.Len())
	}
}
