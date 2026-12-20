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
	windows             sync.Map // Mode -> []catalogWindow
	cardIndex           sync.Map // Mode -> *batchIndex for the last active scope
	mu                  sync.Mutex
	disk                *assetcache.Store
	now                 func() time.Time
	started             time.Time
	categoryActiveUntil time.Time
	nextExpiry          time.Time
	limit               int
	entries             map[string]catalogEntry
	loading             map[string]*catalogFlight
	revision            uint64
	stats               catalogStats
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
	reused      bool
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
	promoted   bool
}

func newCatalogCache(dir string, size int) *catalogCache {
	_, pages := cacheShares(runtime.GOOS, size)
	return newCatalogCacheWithLimit(dir, pages)
}

func newCatalogCacheWithLimit(dir string, pages int64) *catalogCache {
	limit := 8 << 20
	if runtime.GOOS == "darwin" {
		limit = 32 << 20
	}
	return &catalogCache{disk: assetcache.New(filepath.Join(dir, "catalog-v2"), assetcache.Policy{
		Limit: pages, MaxEntry: 2 << 20, Fresh: 24 * time.Hour, Retain: 7 * 24 * time.Hour, Flat: true,
	}), now: time.Now, started: time.Now(), limit: limit, entries: make(map[string]catalogEntry), loading: make(map[string]*catalogFlight)}
}
// stripTrailingNLWriter forwards writes to w while holding back a single
// trailing '\n' so json.NewEncoder(w).Encode(v) produces the exact bytes of
// json.Marshal(v) without allocating a full-sized intermediate buffer.
type stripTrailingNLWriter struct {
	w         interface{ Write([]byte) (int, error) }
	pendingNL bool
}

func (s *stripTrailingNLWriter) Write(p []byte) (int, error) {
	n := len(p)
	if n == 0 {
		return 0, nil
	}
	if s.pendingNL {
		if _, err := s.w.Write([]byte{'\n'}); err != nil {
			return 0, err
		}
		s.pendingNL = false
	}
	if p[n-1] == '\n' {
		s.pendingNL = true
		p = p[:n-1]
	}
	if len(p) > 0 {
		if _, err := s.w.Write(p); err != nil {
			return 0, err
		}
	}
	return n, nil
}

func catalogKey(parts ...string) string {
	h := sha256.New()
	w := stripTrailingNLWriter{w: h}
	_ = json.NewEncoder(&w).Encode(parts)
	var sum [sha256.Size]byte
	return hex.EncodeToString(h.Sum(sum[:0]))
}

// catalogHashBytes hashes a namespace and raw byte slice directly without
// string copies or JSON escaping for in-memory card deduplication keys.
func catalogHashBytes(namespace string, b []byte) string {
	h := sha256.New()
	var hdr [16]byte
	hdr[0] = byte(len(namespace) >> 24)
	hdr[1] = byte(len(namespace) >> 16)
	hdr[2] = byte(len(namespace) >> 8)
	hdr[3] = byte(len(namespace))
	hdr[4] = byte(len(b) >> 24)
	hdr[5] = byte(len(b) >> 16)
	hdr[6] = byte(len(b) >> 8)
	hdr[7] = byte(len(b))
	h.Write(hdr[:8])
	h.Write([]byte(namespace))
	h.Write(b)
	var sum [sha256.Size]byte
	return hex.EncodeToString(h.Sum(sum[:0]))
}
func (s *catalogCache) metrics() catalogStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(s.now())
	return s.stats
}

// The catalog has at most 96 entries. Sweep only when the earliest TTL
// elapses, without a background timer. Pending requests retain ownership.
func (s *catalogCache) expireLocked(now time.Time) {
	if s.nextExpiry.IsZero() || now.Before(s.nextExpiry) {
		return
	}
	s.nextExpiry = time.Time{}
	for k, e := range s.entries {
		if !now.Before(e.until) {
			s.stats.Bytes -= e.cost
			delete(s.entries, k)
			s.stats.Evicted++
		} else if s.nextExpiry.IsZero() || e.until.Before(s.nextExpiry) {
			s.nextExpiry = e.until
		}
	}
}

