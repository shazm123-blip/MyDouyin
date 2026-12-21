// Package assetcache stores immutable, validated public bytes in one local pool.
// Callers own identity, authorization and decoding. A Store exclusively owns its directory.
package assetcache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"douyin/internal/atomicfile"
)

type Policy struct {
	Limit, MaxEntry int64
	Fresh, Retain   time.Duration
	// Flat keeps objects directly under dir/[p-]<key> instead of 256-way
	// hex buckets dir/<key[:2]>/[p-]<key>, while still using persistent
	// indexing, O(1) LRU eviction, and off-lock I/O.
	Flat bool
}

type preloadKey struct{}
type promotionKey struct{}

// Promotion is closed when a foreground reader needs a queued speculative
// fetch. A nil signal leaves independent background slots unchanged.
func Promotion(ctx context.Context) <-chan struct{} {
	ch, _ := ctx.Value(promotionKey{}).(chan struct{})
	return ch
}

// Speculative reads do not promote unused objects, even after a process restart.
func Speculative(ctx context.Context) context.Context {
	return context.WithValue(ctx, preloadKey{}, true)
}

// Foreground clears any inherited Speculative marker when an interactive caller
// adopts an in-flight background request.
func Foreground(ctx context.Context) context.Context {
	return context.WithValue(ctx, preloadKey{}, false)
}

func IsSpeculative(ctx context.Context) bool { return ctx.Value(preloadKey{}) == true }

type Stats struct {
	// Store-lifetime cohort. Count a committed speculative object once, then
	// its first actual foreground read. Older on-disk objects are excluded.
	PrefetchWrites, PrefetchConsumed, AdmissionSkips                     int64
	WrittenBytes                                                         int64 // successful file payloads including the checksum, excluding filesystem metadata
	Unused, Promoted, Skipped                                            int64
	Preloaded, WarmHits                                                  int64
	Hits, Stale, Misses, Joined, Fetches, Writes, Evictions, WriteErrors int64
	Used, Limit                                                          int64
}

type entryNode struct {
	digest     [32]byte
	size       int64
	saved      int64 // UnixNano
	used       int64 // UnixNano
	touchSent  int64 // last persisted used UnixNano
	seq        uint64
	unused     bool
	unconsumed bool // not persisted, tracks this process only
	hot        bool
	flat       bool
	busy       bool
	lastBlock  uint16 // 1..4096 bytes, zero until an older index entry is read
	reading    *diskRead

	lruPrev, lruNext     *entryNode
	savedPrev, savedNext *entryNode
}

type lruList struct {
	head, tail *entryNode
}

func (l *lruList) pushFront(n *entryNode) {
	n.lruPrev = nil
	n.lruNext = l.head
	if l.head != nil {
		l.head.lruPrev = n
	} else {
		l.tail = n
	}
	l.head = n
}

func (l *lruList) pushBack(n *entryNode) {
	n.lruNext = nil
	n.lruPrev = l.tail
	if l.tail != nil {
		l.tail.lruNext = n
	} else {
		l.head = n
	}
	l.tail = n
}

func (l *lruList) remove(n *entryNode) {
	if n.lruPrev != nil {
		n.lruPrev.lruNext = n.lruNext
	} else if l.head == n {
		l.head = n.lruNext
	}
	if n.lruNext != nil {
		n.lruNext.lruPrev = n.lruPrev
	} else if l.tail == n {
		l.tail = n.lruPrev
	}
	n.lruPrev, n.lruNext = nil, nil
}

func (l *lruList) moveToFront(n *entryNode) {
	if l.head == n {
		return
	}
	l.remove(n)
	l.pushFront(n)
}

type savedList struct {
	head, tail *entryNode
}

func (l *savedList) pushBack(n *entryNode) {
	n.savedNext = nil
	n.savedPrev = l.tail
	if l.tail != nil {
		l.tail.savedNext = n
	} else {
		l.head = n
	}
	l.tail = n
}

// insertOrdered keeps savedList descending (head = newest saved, tail = oldest saved).
// Common case (monotonic clock) is O(1) at head.
func (l *savedList) insertOrdered(n *entryNode) {
	if l.head == nil || n.saved >= l.head.saved {
		n.savedPrev = nil
		n.savedNext = l.head
		if l.head != nil {
			l.head.savedPrev = n
		} else {
			l.tail = n
		}
		l.head = n
		return
	}
	cur := l.head.savedNext
	for cur != nil && n.saved < cur.saved {
		cur = cur.savedNext
	}
	if cur == nil {
		l.pushBack(n)
		return
	}
	prev := cur.savedPrev
	n.savedPrev = prev
	n.savedNext = cur
	if prev != nil {
		prev.savedNext = n
	} else {
		l.head = n
	}
	cur.savedPrev = n
}

func (l *savedList) remove(n *entryNode) {
	if n.savedPrev != nil {
		n.savedPrev.savedNext = n.savedNext
	} else if l.head == n {
		l.head = n.savedNext
	}
	if n.savedNext != nil {
		n.savedNext.savedPrev = n.savedPrev
	} else if l.tail == n {
		l.tail = n.savedPrev
	}
	n.savedPrev, n.savedNext = nil, nil
}

type evictTarget struct {
	digest [32]byte
	path   string
	seq    uint64
}

type flight struct {
	// Only speculative flights need promotion. The first waiting foreground
	// reader supplies the single fallback, shared by all readers.
	promote chan struct{}
	retry   Fetch
	visible int
	unused  bool
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	data    []byte
	err     error
}

type Store struct {
	dir    string
	policy Policy
	now    func() time.Time

	// Lock ordering: bucketMu[b] -> mu (never reverse, never hold two buckets).
	// initMu serializes one-time index loading outside mu.
	// persistMu serializes disk writes to .index/snap and .index/wal outside mu.
	// Clear exclusively owns the filesystem, including unindexed objects.
	// Never hold this across a network fetch or while waiting for consumers.
	files         sync.RWMutex
	marked        atomic.Bool
	createdMarker atomic.Bool
	closeOnce     sync.Once
	bucketMu      [256]sync.RWMutex
	initMu        sync.Mutex
	persistMu     sync.Mutex

	rootReady   atomic.Bool
	bucketReady [256]atomic.Bool

	mu                sync.Mutex
	index             map[[32]byte]*entryNode
	unusedLRU         lruList
	usedLRU           lruList
	hotLRU            lruList
	hotBytes          int64
	reserved          int64
	savedList         savedList
	deletedBeforeInit map[[32]byte]struct{}
	indexed           bool
	stats             Stats
	pending           map[[32]byte]*flight
	warm              map[[32]byte][]byte
	generation        uint64
	clearEpoch        uint64
	nextSeq           uint64
	closed            bool

	walPending    []walOp
	walOps        int
	snapGen       uint32
	needCompact   bool
	hasSnapshot   bool
	snapChecked   bool
	closing       chan struct{}
	flushWake     chan struct{}
	indexDirty    bool
	indexFlushing bool
	indexWg       sync.WaitGroup

	// Protected by persistMu: avoids re-verifying the WAL header on every append.
	walVerified    bool
	walVerifiedGen uint32

	wg sync.WaitGroup
}

