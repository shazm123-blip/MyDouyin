// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

// Package ttlcache provides a concurrency-safe, bounded generic cache with
// optional default or per-entry TTL and O(1) LRU eviction.
package ttlcache

import (
	"container/list"
	"sync"
	"time"
)

type entry[K comparable, V any] struct {
	key       K
	val       V
	expiresAt time.Time // zero means no TTL expiration
}

// Cache is a concurrency-safe bounded LRU cache with optional TTL expiration.
// A non-positive maxEntries disables capacity eviction; a non-positive TTL
// disables time-based expiration.
type Cache[K comparable, V any] struct {
	mu         sync.Mutex
	maxEntries int
	defaultTTL time.Duration
	now        func() time.Time
	nextExpiry time.Time // lower bound, recomputed only under capacity pressure
	ll         *list.List
	entries    map[K]*list.Element
}

// New creates a Cache bounded to maxEntries with defaultTTL for Set calls.
func New[K comparable, V any](maxEntries int, defaultTTL time.Duration) *Cache[K, V] {
	return NewWithClock[K, V](maxEntries, defaultTTL, time.Now)
}

// NewWithClock creates a Cache using now as its time source.
func NewWithClock[K comparable, V any](maxEntries int, defaultTTL time.Duration, now func() time.Time) *Cache[K, V] {
	if now == nil {
		now = time.Now
	}
	return &Cache[K, V]{
		maxEntries: maxEntries,
		defaultTTL: defaultTTL,
		now:        now,
		ll:         list.New(),
		entries:    make(map[K]*list.Element),
	}
}

func (c *Cache[K, V]) nowTime() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *Cache[K, V]) expired(e entry[K, V], now time.Time) bool {
	return !e.expiresAt.IsZero() && !now.Before(e.expiresAt)
}

// Get returns the cached value for key if present and not expired, promoting
// the entry to most-recently-used.
func (c *Cache[K, V]) Get(key K) (V, bool) {
	var zero V
	if c == nil {
		return zero, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		return zero, false
	}
	e := el.Value.(entry[K, V])
	if !e.expiresAt.IsZero() && !c.nowTime().Before(e.expiresAt) {
		c.ll.Remove(el)
		delete(c.entries, key)
		return zero, false
	}
	c.ll.MoveToFront(el)
	return e.val, true
}

// Set stores key -> val using the cache's default TTL.
func (c *Cache[K, V]) Set(key K, val V) {
	if c == nil {
		return
	}
	c.SetWithTTL(key, val, c.defaultTTL)
}

// SetWithTTL stores key -> val with an explicit TTL (<= 0 means no expiration).
func (c *Cache[K, V]) SetWithTTL(key K, val V, ttl time.Duration) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setLocked(key, val, ttl)
}

// GetOrSet returns the existing non-expired value for key if present; otherwise
// it stores val with the default TTL and returns val, false.
func (c *Cache[K, V]) GetOrSet(key K, val V) (actual V, loaded bool) {
	if c == nil {
		return val, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		e := el.Value.(entry[K, V])
		if e.expiresAt.IsZero() || !c.expired(e, c.nowTime()) {
			c.ll.MoveToFront(el)
			return e.val, true
		}
		c.ll.Remove(el)
		delete(c.entries, key)
	}
	c.setLocked(key, val, c.defaultTTL)
	return val, false
}

func (c *Cache[K, V]) setLocked(key K, val V, ttl time.Duration) {
	if c.ll == nil {
		c.ll = list.New()
		c.entries = make(map[K]*list.Element)
	}
	var expiresAt, now time.Time
	if ttl > 0 {
		now = c.nowTime()
		expiresAt = now.Add(ttl)
		if c.nextExpiry.IsZero() || expiresAt.Before(c.nextExpiry) {
			c.nextExpiry = expiresAt
		}
	}
	item := entry[K, V]{key: key, val: val, expiresAt: expiresAt}
	if el, ok := c.entries[key]; ok {
		el.Value = item
		c.ll.MoveToFront(el)
		return
	}
	if c.maxEntries > 0 && c.maxEntries <= 1024 && c.ll.Len() >= c.maxEntries && !c.nextExpiry.IsZero() {
		if ttl <= 0 {
			now = c.nowTime()
		}
		if !now.Before(c.nextExpiry) {
			c.nextExpiry = expiresAt
			for k, el := range c.entries {
				e := el.Value.(entry[K, V])
				if c.expired(e, now) {
					delete(c.entries, k)
					c.ll.Remove(el)
				} else if !e.expiresAt.IsZero() && (c.nextExpiry.IsZero() || e.expiresAt.Before(c.nextExpiry)) {
					c.nextExpiry = e.expiresAt
				}
			}
		}
	}
	c.entries[key] = c.ll.PushFront(item)
	for c.maxEntries > 0 && c.ll.Len() > c.maxEntries {
		back := c.ll.Back()
		if back == nil {
			break
		}
		c.ll.Remove(back)
		delete(c.entries, back.Value.(entry[K, V]).key)
	}
}

// Delete removes key from the cache and reports whether it was present.
func (c *Cache[K, V]) Delete(key K) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		return false
	}
	c.ll.Remove(el)
	delete(c.entries, key)
	return true
}

// Clear removes all entries from the cache.
func (c *Cache[K, V]) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.ll != nil {
		c.ll.Init()
	}
	clear(c.entries)
	c.nextExpiry = time.Time{}
	c.mu.Unlock()
}

// Len returns the number of entries currently stored in the cache.
func (c *Cache[K, V]) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
