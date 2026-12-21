package assetcache

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"douyin/internal/atomicfile"
)

const (
	indexSubdir   = ".index"
	snapFileName  = "snap"
	walFileName   = "wal"
	snapMagic     = "ACIX"
	walMagic      = "ACWL"
	indexVersion  = uint32(1)
	snapHeaderLen = 24
	snapRecordLen = 60
	walHeaderLen  = 12
	walRecordLen  = 64

	walOpPut     uint8 = 1
	walOpTouch   uint8 = 2
	walOpPromote uint8 = 3
	walOpDelete  uint8 = 4

	flagHot    uint8 = 1 << 2
	flagUnused uint8 = 1 << 0
	flagFlat   uint8 = 1 << 1

	// Persist access-time updates at most once per minute per key to preserve
	// cross-restart LRU ordering without read-path write amplification.
	touchPersistInterval = int64(time.Minute)
	walCompactMinOps     = 1024
	walFlushCoalesce     = 150 * time.Millisecond
)

var crc32cTable = crc32.MakeTable(crc32.Castagnoli)

var hexByteNames = func() [256]string {
	var t [256]string
	const digits = "0123456789abcdef"
	for i := range 256 {
		t[i] = string([]byte{digits[i>>4], digits[i&0x0f]})
	}
	return t
}()

func parseKey(key string) ([32]byte, bool) {
	var d [32]byte
	if len(key) != 64 {
		return d, false
	}
	for i := range 32 {
		hi, ok1 := hexNibble(key[i*2])
		lo, ok2 := hexNibble(key[i*2+1])
		if !ok1 || !ok2 {
			return d, false
		}
		d[i] = hi<<4 | lo
	}
	return d, true
}

func hexNibble(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	default:
		return 0, false
	}
}

func formatKey(d [32]byte) string {
	return hex.EncodeToString(d[:])
}

type indexRecord struct {
	digest [32]byte
	size   int64
	saved  int64
	used   int64
	unused bool
	hot    bool
	flat   bool
}

type walOp struct {
	op     uint8
	unused bool
	hot    bool
	flat   bool
	digest [32]byte
	size   int64
	saved  int64
	used   int64
}

func encodeFlags(unused, flat bool) uint8 {
	var f uint8
	if unused {
		f |= flagUnused
	}
	if flat {
		f |= flagFlat
	}
	return f
}

func decodeFlags(f uint8) (unused, flat bool) {
	return f&flagUnused != 0, f&flagFlat != 0
}

func (s *Store) indexDir() string  { return filepath.Join(s.dir, indexSubdir) }
func (s *Store) dirtyPath() string { return filepath.Join(s.indexDir(), "dirty") }

// One marker per writing session. A crash between rename and WAL persistence
// forces reconciliation on next index initialization, not on clean restarts.
func (s *Store) markMutation() error {
	if s.marked.Load() {
		return nil
	}
	s.persistMu.Lock()
	defer s.persistMu.Unlock()
	if s.marked.Load() {
		return nil
	}
	if err := os.MkdirAll(s.indexDir(), 0700); err != nil {
		return err
	}
	// Cold reads can promote an object before the full index is loaded.
	// An inherited marker must survive a cold Close until a scan repairs it.
	f, err := os.OpenFile(s.dirtyPath(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		if err := f.Close(); err != nil {
			return err
		}
		s.createdMarker.Store(true)
	} else if !os.IsExist(err) {
		return err
	}
	s.marked.Store(true)
	return nil
}

// removeObjects detaches all recognized object buckets and flat object files
// from s.dir immediately. Bucket subdirectories (00..ff) are renamed into a
// hidden .trash-* directory in O(1) so Clear() returns in milliseconds even
// with tens of thousands of cached thumbnails; callers delete the returned
// trash directories asynchronously.
func (s *Store) removeObjects() ([]string, error) {
	root := filepath.Clean(s.dir)
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrMiss
		}
		return nil, err
	}
	var trashDir string
	var trashDirs []string
	ensureTrash := func() (string, error) {
		if trashDir != "" {
			return trashDir, nil
		}
		dir, err := os.MkdirTemp(root, ".trash-*")
		if err != nil {
			return "", err
		}
		trashDir = dir
		trashDirs = append(trashDirs, dir)
		return dir, nil
	}
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(root, name)
		if entry.IsDir() {
			if strings.HasPrefix(name, ".trash-") {
				trashDirs = append(trashDirs, path)
				continue
			}
			if len(name) != 2 {
				continue
			}
			hi, okHi := hexNibble(name[0])
			lo, okLo := hexNibble(name[1])
			if !okHi || !okLo {
				continue
			}
			b := hi<<4 | lo
			if td, err := ensureTrash(); err == nil {
				if rerr := os.Rename(path, filepath.Join(td, name)); rerr == nil {
					s.bucketReady[b].Store(false)
					continue
				}
			}
			if err := os.RemoveAll(path); err != nil && !os.IsNotExist(err) {
				return trashDirs, err
			}
			s.bucketReady[b].Store(false)
			continue
		}
		key := strings.TrimPrefix(name, "p-")
		_, object := parseKey(key)
		if object || (strings.HasPrefix(name, ".asset-") && strings.HasSuffix(name, ".tmp")) {
			if td, err := ensureTrash(); err == nil {
				if rerr := os.Rename(path, filepath.Join(td, name)); rerr == nil {
					continue
				}
			}
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return trashDirs, err
			}
		}
	}
	return trashDirs, nil
}

