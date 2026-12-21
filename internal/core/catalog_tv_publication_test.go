package core

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"douyin/internal/assetcache"
)

func tvPublicationFixture(t *testing.T) (*env, *catalogFixture, *time.Time, *string) {
	t.Helper()
	e := catalogEnv(t, t.TempDir())
	now := time.Now()
	e.catalog.now = func() time.Time { return now }
	title := "movie"
	a := &catalogFixture{mode: ModeTVBox, account: "A"}
	a.load = func(i int, q FeedQuery) (FeedPage, error) {
		return FeedPage{Shelves: []Shelf{
			{ID: "history", Items: []MediaCard{{Source: ModeTVBox, ID: strconv.Itoa(i)}}},
			{ID: "disc-film", Items: []MediaCard{{Source: ModeTVBox, ID: "id", Title: title, ProgressSec: i, Extra: map[string]any{"private": i}}}},
		}}, nil
	}
	return e, a, &now, &title
}

func TestCatalogTVPublicationScopeAndExpiry(t *testing.T) {
	e, a, now, title := tvPublicationFixture(t)
	q := FeedQuery{Channel: "discover"}
	disk := e.catalog.disk
	start := *now
	catalogPage(t, e, a, q, "prefer")
	before := disk.Stats()
	for i, seconds := range []int{1, 10, 299} {
		*now = start.Add(time.Duration(seconds) * time.Second)
		p := catalogPage(t, e, a, q, "prefer")
		if p.CachedAt != now.Unix() || p.Shelves[0].Items[0].ID != strconv.Itoa(i+2) || p.Shelves[1].Items[0].ProgressSec != i+2 {
			t.Fatal("private content or timestamps frozen")
		}
	}
	if st := disk.Stats(); st.Hits != before.Hits || st.Misses != before.Misses || st.Writes != before.Writes || len(e.catalog.entries) != 0 {
		t.Fatalf("duplicate public projection, before=%+v after=%+v", before, st)
	}
	check := func(why, policy string) {
		t.Helper()
		before := disk.Stats()
		p := catalogPage(t, e, a, q, policy)
		if st := disk.Stats(); st.Hits == before.Hits && st.Writes == before.Writes {
			t.Fatalf("%s skipped publication", why)
		}
		ptr, err := disk.Get(t.Context(), catalogKey("last-page", string(a.mode)), nil)
		if err != nil || string(ptr) != p.PositionKey {
			t.Fatalf("%s wrong pointer %q %v", why, ptr, err)
		}
	}
	*now = start.Add(5 * time.Minute)
	check("five minute boundary", "prefer")
	check("explicit refresh", "refresh")
	*title = "changed"
	check("public edit", "prefer")
	if p := catalogPage(t, e, a, q, "read"); len(p.Shelves) != 1 || p.Shelves[0].Items[0].Title != *title || p.Shelves[0].Items[0].ProgressSec != 0 {
		t.Fatal("incorrect public projection")
	}
	q.Filter = url.Values{"kind": {"new"}}
	check("other directory", "prefer")
	q.Filter = nil
	check("original directory", "prefer")
	a.account = "B"
	check("other account", "prefer")
	e.apiBase = "http://127.0.0.1:9133"
	check("endpoint", "prefer")
	e.catalog.resetMode(ModeTVBox)
	check("mode reset", "prefer")
	*now = now.Add(-time.Second)
	check("clock rewind", "prefer")
	*now = start.Add(5*time.Minute - time.Second + 24*time.Hour - time.Minute)
	check("near expiry", "prefer")
	*now = now.Add(time.Minute)
	check("original 24 hour boundary", "prefer")
}

func TestCatalogTVPublicationMissingFile(t *testing.T) {
	for _, part := range []string{"manifest", "pack", "pointer"} {
		t.Run(part, func(t *testing.T) {
			e, a, now, _ := tvPublicationFixture(t)
			q := FeedQuery{Channel: "discover"}
			key := catalogPage(t, e, a, q, "prefer").PositionKey
			s := e.catalog
			raw, err := s.disk.Get(t.Context(), key, nil)
			if err != nil || len(snapshotDependencies(raw)) != 1 {
				t.Fatal("missing initial pack", err)
			}
			ptr := catalogKey("last-page", string(a.mode))
			id := map[string]string{"manifest": key, "pack": snapshotDependencies(raw)[0], "pointer": ptr}[part]
			if err := os.Remove(filepath.Join(e.cacheDir, "catalog-v2", id)); err != nil {
				t.Fatal(err)
			}
			*now = now.Add(time.Second)
			catalogPage(t, e, a, q, "prefer")
			p := catalogPage(t, e, a, q, "read")
			last, err := s.disk.Get(t.Context(), ptr, nil)
			if len(p.Shelves) != 1 || err != nil || string(last) != key {
				t.Fatalf("failed to repair %s, %v", part, err)
			}
		})
	}
}

