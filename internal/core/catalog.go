package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"path/filepath"
	"runtime"
	"sync"
	"time"
	"unicode/utf8"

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
	tvPublished         tvPublication
}
type catalogEntry struct {
	mode        Mode
	page        *sharedFeed
	cost        int
	data        []byte
	revision    uint64
	until, used time.Time
	reused      bool
	promoting   bool
	oversize    bool
	numbers     extraNumbers
}
type catalogStats struct {
	Responses                                                            catalogResponses
	NewTemplates, SharedTemplates, CompactHits, TemplateHits, RepeatHits int64
	Hits, Misses, Joined, Evicted, Bypassed                              int64
	Bytes                                                                int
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
	joined     bool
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

type catalogDigest struct {
	h       hash.Hash
	scratch [512]byte
	sum     [sha256.Size]byte
}

var catalogDigests = sync.Pool{New: func() any { return &catalogDigest{h: sha256.New()} }}

func (d *catalogDigest) finish() string {
	var dst [2 * sha256.Size]byte
	hex.Encode(dst[:], d.h.Sum(d.sum[:0]))
	d.h.Reset()
	catalogDigests.Put(d)
	return string(dst[:])
}

var catalogSeparators = [...]byte{'[', ',', ']'}

func catalogKey(parts ...string) string {
	d := catalogDigests.Get().(*catalogDigest)
	h := d.h
	_, _ = h.Write(catalogSeparators[0:1])
	for i, p := range parts {
		if i > 0 {
			_, _ = h.Write(catalogSeparators[1:2])
		}
		writeJSONStringEscaped(h, &d.scratch, []byte(p))
	}
	_, _ = h.Write(catalogSeparators[2:3])
	return d.finish()
}

// writeJSONStringEscaped writes s as a JSON string literal (matching encoding/json
// HTMLEscape=true rules) into h using one buffer per digest, avoiding string(b)
// heap copies and intermediate encodeState buffers on 10–200 KiB catalog packs.
func writeJSONStringEscaped(h interface{ Write([]byte) (int, error) }, buf *[512]byte, b []byte) {
	const hexDigits = "0123456789abcdef"
	n := 0
	flush := func() {
		if n > 0 {
			_, _ = h.Write(buf[:n])
			n = 0
		}
	}
	putByte := func(c byte) {
		if n == len(buf) {
			flush()
		}
		buf[n] = c
		n++
	}
	putBytes := func(p []byte) {
		// Keep p local so converting short key parts to []byte need not allocate.
		for len(p) > 0 {
			if n == len(buf) {
				flush()
			}
			written := copy(buf[n:], p)
			n += written
			p = p[written:]
		}
	}
	putByte('"')
	start := 0
	for i := 0; i < len(b); {
		c := b[i]
		if c < 0x80 {
			if c >= 0x20 && c != '\\' && c != '"' && c != '<' && c != '>' && c != '&' {
				i++
				continue
			}
			putBytes(b[start:i])
			switch c {
			case '\\', '"':
				putByte('\\')
				putByte(c)
			case '\b':
				putBytes([]byte(`\b`))
			case '\f':
				putBytes([]byte(`\f`))
			case '\n':
				putBytes([]byte(`\n`))
			case '\r':
				putBytes([]byte(`\r`))
			case '\t':
				putBytes([]byte(`\t`))
			default:
				putBytes([]byte{'\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0xF]})
			}
			i++
			start = i
			continue
		}
		// Match encoding/json: escape U+2028 (e2 80 a8), U+2029 (e2 80 a9),
		// and replace invalid UTF-8 bytes with UTF-8 U+FFFD.
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size == 1 {
			putBytes(b[start:i])
			putBytes([]byte("\ufffd"))
			i++
			start = i
			continue
		}
		if r == '\u2028' || r == '\u2029' {
			putBytes(b[start:i])
			putBytes([]byte{'\\', 'u', '2', '0', '2', hexDigits[r&0xF]})
			i += size
			start = i
			continue
		}
		i += size
	}
	putBytes(b[start:])
	putByte('"')
	flush()
}

// catalogKeyBytes computes the exact same SHA-256 hex digest as
// catalogKey(append(prefix, string(tail))...) without allocating a string copy
// of tail or a full JSON-escaped buffer.
func catalogKeyBytes(prefix []string, tail []byte) string {
	d := catalogDigests.Get().(*catalogDigest)
	h := d.h
	_, _ = h.Write(catalogSeparators[0:1])
	for _, p := range prefix {
		writeJSONStringEscaped(h, &d.scratch, []byte(p))
		_, _ = h.Write(catalogSeparators[1:2])
	}
	writeJSONStringEscaped(h, &d.scratch, tail)
	_, _ = h.Write(catalogSeparators[2:3])
	return d.finish()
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
			e.dropPage()
			delete(s.entries, k)
			s.stats.Evicted++
		} else if s.nextExpiry.IsZero() || e.until.Before(s.nextExpiry) {
			s.nextExpiry = e.until
		}
	}
}

func (s *catalogCache) forgetLocked(key string) {
	e := s.entries[key]
	e.dropPage()
	s.stats.Bytes -= e.cost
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
	s.tvPublished = tvPublication{}
	s.clearEntriesLocked()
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
	s.tvPublished = tvPublication{}
	s.clearEntriesLocked()
	clear(s.loading)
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
		s.tvPublished = tvPublication{}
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
	until := now.Add(ttl)
	if s.nextExpiry.IsZero() || until.Before(s.nextExpiry) {
		s.nextExpiry = until
	}
	e := catalogEntry{mode: mode, cost: cost, data: b, revision: s.revision, until: until, used: now}
	s.retainPageLocked(&e, page, false)
	s.entries[key] = e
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
	return catalogLoadWithOrigin(ctx, nil, s, mode, key, ttl, force, valid, fetch, accept, publish, pack)
}

// Keep the callbacks separate from the typed JSON destination. Only the
// latter escapes to the decoder, so each caller can bind callbacks on stack.
type catalogOp struct {
	reset   func()
	fetch   func() error
	accept  func() bool
	publish func(context.Context, []byte)
	pack    func() *sharedFeed
}

func bindCatalog[T any](dst *T, fetch func() (T, error), accept func(T) bool) catalogOp {
	return catalogOp{
		reset:  func() { var zero T; *dst = zero },
		fetch:  func() (err error) { *dst, err = fetch(); return err },
		accept: func() bool { return accept(*dst) },
	}
}

func bindCatalogOutput[T any](dst *T, publish func(context.Context, T, []byte), pack func(T) *sharedFeed) (pub func(context.Context, []byte), page func() *sharedFeed) {
	if publish != nil {
		pub = func(ctx context.Context, b []byte) { publish(ctx, *dst, b) }
	}
	if pack != nil {
		page = func() *sharedFeed { return pack(*dst) }
	}
	return pub, page
}

func catalogLoadWithOrigin[T any](ctx context.Context, origin *catalogOrigin, s *catalogCache, mode Mode, key string, ttl func() time.Duration, force bool, valid func() bool,
	fetch func() (T, error), accept func(T) bool, publish func(context.Context, T, []byte), pack func(T) *sharedFeed) (T, error) {
	var result T
	op := bindCatalog(&result, fetch, accept)
	op.publish, op.pack = bindCatalogOutput(&result, publish, pack)
	err := loadCatalog(ctx, origin, s, mode, key, ttl, force, valid, &result, op)
	return result, err
}

func loadCatalog(ctx context.Context, origin *catalogOrigin, s *catalogCache, mode Mode, key string, ttl func() time.Duration, force bool, valid func() bool, dst any, op catalogOp) (err error) {
	// Cached paths never expose partially decoded or superseded values.
	// Uncached callers use op.fetch directly and retain the adapter's result.
	defer func() {
		if err != nil {
			op.reset()
		}
	}()
	fetch, accept, publish, pack := op.fetch, op.accept, op.publish, op.pack
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !valid() {
			return context.Canceled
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
				foreground := !assetcache.IsSpeculative(ctx)
				promote := foreground && pack != nil && e.page == nil && e.reused && !e.promoting && !e.oversize
				if foreground {
					if e.reused {
						s.stats.RepeatHits++
					}
					e.promoting = e.promoting || promote
					s.touchLocked(key, e, now)
				}
				if e.page != nil {
					s.stats.TemplateHits++
				} else if pack != nil {
					s.stats.CompactHits++
				}
				s.stats.Hits++
				s.mu.Unlock()
				err := e.decode(dst)
				if err == nil && (!valid() || ctx.Err() != nil) {
					err = context.Canceled
				}
				if promote {
					var page *sharedFeed
					if err == nil {
						page = pack()
						if !valid() || ctx.Err() != nil {
							err, page = context.Canceled, nil
						}
					}
					s.finishPromotion(key, e.revision, page)
				}
				if err != nil {
					return err
				}
				if origin != nil {
					*origin = catalogMemory
				}
				return nil
			}
			s.forgetLocked(key)
		}
		if pending := s.loading[key]; pending != nil {
			s.stats.Joined++
			pending.joined = true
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
				return ctx.Err()
			case <-pending.done:
			}
			if pending.superseded || !valid() {
				return context.Canceled
			}
			// An interactive waiter gets its own attempt after a failed speculative fetch.
			retry := pending.predicted && pending.err != nil && !assetcache.IsSpeculative(ctx)
			if retry || errors.Is(pending.err, context.Canceled) || errors.Is(pending.err, context.DeadlineExceeded) {
				continue
			}
			if pending.err != nil {
				return pending.err
			}
			if err := decodeCatalog(pending.data, dst); err != nil {
				return err
			}
			if origin != nil {
				*origin = catalogJoined
			}
			return nil
		}
		f := &catalogFlight{mode: mode, done: make(chan struct{}), predicted: assetcache.IsSpeculative(ctx)}
		f.promote, _ = ctx.Value(promoteCatalogKey{}).(chan struct{})
		s.loading[key] = f
		s.stats.Misses++
		s.mu.Unlock()
		err := fetch()
		if err == nil {
			err = ctx.Err()
		}
		if !valid() {
			err = context.Canceled
		}
		// A live TVBox page is never retained, and its publisher only needs
		// the redacted projection. Encode private rows only for actual waiters.
		liveFeed := err == nil && mode == ModeTVBox && pack != nil && ttl() == 0
		var encoded []byte
		if err == nil && !liveFeed {
			encoded, err = json.Marshal(dst)
		}
		var page *sharedFeed
		shouldSave := err == nil && accept()
		if shouldSave && pack != nil && !liveFeed {
			s.mu.Lock()
			admit := s.loading[key] == f && s.admitsLocked(f, len(encoded), ttl())
			s.mu.Unlock()
			if admit {
				page = pack()
			}
		}
		// Wait for older writes before checking ownership. A forced reload
		// or reset while queued must fence this completion, too.
		if shouldSave && publish != nil {
			end := s.beginPublication(mode)
			defer end()
		}
		if shouldSave && (!valid() || ctx.Err() != nil) {
			err = context.Canceled
			shouldSave = false
		}
		s.mu.Lock()
		// With no joiners the flight is closed in this same critical section.
		// Otherwise a single immutable buffer serves existing and late waiters.
		if liveFeed && err == nil && f.joined && s.loading[key] == f {
			s.mu.Unlock()
			encoded, err = json.Marshal(dst)
			if err == nil && (!valid() || ctx.Err() != nil) {
				err = context.Canceled
			}
			shouldSave = shouldSave && err == nil
			s.mu.Lock()
		}
		speculativeOnly := f.predicted && !f.promoted
		if s.loading[key] != f {
			f.superseded = true
			err = context.Canceled
		} else {
			delete(s.loading, key)
			if shouldSave {
				lifetime := ttl()
				if s.admitsLocked(f, len(encoded), lifetime) {
					s.putModeLocked(mode, key, encoded, lifetime, page)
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
			publish(pubCtx, encoded)
		}
		return err
	}
}

// Preserve 64-bit IDs carried inside untyped card extras.
func decodeCatalog(data []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return decoder.Decode(dst)
}