func (s *Store) snapPath() string { return filepath.Join(s.dir, indexSubdir, snapFileName) }
func (s *Store) walPath() string  { return filepath.Join(s.dir, indexSubdir, walFileName) }
func (s *Store) bucketDir(b byte) string {
	return filepath.Join(s.dir, hexByteNames[b])
}

func (s *Store) pathFor(key string, digest [32]byte, unused, flat bool) string {
	name := key
	if unused {
		name = "p-" + key
	}
	if flat {
		return filepath.Join(s.dir, name)
	}
	return filepath.Join(s.dir, hexByteNames[digest[0]], name)
}

func (s *Store) nodePath(n *entryNode) string {
	return s.pathFor(formatKey(n.digest), n.digest, n.unused, n.flat)
}

func (s *Store) ensureRootDir() error {
	if s.rootReady.Load() {
		return nil
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	s.rootReady.Store(true)
	return nil
}

func (s *Store) ensureBucketDir(b byte) error {
	if s.bucketReady[b].Load() {
		return nil
	}
	if err := os.MkdirAll(s.bucketDir(b), 0o700); err != nil {
		return err
	}
	s.rootReady.Store(true)
	s.bucketReady[b].Store(true)
	return nil
}

// readSnapGen reads only the snap header's generation number if a valid snap exists.
func readSnapGen(path string) (uint32, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	var hdr [snapHeaderLen]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return 0, false
	}
	if string(hdr[:4]) != snapMagic || binary.LittleEndian.Uint32(hdr[4:8]) != indexVersion {
		return 0, false
	}
	if crc32.Checksum(hdr[:20], crc32cTable) != binary.LittleEndian.Uint32(hdr[20:24]) {
		return 0, false
	}
	return binary.LittleEndian.Uint32(hdr[12:16]), true
}

