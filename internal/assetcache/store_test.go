package assetcache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func key(i int) string { return fmt.Sprintf("%064x", i) }
func policy() Policy {
	return Policy{Limit: 10 * 4096, MaxEntry: 8192, Fresh: time.Hour, Retain: 24 * time.Hour}
}
func body(b string) Fetch {
	return func(context.Context) ([]byte, bool, error) { return []byte(b), true, nil }
}
func get(t *testing.T, s *Store, i int, fetch Fetch, want string) {
	t.Helper()
	b, err := s.Get(t.Context(), key(i), fetch)
	if string(b) != want || err != nil {
		t.Fatalf("key %d = %q, %v", i, b, err)
	}
}
func miss(t *testing.T, s *Store, i int) {
	t.Helper()
	if _, err := s.Get(t.Context(), key(i), nil); !errors.Is(err, ErrMiss) {
		t.Fatalf("key %d: want miss, got %v", i, err)
	}
}

func TestRestartCorruptionAndClear(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, policy())
	get(t, s, 1, body("one"), "one")
	get(t, s, 2, body("two"), "two")
	s.Close()
	s = New(dir, policy())
	defer s.Close()
	get(t, s, 1, nil, "one")
	if s.indexed {
		t.Fatal("reading a preview scanned the pool")
	}
	// Valid data with another resource's digest is still corrupt.
	b, err := os.ReadFile(filepath.Join(dir, key(1)[:2], key(1)))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, key(2)[:2], key(2)), b, 0600); err != nil {
		t.Fatal(err)
	}
	miss(t, s, 2)
	get(t, s, 2, body("repair"), "repair")
	if _, err = s.Get(t.Context(), "../bad", body("bad")); !errors.Is(err, ErrMiss) {
		t.Fatal(err)
	}
	if s.Stats().Used != 8192 {
		t.Fatal(s.Stats())
	}
	if err = s.Clear(); err != nil {
		t.Fatal(err)
	}
	miss(t, s, 1)
	if s.Stats().Used != 0 {
		t.Fatal(s.Stats())
	}
}