func New(dir string, policy Policy) *Store {
	return &Store{
		dir:       dir,
		policy:    policy,
		now:       time.Now,
		closing:   make(chan struct{}),
		flushWake: make(chan struct{}, 1),
		stats:     Stats{Limit: policy.Limit},
		pending:   make(map[[32]byte]*flight),
	}
}

// CanPrefetch estimates admission before a receipt-only fetch. A zero
// payload uses the latest unused object's charge, capped to avoid a large
// outlier stalling the queue. Commit always checks the actual byte count.
func (s *Store) CanPrefetch(key string, payload int) bool {
	digest, ok := parseKey(key)
	if !ok {
		return false
	}
	s.files.RLock()
	defer s.files.RUnlock()
	s.ensureSnapshotIndex()
	s.pruneExpired()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	if s.pending[digest] != nil {
		return true
	}
	prior := s.index[digest]
	size := charge(int64(payload) + sha256.Size)
	if payload == 0 {
		if prior != nil {
			size = prior.size
		} else if recent := s.unusedLRU.head; recent != nil {
			size = min(recent.size, 64<<10)
		}
	}
	allowed := s.fitsPrefetchLocked(prior, size)
	// The positive-size recheck only classifies the receipt after a write.
	if !allowed && payload == 0 {
		s.stats.AdmissionSkips++
	}
	return allowed
}

func (s *Store) fitsPrefetchLocked(prior *entryNode, size int64) bool {
	if s.stats.Used+s.reserved+size > s.policy.Limit*9/10 {
		return false
	}
	unused := s.stats.Unused + size
	if prior != nil {
		if !prior.unused {
			return true
		}
		unused -= prior.size
	}
	return unused <= s.policy.Limit*15/100
}

// Reserve at least one filesystem block per item, including the checksum.
const blockBytes = 4096

func charge(n int64) int64 { return (n + blockBytes - 1) &^ (blockBytes - 1) }

// Keep the exact size of verified files in the node's alignment padding.
// The persistent index still stores the original block-rounded charge.
func lastBlockBytes(n int64) uint16 { return uint16((n-1)%blockBytes + 1) }

func checksum(key string, data []byte) []byte {
	h := sha256.New()
	h.Write([]byte(key))
	h.Write(data)
	return h.Sum(nil)
}

func checksumInto(dst []byte, key string, data []byte) {
	h := sha256.New()
	h.Write([]byte(key))
	h.Write(data)
	h.Sum(dst[:0])
}