// loadPersistentIndex reads snap + matching-generation wal if present and valid.
// Returns (records, snapGen, walOps, needCompact, ok).
func (s *Store) loadPersistentIndex() ([]indexRecord, uint32, int, bool, bool) {
	if _, err := os.Stat(s.dirtyPath()); !os.IsNotExist(err) && !s.createdMarker.Load() {
		// A successful scan and clean Close retire the inherited marker
		// even when this session never writes a new object.
		if err == nil {
			s.marked.Store(true)
		}
		return nil, 0, 0, false, false
	}
	if s.maxEntries > 0 {
		// An index produced by an older build can exceed our entire heap
		// budget. Recover via the bounded directory walk before allocating.
		for path, limit := range map[string]int64{
			s.snapPath(): int64(snapHeaderLen + s.maxEntries*snapRecordLen),
			s.walPath():  int64(walHeaderLen + max(walCompactMinOps, s.maxEntries)*walRecordLen),
		} {
			if fi, err := os.Stat(path); err == nil && fi.Size() > limit {
				return nil, 0, 0, false, false
			}
		}
	}
	raw, err := os.ReadFile(s.snapPath())
	if err != nil {
		return nil, 0, 0, false, false
	}
	if len(raw) < snapHeaderLen || string(raw[:4]) != snapMagic {
		return nil, 0, 0, false, false
	}
	if binary.LittleEndian.Uint32(raw[4:8]) != indexVersion {
		return nil, 0, 0, false, false
	}
	headerCRC := binary.LittleEndian.Uint32(raw[20:24])
	if crc32.Checksum(raw[:20], crc32cTable) != headerCRC {
		return nil, 0, 0, false, false
	}
	count := binary.LittleEndian.Uint32(raw[8:12])
	snapGen := binary.LittleEndian.Uint32(raw[12:16])
	bodyCRC := binary.LittleEndian.Uint32(raw[16:20])
	body := raw[snapHeaderLen:]
	if uint64(len(body)) != uint64(count)*snapRecordLen {
		return nil, 0, 0, false, false
	}
	if crc32.Checksum(body, crc32cTable) != bodyCRC {
		return nil, 0, 0, false, false
	}

	// Clean shutdown can leave a small journal on a large snapshot.
	// Index only keys mentioned in the journal and reserve room for puts
	// so the first append does not duplicate the entire record array.
	var walBody []byte
	stale := false
	walRaw, err := os.ReadFile(s.walPath())
	if err == nil {
		if len(walRaw) < walHeaderLen || string(walRaw[:4]) != walMagic || binary.LittleEndian.Uint32(walRaw[4:8]) != indexVersion {
			return nil, 0, 0, false, false
		}
		stale = binary.LittleEndian.Uint32(walRaw[8:12]) != snapGen
		if !stale {
			walBody = walRaw[walHeaderLen:]
		}
	} else if !os.IsNotExist(err) {
		return nil, 0, 0, false, false
	}
	byDigest := make(map[[32]byte]int, len(walBody)/walRecordLen)
	puts := 0
	for off := 0; off+walRecordLen <= len(walBody); off += walRecordLen {
		byDigest[[32]byte(walBody[off+4:off+36])] = -1
		if walBody[off] == walOpPut {
			puts++
		}
	}
	records := make([]indexRecord, count, int(count)+puts)
	for i := range count {
		off := int(i) * snapRecordLen
		var rec indexRecord
		copy(rec.digest[:], body[off:off+32])
		rec.size = int64(binary.LittleEndian.Uint64(body[off+32 : off+40]))
		rec.saved = int64(binary.LittleEndian.Uint64(body[off+40 : off+48]))
		rec.used = int64(binary.LittleEndian.Uint64(body[off+48 : off+56]))
		rec.unused, rec.flat = decodeFlags(body[off+56])
		rec.hot = body[off+56]&flagHot != 0
		if rec.size <= 0 || rec.size > charge(s.policy.MaxEntry+sha256.Size) {
			return nil, 0, 0, false, false
		}
		records[i] = rec
		if len(byDigest) != 0 {
			if _, tracked := byDigest[rec.digest]; tracked {
				byDigest[rec.digest] = int(i)
			}
		}
	}

	for d, idx := range byDigest {
		if idx < 0 {
			delete(byDigest, d)
		}
	}
	truncated := stale
	for off := 0; off < len(walBody); off += walRecordLen {
		if off+walRecordLen > len(walBody) {
			truncated = true
			break
		}
		chunk := walBody[off : off+walRecordLen]
		wantCRC := binary.LittleEndian.Uint32(chunk[60:64])
		if crc32.Checksum(chunk[:60], crc32cTable) != wantCRC {
			truncated = true
			break
		}
		op := chunk[0]
		unused, flat := decodeFlags(chunk[1])
		var digest [32]byte
		copy(digest[:], chunk[4:36])
		size := int64(binary.LittleEndian.Uint64(chunk[36:44]))
		saved := int64(binary.LittleEndian.Uint64(chunk[44:52]))
		used := int64(binary.LittleEndian.Uint64(chunk[52:60]))

		switch op {
		case walOpPut:
			if size <= 0 || size > charge(s.policy.MaxEntry+sha256.Size) {
				truncated = true
				break
			}
			rec := indexRecord{digest: digest, size: size, saved: saved, used: used, unused: unused, flat: flat}
			if idx, ok := byDigest[digest]; ok {
				records[idx] = rec
			} else {
				byDigest[digest] = len(records)
				records = append(records, rec)
			}
		case walOpTouch:
			if idx, ok := byDigest[digest]; ok && used > records[idx].used {
				records[idx].used = used
				records[idx].hot = chunk[1]&flagHot != 0
			}
		case walOpPromote:
			if idx, ok := byDigest[digest]; ok {
				records[idx].unused = false
				records[idx].flat = flat
				if used > records[idx].used {
					records[idx].used = used
				}
			}
		case walOpDelete:
			if idx, ok := byDigest[digest]; ok {
				last := len(records) - 1
				if idx != last {
					records[idx] = records[last]
					byDigest[records[idx].digest] = idx
				}
				records = records[:last]
				delete(byDigest, digest)
			}
		default:
			truncated = true
		}
		if truncated {
			break
		}
	}
	if s.maxEntries > 0 && len(records) > s.maxEntries {
		return nil, 0, 0, false, false
	}
	return records, snapGen, len(walBody) / walRecordLen, truncated, true
}