func TestFreshStaleAndHardExpiry(t *testing.T) {
	s := New(t.TempDir(), policy())
	defer s.Close()
	now := time.Now()
	s.now = func() time.Time { return now }
	get(t, s, 1, body("old"), "old")
	now = now.Add(59 * time.Minute)
	get(t, s, 1, body("unexpected"), "old")
	now = now.Add(time.Minute)
	get(t, s, 1, nil, "old")
	if s.Stats().Fetches != 1 {
		t.Fatal("local preview fetched")
	}
	allow := make(chan struct{})
	refresh := func(ctx context.Context) ([]byte, bool, error) {
		select {
		case <-allow:
			return []byte("new"), true, nil
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
	get(t, s, 1, refresh, "old")
	get(t, s, 1, refresh, "old")
	close(allow)
	s.wg.Wait()
	get(t, s, 1, nil, "new")
	now = now.Add(time.Hour)
	get(t, s, 1, func(context.Context) ([]byte, bool, error) { return nil, false, errors.New("offline") }, "new")
	s.wg.Wait()
	get(t, s, 1, nil, "new")
	if st := s.Stats(); st.Fetches != 3 || st.Joined != 1 || st.Writes != 2 {
		t.Fatal(st)
	}
	now = now.Add(23 * time.Hour)
	miss(t, s, 1)
}

func TestSharedCancellationAndLateWrite(t *testing.T) {
	s := New(t.TempDir(), policy())
	defer s.Close()
	started, release := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 2)
	fetch := func(work context.Context) ([]byte, bool, error) {
		close(started)
		select {
		case <-release:
			return []byte("ok"), true, nil
		case <-work.Done():
			return nil, false, work.Err()
		}
	}
	go func() { _, err := s.Get(ctx, key(1), fetch); done <- err }()
	<-started
	go func() {
		b, err := s.Get(t.Context(), key(1), body("duplicate"))
		if string(b) != "ok" {
			err = fmt.Errorf("second consumer %q: %v", b, err)
		}
		done <- err
	}()
	deadline := time.Now().Add(3 * time.Second)
	for s.Stats().Joined != 1 {
		if time.Now().After(deadline) {
			t.Fatal("requests never joined")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	get(t, s, 1, nil, "ok")

	started, release = make(chan struct{}), make(chan struct{})
	go func() {
		_, err := s.Get(t.Context(), key(2), func(context.Context) ([]byte, bool, error) {
			close(started)
			<-release
			return []byte("late"), true, nil
		})
		done <- err
	}()
	<-started
	err := s.Clear()
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	miss(t, s, 2)
}

func TestLastConsumerCancelsUpstream(t *testing.T) {
	s := New(t.TempDir(), policy())
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := s.Get(ctx, key(1), func(work context.Context) ([]byte, bool, error) {
		cancel()
		<-work.Done()
		return []byte("obsolete"), true, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	s.wg.Wait()
	miss(t, s, 1)
}

func TestBoundedPool(t *testing.T) {
	s := New(t.TempDir(), policy())
	defer s.Close()
	now := time.Now()
	s.now = func() time.Time { return now }
	for i := 1; i <= 9; i++ {
		now = now.Add(time.Second)
		get(t, s, i, body("data"), "data")
	}
	now = now.Add(time.Second)
	get(t, s, 1, nil, "data")
	get(t, s, 10, body("new"), "new")
	miss(t, s, 2)
	get(t, s, 1, nil, "data")
	if st := s.Stats(); st.Used != 7*4096 || st.Evictions != 3 {
		t.Fatal(st)
	}
	get(t, s, 11, func(context.Context) ([]byte, bool, error) { return []byte("unsafe"), false, nil }, "unsafe")
	miss(t, s, 11)
	big := string(make([]byte, 8193))
	get(t, s, 12, body(big), big)
	miss(t, s, 12)
	var wg sync.WaitGroup
	for i := 20; i < 60; i++ {
		wg.Go(func() {
			if _, err := s.Get(t.Context(), key(i), body("data")); err != nil {
				t.Error(err)
			}
			if st := s.Stats(); st.Used > st.Limit {
				t.Error(st)
			}
		})
	}
	wg.Wait()
	st := s.Stats()
	count := 0
	err := filepath.WalkDir(s.dir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == indexSubdir {
				return filepath.SkipDir
			}
			return nil
		}
		count++
		return nil
	})
	if err != nil || int64(count)*4096 != st.Used {
		t.Fatalf("files %d stats %+v err %v", count, st, err)
	}
}

func TestPutFencesOlderFetch(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, policy())
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := s.Get(t.Context(), key(1), func(context.Context) ([]byte, bool, error) {
			close(started)
			<-release
			return []byte("old"), true, nil
		})
		done <- err
	}()
	<-started
	saved := s.Put(key(1), []byte("new"))
	close(release)
	if err := <-done; !saved || !errors.Is(err, context.Canceled) {
		t.Fatalf("publication %v, older fetch %v", saved, err)
	}
	s.Close()
	if s.Put(key(2), []byte("closed")) {
		t.Fatal("wrote after close")
	}
	s = New(dir, policy())
	defer s.Close()
	get(t, s, 1, nil, "new")
	miss(t, s, 2)
}

func TestLocalPreloadResizeAndOverwrite(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, policy())
	s.Put(key(1), []byte("old"))
	s.Put(key(2), []byte(key(1)))
	s.Close()
	s = New(dir, policy())
	defer s.Close()
	s.Preload([]string{key(2)}, 2)
	s.wg.Wait()
	if len(s.warm) != 0 || s.indexed {
		t.Fatal("warmup exceeded budget or scanned directory")
	}
	s.Preload([]string{key(2)}, 3)
	s.wg.Wait()
	if s.stats.Preloaded != 1 || s.indexed {
		t.Fatal("local warmup failed")
	}
	get(t, s, 1, nil, "old")
	if s.stats.WarmHits != 1 || len(s.warm) != 0 {
		t.Fatal("warm hit should release buffer")
	}
	s.Preload([]string{key(2)}, 3)
	s.wg.Wait()
	s.Put(key(1), []byte("new"))
	get(t, s, 1, nil, "new")
	for i := 3; i < 8; i++ {
		s.Put(key(i), []byte("data"))
	}
	s.Resize(4 * 4096)
	if got := s.Stats(); got.Limit != 4*4096 || got.Used > 3*4096 || got.Evictions == 0 {
		t.Fatalf("shrink %+v", got)
	}
}

func TestCatalogManifestMissingDependency(t *testing.T) {
	s := New(t.TempDir(), policy())
	defer s.Close()
	if !s.Put(key(1), []byte("old")) || s.PutManifest(key(1), []byte("bad"), []string{key(2)}) {
		t.Fatal("lost published version")
	}
	get(t, s, 1, nil, "old")
	if !s.Put(key(2), []byte("cards")) || !s.PutManifest(key(1), []byte("new"), []string{key(2)}) {
		t.Fatal("publish")
	}
	get(t, s, 1, nil, "new")
	if s.Stats().Used != 8192 {
		t.Fatal("incorrect charge")
	}
}

