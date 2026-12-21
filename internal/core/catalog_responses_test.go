package core

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"
)

func responseFixture(t *testing.T, a *catalogFixture) *Core {
	t.Helper()
	return &Core{env: catalogEnv(t, t.TempDir()), modes: map[Mode]*lazyMode{a.mode: {mode: a.mode, a: a}}}
}

func requestCatalog(c *Core, mode Mode, params string) (FeedPage, error) {
	r := httptest.NewRequest("GET", "/feed?"+params, nil)
	r.SetPathValue("mode", string(mode))
	result, err := c.feed(r)
	if err != nil {
		return FeedPage{}, err
	}
	return result.(FeedPage), nil
}

func TestCatalogResponseOrigins(t *testing.T) {
	a := &catalogFixture{mode: ModeBili}
	c := responseFixture(t, a)
	c.env.settings = &settingsStore{s: Settings{AdaptiveCache: true}}
	c.env.thumbnails = newThumbnailStore(t.TempDir(), defaultSettings.CacheMiB)
	t.Cleanup(c.env.thumbnails.Close)
	s := c.env.catalog
	now := time.Now()
	s.now = func() time.Time { return now }
	visit := func(params string) FeedPage {
		t.Helper()
		p, err := requestCatalog(c, ModeBili, "channel=rank&"+params)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	check := func(want catalogResponses) {
		t.Helper()
		total := want.Upstream + want.Memory + want.FreshDisk + want.Partial + want.Joined + want.Stale
		if got := c.env.learning.samples; got != int(total) {
			t.Fatalf("learning samples %d, want %d", got, total)
		}
		if got := s.metrics().Responses; got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}

	const read = "preview=read&cache=display"
	const prefer = "preview=save&cache=prefer"
	visit(read) // empty cold probe
	check(catalogResponses{})
	visit(prefer)
	// Isolate the next sample so a normal prefer hit must earn reuse credit.
	c.env.learning.demand[1] = 0
	visit(prefer)
	if demand := c.env.learning.demand[1]; demand < 1.75 {
		t.Fatalf("prefer memory hit missing reuse credit: %v", demand)
	}
	if !visit(read).WarmFresh {
		t.Fatal("fresh snapshot not displayed")
	}
	want := catalogResponses{Upstream: 1, Memory: 1, FreshDisk: 1}
	check(want)
	visit(prefer + "&prefetch=1")
	visit(read + "&prefetch=1")
	visit("preview=save&cache=refresh")
	check(want)
	now = now.Add(16 * time.Minute)
	if visit(read).WarmFresh {
		t.Fatal("expired snapshot")
	}
	want.Stale++
	check(want)
	visit(prefer + "&cursor=next")
	check(want)
	a.load = func(int, FeedQuery) (FeedPage, error) {
		return FeedPage{Items: []MediaCard{{ID: "public", Source: ModeBili}, {ID: "private", Source: ModeYouTube}}}, nil
	}
	visit("preview=save&cache=refresh")
	if p := visit(read); p.WarmFresh || len(p.Items) != 1 {
		t.Fatalf("partial snapshot %+v", p)
	}
	want.Partial++
	check(want)
	a.load = func(int, FeedQuery) (FeedPage, error) { return FeedPage{}, context.Canceled }
	now = now.Add(16 * time.Minute)
	if _, err := requestCatalog(c, ModeBili, "channel=rank&"+prefer); !errors.Is(err, context.Canceled) {
		t.Fatal("expected cancellation", err)
	}
	check(want)
}

func TestCatalogResponseJoined(t *testing.T) {
	started, resume := make(chan struct{}), make(chan struct{})
	a := &catalogFixture{mode: ModeBili, load: func(i int, q FeedQuery) (FeedPage, error) {
		if i == 1 {
			close(started)
			<-resume
		}
		return FeedPage{Items: []MediaCard{{ID: "1", Source: ModeBili}}}, nil
	}}
	c := responseFixture(t, a)
	done := make(chan error, 2)
	visit := func() {
		_, err := requestCatalog(c, ModeBili, "channel=rank&preview=save&cache=prefer")
		done <- err
	}
	go visit()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		close(resume)
		t.Fatal("owner did not start")
	}
	go visit()
	deadline := time.Now().Add(3 * time.Second)
	for c.env.catalog.metrics().Joined == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	close(resume)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if got := c.env.catalog.metrics().Responses; got != (catalogResponses{Upstream: 1, Joined: 1}) || a.feeds.Load() != 1 {
		t.Fatalf("joined response %+v, adapter calls %d", got, a.feeds.Load())
	}
}

func TestCatalogResponseStaticDirectory(t *testing.T) {
	a := &catalogFixture{mode: ModeFanqie, load: func(int, FeedQuery) (FeedPage, error) {
		return FeedPage{Filters: []FilterGroup{{Key: "category", Label: "分类"}}}, nil
	}}
	c := responseFixture(t, a)
	for range 2 {
		if _, err := requestCatalog(c, ModeFanqie, "channel=category&cache=prefer&preview=save"); err != nil {
			t.Fatal(err)
		}
		c.env.catalog.resetMode(ModeFanqie)
	}
	if got := c.env.catalog.metrics().Responses; got != (catalogResponses{Upstream: 1, FreshDisk: 1}) || a.feeds.Load() != 1 {
		t.Fatalf("static directory %+v, adapter calls %d", got, a.feeds.Load())
	}
}
