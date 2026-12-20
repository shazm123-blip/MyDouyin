package assetcache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