func TestUnusedPrefetchLimitRestartAndPromotion(t *testing.T) {
	dir := t.TempDir()
	p := policy()
	p.Limit = 20 * 4096
	s := New(dir, p)
	ctx := Speculative(t.Context())
	for i := range 3 {
		if !s.PutContext(ctx, key(i), []byte{1}) {
			t.Fatal(i)
		}
	}
	if s.PutContext(ctx, key(3), []byte{1}) || s.Stats().Unused != 3*4096 {
		t.Fatal("15% cap", s.Stats())
	}
	s.Close()
	s = New(dir, p)
	defer s.Close()
	if _, err := s.Get(ctx, key(0), nil); err != nil || s.Stats().Unused != 3*4096 {
		t.Fatal("background read promoted", err)
	}
	if _, err := s.Get(t.Context(), key(0), nil); err != nil || s.Stats().Unused != 2*4096 || s.Stats().Promoted != 1 {
		t.Fatal("not promoted", err)
	}
	if !s.PutContext(ctx, key(3), []byte{1}) {
		t.Fatal("quota not reclaimed")
	}
	s.Resize(10 * 4096)
	if s.Stats().Unused > 4096 || !s.Contains(key(0)) {
		t.Fatal("resize", s.Stats())
	}
	for i := 4; i < 11; i++ {
		s.Put(key(i), []byte{1})
	}
	if _, err := s.Get(t.Context(), key(0), nil); err != nil {
		t.Fatal(err)
	}
	s.Put(key(11), []byte{1})
	if s.Stats().Unused != 0 || !s.Contains(key(0)) {
		t.Fatal("unused entries must go first", s.Stats())
	}
	if err := s.Clear(); err != nil || s.Stats().Used != 0 {
		t.Fatal("clear", err)
	}
}

func TestUnusedPrefetchFetchDoesNotCrowdOutForeground(t *testing.T) {
	s := New(t.TempDir(), policy())
	defer s.Close()
	for i := range 2 {
		data, err := s.Get(Speculative(t.Context()), key(i), body("ok"))
		if err != nil || string(data) != "ok" {
			t.Fatal(err)
		}
	}
	if s.Stats().Unused != 4096 || s.Stats().Skipped != 1 || s.Contains(key(1)) {
		t.Fatal(s.Stats())
	}
	if !s.Put(key(1), []byte("foreground")) {
		t.Fatal("foreground bypassed")
	}
}

func TestExpiryBelowQuotaRespectsRetain(t *testing.T) {
	p := policy()
	p.Limit = 100 * 4096
	s := New(t.TempDir(), p)
	defer s.Close()
	now := time.Now()
	s.now = func() time.Time { return now }
	for i := 1; i <= 20; i++ {
		if !s.Put(key(i), []byte("old")) {
			t.Fatal(i)
		}
	}
	now = now.Add(time.Hour)
	if !s.Put(key(21), []byte("still usable")) {
		t.Fatal("stale seed")
	}
	now = now.Add(23 * time.Hour)
	if s.Contains(key(1)) || s.Fresh(key(21)) || !s.Contains(key(21)) {
		t.Fatal("age checks")
	}
	if st := s.Stats(); st.Evictions != 16 || st.Used != 5*4096 {
		t.Fatal(st)
	}
	if !s.Put(key(22), []byte("new")) {
		t.Fatal("write")
	}
	if st := s.Stats(); st.Evictions != 20 || st.Used != 2*4096 {
		t.Fatal(st)
	}
	get(t, s, 21, nil, "still usable")
	if _, err := os.Stat(filepath.Join(s.dir, key(1)[:2], key(1))); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	now = now.Add(-25 * time.Hour)
	if s.Fresh(key(22)) || s.Contains(key(22)) {
		t.Fatal("future entry accepted")
	}
}

func TestSpeculativeHitPreservesForegroundWarmBuffer(t *testing.T) {
	s := New(t.TempDir(), policy())
	defer s.Close()
	if !s.Put(key(1), []byte("data")) || !s.Put(key(2), []byte(key(1))) {
		t.Fatal("seed")
	}
	s.Preload([]string{key(2)}, 4)
	s.wg.Wait()
	if b, err := s.Get(Speculative(t.Context()), key(1), nil); err != nil || string(b) != "data" {
		t.Fatal(err)
	}
	get(t, s, 1, nil, "data")
	if s.Stats().WarmHits != 2 || len(s.warm) != 0 {
		t.Fatal(s.Stats())
	}
}

