package core

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"douyin/internal/bili"
)

func TestAdaptCacheTrueLRU(t *testing.T) {
	c := newAdaptCache[string](2)
	c.put("k1", "v1")
	c.put("k2", "v2")
	// Accessing k1 must refresh its LRU recency so k2 is evicted next.
	if got, ok := c.get("k1"); !ok || got != "v1" {
		t.Fatalf("get(k1) = %q, %v", got, ok)
	}
	c.put("k3", "v3")
	if _, ok := c.get("k2"); ok {
		t.Fatal("expected k2 (LRU) to be evicted")
	}
	if got, ok := c.get("k1"); !ok || got != "v1" {
		t.Fatalf("expected touched k1 to survive, got %q, %v", got, ok)
	}
	if got, ok := c.get("k3"); !ok || got != "v3" {
		t.Fatalf("expected k3 to survive, got %q, %v", got, ok)
	}
}

func TestCatalogScopedAuthReset(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	ev := &events{onAuth: e.catalog.reset, onAuthMode: e.catalog.resetMode}

	bili := &catalogFixture{mode: ModeBili, account: "b1"}
	yt := &catalogFixture{mode: ModeYouTube, account: "y1"}
	q := FeedQuery{Channel: "home"}

	catalogPage(t, e, bili, q, "prefer")
	catalogPage(t, e, yt, q, "prefer")
	if bili.feeds.Load() != 1 || yt.feeds.Load() != 1 {
		t.Fatalf("unexpected initial fetches: bili=%d yt=%d", bili.feeds.Load(), yt.feeds.Load())
	}

	// Auth update for ModeBili must invalidate ModeBili without evicting ModeYouTube.
	ev.Emit(EvAuthUpdated, map[string]any{"mode": ModeBili, "signedIn": true})
	catalogPage(t, e, yt, q, "prefer")
	if yt.feeds.Load() != 1 {
		t.Fatalf("ModeYouTube memory cache was evicted by ModeBili auth event: calls=%d", yt.feeds.Load())
	}
	catalogPage(t, e, bili, q, "prefer")
	if bili.feeds.Load() != 2 {
		t.Fatalf("ModeBili memory cache was not invalidated: calls=%d", bili.feeds.Load())
	}
}

func TestFanqieCategoryDirectoryPreferHitsDiskAfterRestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	e := catalogEnv(t, dir)
	e.catalog.now = func() time.Time { return now }

	a := &catalogFixture{mode: ModeFanqie, account: "guest"}
	a.load = func(n int, q FeedQuery) (FeedPage, error) {
		return FeedPage{
			Filters: []FilterGroup{{
				Key:     "category",
				Label:   "分类",
				Options: []FilterOption{{Value: "1014", Label: "玄幻"}},
			}},
		}, nil
	}
	q := FeedQuery{Channel: "category", Filter: url.Values{"gender": {"-1"}}}
	first := catalogPage(t, e, a, q, "prefer")
	if len(first.Filters) != 1 || a.feeds.Load() != 1 {
		t.Fatalf("initial directory load failed: filters=%d calls=%d", len(first.Filters), a.feeds.Load())
	}
	e.catalog.disk.Close()

	// Fresh process (empty memory cache): prefer must hit fresh disk snapshot with 0 upstream calls.
	e2 := catalogEnv(t, dir)
	e2.catalog.now = func() time.Time { return now.Add(time.Hour) }
	second := catalogPage(t, e2, a, q, "prefer")
	if a.feeds.Load() != 1 || len(second.Filters) != 1 || second.Filters[0].Options[0].Value != "1014" {
		t.Fatalf("expected disk hit after restart, calls=%d filters=%+v", a.feeds.Load(), second.Filters)
	}
	// Manual refresh must still hit upstream.
	_ = catalogPage(t, e2, a, q, "refresh")
	if a.feeds.Load() != 2 {
		t.Fatalf("expected manual refresh to hit upstream, calls=%d", a.feeds.Load())
	}
}