func (s *catalogCache) forgetLocked(key string) {
	s.stats.Bytes -= s.entries[key].cost
	delete(s.entries, key)
	delete(s.loading, key)
}
func (s *catalogCache) invalidateDetails(m Mode) {
	s.invalidatePersonal(m)
	s.invalidatePrefix("detail:" + string(m) + ":")
	s.invalidatePrefix("browse:" + string(m) + ":")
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

// trim drops rebuildable in-memory catalog entries under memory pressure
// without cancelling or fencing active foreground in-flight requests.
func (s *catalogCache) trim() {
	if s == nil {
		return
	}
	s.publicationBarrier.Lock()
	defer s.publicationBarrier.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disk.DropPreload()
	s.cardIndex.Clear()
	s.windows.Clear()
	s.hgLastPlayed = hgPlayed{}
	s.tvPublishedAt = time.Time{}
	clear(s.entries)
	s.nextExpiry = time.Time{}
	s.stats.Bytes = 0
}

func (s *catalogCache) reset() {
	if s == nil {
		return
	}
	s.publicationBarrier.Lock()
	defer s.publicationBarrier.Unlock()
	s.resetLocked()
}

func (s *catalogCache) clearDisk() error {
	if s == nil {
		return nil
	}
	s.publicationBarrier.Lock()
	defer s.publicationBarrier.Unlock()
	s.resetLocked()
	if s.disk == nil {
		return nil
	}
	return s.disk.Clear()
}

func (s *catalogCache) resetLocked() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disk.DropPreload()
	s.cardIndex.Clear()
	s.windows.Clear()
	s.hgLastPlayed = hgPlayed{}
	s.tvPublishedAt = time.Time{}
	clear(s.entries)
	s.nextExpiry = time.Time{}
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
	if m == ModeFanqie {
		s.invalidatePersonal(ModeHongguo)
	}
	s.publicationBarrier.Lock()
	defer s.publicationBarrier.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disk.DropPreload()
	s.cardIndex.Delete(m)
	s.windows.Delete(m)
	if m == ModeHongguo {
		s.hgLastPlayed = hgPlayed{}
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

const catalogSlots = 96

// Repeated scans can otherwise protect every slot indefinitely. Reserve
// room for a burst of misses (e.g. one multi-site search), by count and
// bytes. Only promotions above the threshold need to inspect other keys.
func (s *catalogCache) touchLocked(key string, e catalogEntry, now time.Time) {
	e.used = now
	if e.reused || e.cost > s.limit*3/5 {
		s.entries[key] = e
		return
	}
	e.reused = true
	s.entries[key] = e
	if len(s.entries) <= catalogSlots*3/5 && s.stats.Bytes <= s.limit*3/5 {
		return
	}
	for {
		count, size, oldest := 0, 0, ""
		for k, other := range s.entries {
			if !other.reused {
				continue
			}
			count++
			size += other.cost
			if k != key && (oldest == "" || other.used.Before(s.entries[oldest].used)) {
				oldest = k
			}
		}
		if oldest == "" || (count <= catalogSlots*3/5 && size <= s.limit*3/5) {
			return
		}
		cold := s.entries[oldest]
		cold.reused = false
		s.entries[oldest] = cold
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
	s.expireLocked(now)
	for s.stats.Bytes+len(b) > s.limit || len(s.entries) >= catalogSlots {
		var oldest string
		for k, e := range s.entries {
			if oldest == "" || (!e.reused && s.entries[oldest].reused) || (e.reused == s.entries[oldest].reused && e.used.Before(s.entries[oldest].used)) {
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
	until := now.Add(ttl)
	if s.nextExpiry.IsZero() || until.Before(s.nextExpiry) {
		s.nextExpiry = until
	}
	s.entries[key] = catalogEntry{mode: mode, page: page, cost: cost, data: b, revision: s.revision, until: until, used: now}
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
	var pub func(context.Context, T, []byte)
	if publish != nil {
		pub = func(_ context.Context, v T, b []byte) { publish(v, b) }
	}
	return catalogLoadModeCtx(ctx, s, mode, key, ttl, force, valid, fetch, accept, pub, pack)
}

func catalogLoadModeCtx[T any](ctx context.Context, s *catalogCache, mode Mode, key string, ttl func() time.Duration, force bool, valid func() bool,
	fetch func() (T, error), accept func(T) bool, publish func(context.Context, T, []byte), pack func(T) *sharedFeed) (T, error) {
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
		s.expireLocked(now)
		if e, ok := s.entries[key]; ok {
			if now.Before(e.until) {
				if !assetcache.IsSpeculative(ctx) {
					s.touchLocked(key, e, now)
				}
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
			if !assetcache.IsSpeculative(ctx) {
				pending.promoted = true
				if pending.promote != nil {
					close(pending.promote)
					pending.promote = nil
				}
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
		speculativeOnly := f.predicted && !f.promoted
		if s.loading[key] != f {
			f.superseded = true
			err = context.Canceled
		} else {
			delete(s.loading, key)
			if shouldSave {
				// Bulk sweeps can exceed the memory LRU. Keep six foreground slots
				// free and publish remaining pages to disk only.
				if speculativeOnly {
					s.expireLocked(s.now())
				}
				if !speculativeOnly || (len(s.entries) < 90 && (s.stats.Bytes+len(encoded))*5 <= s.limit*4) {
					s.putModeLocked(mode, key, encoded, ttl(), page)
				}
			}
		}
		f.data, f.err = encoded, err
		close(f.done)
		s.mu.Unlock()
		if err == nil && shouldSave && publish != nil {
			pubCtx := ctx
			if !speculativeOnly && assetcache.IsSpeculative(ctx) {
				pubCtx = assetcache.Foreground(ctx)
			}
			publish(pubCtx, result, encoded)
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