func writeTempNoSync(dir string, sum, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, ".asset-*.tmp")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	// CreateTemp already creates private (0600) files. Write the prefix
	// separately to avoid copying the whole payload into a second buffer.
	if _, err = f.Write(sum); err == nil {
		_, err = f.Write(data)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

// ensureSnapshotIndex loads an existing persistent .index/snap (+ WAL) on cold
// start without falling back to a full directory scan.
func (s *Store) ensureSnapshotIndex() bool {
	s.mu.Lock()
	if s.indexed {
		s.mu.Unlock()
		return true
	}
	if s.snapChecked || s.closed || s.dir == "" || s.policy.Limit <= 0 {
		s.mu.Unlock()
		return false
	}
	s.mu.Unlock()

	s.initMu.Lock()
	defer s.initMu.Unlock()

	s.mu.Lock()
	if s.indexed {
		s.mu.Unlock()
		return true
	}
	if s.snapChecked || s.closed || s.dir == "" || s.policy.Limit <= 0 {
		s.mu.Unlock()
		return false
	}
	s.mu.Unlock()

	records, loadedGen, replayed, truncatedWAL, ok := s.loadPersistentIndex()
	if !ok {
		s.mu.Lock()
		s.snapChecked = true
		s.mu.Unlock()
		return false
	}
	s.applyLoadedIndex(records, loadedGen, replayed, truncatedWAL, false)
	return true
}

func (s *Store) applyLoadedIndex(records []indexRecord, loadedGen uint32, replayed int, truncatedWAL, fromScan bool) bool {
	s.mu.Lock()
	if s.indexed {
		s.mu.Unlock()
		return true
	}
	if s.closed {
		s.mu.Unlock()
		return false
	}
	if fromScan {
		s.snapGen++
	} else {
		s.snapGen = loadedGen
		s.hasSnapshot = true
		s.walOps = replayed
	}
	priorIndex := s.index
	deleted := s.deletedBeforeInit
	s.deletedBeforeInit = nil

	index := make(map[[32]byte]*entryNode, len(records)+len(priorIndex))
	var total, unused int64
	for _, rec := range records {
		if _, removed := deleted[rec.digest]; removed {
			continue
		}
		var n *entryNode
		if prev, has := priorIndex[rec.digest]; has {
			// Preserve the existing node pointer, seq, and any active diskRead
			// so concurrent readers and eviction checks stay consistent.
			n = prev
			if rec.used > n.used {
				n.used = rec.used
			}
			if rec.used > n.touchSent {
				n.touchSent = rec.used
			}
			n.hot = n.hot || rec.hot
		} else {
			s.nextSeq++
			n = &entryNode{
				digest:    rec.digest,
				size:      rec.size,
				saved:     rec.saved,
				used:      rec.used,
				touchSent: rec.used,
				seq:       s.nextSeq,
				unused:    rec.unused,
				hot:       rec.hot,
				flat:      rec.flat,
			}
		}
		index[rec.digest] = n
		total += n.size
		if n.unused {
			unused += n.size
		}
	}
	reconcile := false
	for d, prev := range priorIndex {
		if _, exists := index[d]; exists {
			continue
		}
		s.nextSeq++
		reconcile = true
		prev.seq = s.nextSeq
		index[d] = prev
		total += prev.size
		if prev.unused {
			unused += prev.size
		}
	}

	s.index = index
	s.indexed = true
	s.snapChecked = true
	s.stats.Used = total
	s.stats.Unused = unused
	s.buildListsLocked()

	victims := s.trimUnusedLocked()
	if s.stats.Used > s.policy.Limit {
		victims = append(victims, s.trimLocked(nil, 0)...)
	}
	if (fromScan && (len(s.index) > 0 || s.marked.Load())) || truncatedWAL || replayed >= max(walCompactMinOps, len(index)/2) || reconcile {
		s.scheduleCompactLocked()
	} else if len(s.walPending) > 0 {
		s.startIndexFlushLocked()
	}
	s.mu.Unlock()

	if len(victims) > 0 {
		s.deleteVictims(victims)
	}
	return true
}

// ensureIndexed loads the persistent index (or falls back to a disk scan on
// first upgrade or corruption) without holding s.mu during disk I/O.
func (s *Store) ensureIndexed() bool {
	s.mu.Lock()
	if s.indexed {
		s.mu.Unlock()
		return true
	}
	if s.dir == "" || s.policy.Limit <= 0 {
		s.mu.Unlock()
		return false
	}
	s.mu.Unlock()

	s.initMu.Lock()
	defer s.initMu.Unlock()

	s.mu.Lock()
	if s.indexed {
		s.mu.Unlock()
		return true
	}
	if s.dir == "" || s.policy.Limit <= 0 {
		s.mu.Unlock()
		return false
	}
	s.mu.Unlock()

	records, loadedGen, replayed, truncatedWAL, ok := s.loadPersistentIndex()
	fromScan := false
	if !ok {
		records, ok = s.scanDisk()
		if !ok {
			return false
		}
		fromScan = true
	}
	return s.applyLoadedIndex(records, loadedGen, replayed, truncatedWAL, fromScan)
}

func (s *Store) insertNodeLocked(n *entryNode) {
	if s.index == nil {
		s.index = make(map[[32]byte]*entryNode)
	}
	s.index[n.digest] = n
	if n.unused {
		s.unusedLRU.pushFront(n)
		s.stats.Unused += n.size
	} else {
		s.usedLRU.pushFront(n)
	}
	s.savedList.insertOrdered(n)
	s.stats.Used += n.size
}

// Keep the most recently reused 60% by bytes protected from sequential
// scans. Demotion is lazy and requires no separate index write.
func (s *Store) balanceHotLocked(now int64) {
	for n := s.hotLRU.tail; n != nil; n = s.hotLRU.tail {
		if s.hotBytes <= s.policy.Limit*3/5 && now-n.used < int64(7*24*time.Hour) {
			break
		}
		s.hotLRU.remove(n)
		s.hotBytes -= n.size
		n.hot = false
		s.usedLRU.pushFront(n)
	}
}

func (s *Store) unlinkUsedLocked(n *entryNode) {
	if n.hot {
		s.hotLRU.remove(n)
		s.hotBytes -= n.size
	} else {
		s.usedLRU.remove(n)
	}
}

func (s *Store) touchNodeLocked(n *entryNode, nowNano int64) {
	if nowNano > n.used {
		n.used = nowNano
	}
	if n.unused {
		s.unusedLRU.moveToFront(n)
	} else if n.hot {
		s.hotLRU.moveToFront(n)
	} else if n.used-n.touchSent >= touchPersistInterval && n.size <= s.policy.Limit*3/5 {
		// Group redraws and repeated reads in the same touch interval.
		s.usedLRU.remove(n)
		n.hot = true
		s.hotLRU.pushFront(n)
		s.hotBytes += n.size
		s.balanceHotLocked(nowNano)
	} else {
		s.usedLRU.moveToFront(n)
	}
	if n.used-n.touchSent >= touchPersistInterval {
		n.touchSent = n.used
		s.enqueueWALLocked(walOp{
			op:     walOpTouch,
			hot:    n.hot,
			unused: n.unused,
			flat:   n.flat,
			digest: n.digest,
			used:   n.used,
		})
	}
}

func (s *Store) detachLocked(n *entryNode) evictTarget {
	target := evictTarget{digest: n.digest, path: s.nodePath(n), seq: n.seq}
	if n.unused {
		s.unusedLRU.remove(n)
		s.stats.Unused -= n.size
	} else {
		s.unlinkUsedLocked(n)
	}
	s.savedList.remove(n)
	s.stats.Used -= n.size
	delete(s.warm, n.digest)
	delete(s.index, n.digest)
	s.stats.Evictions++
	if !s.indexed {
		if s.deletedBeforeInit == nil {
			s.deletedBeforeInit = make(map[[32]byte]struct{})
		}
		s.deletedBeforeInit[n.digest] = struct{}{}
	}
	s.enqueueWALLocked(walOp{op: walOpDelete, digest: n.digest})
	return target
}

// Reclaim hard-expired files even below quota. Bound work per operation,
// use the saved-time tail, and never scan or wake a timer on idle devices.
// Caller holds files.RLock, but no bucket or index locks.
func (s *Store) pruneExpired() {
	s.mu.Lock()
	var victims []evictTarget
	if s.indexed && !s.closed && s.savedList.tail != nil {
		now := s.now().UnixNano()
		for n := s.savedList.tail; n != nil && len(victims) < 16; {
			if now-n.saved < int64(s.policy.Retain) {
				break
			}
			prev := n.savedPrev
			if !n.busy && n.reading == nil {
				victims = append(victims, s.detachLocked(n))
			}
			n = prev
		}
	}
	s.mu.Unlock()
	s.deleteVictims(victims)
}

func (s *Store) trimUnusedLocked() []evictTarget {
	limit := s.policy.Limit * 15 / 100
	if s.stats.Unused <= limit {
		return nil
	}
	var victims []evictTarget
	for v := s.unusedLRU.tail; v != nil && s.stats.Unused > limit; {
		prev := v.lruPrev
		if !v.busy && v.reading == nil {
			victims = append(victims, s.detachLocked(v))
		}
		v = prev
	}
	return victims
}

// Protect the previous generation until the atomic replacement succeeds.
// The old file and all temporary bytes must fit simultaneously.
// Expired first, then unused predictions, ordinary entries and finally hot entries.
func (s *Store) trimLocked(keep [][32]byte, extra int64) []evictTarget {
	if s.stats.Used+s.reserved+extra <= s.policy.Limit*9/10 {
		return nil
	}
	target := s.policy.Limit * 3 / 4
	nowNano := s.now().UnixNano()
	retainNano := int64(s.policy.Retain)
	var victims []evictTarget

	// Protect the previous generation and the packs needed by the new
	// page. Walk each list once even if protected keys occupy its tail.
	protected := make(map[[32]byte]bool, len(keep))
	for _, d := range keep {
		protected[d] = true
	}
	for v := s.savedList.tail; v != nil && s.stats.Used+s.reserved+extra > target; {
		if nowNano-v.saved < retainNano {
			break
		}
		prev := v.savedPrev
		if !protected[v.digest] && !v.busy && v.reading == nil {
			victims = append(victims, s.detachLocked(v))
		}
		v = prev
	}
	s.balanceHotLocked(nowNano)
	for _, list := range []*lruList{&s.unusedLRU, &s.usedLRU, &s.hotLRU} {
		for v := list.tail; v != nil && s.stats.Used+s.reserved+extra > target; {
			prev := v.lruPrev
			if !protected[v.digest] && !v.busy && v.reading == nil {
				victims = append(victims, s.detachLocked(v))
			}
			v = prev
		}
	}
	return victims
}

// deleteVictims unlinks detached victim files outside s.mu, acquiring one
// bucket lock at a time and re-checking that the key was not re-created at
// the same path in the meantime.
func (s *Store) deleteVictims(victims []evictTarget) {
	for _, v := range victims {
		b := v.digest[0]
		s.bucketMu[b].Lock()
		s.mu.Lock()
		cur := s.index[v.digest]
		canRemove := cur == nil || cur.seq == v.seq || s.nodePath(cur) != v.path
		s.mu.Unlock()
		if canRemove {
			_ = os.Remove(v.path)
		}
		s.bucketMu[b].Unlock()
	}
}

func (s *Store) removeExpiredOrCorrupt(digest [32]byte, expectedSeq uint64, expectedModNano int64, fallbackPath string) {
	b := digest[0]
	s.bucketMu[b].Lock()
	var fallbackMatches bool
	if expectedSeq == 0 && fallbackPath != "" {
		// Perform Lstat outside s.mu; bucketMu[b] already serializes all path
		// mutations for keys in this bucket.
		if fi, err := os.Lstat(fallbackPath); err == nil && fi.ModTime().UnixNano() == expectedModNano {
			fallbackMatches = true
		}
	}
	s.mu.Lock()
	var removePath string
	if cur := s.index[digest]; cur != nil {
		if expectedSeq != 0 {
			if cur.seq == expectedSeq {
				target := s.detachLocked(cur)
				removePath = target.path
			}
		} else if fallbackMatches && cur.saved == expectedModNano && s.nodePath(cur) == fallbackPath {
			target := s.detachLocked(cur)
			removePath = target.path
		}
	} else if fallbackMatches {
		removePath = fallbackPath
		if !s.indexed {
			if s.deletedBeforeInit == nil {
				s.deletedBeforeInit = make(map[[32]byte]struct{})
			}
			s.deletedBeforeInit[digest] = struct{}{}
		}
		s.stats.Evictions++
		s.enqueueWALLocked(walOp{op: walOpDelete, digest: digest})
	}
	s.mu.Unlock()
	if removePath != "" {
		_ = os.Remove(removePath)
	}
	s.bucketMu[b].Unlock()
}

// promote moves an unused speculative entry to the foreground pool via atomic
// rename (and migrates legacy flat files into their bucket when !policy.Flat).
func (s *Store) promote(key string, digest [32]byte) {
	// The rename changes the path recorded by the last snapshot even if
	// this process never asks for a complete index.
	if err := s.markMutation(); err != nil {
		s.mu.Lock()
		s.stats.WriteErrors++
		s.mu.Unlock()
		return
	}
	targetFlat := s.policy.Flat
	if !targetFlat {
		_ = s.ensureBucketDir(digest[0])
	}
	b := digest[0]
	s.bucketMu[b].Lock()
	s.mu.Lock()
	n := s.index[digest]
	if n == nil || !n.unused || n.busy || s.closed {
		s.mu.Unlock()
		s.bucketMu[b].Unlock()
		return
	}
	n.busy = true
	oldPath := s.nodePath(n)
	newPath := s.pathFor(key, digest, false, targetFlat)
	s.mu.Unlock()

	renameErr := atomicfile.Rename(oldPath, newPath)
	if renameErr != nil && os.IsNotExist(renameErr) && !targetFlat {
		// Handle OS low-storage eviction of an empty bucket subdirectory.
		s.bucketReady[b].Store(false)
		if s.ensureBucketDir(b) == nil {
			renameErr = atomicfile.Rename(oldPath, newPath)
		}
	}

	s.mu.Lock()
	n.busy = false
	if renameErr == nil && !s.closed && s.index[digest] == n && n.unused {
		s.unusedLRU.remove(n)
		n.unused = false
		n.flat = targetFlat
		s.usedLRU.pushFront(n)
		s.stats.Unused -= n.size
		s.stats.Promoted++
		s.enqueueWALLocked(walOp{
			op:     walOpPromote,
			unused: false,
			flat:   targetFlat,
			digest: digest,
			used:   n.used,
		})
	}
	s.mu.Unlock()
	s.bucketMu[b].Unlock()
}

// Promote moves key from the speculative unused pool to the foreground used
// pool if it is currently indexed as unused, without reading its payload or
// counting an extra hit.
func (s *Store) Promote(key string) {
	digest, ok := parseKey(key)
	if !ok {
		return
	}
	s.files.RLock()
	defer s.files.RUnlock()
	s.mu.Lock()
	n := s.index[digest]
	need := !s.closed && n != nil && n.unused && !n.busy
	s.mu.Unlock()
	if need {
		s.promote(key, digest)
	}
}

type probeCandidate struct {
	path   string
	unused bool
	flat   bool
}

func (s *Store) probeCandidates(key string, digest [32]byte) []probeCandidate {
	if s.policy.Flat {
		return []probeCandidate{
			{s.pathFor(key, digest, false, true), false, true},
			{s.pathFor(key, digest, true, true), true, true},
		}
	}
	return []probeCandidate{
		{s.pathFor(key, digest, false, false), false, false},
		{s.pathFor(key, digest, true, false), true, false},
		{s.pathFor(key, digest, false, true), false, true},
		{s.pathFor(key, digest, true, true), true, true},
	}
}

func (s *Store) verifyPayload(key string, raw []byte) ([]byte, bool) {
	if len(raw) <= sha256.Size || int64(len(raw)) > s.policy.MaxEntry+sha256.Size {
		return nil, false
	}
	var sum [sha256.Size]byte
	checksumInto(sum[:], key, raw[sha256.Size:])
	if !bytes.Equal(raw[:sha256.Size], sum[:]) {
		return nil, false
	}
	return raw[sha256.Size:], true
}

// Only overlapping readers share a buffer. Do not retain another copy
// of every decoded image or page in the Go heap.
type diskRead struct {
	done    sync.WaitGroup
	data    []byte
	invalid bool
}

// Bound the allocation even if a file was replaced outside the pool. A
// transient open/read failure should not evict an otherwise valid object.
func (s *Store) readFile(key, path string, info os.FileInfo) ([]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, os.IsNotExist(err)
	}
	defer f.Close()
	if info == nil {
		info, err = f.Stat()
		if err != nil {
			return nil, false
		}
	}
	if !info.Mode().IsRegular() || info.Size() <= sha256.Size || info.Size() > s.policy.MaxEntry+sha256.Size {
		return nil, true
	}
	raw := make([]byte, int(info.Size()))
	if _, err := io.ReadFull(f, raw); err != nil {
		return nil, false
	}
	payload, ok := s.verifyPayload(key, raw)
	return payload, !ok
}