func encodeSnapHeader(buf []byte, count int, snapGen, crc uint32) {
	copy(buf[:4], snapMagic)
	binary.LittleEndian.PutUint32(buf[4:8], indexVersion)
	binary.LittleEndian.PutUint32(buf[8:12], uint32(count))
	binary.LittleEndian.PutUint32(buf[12:16], snapGen)
	binary.LittleEndian.PutUint32(buf[16:20], crc)
	binary.LittleEndian.PutUint32(buf[20:24], crc32.Checksum(buf[:20], crc32cTable))
}

func encodeSnapRecords(body []byte, records []indexRecord) {
	for i, rec := range records {
		off := i * snapRecordLen
		copy(body[off:off+32], rec.digest[:])
		binary.LittleEndian.PutUint64(body[off+32:off+40], uint64(rec.size))
		binary.LittleEndian.PutUint64(body[off+40:off+48], uint64(rec.saved))
		binary.LittleEndian.PutUint64(body[off+48:off+56], uint64(rec.used))
		body[off+56] = encodeFlags(rec.unused, rec.flat)
		if rec.hot {
			body[off+56] |= flagHot
		}
	}
}

func encodeWALRecords(ops []walOp) []byte {
	buf := make([]byte, len(ops)*walRecordLen)
	for i, op := range ops {
		off := i * walRecordLen
		buf[off] = op.op
		buf[off+1] = encodeFlags(op.unused, op.flat)
		if op.hot {
			buf[off+1] |= flagHot
		}
		copy(buf[off+4:off+36], op.digest[:])
		binary.LittleEndian.PutUint64(buf[off+36:off+44], uint64(op.size))
		binary.LittleEndian.PutUint64(buf[off+44:off+52], uint64(op.saved))
		binary.LittleEndian.PutUint64(buf[off+52:off+60], uint64(op.used))
		binary.LittleEndian.PutUint32(buf[off+60:off+64], crc32.Checksum(buf[off:off+60], crc32cTable))
	}
	return buf
}

// Read bounded batches even for a legacy flat directory with many files.
func walkEntries(dir string, visit func(os.DirEntry) bool) bool {
	f, err := os.Open(dir)
	if err != nil {
		return os.IsNotExist(err)
	}
	defer f.Close()
	for {
		batch, err := f.ReadDir(256)
		for _, e := range batch {
			if !visit(e) {
				return false
			}
		}
		if err != nil {
			return err == io.EOF
		}
	}
}

// A pre-limit installation can have many more files than fit in the new
// index. Periodically keep the newest foreground records, then predictions.
// initMu excludes new writers. Cold reads/promotions own their bucket.
func (s *Store) trimScan(byDigest map[[32]byte]indexRecord) bool {
	if s.maxEntries == 0 || len(byDigest) <= s.maxEntries {
		return true
	}
	candidates := make([]indexRecord, 0, len(byDigest))
	for _, r := range byDigest {
		candidates = append(candidates, r)
	}
	slices.SortFunc(candidates, func(a, b indexRecord) int {
		if a.unused != b.unused {
			if a.unused {
				return 1
			}
			return -1
		}
		return cmp.Compare(b.saved, a.saved)
	})
	for _, r := range candidates[s.maxEntries:] {
		bucket := &s.bucketMu[r.digest[0]]
		bucket.Lock()
		s.mu.Lock()
		seen := s.index[r.digest] != nil
		s.mu.Unlock()
		var err error
		if !seen {
			err = os.Remove(s.pathFor(formatKey(r.digest), r.digest, r.unused, r.flat))
		}
		bucket.Unlock()
		if err != nil && !os.IsNotExist(err) {
			return false
		}
		delete(byDigest, r.digest)
	}
	return true
}

