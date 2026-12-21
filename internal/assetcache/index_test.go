package assetcache

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func writeLegacyFile(t *testing.T, dir, k string, data []byte, unused bool, mod time.Time) string {
	t.Helper()
	name := k
	if unused {
		name = "p-" + k
	}
	p := filepath.Join(dir, name)
	buf := append(checksum(k, data), data...)
	if err := os.WriteFile(p, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	if !mod.IsZero() {
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestLegacyFlatUpgradeAndMigration(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)

	// Seed a directory exactly as produced by the previous flat-layout Store.
	k1, k2, k3 := key(1), key(2), key(3)
	flat1 := writeLegacyFile(t, dir, k1, []byte("legacy-one"), false, now.Add(-3*time.Minute))
	flat2 := writeLegacyFile(t, dir, k2, []byte("legacy-pref"), true, now.Add(-2*time.Minute))
	flat3 := writeLegacyFile(t, dir, k3, []byte("legacy-evict"), false, now.Add(-4*time.Minute))

	p := policy()
	p.Limit = 20 * 4096
	s := New(dir, p)
	s.now = func() time.Time { return now }

	// Cold-start reads must hit legacy flat files without scanning the directory.
	get(t, s, 1, nil, "legacy-one")
	if s.indexed {
		t.Fatal("cold legacy read scanned directory")
	}
	// Speculative read on legacy p-<key> must not promote.
	if b, err := s.Get(Speculative(t.Context()), k2, nil); err != nil || string(b) != "legacy-pref" {
		t.Fatalf("speculative legacy read: %q, %v", b, err)
	}
	if _, err := os.Stat(flat2); err != nil {
		t.Fatalf("speculative read moved legacy p-file: %v", err)
	}
	// Foreground read promotes and migrates legacy p-<key> into its sharded bucket.
	get(t, s, 2, nil, "legacy-pref")
	if _, err := os.Stat(flat2); !os.IsNotExist(err) {
		t.Fatalf("expected legacy p-file removed on promote, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, k2[:2], k2)); err != nil {
		t.Fatalf("expected promoted file in bucket: %v", err)
	}
	// Overwriting legacy flat1 migrates it to bucket and deletes flat1.
	if !s.Put(k1, []byte("migrated-one")) {
		t.Fatal("overwrite legacy key failed")
	}
	if _, err := os.Stat(flat1); !os.IsNotExist(err) {
		t.Fatalf("expected old flat1 removed after overwrite, got %v", err)
	}
	get(t, s, 1, nil, "migrated-one")
	// Legacy flat3 is still readable and counted in Used.
	if st := s.Stats(); st.Used != 3*4096 || st.Unused != 0 {
		t.Fatalf("unexpected stats after migration: %+v", st)
	}
	// Shrinking limit evicts oldest flat3 and removes its legacy flat file.
	s.Resize(2 * 4096)
	if _, err := os.Stat(flat3); !os.IsNotExist(err) {
		t.Fatalf("expected evicted legacy flat3 removed, got %v", err)
	}
	s.Close()

	// Reopening must load cleanly from .index/snap.
	if _, err := os.Stat(filepath.Join(dir, indexSubdir, snapFileName)); err != nil {
		t.Fatalf("expected snap written on Close: %v", err)
	}
	s2 := New(dir, Policy{Limit: 2 * 4096, MaxEntry: 8192, Fresh: time.Hour, Retain: 24 * time.Hour})
	defer s2.Close()
	if st := s2.Stats(); st.Used > 2*4096 || st.Used == 0 {
		t.Fatalf("unexpected stats after restart: %+v", st)
	}
	get(t, s2, 1, nil, "migrated-one")
}

func TestFlatPolicyModeAndExternalDeleteSelfHeal(t *testing.T) {
	dir := t.TempDir()
	p := policy()
	p.Flat = true
	s := New(dir, p)
	if !s.Put(key(1), []byte("flat-a")) || !s.PutContext(Speculative(t.Context()), key(2), []byte("flat-b")) {
		t.Fatal("flat puts failed")
	}
	if _, err := os.Stat(filepath.Join(dir, key(1))); err != nil {
		t.Fatalf("expected flat file for key(1): %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "p-"+key(2))); err != nil {
		t.Fatalf("expected flat p-file for key(2): %v", err)
	}
	s.Close()

	// Reopen: verify persistent index loads in flat mode and self-heals external deletion.
	s2 := New(dir, p)
	defer s2.Close()
	if st := s2.Stats(); st.Used != 8192 || st.Unused != 4096 {
		t.Fatalf("unexpected stats on restart: %+v", st)
	}
	if err := os.Remove(filepath.Join(dir, key(1))); err != nil {
		t.Fatal(err)
	}
	miss(t, s2, 1)
	if st := s2.Stats(); st.Used != 4096 {
		t.Fatalf("expected Used self-healed to 4096, got %+v", st)
	}
	get(t, s2, 2, nil, "flat-b")
	if _, err := os.Stat(filepath.Join(dir, key(2))); err != nil {
		t.Fatalf("expected promoted flat file for key(2): %v", err)
	}
}

func TestRestartPreservesLRUOrder(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)
	s := New(dir, policy())
	s.now = func() time.Time { return now }

	// Fill 9 of 10 slots (1..9). Key 1 has the oldest saved time.
	for i := 1; i <= 9; i++ {
		now = now.Add(time.Second)
		if !s.Put(key(i), []byte("data")) {
			t.Fatalf("Put %d failed", i)
		}
	}
	// Advance past touchPersistInterval and access key 1 so it becomes the MRU entry.
	now = now.Add(2 * time.Minute)
	get(t, s, 1, nil, "data")
	s.Close()

	// Reopen in a fresh Store instance: persistent index must preserve key 1's hot LRU rank.
	s2 := New(dir, policy())
	defer s2.Close()
	s2.now = func() time.Time { return now }
	now = now.Add(time.Second)
	if !s2.Put(key(10), []byte("trigger-trim")) {
		t.Fatal("Put 10 failed")
	}
	// Key 1 must survive; key 2 (oldest untouched) must be evicted.
	get(t, s2, 1, nil, "data")
	miss(t, s2, 2)
}

func TestColdPromotePersistedWithoutInit(t *testing.T) {
	dir := t.TempDir()
	p := policy()
	p.Limit = 20 * 4096
	s := New(dir, p)
	if !s.PutContext(Speculative(t.Context()), key(1), []byte("warm")) {
		t.Fatal("speculative put failed")
	}
	s.Close()

	// Cold restart: foreground Get promotes key(1) while s.indexed remains false, then Close().
	s2 := New(dir, p)
	get(t, s2, 1, nil, "warm")
	if s2.indexed {
		t.Fatal("cold Get unexpectedly indexed pool")
	}
	s2.Close()

	// Third open: WAL replay must know key(1) was promoted (Unused == 0).
	s3 := New(dir, p)
	defer s3.Close()
	if st := s3.Stats(); st.Used != 4096 || st.Unused != 0 {
		t.Fatalf("cold promote lost across restart: %+v", st)
	}
	get(t, s3, 1, nil, "warm")
}

func TestIndexCorruptionAndWALRecovery(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, policy())
	for i := 1; i <= 5; i++ {
		if !s.Put(key(i), []byte("val")) {
			t.Fatalf("Put %d failed", i)
		}
	}
	s.Close()

	// 1. Corrupt snap file completely -> must fall back to disk scan and recover.
	if err := os.WriteFile(filepath.Join(dir, indexSubdir, snapFileName), []byte("corrupted-garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	s2 := New(dir, policy())
	if st := s2.Stats(); st.Used != 5*4096 {
		t.Fatalf("corrupt snap recovery failed: %+v", st)
	}
	for i := 1; i <= 5; i++ {
		get(t, s2, i, nil, "val")
	}
	s2.Close()

	// 2. Append a valid WAL delete for key(1) (matching snapGen) followed by a torn/corrupt tail record.
	snapGen, ok := readSnapGen(filepath.Join(dir, indexSubdir, snapFileName))
	if !ok {
		t.Fatal("expected valid snap header")
	}
	var hdr [walHeaderLen]byte
	copy(hdr[:4], walMagic)
	binary.LittleEndian.PutUint32(hdr[4:8], indexVersion)
	binary.LittleEndian.PutUint32(hdr[8:12], snapGen)
	d1, _ := parseKey(key(1))
	validRec := encodeWALRecords([]walOp{{op: walOpDelete, digest: d1}})
	tornTail := []byte{1, 2, 3, 4, 5, 6, 7}
	walBytes := append(append(hdr[:], validRec...), tornTail...)
	if err := os.WriteFile(filepath.Join(dir, indexSubdir, walFileName), walBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	s3 := New(dir, policy())
	defer s3.Close()
	if st := s3.Stats(); st.Used != 4*4096 {
		t.Fatalf("WAL valid prefix + torn tail recovery failed: %+v", st)
	}
	miss(t, s3, 1)
	get(t, s3, 2, nil, "val")
}

func TestEvictionPriorityExpiredBeforeActive(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)
	s := New(dir, policy()) // Limit = 10*4096, Retain = 24h
	defer s.Close()
	s.now = func() time.Time { return now }

	// Key 1 saved at t=0.
	if !s.Put(key(1), []byte("old-saved")) {
		t.Fatal("Put 1 failed")
	}
	// Keys 2..8 saved at t=12h (so still within Retain at t=25h).
	now = now.Add(12 * time.Hour)
	for i := 2; i <= 8; i++ {
		now = now.Add(time.Second)
		if !s.Put(key(i), []byte("mid")) {
			t.Fatalf("Put %d failed", i)
		}
	}
	// Touch key 1 at t=23h so key 1 has a NEWER `used` timestamp than keys 2..8!
	now = now.Add(11 * time.Hour)
	get(t, s, 1, nil, "old-saved")

	// Add key 9 at t=25h (key 1 is now past Retain=24h, keys 2..8 are still valid).
	now = now.Add(2 * time.Hour)
	if !s.Put(key(9), []byte("nine")) {
		t.Fatal("Put 9 failed")
	}
	// Trigger trim with key 10: expired key 1 MUST be evicted before older-used active key 2.
	if !s.Put(key(10), []byte("ten")) {
		t.Fatal("Put 10 failed")
	}
	miss(t, s, 1)
	get(t, s, 9, nil, "nine")
	get(t, s, 10, nil, "ten")
}

func TestConcurrentStressRace(t *testing.T) {
	dir := t.TempDir()
	p := Policy{
		Limit:    64 * 4096,
		MaxEntry: 16 * 4096,
		Fresh:    50 * time.Millisecond,
		Retain:   time.Hour,
	}
	s := New(dir, p)
	defer s.Close()

	const workers = 12
	const opsPerWorker = 80
	var wg sync.WaitGroup
	var failed atomic.Bool

	for w := range workers {
		wg.Go(func() {
			ctx := context.Background()
			for i := range opsPerWorker {
				// A stale hit can refresh asynchronously after Get returns.
				payload := make([]byte, 2048)
				id := (w*17 + i) % 120
				k := key(id + 1)
				payload[0] = byte(w)
				payload[1] = byte(i)
				switch i % 7 {
				case 0:
					s.Put(k, payload)
				case 1:
					s.PutContext(Speculative(ctx), k, payload)
				case 2:
					_, err := s.Get(ctx, k, nil)
					if err != nil && !errors.Is(err, ErrMiss) {
						t.Errorf("unexpected Get(nil) err: %v", err)
						failed.Store(true)
					}
				case 3:
					_, err := s.Get(ctx, k, func(context.Context) ([]byte, bool, error) {
						return append([]byte(nil), payload...), true, nil
					})
					if err != nil && !errors.Is(err, context.Canceled) {
						t.Errorf("unexpected Get(fetch) err: %v", err)
						failed.Store(true)
					}
				case 4:
					dep := key(((id + 1) % 120) + 1)
					s.PutManifest(k, payload, []string{dep})
				case 5:
					_ = s.Contains(k)
					_ = s.Fresh(k)
					if st := s.Stats(); st.Used > st.Limit {
						t.Errorf("Used exceeded Limit: %+v", st)
						failed.Store(true)
					}
				case 6:
					if w == 0 && i%21 == 0 {
						s.Resize(48 * 4096)
						s.Resize(64 * 4096)
					} else if w == 1 && i%35 == 0 {
						s.Preload([]string{k}, 8192)
					}
				}
			}
		})
	}
	wg.Wait()
	if failed.Load() {
		t.FailNow()
	}
	st := s.Stats()
	if st.Used > st.Limit || st.Used < 0 || st.Unused < 0 {
		t.Fatalf("invalid final stats: %+v", st)
	}
}

func TestCrashAfterSnapWriteIgnoresStaleWAL(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, policy())
	for i := 1; i <= 3; i++ {
		if !s.Put(key(i), []byte("alive")) {
			t.Fatalf("Put %d failed", i)
		}
	}
	s.Close()

	snapGen, ok := readSnapGen(filepath.Join(dir, indexSubdir, snapFileName))
	if !ok || snapGen == 0 {
		t.Fatalf("expected non-zero snapGen, got %d (ok=%v)", snapGen, ok)
	}

	// Simulate a crash right after snap (snapGen) was atomically replaced,
	// leaving behind an old WAL belonging to snapGen-1 that deletes key(1)
	// and puts a nonexistent key(99).
	var hdr [walHeaderLen]byte
	copy(hdr[:4], walMagic)
	binary.LittleEndian.PutUint32(hdr[4:8], indexVersion)
	binary.LittleEndian.PutUint32(hdr[8:12], snapGen-1)
	d1, _ := parseKey(key(1))
	d99, _ := parseKey(key(99))
	staleOps := encodeWALRecords([]walOp{
		{op: walOpDelete, digest: d1},
		{op: walOpPut, digest: d99, size: 4096, saved: time.Now().UnixNano(), used: time.Now().UnixNano()},
	})
	if err := os.WriteFile(filepath.Join(dir, indexSubdir, walFileName), append(hdr[:], staleOps...), 0o600); err != nil {
		t.Fatal(err)
	}

	s2 := New(dir, policy())
	if st := s2.Stats(); st.Used != 3*4096 {
		t.Fatalf("stale WAL polluted snap: %+v", st)
	}
	get(t, s2, 1, nil, "alive")
	miss(t, s2, 99)
	s2.Close()

	// Stale WAL must be cleaned up by compaction on Close.
	if _, err := os.Stat(filepath.Join(dir, indexSubdir, walFileName)); !os.IsNotExist(err) {
		t.Fatalf("expected stale WAL removed after compaction, got %v", err)
	}
}

func TestBucketSubdirPurgedSelfHeals(t *testing.T) {
	dir := t.TempDir()
	p := policy()
	p.Limit = 20 * 4096
	s := New(dir, p)
	defer s.Close()

	k1 := key(1) // bucket "00"
	if !s.Put(k1, []byte("first")) {
		t.Fatal("initial Put failed")
	}
	bucketPath := filepath.Join(dir, k1[:2])
	if _, err := os.Stat(bucketPath); err != nil {
		t.Fatalf("expected bucket dir: %v", err)
	}

	// Simulate OS low-storage cache purge removing the bucket subdirectory while Store is open.
	if err := os.RemoveAll(bucketPath); err != nil {
		t.Fatal(err)
	}
	// Put into the same bucket must self-heal bucketReady and recreate the subdirectory.
	k2 := key(2) // also bucket "00"
	if !s.Put(k2, []byte("healed")) {
		t.Fatalf("Put after bucket purge failed: %+v", s.Stats())
	}
	if st := s.Stats(); st.WriteErrors != 0 {
		t.Fatalf("expected zero WriteErrors on self-heal, got %+v", st)
	}
	get(t, s, 2, nil, "healed")

	// Also verify promoting a legacy flat p-file self-heals if its target bucket dir was purged.
	k3 := key(3) // also bucket "00"
	s2Dir := t.TempDir()
	writeLegacyFile(t, s2Dir, k3, []byte("legacy-warm"), true, time.Now().Add(-time.Minute))
	s2 := New(s2Dir, p)
	defer s2.Close()
	if !s2.Put(k1, []byte("seed-bucket")) {
		t.Fatal("seed Put failed")
	}
	// Purge bucket "00" while bucketReady[0] is cached true; legacy flat p-file is in root.
	if err := os.RemoveAll(filepath.Join(s2Dir, k3[:2])); err != nil {
		t.Fatal(err)
	}
	get(t, s2, 3, nil, "legacy-warm")
	if _, err := os.Stat(filepath.Join(s2Dir, k3[:2], k3)); err != nil {
		t.Fatalf("promote failed to self-heal purged bucket dir: %v", err)
	}
}

func TestColdCorruptReadDoesNotDeleteConcurrentPut(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, policy())
	defer s.Close()

	k1 := key(1)
	d1, _ := parseKey(k1)
	staleTime := time.Now().Add(-10 * time.Minute).Truncate(time.Second)
	bucketDir := filepath.Join(dir, k1[:2])
	if err := os.MkdirAll(bucketDir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(bucketDir, k1)
	if err := os.WriteFile(target, []byte("corrupt-payload-bytes-padding-1234567890"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(target, staleTime, staleTime); err != nil {
		t.Fatal(err)
	}

	// Concurrent valid Put replaces the corrupt file before a delayed cold-read cleanup runs.
	if !s.Put(k1, []byte("fresh-valid")) {
		t.Fatal("fresh Put failed")
	}
	// Delayed cold-start cleanup carrying expectedSeq=0 and staleTime must NOT delete fresh Put.
	s.removeExpiredOrCorrupt(d1, 0, staleTime.UnixNano(), target)
	get(t, s, 1, nil, "fresh-valid")
	if st := s.Stats(); st.Used != 4096 {
		t.Fatalf("fresh entry was wrongly evicted: %+v", st)
	}
}

func TestScanDiskDuplicatePrefersTargetLayout(t *testing.T) {
	dir := t.TempDir()
	k1 := key(1)
	sameMod := time.Now().Add(-5 * time.Minute).Truncate(time.Second)

	// Create identical-mtime flat AND sharded copies (simulating crash before oldPath unlink).
	flatPath := writeLegacyFile(t, dir, k1, []byte("old-flat"), false, sameMod)
	bucketDir := filepath.Join(dir, k1[:2])
	if err := os.MkdirAll(bucketDir, 0o700); err != nil {
		t.Fatal(err)
	}
	bucketPath := filepath.Join(bucketDir, k1)
	if err := os.WriteFile(bucketPath, append(checksum(k1, []byte("new-bucket")), []byte("new-bucket")...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(bucketPath, sameMod, sameMod); err != nil {
		t.Fatal(err)
	}

	s := New(dir, policy())
	defer s.Close()
	if st := s.Stats(); st.Used != 4096 {
		t.Fatalf("expected deduplicated Used=4096, got %+v", st)
	}
	get(t, s, 1, nil, "new-bucket")
	if _, err := os.Stat(flatPath); !os.IsNotExist(err) {
		t.Fatalf("expected duplicate legacy flat file removed, got %v", err)
	}
}

func TestColdPromoteReplacesStaleWAL(t *testing.T) {
	dir := t.TempDir()
	p := policy()
	p.Limit = 20 * 4096
	s := New(dir, p)
	if !s.PutContext(Speculative(t.Context()), key(1), []byte("warm-stale-wal")) {
		t.Fatal("speculative Put failed")
	}
	s.Close()

	snapGen, ok := readSnapGen(filepath.Join(dir, indexSubdir, snapFileName))
	if !ok || snapGen == 0 {
		t.Fatalf("expected valid snapGen, got %d (ok=%v)", snapGen, ok)
	}

	// Plant a stale WAL from snapGen-1 (crash before old WAL removal).
	var hdr [walHeaderLen]byte
	copy(hdr[:4], walMagic)
	binary.LittleEndian.PutUint32(hdr[4:8], indexVersion)
	binary.LittleEndian.PutUint32(hdr[8:12], snapGen-1)
	d99, _ := parseKey(key(99))
	stale := encodeWALRecords([]walOp{{op: walOpPut, digest: d99, size: 4096, saved: time.Now().UnixNano(), used: time.Now().UnixNano()}})
	if err := os.WriteFile(filepath.Join(dir, indexSubdir, walFileName), append(hdr[:], stale...), 0o600); err != nil {
		t.Fatal(err)
	}

	// Cold restart: foreground Get promotes key(1) while s2.indexed remains false, then Close().
	// appendWALFile must truncate the stale snapGen-1 WAL and write a fresh snapGen WAL.
	s2 := New(dir, p)
	get(t, s2, 1, nil, "warm-stale-wal")
	if s2.indexed {
		t.Fatal("cold Get unexpectedly indexed pool")
	}
	s2.Close()

	// Next restart must replay the cold promote cleanly and ignore the truncated stale op.
	s3 := New(dir, p)
	defer s3.Close()
	if st := s3.Stats(); st.Used != 4096 || st.Unused != 0 {
		t.Fatalf("cold promote lost or stale WAL survived: %+v", st)
	}
	get(t, s3, 1, nil, "warm-stale-wal")
	miss(t, s3, 99)
}

func TestCheckpointCleansDirtyAndSurvivesJetsam(t *testing.T) {
	// Nil store Checkpoint is a safe no-op.
	var nilStore *Store
	nilStore.Checkpoint()

	dir := t.TempDir()
	p := policy()
	p.Limit = 20 * 4096
	s := New(dir, p)
	defer s.Close()

	if !s.Put(key(1), []byte("alpha")) || !s.Put(key(2), []byte("beta")) {
		t.Fatal("initial puts failed")
	}
	dirtyFile := filepath.Join(dir, indexSubdir, "dirty")
	if _, err := os.Stat(dirtyFile); err != nil {
		t.Fatalf("expected .index/dirty after Put: %v", err)
	}

	// Checkpoint flushes persistent index and clears .index/dirty without closing s.
	s.Checkpoint()
	if _, err := os.Stat(dirtyFile); !os.IsNotExist(err) {
		t.Fatalf("expected .index/dirty removed after Checkpoint, got err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, indexSubdir, snapFileName)); err != nil {
		t.Fatalf("expected .index/snap created by Checkpoint: %v", err)
	}

	// Simulate iOS jetsam: reopen on dir WITHOUT calling s.Close().
	// ensureSnapshotIndex must succeed cleanly without falling back to scanDisk().
	s2 := New(dir, p)
	defer s2.Close()
	if !s2.ensureSnapshotIndex() {
		t.Fatal("reopened store failed to load persistent index after Checkpoint (would fall back to scanDisk)")
	}
	if !s2.Contains(key(1)) || !s2.Contains(key(2)) {
		t.Fatal("reopened store missing keys after Checkpoint")
	}
	if st := s2.Stats(); st.Used != 2*4096 {
		t.Fatalf("reopened stats Used = %d, want %d", st.Used, 2*4096)
	}

	// Simulate post-resume mutation on the live store s: .index/dirty must be recreated.
	if !s.Put(key(3), []byte("gamma")) {
		t.Fatal("post-checkpoint Put failed")
	}
	if _, err := os.Stat(dirtyFile); err != nil {
		t.Fatalf("expected .index/dirty recreated on post-checkpoint mutation: %v", err)
	}

	// Concurrent Checkpoint with reads/writes must be race-free.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 4; i <= 8; i++ {
			_ = s.Put(key(i), []byte("concurrent"))
			_, _ = s.Get(t.Context(), key(1), nil)
		}
	}()
	go func() {
		defer wg.Done()
		for range 5 {
			s.Checkpoint()
		}
	}()
	wg.Wait()

	// Final Checkpoint clears dirty again and persists all mutations cleanly.
	s.Checkpoint()
	if _, err := os.Stat(dirtyFile); !os.IsNotExist(err) {
		t.Fatalf("expected .index/dirty removed after final Checkpoint, got err=%v", err)
	}
	s3 := New(dir, p)
	defer s3.Close()
	if !s3.ensureSnapshotIndex() {
		t.Fatal("s3 failed to load persistent index after second Checkpoint")
	}
	if !s3.Contains(key(3)) || !s3.Contains(key(8)) {
		t.Fatal("s3 missing post-resume keys after second Checkpoint")
	}

	// Checkpoint on a closed store is a safe no-op.
	s.Close()
	s.Checkpoint()
}