func TestCatalogTVPublicationForegroundPromotion(t *testing.T) {
	e, a, now, _ := tvPublicationFixture(t)
	q := FeedQuery{Channel: "discover"}
	ctx := assetcache.Speculative(context.Background())
	if _, err := e.cachedFeed(ctx, a.mode, a, q, "save", "prefer"); err != nil {
		t.Fatal(err)
	}
	s := e.catalog.disk
	if s.Stats().Unused == 0 {
		t.Fatal("no speculative files")
	}
	*now = now.Add(time.Second)
	key := catalogPage(t, e, a, q, "prefer").PositionKey
	ptr := catalogKey("last-page", string(a.mode))
	if b, err := s.Get(t.Context(), ptr, nil); err != nil || string(b) != key || s.Stats().Unused != 0 {
		t.Fatal("foreground failed to claim speculative page", err)
	}
	if !s.Put(ptr, []byte(catalogKey("other"))) {
		t.Fatal("pointer fixture")
	}
	catalogPage(t, e, a, q, "prefer")
	if b, err := s.Get(t.Context(), ptr, nil); err != nil || string(b) != key {
		t.Fatal("stale foreground pointer", err)
	}
}

func TestCatalogTVPublicationJoinedLiveFeed(t *testing.T) {
	e, a, _, _ := tvPublicationFixture(t)
	ready, release, joined := make(chan struct{}), make(chan struct{}), make(chan struct{})
	load := a.load
	a.load = func(i int, q FeedQuery) (FeedPage, error) {
		close(ready)
		<-release
		return load(i, q)
	}
	type result struct {
		p   FeedPage
		err error
	}
	responses := make(chan result, 2)
	request := func(ctx context.Context) {
		p, err := e.cachedFeed(ctx, a.mode, a, FeedQuery{Channel: "discover"}, "save", "prefer")
		responses <- result{p, err}
	}
	go request(context.WithValue(assetcache.Speculative(t.Context()), promoteCatalogKey{}, joined))
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("owner did not start")
	}
	go request(t.Context())
	select {
	case <-joined:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("foreground did not join")
	}
	close(release)
	one, two := <-responses, <-responses
	if one.err != nil || two.err != nil || a.feeds.Load() != 1 || len(one.p.Shelves) != 2 || len(two.p.Shelves) != 2 {
		t.Fatalf("joined response: %v %v calls=%d", one.err, two.err, a.feeds.Load())
	}
	one.p.Shelves[0].Items[0].ID = "mutated"
	if two.p.Shelves[0].Items[0].ID != "1" || len(e.catalog.entries) != 0 {
		t.Fatal("private rows shared or retained")
	}
	snapshot := catalogPage(t, e, a, FeedQuery{Channel: "discover"}, "read")
	if len(snapshot.Shelves) != 1 || snapshot.Shelves[0].Items[0].Extra["query"] != "movie" {
		t.Fatal("invalid disk projection")
	}
}

func TestCatalogTVProjectionDigestBoundaries(t *testing.T) {
	projection := func() feedPreview {
		return feedPreview{Scope: "A", Complete: true, Shelves: []Shelf{
			{ID: "disc-films", Title: "movies", Items: []MediaCard{{ID: "1", Title: "a"}, {ID: "2", Title: "b"}}},
			{ID: "disc-plays", Items: []MediaCard{{ID: "3", Title: "c"}}},
		}}
	}
	first := projection()
	digest, err := tvProjectionDigest(first)
	if err != nil || len(first.Shelves[0].Items) != 2 {
		t.Fatal("digest mutated source", err)
	}
	first.Saved = time.Now()
	first.Validated = first.Saved
	if got, err := tvProjectionDigest(first); err != nil || got != digest {
		t.Fatal("time must not affect digest")
	}
	for name, edit := range map[string]func(*feedPreview){
		"order": func(p *feedPreview) { p.Shelves[0], p.Shelves[1] = p.Shelves[1], p.Shelves[0] },
		"group": func(p *feedPreview) {
			p.Shelves[1].Items = append(p.Shelves[0].Items[1:], p.Shelves[1].Items...)
			p.Shelves[0].Items = p.Shelves[0].Items[:1]
		},
		"badge":    func(p *feedPreview) { p.Shelves[0].Items[0].Badge = "popular" },
		"title":    func(p *feedPreview) { p.Shelves[0].Title = "others" },
		"complete": func(p *feedPreview) { p.Complete = false },
		"scope":    func(p *feedPreview) { p.Scope = "B" },
	} {
		next := projection()
		edit(&next)
		if got, err := tvProjectionDigest(next); err != nil || got == digest {
			t.Fatalf("ignored %s change: %v", name, err)
		}
	}
}
