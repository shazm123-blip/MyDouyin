//go:build !tvcore

package core

import (
	"context"
	"errors"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestFanqiePredictionReplay(t *testing.T) {
	for _, tc := range []struct {
		trace        string
		hits, issued int
	}{
		{"AAAAAAAAAAAA", 10, 10}, {"AABAAACAABAA", 5, 8}, {"AAAABBBBCCCC", 4, 8}, {"ABCDEFGHIJKL", 0, 0}, {"ABABABABABAB", 0, 0}, {"AABBCCDDEEFF", 0, 1},
	} {
		var h categoryHistory
		hits, issued := 0, 0
		for _, c := range tc.trace {
			if next := h.predict(); next != "" {
				issued++
				if next == string(c) {
					hits++
				}
			}
			h.Visits = append(h.Visits, categoryVisit{Filter: string(c)})
			h.Visits = h.Visits[max(0, len(h.Visits)-4):]
		}
		if hits != tc.hits || issued != tc.issued {
			t.Errorf("%s: %d hits from %d attempts", tc.trace, hits, issued)
		}
	}
}

func categoryFixture(t *testing.T, dir string, a *catalogFixture) *Core {
	t.Helper()
	return &Core{env: catalogEnv(t, dir), modes: map[Mode]*lazyMode{ModeFanqie: {mode: ModeFanqie, a: a}}}
}

func visitCategory(t *testing.T, c *Core, params string) FeedPage {
	t.Helper()
	r := httptest.NewRequest("GET", "/feed?channel=category&filter=category%3D1014&"+params, nil)
	r.SetPathValue("mode", string(ModeFanqie))
	page, err := c.feed(r)
	if err != nil {
		t.Fatal(err)
	}
	return page.(FeedPage)
}

func trainedCategory(t *testing.T) (*env, *catalogFixture) {
	t.Helper()
	dir := t.TempDir()
	a := &catalogFixture{mode: ModeFanqie, account: "test"}
	for i := range 2 {
		c := categoryFixture(t, dir, a)
		for _, params := range []string{"cache=prefer&prefetch=1", "preview=read", "cache=refresh", "cache=prefer&cursor=app:10", "cache=prefer&preview=save", "cache=prefer"} {
			visitCategory(t, c, params)
		}
		s := c.env.catalog
		h := s.categoryHistory(t.Context(), catalogKey("fq-visits-v1", previewScope(a, "category")))
		if len(h.Visits) != i+1 || c.env.warmCategory(t.Context(), a, "", nil) {
			t.Fatal("duplicate, speculative or same-session visit")
		}
		s.disk.Close()
	}
	return catalogEnv(t, dir), a
}

func TestFanqiePredictionRestartQuotaAndScope(t *testing.T) {
	e, a := trainedCategory(t)
	s := e.catalog
	ctx := t.Context()
	warm := func() bool { return e.warmCategory(ctx, a, "", nil) }
	a.account = "other"
	if warm() {
		t.Fatal("cross-account")
	}
	a.account = "test"
	now := s.now
	s.now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	if warm() {
		t.Fatal("expired")
	}
	s.now = now
	limit := s.disk.Limit()
	used := s.disk.Stats().Used
	s.disk.Resize(used * 6 / 5)
	if warm() {
		t.Fatal("quota")
	}
	s.disk.Resize(limit)
	s.stats.Bytes = s.limit
	if warm() {
		t.Fatal("memory")
	}
	s.stats.Bytes = 0
	// Exercise the network prediction only after the local snapshot expires.
	s.now = func() time.Time { return time.Now().Add(31 * time.Minute) }
	before := a.feeds.Load()
	if !warm() || warm() {
		t.Fatal("expected one prediction")
	}
	p := catalogPage(t, e, a, FeedQuery{Channel: "category", Filter: url.Values{"category": {"1014"}}}, "prefer")
	if !p.HasMore || a.feeds.Load() != before+1 || s.metrics().Hits != 1 {
		t.Fatal("full page not reused")
	}
	s.disk.Close()
	if catalogEnv(t, e.cacheDir).warmCategory(ctx, a, "", nil) {
		t.Fatal("unused prediction reissued")
	}
}

func TestFanqiePredictionForegroundJoin(t *testing.T) {
	for _, fail := range []bool{false, true} {
		e, a := trainedCategory(t)
		e.catalog.now = func() time.Time { return time.Now().Add(31 * time.Minute) }
		started, release := make(chan struct{}), make(chan struct{})
		n := a.feeds.Load()
		a.load = func(i int, q FeedQuery) (FeedPage, error) {
			if int32(i) == n+1 {
				close(started)
				<-release
				if fail {
					return FeedPage{}, errors.New("prefetch failed")
				}
			}
			return FeedPage{Items: []MediaCard{{ID: "123", Source: ModeFanqie, Title: "book"}}}, nil
		}
		done := make(chan bool, 1)
		go func() { done <- e.warmCategory(t.Context(), a, "", nil) }()
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("no warmup")
		}
		joined := make(chan error, 1)
		go func() {
			_, err := e.cachedFeed(t.Context(), ModeFanqie, a, FeedQuery{Channel: "category", Filter: url.Values{"category": {"1014"}}}, "save", "prefer")
			joined <- err
		}()
		deadline := time.Now().Add(time.Second)
		for e.catalog.metrics().Joined == 0 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		close(release)
		if <-done == fail || <-joined != nil || e.catalog.metrics().Joined != 1 {
			t.Fatal("foreground request lost")
		}
		want := n + 1
		if fail {
			want++
		}
		if a.feeds.Load() != want {
			t.Fatal("wrong retry count")
		}
	}
}

