package assetcache

import (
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

	flagUnused uint8 = 1 << 0
	flagFlat   uint8 = 1 << 1

	// Persist access-time updates at most once per minute per key to preserve
	// cross-restart LRU ordering without read-path write amplification.
	touchPersistInterval = int64(time.Minute)
	walCompactMinOps     = 1024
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
	flat   bool
}

type walOp struct {
	op     uint8
	unused bool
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

func (s *Store) removeObjects() error {
	root := filepath.Clean(s.dir)
	return filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			if !entry.IsDir() {
				return ErrMiss
			}
			return nil
		}
		name := entry.Name()
		if entry.IsDir() {
			if filepath.Dir(path) != root || len(name) != 2 {
				return filepath.SkipDir
			}
			_, hi := hexNibble(name[0])
			_, lo := hexNibble(name[1])
			if !hi || !lo {
				return filepath.SkipDir
			}
			return nil
		}
		key := strings.TrimPrefix(name, "p-")
		_, object := parseKey(key)
		if object || (strings.HasPrefix(name, ".asset-") && strings.HasSuffix(name, ".tmp")) {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		return nil
	})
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
// Returns (records, snapGen, needCompact, ok).
func (s *Store) loadPersistentIndex() ([]indexRecord, uint32, bool, bool) {
	if _, err := os.Stat(s.dirtyPath()); !os.IsNotExist(err) && !s.createdMarker.Load() {
		// A successful scan and clean Close retire the inherited marker
		// even when this session never writes a new object.
		if err == nil {
			s.marked.Store(true)
		}
		return nil, 0, false, false
	}
	raw, err := os.ReadFile(s.snapPath())
	if err != nil {
		return nil, 0, false, false
	}
	if len(raw) < snapHeaderLen || string(raw[:4]) != snapMagic {
		return nil, 0, false, false
	}
	if binary.LittleEndian.Uint32(raw[4:8]) != indexVersion {
		return nil, 0, false, false
	}
	headerCRC := binary.LittleEndian.Uint32(raw[20:24])
	if crc32.Checksum(raw[:20], crc32cTable) != headerCRC {
		return nil, 0, false, false
	}
	count := binary.LittleEndian.Uint32(raw[8:12])
	snapGen := binary.LittleEndian.Uint32(raw[12:16])
	bodyCRC := binary.LittleEndian.Uint32(raw[16:20])
	body := raw[snapHeaderLen:]
	if uint64(len(body)) != uint64(count)*snapRecordLen {
		return nil, 0, false, false
	}
	if crc32.Checksum(body, crc32cTable) != bodyCRC {
		return nil, 0, false, false
	}

	records := make([]indexRecord, count)
	var byDigest map[[32]byte]int
	for i := range count {
		off := int(i) * snapRecordLen
		var rec indexRecord
		copy(rec.digest[:], body[off:off+32])
		rec.size = int64(binary.LittleEndian.Uint64(body[off+32 : off+40]))
		rec.saved = int64(binary.LittleEndian.Uint64(body[off+40 : off+48]))
		rec.used = int64(binary.LittleEndian.Uint64(body[off+48 : off+56]))
		rec.unused, rec.flat = decodeFlags(body[off+56])
		if rec.size <= 0 || rec.size > charge(s.policy.MaxEntry+sha256.Size) {
			return nil, 0, false, false
		}
		records[i] = rec
	}

	// Replay optional WAL on top of snapshot only if its generation matches snapGen.
	walRaw, err := os.ReadFile(s.walPath())
	if err != nil {
		if os.IsNotExist(err) {
			return records, snapGen, false, true
		}
		return nil, 0, false, false
	}
	if len(walRaw) < walHeaderLen || string(walRaw[:4]) != walMagic || binary.LittleEndian.Uint32(walRaw[4:8]) != indexVersion {
		return nil, 0, false, false
	}
	walGen := binary.LittleEndian.Uint32(walRaw[8:12])
	if walGen != snapGen {
		// Stale WAL left behind by a crash between snap commit and wal removal.
		return records, snapGen, true, true
	}
	byDigest = make(map[[32]byte]int, len(records)+len(walRaw)/walRecordLen)
	for i := range records {
		byDigest[records[i].digest] = i
	}
	truncated := false
	walBody := walRaw[walHeaderLen:]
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
	return records, snapGen, truncated, true
}

func encodeSnap(records []indexRecord, snapGen uint32) []byte {
	buf := make([]byte, snapHeaderLen+len(records)*snapRecordLen)
	copy(buf[:4], snapMagic)
	binary.LittleEndian.PutUint32(buf[4:8], indexVersion)
	binary.LittleEndian.PutUint32(buf[8:12], uint32(len(records)))
	binary.LittleEndian.PutUint32(buf[12:16], snapGen)
	body := buf[snapHeaderLen:]
	for i, rec := range records {
		off := i * snapRecordLen
		copy(body[off:off+32], rec.digest[:])
		binary.LittleEndian.PutUint64(body[off+32:off+40], uint64(rec.size))
		binary.LittleEndian.PutUint64(body[off+40:off+48], uint64(rec.saved))
		binary.LittleEndian.PutUint64(body[off+48:off+56], uint64(rec.used))
		body[off+56] = encodeFlags(rec.unused, rec.flat)
	}
	binary.LittleEndian.PutUint32(buf[16:20], crc32.Checksum(body, crc32cTable))
	binary.LittleEndian.PutUint32(buf[20:24], crc32.Checksum(buf[:20], crc32cTable))
	return buf
}

