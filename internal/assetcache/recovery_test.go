package assetcache

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecoverUnjournaledObjectsAndClear(t *testing.T) {
	for _, flat := range []bool{false, true} {
		p := policy()
		p.Flat = flat
		dir := t.TempDir()
		s := New(dir, p)
		if !s.Put(key(1), []byte("a")) {
			t.Fatal("seed")
		}
		s.Close()
		s = New(dir, p)
		if !s.Put(key(2), []byte("b")) {
			t.Fatal("write")
		}
		s.indexWg.Wait()
		// Simulate process loss before journal persistence (no Close).
		if err := os.Truncate(s.walPath(), walHeaderLen); err != nil {
			t.Fatal(err)
		}
		r := New(dir+string(os.PathSeparator), p)
		if !flat {
			get(t, r, 2, nil, "b")
			if r.indexed {
				t.Fatal("cold single-key read scanned the directory")
			}
		}
		if st := r.Stats(); st.Used != 8192 {
			t.Fatal(st)
		}
		get(t, r, 2, nil, "b")
		// Even files missing from a legacy snapshot must be removed, including
		// duplicate unused versions, without deleting unrelated data.
		for _, name := range []string{key(3), "p-" + key(3), "keep.txt"} {
			if err := os.WriteFile(filepath.Join(dir, name), append(checksum(key(3), []byte("c")), 'c'), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.Clear(); err != nil {
			t.Fatal(err)
		}
		r.Close()
		if _, err := os.Stat(r.dirtyPath()); !os.IsNotExist(err) {
			t.Fatalf("clean close retained recovery marker: %v", err)
		}
		next := New(dir, p)
		for i := 1; i <= 3; i++ {
			miss(t, next, i)
		}
		if next.Stats().Used != 0 {
			t.Fatal(next.Stats())
		}
		if _, err := os.Stat(filepath.Join(dir, "keep.txt")); err != nil {
			t.Fatal(err)
		}
		next.Close()
	}
}

func TestCancelledExplicitWritesPreserveFetchAndManifest(t *testing.T) {
	s := New(t.TempDir(), policy())
	defer s.Close()
	if !s.Put(key(1), []byte("old")) || !s.PutManifest(key(2), []byte("manifest"), []string{key(1)}) {
		t.Fatal("seed")
	}
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := s.Get(t.Context(), key(3), func(ctx context.Context) ([]byte, bool, error) {
			close(started)
			<-release
			return []byte("fetched"), true, ctx.Err()
		})
		done <- err
	}()
	<-started
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	before := s.Stats()
	if s.PutContext(ctx, key(1), []byte("bad")) || s.PutManifestContext(ctx, key(2), []byte("bad"), []string{key(1)}) || s.PutContext(ctx, key(3), []byte("bad")) || s.Stats().Writes != before.Writes {
		t.Error("cancelled publication changed cache")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	get(t, s, 1, nil, "old")
	get(t, s, 2, nil, "manifest")
	get(t, s, 3, nil, "fetched")
}

func TestJournalFailureRetriedAsSnapshot(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, policy())
	if !s.Put(key(1), []byte("base")) {
		t.Fatal("seed")
	}
	s.Close()
	s = New(dir, policy())
	s.Stats()
	if err := os.Mkdir(s.walPath(), 0700); err != nil {
		t.Fatal(err)
	}
	if !s.Put(key(2), []byte("next")) {
		t.Fatal("put")
	}
	s.indexWg.Wait()
	if s.Stats().WriteErrors == 0 {
		t.Fatal("unreported journal failure")
	}
	if err := os.Remove(s.walPath()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	r := New(dir, policy())
	defer r.Close()
	if r.Stats().Used != 8192 {
		t.Fatal(r.Stats())
	}
	get(t, r, 2, nil, "next")
}

func TestInterruptedColdPromotionRecoversAfterIndexFirst(t *testing.T) {
	for _, crash := range []bool{true, false} {
		dir := t.TempDir()
		s := New(dir, policy())
		if !s.PutContext(Speculative(t.Context()), key(1), []byte("warm")) {
			t.Fatal("seed")
		}
		s.Close()
		cold := New(dir, policy())
		get(t, cold, 1, nil, "warm")
		if cold.indexed {
			t.Fatal("promotion must keep the cold path")
		}
		if !crash {
			// A failed append on cold shutdown must trigger reconciliation too.
			if err := os.Mkdir(cold.walPath(), 0700); err != nil {
				t.Fatal(err)
			}
			cold.Close()
			if cold.stats.WriteErrors != 1 {
				t.Errorf("cold WAL errors = %d", cold.stats.WriteErrors)
			}
			if err := os.Remove(cold.walPath()); err != nil {
				t.Fatal(err)
			}
		}
		reopened := New(dir, policy())
		if st := reopened.Stats(); st.Used != 4096 || st.Unused != 0 {
			t.Errorf("crash=%v: promotion lost: %+v", crash, st)
		}
		get(t, reopened, 1, nil, "warm")
		reopened.Close()
	}
}

func TestRecoveryMarkerBelongsToCurrentSession(t *testing.T) {
	dir := t.TempDir()
	first := New(dir, policy())
	if !first.Put(key(1), []byte("one")) {
		t.Fatal("first write")
	}
	first.Close()
	second := New(dir, policy())
	if !second.Put(key(2), []byte("two")) {
		t.Fatal("second write")
	}
	second.indexWg.Wait()
	first.Close()
	if _, err := os.Stat(second.dirtyPath()); err != nil {
		t.Fatalf("old close removed new recovery marker: %v", err)
	}
	second.Close()
}

func TestColdCloseDoesNotRetireInheritedMarker(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, policy())
	if !s.PutContext(Speculative(t.Context()), key(1), []byte("warm")) {
		t.Fatal("seed")
	}
	s.Close()

	writer := New(dir, policy())
	if !writer.Put(key(2), []byte("unlogged")) {
		t.Fatal("new object")
	}
	writer.indexWg.Wait()
	if err := os.Truncate(writer.walPath(), walHeaderLen); err != nil {
		t.Fatal(err)
	}
	cold := New(dir, policy())
	get(t, cold, 1, nil, "warm")
	cold.Close()
	for _, name := range []string{".keep.tmp", ".asset-123.tmp"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}

	r := New(dir, policy())
	defer r.Close()
	if st := r.Stats(); st.Used != 8192 || st.Unused != 0 {
		t.Fatal(st)
	}
	get(t, r, 2, nil, "unlogged")
	if _, err := os.Stat(filepath.Join(dir, ".asset-123.tmp")); !os.IsNotExist(err) {
		t.Error("stale cache temporary file")
	}
	if _, err := os.Stat(filepath.Join(dir, ".keep.tmp")); err != nil {
		t.Error(err)
	}
}

func TestCancelWhileWaitingForCacheCommit(t *testing.T) {
	s := New(t.TempDir(), policy())
	defer s.Close()
	if !s.Put(key(1), []byte("old")) {
		t.Fatal("seed")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	digest, _ := parseKey(key(1))
	bucket := &s.bucketMu[digest[0]]
	bucket.Lock()
	done := make(chan bool, 1)
	go func() { done <- s.PutContext(ctx, key(1), []byte("new")) }()
	// Wait for a real temporary file so the early cancellation check has
	// already passed, but hold the bucket until the context is cancelled.
	pattern := filepath.Join(s.bucketDir(digest[0]), ".asset-*.tmp")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if files, _ := filepath.Glob(pattern); len(files) > 0 {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			bucket.Unlock()
			<-done
			t.Fatal("write never reached staging")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	bucket.Unlock()
	if <-done || s.Stats().Writes != 1 {
		t.Fatal("cancelled commit replaced the old object")
	}
	get(t, s, 1, nil, "old")
	if files, err := filepath.Glob(pattern); err != nil || len(files) != 0 {
		t.Fatalf("stale temporary files: %v %v", files, err)
	}
}

func TestClearRemovesDirtyMarkerAndColdExpirySetsDirtyMarker(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	pol := policy()
	pol.Retain = time.Hour

	s := New(dir, pol)
	s.now = func() time.Time { return now }
	if !s.Put(key(1), []byte("payload")) {
		t.Fatal("seed")
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.dirtyPath()); !os.IsNotExist(err) {
		t.Fatalf("expected clean Clear to remove dirty marker, err=%v", err)
	}
	if !s.Put(key(2), []byte("expiring")) {
		t.Fatal("seed2")
	}
	s.Close()

	// Cold read of an expired entry unlinks the file and marks dirty even without Close.
	cold := New(dir, pol)
	cold.now = func() time.Time { return now.Add(2 * time.Hour) }
	if _, err := cold.Get(t.Context(), key(2), nil); err != ErrMiss {
		t.Fatalf("expected ErrMiss on expired cold read, got %v", err)
	}
	if _, err := os.Stat(cold.dirtyPath()); err != nil {
		t.Fatalf("expected cold expiry unlink to write dirty marker, err=%v", err)
	}
	// Simulate crash (no Close) and reopen: reconciliation must NOT report key(2) as present.
	reopened := New(dir, pol)
	reopened.now = func() time.Time { return now }
	defer reopened.Close()
	if reopened.Contains(key(2)) {
		t.Fatal("reopened store reported cold-deleted key as present")
	}
}

func TestCancelledForegroundJoinRestoresSpeculativeUnusedBudget(t *testing.T) {
	dir := t.TempDir()
	pol := policy()
	pol.Limit = 20 * 4096 // unused 15% cap = 3 * 4096
	s := New(dir, pol)
	defer s.Close()

	started := make(chan struct{})
	release := make(chan struct{})
	specDone := make(chan error, 1)
	go func() {
		_, err := s.Get(Speculative(t.Context()), key(1), func(ctx context.Context) ([]byte, bool, error) {
			close(started)
			<-release
			return []byte("spec-payload"), true, nil
		})
		specDone <- err
	}()
	<-started

	fgCtx, fgCancel := context.WithCancel(t.Context())
	fgDone := make(chan error, 1)
	go func() {
		_, err := s.Get(fgCtx, key(1), func(ctx context.Context) ([]byte, bool, error) {
			return []byte("fg-fallback"), true, nil
		})
		fgDone <- err
	}()
	// Wait until foreground joins the speculative flight, then cancel it before fetch completes.
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		d, _ := parseKey(key(1))
		f := s.pending[d]
		joined := f != nil && f.visible == 1
		s.mu.Unlock()
		if joined {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("foreground did not join speculative flight")
		}
		time.Sleep(time.Millisecond)
	}
	fgCancel()
	if err := <-fgDone; err != context.Canceled {
		t.Fatalf("fg err = %v, want context.Canceled", err)
	}
	close(release)
	if err := <-specDone; err != nil {
		t.Fatalf("spec err = %v", err)
	}
	if st := s.Stats(); st.Unused == 0 {
		t.Fatalf("expected cancelled foreground join to preserve unused accounting, got %+v", st)
	}
}