func TestManifestProtectsOldestDependencyDuringTrim(t *testing.T) {
	s := New(t.TempDir(), policy())
	defer s.Close()
	for i := 1; i <= 9; i++ {
		if !s.Put(key(i), []byte("data")) {
			t.Fatal(i)
		}
	}
	if !s.PutManifest(key(10), []byte("page"), []string{key(1)}) {
		t.Fatal("evicted own dependency")
	}
	get(t, s, 1, nil, "data")
	get(t, s, 10, nil, "page")
	miss(t, s, 2)
}

func TestJournalCloseReplaysIncrementally(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, policy())
	if !s.Put(key(1), []byte("a")) {
		t.Fatal("seed")
	}
	s.Close()
	gen, ok := readSnapGen(s.snapPath())
	if !ok {
		t.Fatal("missing base")
	}
	for i := 2; i <= 5; i++ {
		s = New(dir, policy())
		if !s.Put(key(i), []byte("b")) {
			t.Fatal(i)
		}
		s.Close()
		if g, ok := readSnapGen(s.snapPath()); !ok || g != gen {
			t.Fatal("unnecessary full snapshot", g)
		}
	}
	s = New(dir, policy())
	defer s.Close()
	if st := s.Stats(); st.Used != 5*4096 || s.walOps != 4 {
		t.Fatal(st, s.walOps)
	}
	get(t, s, 1, nil, "a")
	get(t, s, 5, nil, "b")
}

func TestHotSurvivesScanAndRestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	open := func() *Store {
		s := New(dir, policy())
		s.now = func() time.Time { return now }
		t.Cleanup(s.Close)
		return s
	}
	s := open()
	for i := range 5 {
		if !s.Put(key(i), []byte("data")) {
			t.Fatal(i)
		}
	}
	now = now.Add(2 * time.Minute)
	get(t, s, 0, nil, "data")
	if _, err := s.Get(Speculative(t.Context()), key(1), nil); err != nil {
		t.Fatal(err)
	}
	if s.hotBytes != 4096 {
		t.Fatalf("speculation heated cache: %d", s.hotBytes)
	}
	s.Close()
	s = open()
	for i := 5; i < 80; i++ {
		now = now.Add(time.Second)
		if !s.Put(key(i), []byte("data")) {
			t.Fatal(i)
		}
	}
	if !s.Contains(key(0)) || s.Contains(key(1)) || s.hotBytes != 4096 {
		t.Fatal("lost protected item or retained one-shot data")
	}
	for i := 80; i < 93; i++ {
		if !s.Put(key(i), []byte("data")) {
			t.Fatal(i)
		}
		now = now.Add(2 * time.Minute)
		get(t, s, i, nil, "data")
		if s.hotBytes > policy().Limit*3/5 {
			t.Fatal("unbounded hot segment")
		}
	}
	if s.Contains(key(0)) || !s.Contains(key(92)) {
		t.Fatal("old favorites never displaced")
	}
	s.Resize(4 * 4096)
	if s.hotBytes > 2*4096 {
		t.Fatal("quota change did not demote hot entries")
	}
}

func TestStoreReplaceOversizedPreservesOtherEntries(t *testing.T) {
	p := Policy{Limit: 4 * 4096, MaxEntry: 3 * 4096, Fresh: time.Hour, Retain: 2 * time.Hour}
	s := New(t.TempDir(), p)
	defer s.Close()

	// Seed key(2) (1 block = 4 KiB) and key(1) (2 blocks = 8 KiB).
	// Total used = 12 KiB <= 90% of 16 KiB (14.4 KiB), so both stay resident.
	twoBlocks := make([]byte, 5000)
	threeBlocks := make([]byte, 9000)
	if !s.Put(key(2), []byte("keep")) || !s.Put(key(1), twoBlocks) {
		t.Fatal("seed")
	}
	// Replacing key(1) with a 3-block payload requires 2 + 3 = 5 blocks > Limit (4 blocks).
	// It must fail fast without evicting unrelated key(2).
	if s.Put(key(1), threeBlocks) {
		t.Fatal("expected oversized replacement to fail")
	}
	get(t, s, 2, nil, "keep")
}