func encodeWALRecords(ops []walOp) []byte {
	buf := make([]byte, len(ops)*walRecordLen)
	for i, op := range ops {
		off := i * walRecordLen
		buf[off] = op.op
		buf[off+1] = encodeFlags(op.unused, op.flat)
		copy(buf[off+4:off+36], op.digest[:])
		binary.LittleEndian.PutUint64(buf[off+36:off+44], uint64(op.size))
		binary.LittleEndian.PutUint64(buf[off+44:off+52], uint64(op.saved))
		binary.LittleEndian.PutUint64(buf[off+52:off+60], uint64(op.used))
		binary.LittleEndian.PutUint32(buf[off+60:off+64], crc32.Checksum(buf[off:off+60], crc32cTable))
	}
	return buf
}

// scanDisk performs a fallback directory walk covering both sharded 256-bucket
// directories and legacy flat files in s.dir.
func (s *Store) scanDisk() ([]indexRecord, bool) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return nil, false
	}
	byDigest := make(map[[32]byte]indexRecord, len(entries))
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
		return true
	}

	for _, f := range entries {
		if f.IsDir() {
			name := f.Name()
			if len(name) == 2 {
				hi, ok1 := hexNibble(name[0])
				lo, ok2 := hexNibble(name[1])
				if ok1 && ok2 {
					b := hi<<4 | lo
					sub := filepath.Join(s.dir, name)
					subEntries, err := os.ReadDir(sub)
					if err != nil {
						if os.IsNotExist(err) {
							continue
						}
						return nil, false
					}
					for _, sf := range subEntries {
						if !scanFile(sub, sf, false, b) {
							return nil, false
						}
					}
				}
			}
			continue
		}
		if !scanFile(s.dir, f, true, 0) {
			return nil, false
		}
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
	for n := s.usedLRU.head; n != nil; n = n.lruNext {
		records = append(records, indexRecord{
			digest: n.digest, size: n.size, saved: n.saved, used: n.used, unused: false, flat: n.flat,
		})
	}
	return records
}

func (s *Store) enqueueWALLocked(op walOp) {
	if s.dir == "" || s.closed {
		return
	}
	s.indexDirty = true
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
			}
		} else if len(ops) > 0 {
			err = s.appendWALFile(ops, gen)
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
	}
}

func (s *Store) writeSnapFile(records []indexRecord, snapGen uint32) error {
	data := encodeSnap(records, snapGen)
	return atomicfile.Write(s.snapPath(), data, 0o600)
}

func (s *Store) appendWALFile(ops []walOp, snapGen uint32) (err error) {
	if err := os.MkdirAll(s.indexDir(), 0o700); err != nil {
		return err
	}
	walPath := s.walPath()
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
	_, err = f.Write(encodeWALRecords(ops))
	return err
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
	return true
}

// buildListsLocked rebuilds unusedLRU, usedLRU, and savedList from s.index in
// descending time order (head = newest, tail = oldest).
func (s *Store) buildListsLocked() {
	s.unusedLRU = lruList{}
	s.usedLRU = lruList{}
	s.savedList = savedList{}
	if len(s.index) == 0 {
		return
	}
	var unusedNodes, usedNodes, allNodes []*entryNode
	allNodes = make([]*entryNode, 0, len(s.index))
	for _, n := range s.index {
		n.lruPrev, n.lruNext = nil, nil
		n.savedPrev, n.savedNext = nil, nil
		allNodes = append(allNodes, n)
		if n.unused {
			unusedNodes = append(unusedNodes, n)
		} else {
			usedNodes = append(usedNodes, n)
		}
	}
	slices.SortFunc(unusedNodes, func(a, b *entryNode) int {
		if a.used > b.used {
			return -1
		}
		if a.used < b.used {
			return 1
		}
		return 0
	})
	for _, n := range unusedNodes {
		s.unusedLRU.pushBack(n)
	}
	slices.SortFunc(usedNodes, func(a, b *entryNode) int {
		if a.used > b.used {
			return -1
		}
		if a.used < b.used {
			return 1
		}
		return 0
	})
	for _, n := range usedNodes {
		s.usedLRU.pushBack(n)
	}
	slices.SortFunc(allNodes, func(a, b *entryNode) int {
		if a.saved > b.saved {
			return -1
		}
		if a.saved < b.saved {
			return 1
		}
		return 0
	})
	for _, n := range allNodes {
		s.savedList.pushBack(n)
	}
}