type preloadRequest struct {
	generation uint64
	budget     int
	pointer    bool
}

// Publish while the read still owns its bucket. A concurrent replacement
// must never acquire an old warm buffer after invalidating the previous one.
func (s *Store) warmLocked(req *preloadRequest, digest [32]byte, data []byte) {
	if req == nil || req.pointer || s.closed || s.generation != req.generation ||
		s.warm[digest] != nil || len(data) > req.budget || !s.validLocked(s.index[digest], s.policy.Fresh) {
		return
	}
	if s.warm == nil {
		s.warm = make(map[[32]byte][]byte)
	}
	s.warm[digest] = data
	req.budget -= len(data)
	s.stats.Preloaded++
}

func (s *Store) read(key string, digest [32]byte, speculative bool, preload *preloadRequest) (data []byte, stale bool, source *entryNode) {
	consumeWarm := preload == nil
	s.files.RLock()
	defer s.files.RUnlock()
	if s.dir == "" {
		return nil, false, nil
	}
	b := digest[0]
	s.bucketMu[b].RLock()
	s.mu.Lock()
	if s.closed || s.policy.Limit <= 0 || (preload != nil && s.generation != preload.generation) {
		s.mu.Unlock()
		s.bucketMu[b].RUnlock()
		return nil, false, nil
	}
	limit := s.policy.Limit
	n := s.index[digest]
	if n != nil {
		nowNano := s.now().UnixNano()
		age := time.Duration(nowNano - n.saved)
		if age < 0 || age >= s.policy.Retain {
			seq := n.seq
			s.mu.Unlock()
			s.bucketMu[b].RUnlock()
			s.removeExpiredOrCorrupt(digest, seq, 0, "")
			return nil, false, nil
		}
		if preload != nil && (age >= s.policy.Fresh || n.size > charge(int64(preload.budget)+sha256.Size)) {
			s.mu.Unlock()
			s.bucketMu[b].RUnlock()
			return nil, false, nil
		}
		if warm := s.warm[digest]; warm != nil {
			if consumeWarm {
				if !speculative {
					delete(s.warm, digest)
				}
				if !speculative && preload == nil {
					s.touchNodeLocked(n, nowNano)
				}
				s.stats.WarmHits++
			}
			needPromote := !speculative && n.unused
			s.mu.Unlock()
			s.bucketMu[b].RUnlock()
			if needPromote {
				s.promote(key, digest)
			}
			return warm, age >= s.policy.Fresh, n
		}
		r := n.reading
		if r == nil {
			r = &diskRead{}
			r.done.Add(1)
			n.reading = r
			unused, flat := n.unused, n.flat
			s.mu.Unlock()
			r.data, r.invalid = s.readFile(key, s.pathFor(key, digest, unused, flat), nil)
			s.mu.Lock()
			if r.data != nil && n.lastBlock == 0 {
				n.lastBlock = lastBlockBytes(int64(len(r.data)) + sha256.Size)
			}
			n.reading = nil
			r.done.Done()
		} else {
			s.mu.Unlock()
			r.done.Wait()
			s.mu.Lock()
		}
		needPromote := false
		if r.data != nil {
			nowNano = s.now().UnixNano()
			stale = time.Duration(nowNano-n.saved) >= s.policy.Fresh
			if !s.closed && s.index[digest] == n {
				if !speculative && preload == nil {
					s.touchNodeLocked(n, nowNano)
				}
				s.warmLocked(preload, digest, r.data)
				needPromote = !speculative && n.unused
			}
		}
		seq := n.seq
		s.mu.Unlock()
		s.bucketMu[b].RUnlock()
		if r.invalid {
			s.removeExpiredOrCorrupt(digest, seq, 0, "")
		} else if needPromote {
			s.promote(key, digest)
		}
		return r.data, stale, n
	}

	if s.indexed {
		s.mu.Unlock()
		s.bucketMu[b].RUnlock()
		return nil, false, nil
	}
	s.mu.Unlock()

	// Cold-start single-key probe: never scan the directory or set s.indexed.
	var found probeCandidate
	var fi os.FileInfo
	for _, cand := range s.probeCandidates(key, digest) {
		info, err := os.Lstat(cand.path)
		if err == nil {
			found = cand
			fi = info
			break
		}
	}
	if fi == nil || !fi.Mode().IsRegular() || fi.Size() > s.policy.MaxEntry+sha256.Size || charge(fi.Size()) > limit {
		s.bucketMu[b].RUnlock()
		return nil, false, nil
	}

	nowNano := s.now().UnixNano()
	savedNano := fi.ModTime().UnixNano()
	age := time.Duration(nowNano - savedNano)
	if age < 0 || age >= s.policy.Retain {
		s.bucketMu[b].RUnlock()
		s.removeExpiredOrCorrupt(digest, 0, savedNano, found.path)
		return nil, false, nil
	}
	if preload != nil && (age >= s.policy.Fresh || fi.Size()-sha256.Size > int64(preload.budget)) {
		s.bucketMu[b].RUnlock()
		return nil, false, nil
	}
	payload, invalid := s.readFile(key, found.path, fi)
	if payload == nil {
		s.bucketMu[b].RUnlock()
		if invalid {
			s.removeExpiredOrCorrupt(digest, 0, savedNano, found.path)
		}
		return nil, false, nil
	}

	s.mu.Lock()
	var needPromote bool
	if !s.closed {
		if cur := s.index[digest]; cur == nil {
			// If ensureIndexed finished concurrently and evicted this key,
			// do not resurrect it into s.index or block deleteVictims.
			if !s.indexed {
				s.nextSeq++
				n := &entryNode{
					digest:    digest,
					size:      charge(fi.Size()),
					lastBlock: lastBlockBytes(fi.Size()),
					saved:     savedNano,
					used:      savedNano,
					touchSent: savedNano,
					seq:       s.nextSeq,
					unused:    found.unused,
					flat:      found.flat,
				}
				s.insertNodeLocked(n)
				if !speculative && preload == nil {
					s.touchNodeLocked(n, nowNano)
				}
				needPromote = consumeWarm && !speculative && n.unused
				s.warmLocked(preload, digest, payload)
			}
		} else {
			if !speculative && preload == nil {
				s.touchNodeLocked(cur, nowNano)
			}
			needPromote = consumeWarm && !speculative && cur.unused
			s.warmLocked(preload, digest, payload)
		}
	}
	s.mu.Unlock()
	s.bucketMu[b].RUnlock()

	if needPromote {
		s.promote(key, digest)
	}
	return payload, age >= s.policy.Fresh, nil
}

