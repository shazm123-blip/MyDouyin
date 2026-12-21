package core

import (
	"math"
	"time"

	"douyin/internal/ttlcache"
)

const adaptCacheTTL = 5 * time.Minute

// Keep the type check at the adapter boundary. All value types share the same
// eviction, locking and expiry code, including the large detail structs.
type adaptCache[V any] struct {
	store *ttlcache.Cache[string, any]
}

func newModeCache[V any](limit int, ttl time.Duration) adaptCache[V] {
	if limit <= 0 {
		// Adapters use zero capacity to disable caching, never for an unbounded cache.
		return adaptCache[V]{}
	}
	return adaptCache[V]{store: ttlcache.New[string, any](limit, ttl)}
}

func newAdaptCache[V any](limit int) *adaptCache[V] {
	return newAdaptCacheWithTTL[V](limit, adaptCacheTTL)
}

func newAdaptCacheWithTTL[V any](limit int, ttl time.Duration) *adaptCache[V] {
	if ttl <= 0 {
		ttl = adaptCacheTTL
	}
	// Adapter entries used age > ttl. ttlcache expires at age >= ttl.
	// Preserve the inclusive end instant for these callers only.
	if ttl < math.MaxInt64 {
		ttl += time.Nanosecond
	}
	c := newModeCache[V](limit, ttl)
	return &c
}

func (c *adaptCache[V]) get(key string) (V, bool) {
	raw, ok := c.store.Get(key)
	if raw == nil {
		var zero V
		return zero, ok
	}
	return raw.(V), ok
}

func (c *adaptCache[V]) put(key string, value V) { c.store.Set(key, value) }

func (c *adaptCache[V]) clear() { c.store.Clear() }