// scanDisk performs a fallback directory walk covering both sharded 256-bucket
// directories and legacy flat files in s.dir.
func (s *Store) scanDisk() ([]indexRecord, bool) {
	byDigest := make(map[[32]byte]indexRecord)
	scanFile := func(dir string, f os.DirEntry, flat bool, expectedBucket byte) bool {
		if f.IsDir() {
			return true
		}
		rawName := f.Name()
		name, speculative := strings.CutPrefix(rawName, "p-")
		digest, ok := parseKey(name)
		if !ok {
			if strings.HasPrefix(rawName, ".asset-") && strings.HasSuffix(rawName, ".tmp") {
				if err := os.Remove(filepath.Join(dir, rawName)); err != nil && !os.IsNotExist(err) {
					return false
				}
			}
			return true
		}
		if !flat && digest[0] != expectedBucket {
			return true
		}
		info, err := f.Info()
		if err != nil {
			if os.IsNotExist(err) {
				return true
			}
			return false
		}
		if !info.Mode().IsRegular() || info.Size() <= sha256.Size || info.Size() > s.policy.MaxEntry+sha256.Size {
			if err := os.Remove(filepath.Join(dir, rawName)); err != nil && !os.IsNotExist(err) {
				return false
			}
			return true
		}
		mod := info.ModTime().UnixNano()
		rec := indexRecord{
			digest: digest,
			size:   charge(info.Size()),
			saved:  mod,
			used:   mod,
			unused: speculative,
			flat:   flat,
		}
		if prev, exists := byDigest[digest]; exists {
			// Prefer newer modification time, then non-speculative, then target layout.
			keepNew := rec.saved > prev.saved ||
				(rec.saved == prev.saved && !rec.unused && prev.unused) ||
				(rec.saved == prev.saved && rec.unused == prev.unused && rec.flat == s.policy.Flat && prev.flat != s.policy.Flat)
			if keepNew {
				_ = os.Remove(s.pathFor(name, digest, prev.unused, prev.flat))
				byDigest[digest] = rec
			} else {
				_ = os.Remove(filepath.Join(dir, rawName))
			}
			return true
		}
		byDigest[digest] = rec
		return s.maxEntries == 0 || len(byDigest) < s.maxEntries+max(1, s.maxEntries/8) || s.trimScan(byDigest)
	}

	ok := walkEntries(s.dir, func(f os.DirEntry) bool {
		if !f.IsDir() {
			return scanFile(s.dir, f, true, 0)
		}
		name := f.Name()
		if strings.HasPrefix(name, ".trash-") {
			_ = os.RemoveAll(filepath.Join(s.dir, name))
		}
		if len(name) != 2 {
			return true
		}
		hi, ok1 := hexNibble(name[0])
		lo, ok2 := hexNibble(name[1])
		if !ok1 || !ok2 {
			return true
		}
		sub := filepath.Join(s.dir, name)
		return walkEntries(sub, func(sf os.DirEntry) bool { return scanFile(sub, sf, false, hi<<4|lo) })
	})
	if !ok || !s.trimScan(byDigest) {
		return nil, false
	}

	records := make([]indexRecord, 0, len(byDigest))
	for _, rec := range byDigest {
		records = append(records, rec)
	}
	return records, true
}

// snapshotRecordsLocked returns all indexed entries ordered with unusedLRU
// (head->tail) followed by usedLRU (head->tail) so reloads preserve LRU order.
func (s *Store) snapshotRecordsLocked() []indexRecord {
	records := make([]indexRecord, 0, len(s.index))
	for n := s.unusedLRU.head; n != nil; n = n.lruNext {
		records = append(records, indexRecord{
			digest: n.digest, size: n.size, saved: n.saved, used: n.used, unused: true, flat: n.flat,
		})
	}
	for _, list := range []*lruList{&s.usedLRU, &s.hotLRU} {
		for n := list.head; n != nil; n = n.lruNext {
			records = append(records, indexRecord{
				digest: n.digest, size: n.size, saved: n.saved, used: n.used, unused: false, hot: n.hot, flat: n.flat,
			})
		}
	}
	return records
}

