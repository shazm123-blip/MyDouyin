package core

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"douyin/internal/assetcache"
)

func TestSharedCardLifetimeAndIsolation(t *testing.T) {
	p := FeedPage{Items: []MediaCard{{Source: ModeBili, ID: "one", Extra: map[string]any{"key": "original"}}}}
	a := shareFeed("account", p)
	p.Items[0].Badge = "tag"
	b := shareFeed("account", p)
	if a.items[0].card != b.items[0].card || a.items[0].badge != "" || b.items[0].badge != "tag" {
		t.Fatal("template sharing or overlay")
	}
	if a.items[0].card == shareFeed("other", p).items[0].card {
		t.Fatal("cross-account reuse")
	}
	p.Items[0].Extra["key"] = "changed"
	if a.items[0].card == shareFeed("account", p).items[0].card {
		t.Fatal("stale template")
	}
	var hit FeedPage
	if err := (catalogEntry{page: a}).decode(&hit); err != nil {
		t.Fatal(err)
	}
	hit.Items[0].Extra["key"] = "caller"
	if b.items[0].card.Extra["key"] != "original" {
		t.Fatal("caller mutation leaked")
	}
}

func TestCatalogRevalidationPreservesHardExpiry(t *testing.T) {
	dir := t.TempDir()
	start := time.Now()
	a := &catalogFixture{mode: ModeBili, account: "A"}
	fail := false
	a.load = func(int, FeedQuery) (FeedPage, error) {
		if fail {
			return FeedPage{}, errors.New("offline")
		}
		return FeedPage{Items: []MediaCard{{Source: a.mode, ID: "one"}}}, nil
	}
	q := FeedQuery{Channel: "rank"}
	ctx := assetcache.Speculative(t.Context())
	for _, step := range []struct {
		minute                int
		fresh, offline, empty bool
	}{
		{0, false, false, true}, {16, false, true, false}, {17, false, false, false}, {18, true, false, false}, {1439, false, false, false}, {1440, false, false, true},
	} {
		e := catalogEnv(t, dir)
		e.catalog.now = func() time.Time { return start.Add(time.Duration(step.minute) * time.Minute) }
		p, err := e.cachedFeed(ctx, a.mode, a, q, "read", "")
		if err != nil || p.WarmFresh != step.fresh || (len(p.Items) == 0) != step.empty {
			t.Fatalf("%+v: %+v %v", step, p, err)
		}
		fail = step.offline
		if !p.WarmFresh {
			_, err = e.cachedFeed(ctx, a.mode, a, q, "save", "prefer")
			if (err != nil) != fail {
				t.Fatal(err)
			}
		}
		e.catalog.disk.Close()
	}
	if a.feeds.Load() != 5 {
		t.Fatal(a.feeds.Load())
	}
}

func TestCatalogSlowPublisherAllowsOtherHits(t *testing.T) {
	s := catalogEnv(t, t.TempDir()).catalog
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	load := func(ctx context.Context, m Mode, publish func(int, []byte)) (int, error) {
		return catalogLoadMode(ctx, s, m, string(m), func() time.Duration { return time.Hour }, false, func() bool { return true },
			func() (int, error) { return 42, nil }, func(int) bool { return true }, publish, nil)
	}
	if _, err := load(t.Context(), ModeBili, nil); err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(done)
		_, _ = load(t.Context(), ModeFanqie, func(int, []byte) { close(started); <-release })
	}()
	<-started
	hit := make(chan bool, 1)
	go func() {
		v, err := load(t.Context(), ModeBili, nil)
		hit <- v == 42 && err == nil && s.metrics().Hits == 1
	}()
	select {
	case ok := <-hit:
		if !ok {
			t.Error("lost hot page")
		}
	case <-time.After(2 * time.Second):
		t.Error("blocked by unrelated disk write")
	}
	close(release)
	<-done
}

func TestCatalogResetFencesQueuedPublication(t *testing.T) {
	s := catalogEnv(t, t.TempDir()).catalog
	var writer sync.Mutex
	writer.Lock()
	s.publishers.Store(ModeBili, &writer)
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := catalogLoadMode(t.Context(), s, ModeBili, "queued", func() time.Duration { return time.Hour },
			false, func() bool { return true }, func() (int, error) { return 1, nil },
			func(int) bool { close(ready); return true },
			func(int, []byte) { t.Error("published a response from the old session") }, nil)
		done <- err
	}()
	<-ready
	s.resetMode(ModeBili)
	writer.Unlock()
	if err := <-done; !errors.Is(err, context.Canceled) || len(s.entries) != 0 {
		t.Fatalf("queued response survived reset: %v", err)
	}
}