// writeObject performs checksum computation and temporary file I/O off-lock,
// then commits atomically under bucketMu[b] -> mu.
// If expectedFlight != nil, commit succeeds only while s.pending[digest] == expectedFlight
// and resolves the flight before releasing the wait barrier.
func (s *Store) writeObject(
	ctx context.Context,
	key string,
	digest [32]byte,
	data []byte,
	speculative bool,
	deps [][32]byte,
	hasDeps bool,
	expectedFlight *flight,
) (written bool, fenced bool) {
	s.files.RLock()
	defer s.files.RUnlock()
	if ctx.Err() != nil || len(data) == 0 || int64(len(data)) > s.policy.MaxEntry {
		return false, false
	}
	size := charge(int64(len(data)) + sha256.Size)
	if size > s.Limit() {
		return false, false
	}
	if !s.ensureIndexed() {
		return false, false
	}

	s.pruneExpired()

	// Fast pre-check before touching disk so skipped speculative writes or
	// fenced flights avoid temporary file I/O.
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false, expectedFlight != nil
	}
	if expectedFlight != nil {
		if s.pending[digest] != expectedFlight {
			s.mu.Unlock()
			return false, true
		}
		speculative = expectedFlight.unused
	}
	for _, dep := range deps {
		if !s.validLocked(s.index[dep], s.policy.Retain) {
			s.mu.Unlock()
			return false, false
		}
	}
	if speculative && !s.fitsPrefetchLocked(s.index[digest], size) {
		s.stats.Skipped++
		s.mu.Unlock()
		return false, false
	}
	s.mu.Unlock()

	if ctx.Err() != nil {
		return false, false
	}
	if err := s.markMutation(); err != nil {
		s.mu.Lock()
		s.stats.WriteErrors++
		s.mu.Unlock()
		return false, false
	}

	// Off-lock checksum and temporary file creation (no per-file fsync).
	var sum [sha256.Size]byte
	checksumInto(sum[:], key, data)

	targetFlat := s.policy.Flat
	var targetDir string
	if targetFlat {
		if err := s.ensureRootDir(); err != nil {
			s.mu.Lock()
			s.stats.WriteErrors++
			s.mu.Unlock()
			return false, false
		}
		targetDir = s.dir
	} else {
		if err := s.ensureBucketDir(digest[0]); err != nil {
			s.mu.Lock()
			s.stats.WriteErrors++
			s.mu.Unlock()
			return false, false
		}
		targetDir = s.bucketDir(digest[0])
	}
	tmp, err := writeTempNoSync(targetDir, sum[:], data)
	if err != nil && os.IsNotExist(err) {
		// Self-heal if the OS purged cache subdirectories under storage pressure.
		if targetFlat {
			s.rootReady.Store(false)
			if s.ensureRootDir() == nil {
				tmp, err = writeTempNoSync(targetDir, sum[:], data)
			}
		} else {
			s.bucketReady[digest[0]].Store(false)
			if s.ensureBucketDir(digest[0]) == nil {
				tmp, err = writeTempNoSync(targetDir, sum[:], data)
			}
		}
	}
	if err != nil {
		s.mu.Lock()
		s.stats.WriteErrors++
		s.mu.Unlock()
		return false, false
	}

	b := digest[0]
	var victims []evictTarget
	var oldPath string

	s.bucketMu[b].Lock()
	s.mu.Lock()
	if s.closed || ctx.Err() != nil {
		s.mu.Unlock()
		s.bucketMu[b].Unlock()
		_ = os.Remove(tmp)
		return false, expectedFlight != nil
	}
	if expectedFlight != nil {
		if s.pending[digest] != expectedFlight {
			s.mu.Unlock()
			s.bucketMu[b].Unlock()
			_ = os.Remove(tmp)
			return false, true
		}
		speculative = expectedFlight.unused
	}

	prior := s.index[digest]
	var priorSize int64
	if prior != nil {
		priorSize = prior.size
		if priorSize+size > s.policy.Limit {
			// Atomic replacement requires both the old and new files to fit
			// simultaneously; fail before evicting unrelated entries.
			s.mu.Unlock()
			s.bucketMu[b].Unlock()
			_ = os.Remove(tmp)
			return false, false
		}
	}
	unused := speculative && (prior == nil || prior.unused)
	if speculative && !s.fitsPrefetchLocked(prior, size) {
		s.stats.Skipped++
		s.mu.Unlock()
		s.bucketMu[b].Unlock()
		_ = os.Remove(tmp)
		return false, false
	}
	if !speculative && s.stats.Used+s.reserved+size > s.policy.Limit*9/10 {
		victims = s.trimLocked(append(deps, digest), size)
	}
	if hasDeps {
		for _, dep := range deps {
			if !s.validLocked(s.index[dep], s.policy.Retain) || dep == digest {
				s.mu.Unlock()
				s.bucketMu[b].Unlock()
				_ = os.Remove(tmp)
				if len(victims) > 0 {
					s.deleteVictims(victims)
				}
				return false, false
			}
		}
	}
	if ctx.Err() != nil || s.stats.Used+s.reserved+size > s.policy.Limit {
		s.mu.Unlock()
		s.bucketMu[b].Unlock()
		_ = os.Remove(tmp)
		if len(victims) > 0 {
			s.deleteVictims(victims)
		}
		return false, false
	}

	dst := s.pathFor(key, digest, unused, targetFlat)
	// Reserve quota and pin prior while performing Rename off global s.mu
	// (bucketMu[b].Lock() already serializes all mutations to this bucket).
	s.reserved += size
	if prior != nil {
		prior.busy = true
	}
	s.mu.Unlock()

	renameErr := atomicfile.Rename(tmp, dst)

	s.mu.Lock()
	s.reserved -= size
	if prior != nil {
		prior.busy = false
	}
	if renameErr != nil {
		s.stats.WriteErrors++
		s.mu.Unlock()
		s.bucketMu[b].Unlock()
		_ = os.Remove(tmp)
		if len(victims) > 0 {
			s.deleteVictims(victims)
		}
		return false, false
	}
	if s.closed {
		if prior != nil && s.nodePath(prior) == dst {
			// The in-place rename overwrote prior's file before we remove dst;
			// detach prior so closeStore() never persists a ghost entry.
			if prior.unused {
				s.unusedLRU.remove(prior)
				s.stats.Unused -= prior.size
			} else {
				s.unlinkUsedLocked(prior)
			}
			s.savedList.remove(prior)
			s.stats.Used -= prior.size
			delete(s.index, digest)
			delete(s.warm, digest)
		}
		s.mu.Unlock()
		_ = os.Remove(dst)
		s.bucketMu[b].Unlock()
		if len(victims) > 0 {
			s.deleteVictims(victims)
		}
		return false, expectedFlight != nil
	}

	nowNano := s.now().UnixNano()
	if prior != nil {
		if p := s.nodePath(prior); p != dst {
			oldPath = p
		}
		if prior.unused {
			s.unusedLRU.remove(prior)
			s.stats.Unused -= prior.size
			if !unused {
				s.stats.Promoted++
			}
		} else {
			s.unlinkUsedLocked(prior)
		}
		s.savedList.remove(prior)
		s.stats.Used -= prior.size
	}

	s.nextSeq++
	n := &entryNode{
		digest:    digest,
		size:      size,
		lastBlock: lastBlockBytes(int64(len(data)) + sha256.Size),
		saved:     nowNano,
		used:      nowNano,
		touchSent: nowNano,
		seq:       s.nextSeq,
		unused:    unused,
		flat:      targetFlat,
	}
	if speculative {
		n.unconsumed = true
		s.stats.PrefetchWrites++
	}
	s.insertNodeLocked(n)
	delete(s.warm, digest)
	s.stats.Writes++
	s.stats.WrittenBytes += int64(sha256.Size + len(data))
	s.enqueueWALLocked(walOp{
		op:     walOpPut,
		unused: unused,
		flat:   targetFlat,
		digest: digest,
		size:   size,
		saved:  nowNano,
		used:   nowNano,
	})
	// Fence an older fetch only after a successful explicit commit.
	if f := s.pending[digest]; f != nil {
		delete(s.pending, digest)
		if f != expectedFlight {
			f.cancel()
		}
	}
	s.mu.Unlock()

	if oldPath != "" {
		_ = os.Remove(oldPath)
	}
	s.bucketMu[b].Unlock()

	if len(victims) > 0 {
		s.deleteVictims(victims)
	}
	return true, false
}

