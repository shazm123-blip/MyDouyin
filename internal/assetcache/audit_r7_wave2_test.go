package assetcache

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func r7Until(t *testing.T, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatal("condition did not become true")
		}
		runtime.Gosched()
	}
}

func TestR7MobileIndexLimitAndStreamingSnapshot(t *testing.T) {
	if indexLimit(32, "android") != 32768 || indexLimit(64, "ios") != 65536 || indexLimit(64, "darwin") != 0 {
		t.Fatal("platform limits")
	}
	p := policy()
	p.Limit = 16 << 20
	dir := t.TempDir()
	s := New(dir, p)
	records := make([]indexRecord, 1053)
	for i := range records {
		d, _ := parseKey(key(i))
		records[i] = indexRecord{digest: d, size: 4096, used: int64(i + 1), saved: int64(i + 1), unused: i%2 == 0, flat: i%3 == 0, hot: i%5 == 1}
	}
	if err := s.writeSnapFile(records, 88); err != nil {
		t.Fatal(err)
	}
	got, gen, _, _, ok := s.loadPersistentIndex()
	if !ok || gen != 88 || len(got) != len(records) {
		t.Fatalf("invalid snapshot %d %d", gen, len(got))
	}
	for i := range records {
		if got[i] != records[i] {
			t.Fatalf("corrupt record %d", i)
		}
	}
	s.Close()

	now := time.Now()
	for i := 1; i <= 8; i++ {
		writeLegacyFile(t, dir, key(i), []byte{byte(i)}, false, now.Add(time.Duration(i-10)*time.Minute))
	}
	s = New(dir, p)
	defer s.Close()
	s.maxEntries = 3
	if st := s.Stats(); st.Used != 3*4096 || len(s.index) != 3 || !s.Contains(key(8)) || s.Contains(key(1)) {
		t.Fatalf("legacy limit: %+v", st)
	}
	if s.PutContext(Speculative(t.Context()), key(9), []byte("no")) {
		t.Fatal("speculation displaced foreground")
	}
	if !s.Put(key(9), []byte("yes")) || len(s.index) != 3 || s.Contains(key(6)) {
		t.Fatal("foreground count eviction")
	}
}