func (s *Store) enqueueWALLocked(op walOp) {
	if s.dir == "" || s.closed {
		return
	}
	if s.needCompact {
		if s.indexed {
			s.startIndexFlushLocked()
		}
		// The pending snapshot will capture the current state under mu.
		return
	}
	s.indexDirty = true
	// A journal without a base snapshot cannot be replayed. On a new
	// pool, checkpoint once it grows or at Close, whichever comes first.
	if s.indexed && !s.hasSnapshot && !s.indexFlushing {
		if len(s.index) >= 128 {
			s.scheduleCompactLocked()
		}
		return
	}
	if s.indexed && s.maxEntries > 0 && len(s.walPending) >= max(walCompactMinOps, s.maxEntries/4) {
		// Keep a burst behind a slow mobile disk from retaining an unbounded
		// journal. The next snapshot captures all changes including op.
		s.walPending = nil
		s.scheduleCompactLocked()
		return
	}
	s.walPending = append(s.walPending, op)
	if !s.indexed {
		return
	}
	s.startIndexFlushLocked()
}

func (s *Store) scheduleCompactLocked() {
	if s.dir == "" || s.closed || !s.indexed {
		return
	}
	s.indexDirty = true
	s.needCompact = true
	s.startIndexFlushLocked()
}

func (s *Store) startIndexFlushLocked() {
	if s.indexFlushing {
		return
	}
	s.indexFlushing = true
	s.indexWg.Add(1)
	go s.runIndexFlush()
}

func (s *Store) runIndexFlush() {
	defer s.indexWg.Done()
	for {
		s.mu.Lock()
		if !s.indexed || (len(s.walPending) == 0 && !s.needCompact) {
			s.indexFlushing = false
			s.mu.Unlock()
			return
		}
		// Coalesce a burst into one open/write/close. No periodic wakeups
		// when idle, and Close/Checkpoint drain outstanding work immediately.
		if !s.closed && !s.needCompact && len(s.walPending) < 128 {
			s.mu.Unlock()
			select {
			case <-time.After(walFlushCoalesce):
			case <-s.closing:
			case <-s.flushWake:
			}
			s.mu.Lock()
		}
		ops := s.walPending
		s.walPending = nil
		threshold := max(walCompactMinOps, len(s.index)/2)
		compact := s.needCompact || (s.walOps+len(ops) >= threshold)
		var snapRecords []indexRecord
		var gen uint32
		if compact {
			s.snapGen++
			gen = s.snapGen
			snapRecords = s.snapshotRecordsLocked()
			s.needCompact = false
			s.walOps = 0
		} else {
			gen = s.snapGen
			s.walOps += len(ops)
		}
		s.mu.Unlock()

		s.persistMu.Lock()
		var err error
		if compact {
			err = s.writeSnapFile(snapRecords, gen)
			if err == nil {
				_ = os.Remove(s.walPath())
				s.walVerified = false
			}
		} else if len(ops) > 0 {
			err = s.appendWALFile(ops, gen)
			if err != nil {
				s.walVerified = false
			}
		}
		s.persistMu.Unlock()
		if err != nil {
			// Retry with a full snapshot on the next mutation or Close.
			// Do not spin on a full or temporarily unavailable volume.
			s.mu.Lock()
			s.stats.WriteErrors++
			s.needCompact, s.indexDirty, s.indexFlushing = true, true, false
			s.mu.Unlock()
			return
		}
		s.mu.Lock()
		if compact {
			s.hasSnapshot = true
		}
		// A complete journal is sufficient for restart. Do not rewrite
		// thousands of unchanged entries on every clean shutdown.
		if s.hasSnapshot && len(s.walPending) == 0 && !s.needCompact {
			s.indexDirty = false
		}
		s.mu.Unlock()
	}
}

func (s *Store) writeSnapFile(records []indexRecord, snapGen uint32) error {
	// Keep the on-disk format identical without a second O(entries) buffer.
	return atomicfile.WriteFunc(s.snapPath(), 0o600, func(f *os.File) error {
		var header [snapHeaderLen]byte
		if _, err := f.Write(header[:]); err != nil {
			return err
		}
		const block = 512
		buf := make([]byte, min(block, len(records))*snapRecordLen)
		var crc uint32
		for batch := range slices.Chunk(records, block) {
			b := buf[:len(batch)*snapRecordLen]
			encodeSnapRecords(b, batch)
			crc = crc32.Update(crc, crc32cTable, b)
			if _, err := f.Write(b); err != nil {
				return err
			}
		}
		encodeSnapHeader(header[:], len(records), snapGen, crc)
		_, err := f.WriteAt(header[:], 0)
		return err
	})
}