var ErrMiss = errors.New("asset cache miss")

// Fetch returns bytes, whether they are safe to persist, and a transport error.
// A nil fetch is strictly local. Returned slices must never be mutated.
type Fetch func(context.Context) ([]byte, bool, error)

func (s *Store) Get(ctx context.Context, key string, fetch Fetch) ([]byte, error) {
	data, _, err := s.GetHit(ctx, key, fetch)
	return data, err
}

// GetHit behaves like Get and additionally reports whether data came from a
// local cache hit (true) versus an upstream fetch (false).
func (s *Store) GetHit(ctx context.Context, key string, fetch Fetch) ([]byte, bool, error) {
	digest, ok := parseKey(key)
	if !ok {
		return nil, false, ErrMiss
	}
	s.mu.Lock()
	if s.closed || ctx.Err() != nil {
		s.mu.Unlock()
		return nil, false, context.Canceled
	}
	epoch := s.clearEpoch
	s.mu.Unlock()

	speculative := IsSpeculative(ctx)
	data, stale, source := s.read(key, digest, speculative, nil)

	s.mu.Lock()
	if s.closed || ctx.Err() != nil || epoch != s.clearEpoch {
		s.mu.Unlock()
		return nil, false, context.Canceled
	}
	if data != nil {
		s.stats.Hits++
		// Use the exact version that supplied the bytes. A concurrent
		// replacement must not receive credit for a read of the old file.
		if !speculative && source != nil && source.unconsumed {
			source.unconsumed = false
			s.stats.PrefetchConsumed++
		}
	} else {
		s.stats.Misses++
	}
	if stale {
		s.stats.Stale++
	}
	if fetch == nil || (data != nil && !stale) {
		s.mu.Unlock()
		if data == nil {
			return nil, false, ErrMiss
		}
		return data, true, nil
	}
	f := s.pending[digest]
	if f == nil {
		work, cancel := context.WithCancel(context.WithoutCancel(ctx))
		f = &flight{unused: speculative, done: make(chan struct{}), cancel: cancel}
		if speculative {
			f.promote = make(chan struct{})
			work = context.WithValue(work, promotionKey{}, f.promote)
		}
		s.pending[digest] = f
		s.stats.Fetches++
		s.wg.Add(1)
		go s.run(work, key, digest, f, fetch)
	} else {
		if !speculative {
			f.unused = false
			if f.promote != nil && data == nil {
				if f.retry == nil {
					f.retry = fetch
					close(f.promote)
				}
				f.visible++
			}
		}
		s.stats.Joined++
	}
	// A stale refresh keeps a background reference until completion.
	f.waiters++
	s.mu.Unlock()
	if data != nil {
		return data, true, nil
	}
	select {
	case <-f.done:
		return f.data, false, f.err
	case <-ctx.Done():
		s.mu.Lock()
		f.waiters--
		if !speculative && f.promote != nil {
			f.visible--
		}
		if f.waiters == 0 && s.pending[digest] == f {
			delete(s.pending, digest)
			f.cancel()
		}
		s.mu.Unlock()
		return nil, false, ctx.Err()
	}
}

