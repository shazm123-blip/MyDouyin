//go:build !applecore

package core

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"douyin/internal/tvbox"
)

func TestPruneTimeMapAndBoundedModeMaps(t *testing.T) {
	now := time.Now()
	m := map[string]time.Time{
		"old-1":   now.Add(-20 * time.Minute),
		"old-2":   now.Add(-15 * time.Minute),
		"fresh-1": now.Add(-1 * time.Minute),
		"fresh-2": now.Add(-30 * time.Second),
	}
	// At capacity (4), expired entries are dropped while fresh entries survive.
	pruneTimeMap(m, 4, 10*time.Minute, now)
	if len(m) != 2 || m["fresh-1"].IsZero() || m["fresh-2"].IsZero() {
		t.Fatalf("expected only fresh entries to survive, got %v", m)
	}
	// If all entries are still fresh at capacity (2), clear resets cleanly.
	pruneTimeMap(m, 2, 10*time.Minute, now)
	if len(m) != 0 {
		t.Fatalf("expected full fresh map to clear, got %d entries", len(m))
	}

	// At capacity, a recently touched but expired home must be removed
	// before a live one. With no expired entries, recency decides.
	synctest.Test(t, func(t *testing.T) {
		tv := newModeCache[*tvbox.HomeResult](3, tvboxCacheTTL)
		h := &tvbox.HomeResult{}
		tv.put("expired", h)
		time.Sleep(tvboxCacheTTL - time.Minute)
		tv.put("oldest", h)
		tv.put("newest", h)
		if v, ok := tv.get("expired"); !ok || v != h {
			t.Fatal("entry expired too soon")
		}
		time.Sleep(time.Minute)
		tv.put("inserted", h)
		if tv.store.Len() != 3 {
			t.Fatalf("unexpected cache size %d", tv.store.Len())
		}
		if _, ok := tv.get("expired"); ok || tv.store.Len() != 3 {
			t.Fatal("insert did not reclaim expired entry first")
		}
		tv.put("fourth", h)
		if _, ok := tv.get("oldest"); ok {
			t.Fatal("oldest live entry not evicted")
		}
		if v, ok := tv.get("newest"); !ok || v != h {
			t.Fatal("newest live entry lost")
		}
		tv.put("fifth", h)
		if _, ok := tv.get("inserted"); ok {
			t.Fatal("did not evict least recently used home")
		}
		if _, ok := tv.get("newest"); !ok || tv.store.Len() != 3 {
			t.Fatal("lookup failed to promote home")
		}
	})

	// Bili refs stays bounded past 4096 entries.
	bm := &biliMode{refs: map[int64]biliRef{}}
	for i := int64(1); i <= 4200; i++ {
		bm.rememberRef(i, i, i)
	}
	if len(bm.refs) > 4097 {
		t.Fatalf("bili refs grew unbounded: %d", len(bm.refs))
	}
}

func TestBatchIndexKeepsMaxCatalogPacksWithoutOscillating(t *testing.T) {
	b := &batchIndex{scope: "acct"}
	for i := range maxCatalogPacks {
		id := sha256.Sum256([]byte(strconv.Itoa(i)))
		b.remember(fmt.Sprintf("pack-%d", i), nil, [][32]byte{id})
	}
	if len(b.batches) != maxCatalogPacks {
		t.Fatalf("expected exactly %d packs retained, got %d", maxCatalogPacks, len(b.batches))
	}
	// Adding one more pack evicts only the oldest pack (pack-0), keeping maxCatalogPacks.
	extra := sha256.Sum256([]byte("overflow"))
	b.remember("pack-overflow", nil, [][32]byte{extra})
	if len(b.batches) != maxCatalogPacks || b.batches[0].Key != "pack-1" || b.batches[len(b.batches)-1].Key != "pack-overflow" {
		t.Fatalf("unexpected eviction window: len=%d first=%q last=%q", len(b.batches), b.batches[0].Key, b.batches[len(b.batches)-1].Key)
	}
}

func TestPortChangeInvalidatesPortBoundModeCaches(t *testing.T) {
	c := startCore(t, Config{EnabledModes: []Mode{ModeBili}})
	bRaw, err := c.mode(ModeBili)
	if err != nil {
		t.Fatal(err)
	}
	bm := bRaw.(*biliMode)
	bm.collections.put("col-1", Detail{Card: MediaCard{Cover: "http://127.0.0.1:1111/api/v1/image?url=a"}})
	bm.shots.put("bv:1", &SeekPreview{})

	c.invalidatePortBoundCaches()

	if _, ok := bm.collections.get("col-1"); ok {
		t.Fatal("bili collections survived port change")
	}
	if _, ok := bm.shots.get("bv:1"); ok {
		t.Fatal("bili shots survived port change")
	}

}