func TestR7ReservationBeforeTempAndRollback(t *testing.T) {
	for _, spec := range []bool{true, false} {
		p := policy()
		if !spec {
			p.Limit = 4096
		}
		s := New(t.TempDir(), p)
		defer s.Close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		if spec {
			ctx = Speculative(ctx)
		}
		d, _ := parseKey(key(1))
		b := &s.bucketMu[d[0]]
		b.Lock()
		var once sync.Once
		unlock := func() { once.Do(b.Unlock) }
		defer unlock()
		done := make(chan bool, 1)
		go func() { done <- s.PutContext(ctx, key(1), []byte("pending")) }()
		pattern := filepath.Join(s.bucketDir(d[0]), ".asset-*.tmp")
		r7Until(t, func() bool { files, _ := filepath.Glob(pattern); return len(files) == 1 })
		s.mu.Lock()
		staged, unused := s.reserved, s.reservedUnused
		s.mu.Unlock()
		if staged != 4096 || (unused == 4096) != spec {
			t.Fatalf("staging %d unused %d", staged, unused)
		}
		other := make(chan bool, 1)
		go func() { other <- s.PutContext(ctx, key(2), []byte("overflow")) }()
		select {
		case ok := <-other:
			if ok {
				t.Fatal("simultaneous overcommit")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("over-budget writer reached the bucket lock")
		}
		cancel()
		unlock()
		if <-done || s.reserved != 0 || s.reservedUnused != 0 || s.reservedEntries != 0 {
			t.Fatal("reservation leaked")
		}
		if !s.Put(key(2), []byte("next")) {
			t.Fatal("quota not restored")
		}
	}
}

func TestR7UnlinkDebtAndBoundedRecovery(t *testing.T) {
	p := policy()
	p.Limit = 4096
	s := New(t.TempDir(), p)
	defer s.Close()
	if !s.Put(key(1), []byte("old")) {
		t.Fatal("seed")
	}
	d, _ := parseKey(key(1))
	path := s.nodePath(s.index[d])
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(path, "occupied")
	if err := os.WriteFile(child, []byte("busy"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.Put(key(2), []byte("denied")) || s.Stats().UnlinkFailedBytes != 4096 {
		t.Fatalf("unaccounted unlink failure %+v", s.Stats())
	}
	if err := os.Remove(child); err != nil {
		t.Fatal(err)
	}
	if !s.Put(key(2), []byte("retry")) || s.Stats().UnlinkFailedBytes != 0 {
		t.Fatal("debt not reclaimed")
	}
}

func TestR7ColdProbeCoalescesAndSeparatesBudgets(t *testing.T) {
	for _, small := range []bool{false, true} {
		dir := t.TempDir()
		want := bytes.Repeat([]byte("x"), 1024)
		now := time.Now()
		writeLegacyFile(t, dir, key(1), want, false, now.Add(-time.Minute))
		s := New(dir, policy())
		defer s.Close()
		entered, release := make(chan struct{}), make(chan struct{})
		var first atomic.Bool
		s.now = func() time.Time {
			if first.CompareAndSwap(false, true) {
				close(entered)
				<-release
			}
			return now
		}
		var once sync.Once
		resume := func() { once.Do(func() { close(release) }) }
		defer resume()
		d, _ := parseKey(key(1))
		preload := &preloadRequest{budget: 4096}
		if small {
			preload.budget = 1
		}
		preloaded := make(chan []byte, 1)
		go func() { buf, _, _ := s.read(key(1), d, true, preload); preloaded <- buf }()
		<-entered
		out := make(chan []byte, 1)
		go func() { buf, _ := s.Get(t.Context(), key(1), nil); out <- buf }()
		r7Until(t, func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.stats.ColdJoined == 1 })
		resume()
		a, b := <-preloaded, <-out
		if !bytes.Equal(b, want) || small && a != nil || !small && (!bytes.Equal(a, b) || &a[0] != &b[0]) {
			t.Fatal("coalescing or budget violation")
		}
		if !small && s.stats.ColdProbes != 1 || s.indexed || len(s.cold) != 0 {
			t.Fatalf("unwanted scan or extra probe %+v", s.stats)
		}
	}
}

func TestR7BoundedRefreshCancelAndForeground(t *testing.T) {
	s := New(t.TempDir(), Policy{Limit: 1 << 20, MaxEntry: 4096, Fresh: time.Minute, Retain: time.Hour})
	defer s.Close()
	now := time.Now()
	s.now = func() time.Time { return now }
	for i := range 10 {
		if !s.Put(key(i), []byte("old")) {
			t.Fatal("seed")
		}
	}
	now = now.Add(2 * time.Minute)
	var started atomic.Int32
	block := func(ctx context.Context) ([]byte, bool, error) {
		started.Add(1)
		<-ctx.Done()
		return nil, false, ctx.Err()
	}
	for i := range 10 {
		source := "a"
		if i == 9 {
			source = "b"
		}
		buf, hit, err := s.GetHit(WithRefreshSource(t.Context(), source), key(i), block)
		if err != nil || !hit || string(buf) != "old" {
			t.Fatal(i, err)
		}
	}
	r7Until(t, func() bool { return started.Load() >= 3 })
	s.mu.Lock()
	count := s.refreshCount
	s.mu.Unlock()
	if count != refreshSlots+refreshQueue+1 || started.Load() != 3 {
		t.Fatalf("in flight %d started %d", count, started.Load())
	}
	get(t, s, 30, body("immediate"), "immediate")
	s.CancelRefreshes()
	s.wg.Wait()
	if len(s.pending) != 0 || s.refreshCount != 0 || len(s.refreshes) != 0 || started.Load() != 3 {
		t.Fatal("orphan or queued refresh started")
	}
	if _, err := s.Get(t.Context(), key(33), nil); !errors.Is(err, ErrMiss) {
		t.Fatal(err)
	}
}

func TestR7IndexBuildAllowsColdReadAndKeepsNode(t *testing.T) {
	dir := t.TempDir()
	w := New(dir, policy())
	if !w.Put(key(1), []byte("seed")) {
		t.Fatal("seed")
	}
	w.Close()

	s := New(dir, policy())
	defer s.Close()
	now := time.Now()
	var first atomic.Bool
	start, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	resume := func() { once.Do(func() { close(release) }) }
	defer resume()
	s.now = func() time.Time {
		if first.CompareAndSwap(false, true) {
			close(start)
			<-release
		}
		return now
	}
	done := make(chan Stats, 1)
	go func() { done <- s.Stats() }()
	select {
	case <-start:
	case <-time.After(2 * time.Second):
		t.Fatal("index load not started")
	}
	read := make(chan []byte, 1)
	go func() { data, _ := s.Get(t.Context(), key(1), nil); read <- data }()
	select {
	case data := <-read:
		if string(data) != "seed" {
			t.Fatal("cold read failed")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("global lock held while building lists")
	}
	d, _ := parseKey(key(1))
	s.mu.Lock()
	node := s.index[d]
	s.mu.Unlock()
	resume()
	st := <-done
	if node == nil || node != s.index[d] || st.Used != 4096 || len(s.index) != 1 {
		t.Fatalf("cold node lost or double-counted %+v", st)
	}
}

func TestR7RefreshAdoptedByForegroundSurvivesSuspend(t *testing.T) {
	p := policy()
	p.Fresh = 0
	s := New(t.TempDir(), p)
	defer s.Close()
	if !s.Put(key(1), []byte("old")) {
		t.Fatal("seed")
	}
	start, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	resume := func() { once.Do(func() { close(release) }) }
	defer resume()
	stale, err := s.Get(t.Context(), key(1), func(ctx context.Context) ([]byte, bool, error) {
		close(start)
		select {
		case <-release:
			return []byte("new"), true, nil
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	})
	if err != nil || string(stale) != "old" {
		t.Fatal(err)
	}
	<-start
	d, _ := parseKey(key(1))
	if err := os.Remove(s.nodePath(s.index[d])); err != nil {
		t.Fatal(err)
	}
	done := make(chan []byte, 1)
	go func() { data, _ := s.Get(t.Context(), key(1), body("duplicate")); done <- data }()
	r7Until(t, func() bool { s.mu.Lock(); defer s.mu.Unlock(); f := s.pending[d]; return f != nil && f.waiters == 1 })
	s.CancelRefreshes()
	resume()
	if data := <-done; string(data) != "new" {
		t.Fatalf("adopted refresh lost %q", data)
	}
}

func TestR7StagingFailureReleasesBothQuotas(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, policy())
	defer s.Close()
	if !s.ensureIndexed() {
		t.Fatal("index")
	}
	d, _ := parseKey(key(1))
	bucket := s.bucketDir(d[0])
	if err := os.WriteFile(bucket, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := Speculative(t.Context())
	if s.PutContext(ctx, key(1), []byte("denied")) || s.reserved != 0 || s.reservedUnused != 0 || s.reservedEntries != 0 {
		t.Fatal("quota leaked")
	}
	if err := os.Remove(bucket); err != nil {
		t.Fatal(err)
	}
	if !s.PutContext(ctx, key(1), []byte("ok")) {
		t.Fatal("speculative retry blocked")
	}
}