func TestStoreColdReadDoesNotResurrectEvictedEntry(t *testing.T) {
	dir := t.TempDir()
	p := Policy{Limit: 3 * 4096, MaxEntry: 4096, Fresh: time.Hour, Retain: 2 * time.Hour}
	s := New(dir, p)
	for i := range 3 {
		if !s.Put(key(i), []byte("val")) {
			t.Fatal(i)
		}
	}
	s.Close()

	// Reopen with smaller limit (1 block) so ensureIndexed will evict 2 keys.
	small := p
	small.Limit = 4096
	r := New(dir, small)
	defer r.Close()

	// Exercise concurrent cold reads racing with ensureIndexed / Put.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 20 {
			for i := range 3 {
				_, _ = r.Get(t.Context(), key(i), nil)
			}
		}
	}()
	_ = r.Stats()
	<-done

	if st := r.Stats(); st.Used > small.Limit {
		t.Fatalf("cold-read race resurrected evicted entry past limit: used=%d limit=%d", st.Used, small.Limit)
	}
}

func TestStoreGetHitReportsHitVsFetch(t *testing.T) {
	s := New(t.TempDir(), policy())
	defer s.Close()

	data, hit, err := s.GetHit(t.Context(), key(10), func(context.Context) ([]byte, bool, error) {
		return []byte("fresh"), true, nil
	})
	if err != nil || hit || string(data) != "fresh" {
		t.Fatalf("first GetHit = (%q, %v, %v), want (fresh, false, nil)", data, hit, err)
	}

	data, hit, err = s.GetHit(t.Context(), key(10), func(context.Context) ([]byte, bool, error) {
		t.Fatal("should not fetch on warm hit")
		return nil, false, nil
	})
	if err != nil || !hit || string(data) != "fresh" {
		t.Fatalf("second GetHit = (%q, %v, %v), want (fresh, true, nil)", data, hit, err)
	}
}

func TestStoreConcurrentPromoteAndWriteRespectQuota(t *testing.T) {
	p := Policy{Limit: 12 * 4096, MaxEntry: 4096, Fresh: time.Hour, Retain: 2 * time.Hour}
	s := New(t.TempDir(), p)
	defer s.Close()

	// Seed speculative items and concurrently promote + write new items across buckets.
	for i := range 20 {
		s.PutContext(Speculative(t.Context()), key(i), []byte("spec"))
	}
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 25 {
				k := key(id*25 + i)
				_, _ = s.Get(t.Context(), key(i%20), nil)
				s.Put(k, []byte("fg-payload"))
			}
		}(g)
	}
	wg.Wait()
	if st := s.Stats(); st.Used > p.Limit {
		t.Fatalf("concurrent off-lock Rename exceeded quota: used=%d limit=%d", st.Used, p.Limit)
	}
}

func TestStoreConcurrentPromoteClearAndClose(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, policy())
	for i := range 32 {
		s.PutContext(Speculative(t.Context()), key(i), []byte("payload-promote"))
	}
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := range 64 {
			s.Promote(key(i % 32))
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 32 {
			s.PutContext(Speculative(t.Context()), key(100+i), []byte("spec"))
		}
	}()
	go func() {
		defer wg.Done()
		time.Sleep(time.Millisecond)
		_ = s.Clear()
	}()
	wg.Wait()
	s.Close()
}

func TestStoreScanDiskReapsLeftoverTrash(t *testing.T) {
	dir := t.TempDir()
	trashDir := filepath.Join(dir, ".trash-999999")
	if err := os.MkdirAll(filepath.Join(trashDir, "aa"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(trashDir, "aa", "dead"), []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(dir, policy())
	defer s.Close()
	_ = s.Stats()
	if _, err := os.Stat(trashDir); !os.IsNotExist(err) {
		t.Fatalf("expected scanDisk to reap leftover .trash dir, stat err=%v", err)
	}
}

func TestStoreClearFlatObjectsAsyncTrash(t *testing.T) {
	dir := t.TempDir()
	p := policy()
	p.Flat = true
	s := New(dir, p)
	for i := range 10 {
		s.Put(key(i), []byte("catalog-flat-payload"))
	}
	if s.Stats().Used == 0 {
		t.Fatal("expected non-zero usage before Clear")
	}
	if err := s.Clear(); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	if st := s.Stats(); st.Used != 0 {
		t.Fatalf("expected empty store after Clear, got %+v", st)
	}
	s.Close()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".trash-") {
			t.Fatalf("expected async trash directory to be removed before Close returned: %s", e.Name())
		}
	}
}
