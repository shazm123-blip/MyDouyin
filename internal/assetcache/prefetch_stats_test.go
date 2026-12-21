package assetcache

import (
	"context"
	"sync"
	"testing"
)

func TestPrefetchConsumptionCountsActualReadsOnce(t *testing.T) {
	s := New(t.TempDir(), policy())
	defer s.Close()
	ctx := Speculative(t.Context())
	if !s.PutContext(ctx, key(1), []byte("one")) {
		t.Fatal("prefetch")
	}
	if s.CanPrefetch(key(2), 0) || s.PutContext(ctx, key(2), []byte("too many")) || s.CanPrefetch(key(2), 8) {
		t.Fatal("unexpected admission")
	}
	if _, err := s.Get(ctx, key(1), nil); err != nil {
		t.Fatal(err)
	}
	s.Promote(key(1))
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, _ = s.GetHit(cancelled, key(1), nil)
	if a := s.Stats(); a.PrefetchWrites != 1 || a.PrefetchConsumed != 0 || a.AdmissionSkips != 1 || a.Skipped != 1 {
		t.Fatal("metadata and cancelled reads must not count", a)
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if b, hit, err := s.GetHit(t.Context(), key(1), nil); err != nil || !hit || string(b) != "one" {
				t.Errorf("unexpected read: %s %v %v", b, hit, err)
			}
		})
	}
	wg.Wait()
	if a := s.Stats(); a.PrefetchWrites != 1 || a.PrefetchConsumed != 1 {
		t.Fatal("counted repeat reads", a)
	}
}

func TestPrefetchConsumptionExcludesReplacementAndOldFiles(t *testing.T) {
	dir := t.TempDir()
	ctx := Speculative(t.Context())
	s := New(dir, policy())
	if !s.PutContext(ctx, key(1), []byte("one")) || !s.Put(key(1), []byte("new")) {
		t.Fatal("replace unused entry")
	}
	get(t, s, 1, nil, "new")
	if !s.PutContext(ctx, key(2), []byte("two")) {
		t.Fatal("second write")
	}
	if a := s.Stats(); a.PrefetchWrites != 2 || a.PrefetchConsumed != 0 {
		t.Fatal("replacement is not consumption", a)
	}
	s.Close()
	s = New(dir, policy())
	defer s.Close()
	get(t, s, 2, nil, "two")
	if a := s.Stats(); a.PrefetchWrites != 0 || a.PrefetchConsumed != 0 || a.Promoted != 1 {
		t.Fatal("unrelated observation windows", a)
	}
}