func TestDiskCacheKeyAutoMatchesExplicit(t *testing.T) {
	body := bytes.Repeat([]byte("abc"), 200000)
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", "\"rev-1\"")
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(body))
	}))
	t.Cleanup(cdn.Close)
	svc := &cacheTestBili{fakeBili: &fakeBili{cdn: cdn.URL}}
	swap(t, &newBiliService, func(bili.Config) tvBiliService { return svc })
	c := startCore(t, Config{AndroidVideoLimits: []VideoDecodeLimit{{Codec: "avc", Width: 1920, Height: 1080, FPS: 30}}})
	var out struct{ StreamURL string }
	if code := call(t, c, "POST", "/api/v1/play", PlayRequest{Source: ModeBili, ID: fakeBV}, &out); code != 200 || out.StreamURL == "" {
		t.Fatalf("play failed: code=%d url=%q", code, out.StreamURL)
	}
	session := PlaySession{
		Source:              ModeBili,
		ID:                  fakeBV,
		StreamURL:           out.StreamURL,
		AudioURL:            out.StreamURL,
		StreamType:          "progressive",
		VideoCodec:          "avc",
		CurrentEpisodeIndex: 2,
		Routes:              []RouteRef{{ID: "main", Active: true}},
		Qualities:           []Quality{{ID: "1080", Active: true}},
		AudioQualities:      []Quality{{ID: "30280", Active: true}},
		AudioTracks:         []Quality{{ID: "zh", Active: true}},
	}
	a, b := session, session
	a.setDiskCacheKeys("p", "guest", PlayRequest{Source: ModeBili, ID: fakeBV})
	b.setDiskCacheKeys("p", "guest", PlayRequest{
		Source:       ModeBili,
		ID:           fakeBV,
		RouteID:      "main",
		EpisodeIndex: 2,
		Quality:      "1080",
		AudioQuality: "30280",
		AudioTrack:   "zh",
	})
	if len(a.DiskCacheKey) != 64 || len(a.AudioDiskCacheKey) != 64 {
		t.Fatalf("expected 64-hex keys, got video=%q audio=%q", a.DiskCacheKey, a.AudioDiskCacheKey)
	}
	if a.DiskCacheKey != b.DiskCacheKey || a.AudioDiskCacheKey != b.AudioDiskCacheKey {
		t.Fatalf("auto vs explicit keys diverged: %q/%q vs %q/%q", a.DiskCacheKey, a.AudioDiskCacheKey, b.DiskCacheKey, b.AudioDiskCacheKey)
	}
}

func TestSharedFeedCloneIsolatesNestedMutations(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	hero := &MediaCard{
		Source:    ModeBili,
		ID:        "hero",
		Title:     "hero-title",
		WatchedAt: &now,
		Extra:     map[string]any{
			"nested":  map[string]any{"k": "v"},
			"nums":    []any{int64(9223372036854775806)},
			"seasons": []map[string]any{{"id": "s1"}},
			"tags":    []string{"t1"},
			"labels":  map[string]string{"a": "b"},
		},
	}
	orig := FeedPage{
		Hero:    hero,
		Filters: []FilterGroup{{Key: "sort", Options: []FilterOption{{Value: "hot", Label: "热门"}}}},
		Items: []MediaCard{{
			Source:    ModeBili,
			ID:        "1",
			Title:     "item-1",
			WatchedAt: &now,
			Extra:     map[string]any{"arr": []any{"a", "b"}},
		}},
	}
	entry := catalogEntry{page: shareFeed("ns", orig)}
	var first, second FeedPage
	if err := entry.decode(&first); err != nil {
		t.Fatal(err)
	}
	// Mutate every nested reference on first copy.
	first.Hero.Title = "mutated"
	*first.Hero.WatchedAt = now.Add(time.Hour)
	first.Hero.Extra["nested"].(map[string]any)["k"] = "mutated"
	first.Hero.Extra["seasons"].([]map[string]any)[0]["id"] = "mutated"
	first.Hero.Extra["tags"].([]string)[0] = "mutated"
	first.Hero.Extra["labels"].(map[string]string)["a"] = "mutated"
	first.Filters[0].Options[0].Label = "mutated"
	first.Items[0].Extra["arr"].([]any)[0] = "mutated"

	if err := entry.decode(&second); err != nil {
		t.Fatal(err)
	}
	if second.Hero.Title != "hero-title" || !second.Hero.WatchedAt.Equal(now) ||
		second.Hero.Extra["nested"].(map[string]any)["k"] != "v" ||
		second.Hero.Extra["seasons"].([]map[string]any)[0]["id"] != "s1" ||
		second.Hero.Extra["tags"].([]string)[0] != "t1" ||
		second.Hero.Extra["labels"].(map[string]string)["a"] != "b" ||
		second.Filters[0].Options[0].Label != "热门" ||
		second.Items[0].Extra["arr"].([]any)[0] != "a" {
		t.Fatalf("mutation leaked into sharedFeed: %+v", second)
	}
}