func (s *Store) appendWALFile(ops []walOp, snapGen uint32) (err error) {
	walPath := s.walPath()
	// Fast path: header & directory already verified for this snapGen.
	if s.walVerified && s.walVerifiedGen == snapGen {
		f, err := os.OpenFile(walPath, os.O_WRONLY|os.O_APPEND, 0o600)
		if err == nil {
			_, err = f.Write(encodeWALRecords(ops))
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err == nil {
				return nil
			}
		}
		s.walVerified = false
	}
	if err := os.MkdirAll(s.indexDir(), 0o700); err != nil {
		return err
	}
	reset := false
	if rf, err := os.Open(walPath); err == nil {
		var hdr [walHeaderLen]byte
		_, rerr := io.ReadFull(rf, hdr[:])
		_ = rf.Close()
		if rerr != nil || string(hdr[:4]) != walMagic ||
			binary.LittleEndian.Uint32(hdr[4:8]) != indexVersion ||
			binary.LittleEndian.Uint32(hdr[8:12]) != snapGen {
			reset = true
		}
	}
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if reset {
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}
	f, err := os.OpenFile(walPath, flags, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		var hdr [walHeaderLen]byte
		copy(hdr[:4], walMagic)
		binary.LittleEndian.PutUint32(hdr[4:8], indexVersion)
		binary.LittleEndian.PutUint32(hdr[8:12], snapGen)
		if _, err := f.Write(hdr[:]); err != nil {
			return err
		}
	}
	if _, err = f.Write(encodeWALRecords(ops)); err != nil {
		return err
	}
	s.walVerified = true
	s.walVerifiedGen = snapGen
	return nil
}

func (s *Store) flushSnapSync() bool {
	s.mu.Lock()
	if !s.indexed || !s.indexDirty || s.dir == "" {
		s.mu.Unlock()
		return true
	}
	s.snapGen++
	gen := s.snapGen
	records := s.snapshotRecordsLocked()
	s.walPending = nil
	s.walOps = 0
	s.needCompact = false
	s.indexDirty = false
	s.mu.Unlock()

	s.persistMu.Lock()
	defer s.persistMu.Unlock()
	if err := s.writeSnapFile(records, gen); err != nil {
		s.mu.Lock()
		s.stats.WriteErrors++
		s.indexDirty = true
		s.mu.Unlock()
		return false
	}
	_ = os.Remove(s.walPath())
	s.walVerified = false
	s.mu.Lock()
	s.hasSnapshot = true
	s.mu.Unlock()
	return true
}

// buildListsLocked rebuilds unusedLRU, usedLRU, and savedList from s.index in
// descending time order (head = newest, tail = oldest).
func (s *Store) buildListsLocked() {
	s.unusedLRU = lruList{}
	s.usedLRU = lruList{}
	s.hotLRU, s.hotBytes = lruList{}, 0
	s.savedList = savedList{}
	if len(s.index) == 0 {
		return
	}
	nodes := make([]*entryNode, 0, len(s.index))
	for _, n := range s.index {
		nodes = append(nodes, n)
	}
	// One scratch slice serves both orders. The common case (no touches)
	// is already sorted for the second pass.
	slices.SortFunc(nodes, func(a, b *entryNode) int { return cmp.Compare(b.used, a.used) })
	now := s.now().UnixNano()
	for _, n := range nodes {
		n.hot = n.hot && !n.unused && s.hotBytes+n.size <= s.policy.Limit*3/5 && now-n.used < int64(7*24*time.Hour)
		if n.unused {
			s.unusedLRU.pushBack(n)
		} else if n.hot {
			s.hotLRU.pushBack(n)
			s.hotBytes += n.size
		} else {
			s.usedLRU.pushBack(n)
		}
	}
	slices.SortFunc(nodes, func(a, b *entryNode) int { return cmp.Compare(b.saved, a.saved) })
	for _, n := range nodes {
		s.savedList.pushBack(n)
	}
}