func (s *Store) run(ctx context.Context, key string, digest [32]byte, f *flight, fetch Fetch) {
	defer s.wg.Done()
	defer f.cancel()
	data, ok, err := fetch(ctx)
	// Never start competing transfers. A failed speculative request can
	// use the foreground fetch once, still fenced by the original flight.
	if err != nil && f.promote != nil {
		s.mu.Lock()
		if f.visible == 0 || s.pending[digest] != f || ctx.Err() != nil {
			s.finishLocked(digest, f, data, err, false, false)
			s.mu.Unlock()
			return
		}
		retry := f.retry
		s.stats.Fetches++
		s.mu.Unlock()
		data, ok, err = retry(Foreground(ctx))
	}
	var written, fenced bool
	if err == nil && ok {
		written, fenced = s.writeObject(ctx, key, digest, data, false, nil, false, f)
	}
	s.mu.Lock()
	s.finishLocked(digest, f, data, err, written, fenced)
	s.mu.Unlock()
}

func (s *Store) finishLocked(digest [32]byte, f *flight, data []byte, err error, written, fenced bool) {
	// A successful write already detached this flight at commit.
	if fenced || (!written && s.pending[digest] != f) {
		data, err = nil, context.Canceled
	} else if !written {
		delete(s.pending, digest)
	}
	f.data, f.err = data, err
	close(f.done)
}

