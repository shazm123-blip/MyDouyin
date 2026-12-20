package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"douyin/internal/assetcache"
)

// Only redacted projections reach disk. Full pages, including signed links
// and pagination state, are scoped to this adapter session and API endpoint.
type catalogCache struct {
	// Writers for a provider serialize its disk state. No disk I/O under mu.
	publicationBarrier  sync.RWMutex
	publishers          sync.Map // Mode -> *sync.Mutex
	cardIndex           sync.Map // Mode -> *batchIndex for the last active scope
	mu                  sync.Mutex
	disk                *assetcache.Store
	now                 func() time.Time
	started             time.Time
	categoryActiveUntil time.Time
	limit               int
	entries             map[string]catalogEntry
	loading             map[string]*catalogFlight
	revision            uint64
	stats               catalogStats
	hgNext              string
	hgStaged            []hgPendingPage
	hgLastPlayed        hgPlayed
	tvPublished         [32]byte
	tvPublishedAt       time.Time
}
type catalogEntry struct {
	mode        Mode
	page        *sharedFeed
	cost        int
	data        []byte
	revision    uint64
	until, used time.Time
}
type catalogStats struct {
	Hits, Misses, Joined, Evicted, Bypassed int64
	Bytes                                   int
}
type promoteCatalogKey struct{}

type catalogFlight struct {
	mode       Mode
	promote    chan struct{}
	done       chan struct{}
	data       []byte
	err        error
	superseded bool
	predicted  bool
}

func newCatalogCache(dir string, size int) *catalogCache {
	_, pages := cacheShares(runtime.GOOS, size)
	limit := 8 << 20
	if runtime.GOOS == "darwin" {
		limit = 32 << 20
	}
	return &catalogCache{disk: assetcache.New(filepath.Join(dir, "catalog-v2"), assetcache.Policy{
		Limit: pages, MaxEntry: 2 << 20, Fresh: 24 * time.Hour, Retain: 7 * 24 * time.Hour, Flat: true,
	}), now: time.Now, started: time.Now(), limit: limit, entries: make(map[string]catalogEntry), loading: make(map[string]*catalogFlight)}
}
func catalogKey(parts ...string) string {
	b, _ := json.Marshal(parts)
	digest := sha256.Sum256(b)
	return hex.EncodeToString(digest[:])
}
func (s *catalogCache) metrics() catalogStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}
func (s *catalogCache) forgetLocked(key string) {
	s.stats.Bytes -= s.entries[key].cost
	delete(s.entries, key)
	delete(s.loading, key)
}
func (s *catalogCache) invalidateDetails(m Mode) {
	if s == nil {
		return
	}
	prefix := "detail:" + string(m) + ":"
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.entries {
		if strings.HasPrefix(k, prefix) {
			s.forgetLocked(k)
		}
	}
	for k := range s.loading {
		if strings.HasPrefix(k, prefix) {
			delete(s.loading, k)
		}
	}
}

func (s *catalogCache) beginPublication(mode Mode) func() {
	v, _ := s.publishers.LoadOrStore(mode, new(sync.Mutex))
	writer := v.(*sync.Mutex)
	writer.Lock()
	s.publicationBarrier.RLock()
	return func() {
		s.publicationBarrier.RUnlock()
		writer.Unlock()
	}
}

func (s *catalogCache) reset() {
	if s == nil {
		return
	}
	s.publicationBarrier.Lock()
	defer s.publicationBarrier.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disk.DropPreload()
	s.cardIndex.Clear()
	s.hgNext, s.hgLastPlayed = "", hgPlayed{}
	s.hgStaged = nil
	s.tvPublishedAt = time.Time{}
	clear(s.entries)
	clear(s.loading)
	s.stats.Bytes = 0
}

// resetMode drops in-memory entries and flights belonging to mode m on
// single-provider auth changes without evicting unrelated modes.
func (s *catalogCache) resetMode(m Mode) {
	if s == nil {
		return
	}
	if m == "" {
		s.reset()
		return
	}
	s.publicationBarrier.Lock()
	defer s.publicationBarrier.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disk.DropPreload()
	s.cardIndex.Delete(m)
	if m == ModeHongguo {
		s.hgNext, s.hgLastPlayed = "", hgPlayed{}
		s.hgStaged = nil
	}
	if m == ModeTVBox {
		s.tvPublishedAt = time.Time{}
	}
	for k, e := range s.entries {
		if e.mode == "" || e.mode == m {
			s.forgetLocked(k)
		}
	}
	for k, f := range s.loading {
		if f.mode == "" || f.mode == m {
			delete(s.loading, k)
		}
	}
}
func (s *catalogCache) putLocked(key string, b []byte, ttl time.Duration, page *sharedFeed) {
	s.putModeLocked("", key, b, ttl, page)
}
func (s *catalogCache) putModeLocked(mode Mode, key string, b []byte, ttl time.Duration, page *sharedFeed) {
	if len(b) > 2<<20 || len(b) > s.limit || ttl <= 0 {
		return
	}
	s.forgetLocked(key)
	now := s.now()
	for s.stats.Bytes+len(b) > s.limit || len(s.entries) >= 96 {
		var oldest string
		for k, e := range s.entries {
			if !now.Before(e.until) {
				oldest = k
				break
			}
			if oldest == "" || e.used.Before(s.entries[oldest].used) {
				oldest = k
			}
		}
		s.forgetLocked(oldest)
		s.stats.Evicted++
	}
	s.revision++
	// Charge the unshared representation conservatively.
	cost := len(b)
	if page != nil {
		b = nil
	}
	s.entries[key] = catalogEntry{mode: mode, page: page, cost: cost, data: b, revision: s.revision, until: now.Add(ttl), used: now}
	s.stats.Bytes += cost
}