func TestUncleanKillAndRestartPreservesAdaptiveSplitAndCatalogQuota(t *testing.T) {
	dataDir, cacheDir := t.TempDir(), t.TempDir()
	c1, err := Start(dataDir, cacheDir, Config{DisablePlugins: true, EnabledModes: []Mode{ModeYouTube}})
	if err != nil {
		t.Fatal(err)
	}
	// Persist a catalog snapshot and trigger an adaptive cache split rebalance.
	a := &catalogFixture{mode: ModeYouTube, account: "kill-acct"}
	a.load = func(_ int, _ FeedQuery) (FeedPage, error) {
		return FeedPage{Items: []MediaCard{
			{Source: ModeYouTube, ID: "yt-kill-1", Title: "Survives Unclean Kill"},
		}}, nil
	}
	if _, err := c1.env.cachedFeed(t.Context(), ModeYouTube, a, FeedQuery{Channel: "home"}, "save", "prefer"); err != nil {
		t.Fatal(err)
	}
	// Simulate strong page pressure to persist an adjusted adaptive split.
	for range 12 {
		c1.env.cacheAccess(true, 10*time.Millisecond, false)
	}
	c1.env.cacheMu.Lock()
	c1.env.learning.checked = time.Now().Add(-time.Hour)
	c1.env.cacheMu.Unlock()
	c1.env.rebalance()
	wantCovers, wantPages := c1.env.thumbnails.Stats().Limit, c1.env.catalog.disk.Stats().Limit

	// Simulate unclean kill: do NOT call c1.Stop(); open a fresh Core directly on the same dirs.
	c2, err := Start(dataDir, cacheDir, Config{DisablePlugins: true, EnabledModes: []Mode{ModeYouTube}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c2.Stop()
		c1.Stop()
	})

	gotCovers, gotPages := c2.env.thumbnails.Stats().Limit, c2.env.catalog.disk.Stats().Limit
	if gotCovers != wantCovers || gotPages != wantPages {
		t.Fatalf("adaptive split not preserved across unclean restart: got (%d,%d), want (%d,%d)", gotCovers, gotPages, wantCovers, wantPages)
	}
	st := c2.env.catalog.disk.Stats()
	if st.Used > st.Limit {
		t.Fatalf("catalog disk quota inconsistent after unclean restart: used=%d limit=%d", st.Used, st.Limit)
	}
	page, err := c2.env.cachedFeed(t.Context(), ModeYouTube, a, FeedQuery{Channel: "home"}, "read", "display")
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "yt-kill-1" {
		t.Fatalf("expected catalog snapshot to recover after unclean restart, got items=%+v err=%v", page.Items, err)
	}
}

func TestOver300RankPaginationPreservesHeadAndRecoversOffline(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	offline := false
	a := &catalogFixture{mode: ModeHongguo, account: "rank-300"}
	a.load = func(n int, q FeedQuery) (FeedPage, error) {
		if offline {
			return FeedPage{}, errors.New("network unreachable")
		}
		start := (n - 1) * 20
		p := FeedPage{HasMore: n < 16, NextCursor: fmt.Sprintf("cur-%d", n)}
		if !p.HasMore {
			p.NextCursor = ""
		}
		for i := range 20 {
			rank := start + i + 1
			p.Items = append(p.Items, MediaCard{
				Source: ModeHongguo,
				ID:     strconv.Itoa(rank),
				Title:  fmt.Sprintf("剧 %d", rank),
				Badge:  fmt.Sprintf("TOP %d", rank),
			})
		}
		return p, nil
	}

	// Paginate 16 pages x 20 = 320 items (> catalogWindowLimit 300).
	q := FeedQuery{Channel: hgChRank}
	for range 16 {
		page, err := e.cachedFeed(context.Background(), ModeHongguo, a, q, "save", "prefer")
		if err != nil {
			t.Fatalf("page fetch failed: %v", err)
		}
		if !page.HasMore {
			break
		}
		q.Cursor = page.NextCursor
	}

	// Go offline and reopen cold (clear memory) -> display snapshot must recover TOP 1..300 cleanly with no duplicate ranks.
	offline = true
	e.catalog.reset()
	got, err := e.cachedFeed(context.Background(), ModeHongguo, a, FeedQuery{Channel: hgChRank}, "read", "display")
	if err != nil {
		t.Fatalf("offline snapshot read failed: %v", err)
	}
	if len(got.Items) != catalogWindowLimit {
		t.Fatalf("expected %d cached rank rows, got %d", catalogWindowLimit, len(got.Items))
	}
	if got.Items[0].ID != "1" || got.Items[0].Badge != "TOP 1" {
		t.Fatalf("head TOP 1 lost: got id=%q badge=%q", got.Items[0].ID, got.Items[0].Badge)
	}
	seen := make(map[string]bool, len(got.Items))
	for i, it := range got.Items {
		if seen[it.ID] {
			t.Fatalf("duplicate rank item %q at index %d", it.ID, i)
		}
		seen[it.ID] = true
		if want := fmt.Sprintf("TOP %d", i+1); it.Badge != want {
			t.Fatalf("rank mismatch at %d: got %q want %q", i, it.Badge, want)
		}
	}
}