func (s *Store) Stats() Stats {
	s.files.RLock()
	defer s.files.RUnlock()
	if s.ensureIndexed() {
		s.pruneExpired()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

func (s *Store) cancelLocked() {
	s.generation++
	clear(s.warm)
	for digest, f := range s.pending {
		delete(s.pending, digest)
		f.cancel()
	}
}

func (s *Store) Clear() error {
	s.files.Lock()
	defer s.files.Unlock()
	s.mu.Lock()
	if s.closed || s.dir == "" {
		s.mu.Unlock()
		return ErrMiss
	}
	s.clearEpoch++
	s.cancelLocked()
	// Discard pending WAL/compaction work so runIndexFlush exits immediately
	// without writing stale ops right before Clear replaces the snapshot.
	s.walPending, s.walOps = nil, 0
	s.needCompact, s.indexDirty = false, false
	s.mu.Unlock()
	s.indexWg.Wait()
	if err := s.markMutation(); err != nil {
		return err
	}

	// The snapshot/WAL may have missed a rename. Do not use them as a
	// deletion manifest. Detach only recognized object paths in this pool.
	trashDirs, err := s.removeObjects()
	s.mu.Lock()
	s.stats.Evictions += int64(len(s.index))
	s.stats.Used, s.stats.Unused = 0, 0
	s.index, s.deletedBeforeInit = nil, nil
	s.hotLRU, s.hotBytes = lruList{}, 0
	s.usedLRU, s.unusedLRU, s.savedList = lruList{}, lruList{}, savedList{}
	s.indexed = err == nil
	s.snapGen++
	gen := s.snapGen
	s.walPending, s.walOps = nil, 0
	s.needCompact, s.indexDirty = false, true
	asyncCleanup := !s.closed && len(trashDirs) > 0
	if asyncCleanup {
		s.wg.Add(1)
	}
	s.mu.Unlock()
	if asyncCleanup {
		go func(dirs []string) {
			defer s.wg.Done()
			for _, d := range dirs {
				_ = os.RemoveAll(d)
			}
		}(trashDirs)
	} else {
		for _, d := range trashDirs {
			_ = os.RemoveAll(d)
		}
	}
	if err != nil {
		return err
	}

	s.persistMu.Lock()
	defer s.persistMu.Unlock()
	s.walVerified = false
	if err := s.writeSnapFile(nil, gen); err != nil {
		return err
	}
	if err := os.Remove(s.walPath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	s.mu.Lock()
	s.hasSnapshot, s.indexDirty = true, false
	s.mu.Unlock()
	return nil
}

// Checkpoint flushes pending index/WAL metadata to disk and removes the
// .index/dirty marker without closing the Store, so an OS kill while suspended
// (e.g. iOS jetsam) leaves a clean persistent index that loads without a full
// disk scan. A subsequent post-resume mutation will recreate .index/dirty.
func (s *Store) Checkpoint() {
	if s == nil {
		return
	}
	s.files.Lock()
	defer s.files.Unlock()

	s.mu.Lock()
	if s.closed || s.dir == "" {
		s.mu.Unlock()
		return
	}
	if s.flushWake != nil {
		select {
		case s.flushWake <- struct{}{}:
		default:
		}
	}
	s.mu.Unlock()

	s.indexWg.Wait()

	s.mu.Lock()
	if s.closed || s.dir == "" {
		s.mu.Unlock()
		return
	}
	indexed := s.indexed
	hasSnap := s.hasSnapshot
	indexDirty := s.indexDirty
	preWAL := s.walPending
	if !indexed {
		s.walPending = nil
	} else if !hasSnap && (indexDirty || len(s.index) > 0 || s.marked.Load()) {
		s.indexDirty = true
		indexDirty = true
	}
	s.mu.Unlock()

	if indexed {
		ok := true
		if indexDirty {
			ok = s.flushSnapSync()
		}
		if ok {
			s.persistMu.Lock()
			if s.marked.Load() {
				if err := os.Remove(s.dirtyPath()); err == nil || os.IsNotExist(err) {
					s.marked.Store(false)
					s.createdMarker.Store(false)
				}
			}
			s.persistMu.Unlock()
		}
		return
	}

	if len(preWAL) > 0 {
		s.persistMu.Lock()
		if snapGen, ok := readSnapGen(s.snapPath()); ok {
			if err := s.appendWALFile(preWAL, snapGen); err != nil {
				s.mu.Lock()
				s.stats.WriteErrors++
				s.mu.Unlock()
			} else if s.createdMarker.Load() {
				if err := os.Remove(s.dirtyPath()); err == nil || os.IsNotExist(err) {
					s.marked.Store(false)
					s.createdMarker.Store(false)
				}
			}
		}
		s.persistMu.Unlock()
	}
}

func (s *Store) Close() {
	s.closeOnce.Do(s.closeStore)
}

func (s *Store) closeStore() {
	s.mu.Lock()
	close(s.closing)
	s.closed = true
	s.cancelLocked()
	s.mu.Unlock()

	s.wg.Wait()
	s.files.Lock()
	defer s.files.Unlock()
	s.indexWg.Wait()
	s.mu.Lock()
	indexed := s.indexed
	preWAL := s.walPending
	if !indexed {
		s.walPending = nil
	}
	s.mu.Unlock()

	if indexed {
		if s.flushSnapSync() && s.marked.Load() {
			_ = os.Remove(s.dirtyPath())
		}
	} else if len(preWAL) > 0 && s.dir != "" {
		// Preserve promotions/deletes/touches observed during cold reads
		// when a persistent snapshot already exists on disk.
		s.persistMu.Lock()
		if snapGen, ok := readSnapGen(s.snapPath()); ok {
			if err := s.appendWALFile(preWAL, snapGen); err != nil {
				s.mu.Lock()
				s.stats.WriteErrors++
				s.mu.Unlock()
			} else if s.createdMarker.Load() {
				_ = os.Remove(s.dirtyPath())
			}
		}
		s.persistMu.Unlock()
	}
}

// Put publishes already validated, caller-supplied bytes (e.g. a redacted
// snapshot). Never let a previous fetch replace a newer explicit publication.
func (s *Store) Put(key string, data []byte) bool {
	return s.PutContext(context.Background(), key, data)
}

func (s *Store) PutContext(ctx context.Context, key string, data []byte) bool {
	digest, ok := parseKey(key)
	if !ok {
		return false
	}
	written, _ := s.writeObject(ctx, key, digest, data, IsSpeculative(ctx), nil, false, nil)
	return written
}

// Resize serializes quota changes with writes. Lowering the limit also
// reclaims old files that have not been opened in this process yet.
func (s *Store) Resize(limit int64) {
	s.files.RLock()
	defer s.files.RUnlock()
	s.mu.Lock()
	if s.closed || limit <= 0 || limit == s.policy.Limit {
		s.mu.Unlock()
		return
	}
	old := s.policy.Limit
	s.policy.Limit, s.stats.Limit = limit, limit
	s.balanceHotLocked(s.now().UnixNano())
	s.mu.Unlock()

	if limit < old && s.ensureIndexed() {
		s.mu.Lock()
		victims := s.trimUnusedLocked()
		victims = append(victims, s.trimLocked(nil, 0)...)
		s.mu.Unlock()
		if len(victims) > 0 {
			s.deleteVictims(victims)
		}
	}
}

// Preload follows a short list of opaque local pointers, one at a time.
// No directory scan, callback or fetch is allowed on this path.
func (s *Store) Preload(pointers []string, budget int) {
	s.PreloadGroup(pointers, budget, nil)
}

// PreloadGroup also warms one level of immutable dependencies. The decoder
// must only parse the supplied manifest. It runs outside the store lock.
func (s *Store) PreloadGroup(pointers []string, budget int, dependencies func([]byte) []string) {
	s.mu.Lock()
	if s.closed || budget <= 0 || len(pointers) == 0 {
		s.mu.Unlock()
		return
	}
	s.wg.Add(1)
	generation := s.generation
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		req := &preloadRequest{generation: generation, budget: budget}
		ptr := &preloadRequest{generation: generation, budget: 64, pointer: true}
		warm := func(key string) []byte {
			digest, ok := parseKey(key)
			if req.budget <= 0 || !ok {
				return nil
			}
			remaining := req.budget
			data, old, _ := s.read(key, digest, true, req)
			if old || len(data) > remaining {
				return nil
			}
			return data
		}
		for _, pointer := range pointers {
			pDigest, ok := parseKey(pointer)
			if req.budget <= 0 {
				return
			}
			if !ok {
				continue
			}
			s.mu.Lock()
			if s.closed || s.generation != generation {
				s.mu.Unlock()
				return
			}
			s.mu.Unlock()

			address, stale, _ := s.read(pointer, pDigest, true, ptr)
			var raw []byte
			if !stale {
				raw = warm(string(address))
			}
			if len(raw) == 0 || dependencies == nil {
				continue
			}
			for _, child := range dependencies(raw) {
				s.mu.Lock()
				if s.closed || s.generation != generation {
					s.mu.Unlock()
					return
				}
				s.mu.Unlock()
				warm(child)
			}
		}
	}()
}

func (s *Store) DropPreload() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	clear(s.warm)
}

// Contains reports whether this store tracks a previously written key, loading
// an existing persistent snapshot if available without scanning the directory.
func (s *Store) Contains(key string) bool {
	digest, ok := parseKey(key)
	if !ok {
		return false
	}
	s.ensureSnapshotIndex()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.validLocked(s.index[digest], s.policy.Retain)
}

func (s *Store) Fresh(key string) bool {
	digest, ok := parseKey(key)
	if !ok {
		return false
	}
	s.ensureSnapshotIndex()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.validLocked(s.index[digest], min(s.policy.Retain, s.policy.Fresh))
}

func (s *Store) validLocked(n *entryNode, ttl time.Duration) bool {
	if s.closed || n == nil {
		return false
	}
	age := time.Duration(s.now().UnixNano() - n.saved)
	return age >= 0 && age < ttl
}

// PutManifest checks dependency residency after making room and before
// replacing a previous snapshot. Later independent eviction is a safe miss.
func (s *Store) PutManifest(key string, data []byte, dependencies []string) bool {
	return s.PutManifestContext(context.Background(), key, data, dependencies)
}

func (s *Store) PutManifestContext(ctx context.Context, key string, data []byte, dependencies []string) bool {
	if ctx.Err() != nil {
		return false
	}
	digest, ok := parseKey(key)
	if !ok {
		return false
	}
	deps := make([][32]byte, len(dependencies), len(dependencies)+1)
	for i, id := range dependencies {
		d, ok := parseKey(id)
		if !ok || d == digest {
			return false
		}
		deps[i] = d
	}
	written, _ := s.writeObject(ctx, key, digest, data, IsSpeculative(ctx), deps, true, nil)
	return written
}

// Limit avoids indexing a cold cache simply to read its budget.
func (s *Store) Limit() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.policy.Limit
}