// Load under the caller's adapter read lock. A waiting client may leave
// independently. If the owner disconnects, another waiter takes over.
// A newer forced request, profile reset or Trim fences older completions.
func catalogLoad[T any](ctx context.Context, s *catalogCache, key string, ttl func() time.Duration, force bool, valid func() bool,
	fetch func() (T, error), accept func(T) bool, publish func(T, []byte), pack func(T) *sharedFeed) (T, error) {
	return catalogLoadMode(ctx, s, "", key, ttl, force, valid, fetch, accept, publish, pack)
}

func catalogLoadMode[T any](ctx context.Context, s *catalogCache, mode Mode, key string, ttl func() time.Duration, force bool, valid func() bool,
	fetch func() (T, error), accept func(T) bool, publish func(T, []byte), pack func(T) *sharedFeed) (T, error) {
	var zero T
	for {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		if !valid() {
			return zero, context.Canceled
		}
		s.mu.Lock()
		if force {
			s.forgetLocked(key)
			s.stats.Bypassed++
		}
		now := s.now()
		if e, ok := s.entries[key]; ok {
			if now.Before(e.until) {
				e.used = now
				s.entries[key] = e
				s.stats.Hits++
				s.mu.Unlock()
				var hit T
				if err := e.decode(&hit); err != nil {
					return zero, err
				}
				if !valid() {
					return zero, context.Canceled
				}
				return hit, nil
			}
			s.forgetLocked(key)
		}
		if pending := s.loading[key]; pending != nil {
			s.stats.Joined++
			if pending.promote != nil && !assetcache.IsSpeculative(ctx) {
				close(pending.promote)
				pending.promote = nil
			}
			s.mu.Unlock()
			select {
			case <-ctx.Done():
				return zero, ctx.Err()
			case <-pending.done:
			}
			if pending.superseded || !valid() {
				return zero, context.Canceled
			}
			// An interactive waiter gets its own attempt after a failed speculative fetch.
			retry := pending.predicted && pending.err != nil && !assetcache.IsSpeculative(ctx)
			if retry || errors.Is(pending.err, context.Canceled) || errors.Is(pending.err, context.DeadlineExceeded) {
				continue
			}
			if pending.err != nil {
				return zero, pending.err
			}
			var hit T
			if err := decodeCatalog(pending.data, &hit); err != nil {
				return zero, err
			}
			return hit, nil
		}
		f := &catalogFlight{mode: mode, done: make(chan struct{}), predicted: assetcache.IsSpeculative(ctx)}
		f.promote, _ = ctx.Value(promoteCatalogKey{}).(chan struct{})
		s.loading[key] = f
		s.stats.Misses++
		s.mu.Unlock()
		result, err := fetch()
		if err == nil {
			err = ctx.Err()
		}
		if !valid() {
			err = context.Canceled
		}
		var encoded []byte
		if err == nil {
			encoded, err = json.Marshal(result)
		}
		var page *sharedFeed
		shouldSave := err == nil && accept(result)
		if shouldSave && pack != nil && ttl() > 0 && len(encoded) <= 2<<20 {
			page = pack(result)
		}
		// Wait for older writes before checking ownership. A forced reload
		// or reset while queued must fence this completion, too.
		if shouldSave && publish != nil {
			end := s.beginPublication(mode)
			defer end()
			if !valid() || ctx.Err() != nil {
				err = context.Canceled
				shouldSave = false
			}
		}
		s.mu.Lock()
		if s.loading[key] != f {
			f.superseded = true
			err = context.Canceled
		} else {
			delete(s.loading, key)
			if shouldSave {
				// Bulk sweeps can exceed the memory LRU. Keep six foreground slots
				// free and publish remaining pages to disk only.
				if !f.predicted || (len(s.entries) < 90 && (s.stats.Bytes+len(encoded))*5 <= s.limit*4) {
					s.putModeLocked(mode, key, encoded, ttl(), page)
				}
			}
		}
		f.data, f.err = encoded, err
		close(f.done)
		s.mu.Unlock()
		if err == nil && shouldSave && publish != nil {
			publish(result, encoded)
		}
		if err != nil {
			return zero, err
		}
		return result, nil
	}
}

// Preserve 64-bit IDs carried inside untyped card extras.
func decodeCatalog(data []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return decoder.Decode(dst)
}