func TestFanqieCategorySweepGuard(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeFanqie}
	scope := previewScope(a, "category")
	key := feedIdentity(a.mode, FeedQuery{Channel: "category"}, scope)
	ctx := t.Context()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	filter := url.Values{"category": {"1014"}}
	if e.warmCategory(canceled, a, key, filter) || e.warmCategory(ctx, a, "other", filter) {
		t.Fatal("invalid category owner")
	}
	for _, bad := range []url.Values{{"category": {"a"}}, {"category": {"1", "2"}}, {"category": {"1"}, "q": {"search"}}, {"category": {"1"}, "gender": {"1"}}, {"category": {"1"}, "sort": {"9"}}} {
		if e.warmCategory(ctx, a, key, bad) {
			t.Fatal("unexpected filter")
		}
	}
	if a.feeds.Load() != 0 || !e.warmCategory(ctx, a, key, filter) {
		t.Fatal("valid directory not warmed")
	}
	e.catalog.reset()
	if !e.warmCategory(ctx, a, key, filter) || a.feeds.Load() != 1 {
		t.Fatal("redownloaded snapshot")
	}
	if e.catalog.disk.Contains(catalogKey("last-page", string(a.mode))) {
		t.Fatal("speculation changed last page")
	}
}

func (e *env) warmCategory(ctx context.Context, a adapter, directory string, filter url.Values) bool {
	return e.prepareCategory(ctx, a, directory, filter, false).Warmed
}

func TestFanqieSweepKeepsForegroundSlots(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeFanqie}
	scope := previewScope(a, "category")
	key := feedIdentity(a.mode, FeedQuery{Channel: "category"}, scope)
	s := e.catalog
	s.mu.Lock()
	for i := range 90 {
		s.putLocked(string(rune('A'+i)), []byte("test"), time.Hour, nil)
	}
	s.mu.Unlock()
	filter := url.Values{"category": {"1014"}}
	if !e.warmCategory(t.Context(), a, key, filter) || len(s.entries) != 90 || s.metrics().Evicted != 0 {
		t.Fatal("sweep displaced foreground pages")
	}
	if p := catalogPage(t, e, a, FeedQuery{Channel: "category", Filter: filter}, "read"); len(p.Items) == 0 {
		t.Fatal("overflow page missing on disk")
	}
}

type waitingBook struct {
	*catalogFixture
	started chan struct{}
}

func (a *waitingBook) Feed(ctx context.Context, q FeedQuery) (FeedPage, error) {
	promote, ok := ctx.Value(promoteCatalogKey{}).(chan struct{})
	if !ok {
		return FeedPage{}, errors.New("missing bulk context")
	}
	close(a.started)
	select {
	case <-promote:
		return a.catalogFixture.Feed(ctx, q)
	case <-ctx.Done():
		return FeedPage{}, ctx.Err()
	}
}

func TestFanqieSweepForegroundPromotion(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &waitingBook{&catalogFixture{mode: ModeFanqie}, make(chan struct{})}
	key := feedIdentity(a.mode, FeedQuery{Channel: "category"}, previewScope(a, "category"))
	filter := url.Values{"category": {"1014"}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- e.warmCategory(ctx, a, key, filter) }()
	select {
	case <-a.started:
	case <-ctx.Done():
		t.Fatal("sweep not started")
	}
	p, err := e.cachedFeed(ctx, a.mode, a, FeedQuery{Channel: "category", Filter: filter}, "save", "prefer")
	if !<-done || err != nil || len(p.Items) == 0 || a.feeds.Load() != 1 || e.catalog.metrics().Joined != 1 {
		t.Fatal("lost foreground join", err)
	}
}

func TestFanqiePredictionUsesFreshDiskBeforeNetwork(t *testing.T) {
	e, a := trainedCategory(t)
	before := a.feeds.Load()
	if !e.warmCategory(t.Context(), a, "", nil) || a.feeds.Load() != before {
		t.Fatal("fresh prediction contacted upstream")
	}
}
