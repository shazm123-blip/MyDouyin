package core

import (
	"fmt"
	"net/url"
	"testing"
	"time"

	"douyin/internal/assetcache"
)

func TestCatalogWarmWindowAcrossProviders(t *testing.T) {
	for _, m := range []Mode{ModeBili, ModeYouTube, ModeFanqie, ModeHongguo, ModeXimalaya, ModeDongpian, ModeRenren} {
		t.Run(string(m), func(t *testing.T) {
			dir := t.TempDir()
			e := catalogEnv(t, dir)
			a := &catalogFixture{mode: m}
			now := time.Now()
			e.catalog.now = func() time.Time { return now }
			q := FeedQuery{Channel: "home"}
			if m == ModeHongguo || m == ModeFanqie {
				q.Channel = "discover"
			}
			a.load = func(n int, q FeedQuery) (FeedPage, error) {
				p := FeedPage{NextCursor: fmt.Sprint(n), HasMore: true}
				for i := range 9 {
					id := fmt.Sprint(((n-1)%5)*9 + i + 1)
					p.Items = append(p.Items, MediaCard{Source: m, ID: id, Title: "示例标题" + id})
				}
				return p, nil
			}
			warm := assetcache.Speculative(t.Context())
			head := catalogPage(t, e, a, q, "prefer")
			before := e.catalog.disk.Stats()
			cursor := head.NextCursor
			for range 4 {
				next, err := e.cachedFeed(warm, m, a, FeedQuery{Channel: q.Channel, Cursor: cursor}, "", "prefer")
				if err != nil {
					t.Fatal(err)
				}
				cursor = next.NextCursor
			}
			if writes := e.catalog.disk.Stats().Writes - before.Writes; writes != 8 {
				t.Fatalf("four page deltas should write four packs and four manifests, got %d objects", writes)
			}
			e.catalog.disk.Close()
			e = catalogEnv(t, dir)
			e.catalog.now = func() time.Time { return now }
			check := func() {
				t.Helper()
				p, err := e.cachedFeed(warm, m, a, q, "save", "prefer")
				if err != nil || !p.WarmFresh || len(p.Items) != 45 || p.NextCursor != "" {
					t.Fatalf("warmup lost rows: %v %d %v", err, len(p.Items), p.WarmFresh)
				}
			}
			check()
			if a.feeds.Load() != 5 || e.catalog.disk.Stats().Writes != 0 {
				t.Fatal("warmup refetched or rewrote a hit")
			}
			now = now.Add(16 * time.Minute)
			catalogPage(t, e, a, q, "refresh")
			check()
			if a.feeds.Load() != 6 {
				t.Fatalf("unexpected reload %d", a.feeds.Load())
			}
			a.account = "next"
			if len(catalogPage(t, e, a, q, "read").Items) != 0 {
				t.Fatal("wrong scope")
			}
		})
	}
}

func TestRankRestartsAtFirstMissingRow(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	a := &catalogFixture{mode: ModeHongguo, account: "same-login"}
	a.load = func(n int, q FeedQuery) (FeedPage, error) {
		if n > 1 && q.Cursor == "" {
			t.Fatal("loaded an existing page")
		}
		p := FeedPage{HasMore: n < 7, NextCursor: fmt.Sprintf("session-%d", n)}
		if !p.HasMore {
			p.NextCursor = ""
		}
		for i := range 10 {
			rank := (n-1)*10 + i + 1
			p.Items = append(p.Items, MediaCard{Source: ModeHongguo, ID: fmt.Sprint(rank), Title: "剧", Badge: fmt.Sprintf("TOP %d", rank)})
		}
		return p, nil
	}
	q := FeedQuery{Channel: "rank"}
	for range 6 {
		page, err := e.cachedFeed(t.Context(), ModeHongguo, a, q, "save", "prefer")
		if err != nil {
			t.Fatal(err)
		}
		q.Cursor = page.NextCursor
	}
	e.catalog.disk.Close()
	e = catalogEnv(t, dir)
	q.Cursor = ""
	p := catalogPage(t, e, a, q, "prefer")
	if len(p.Items) != 60 || !p.HasMore || p.NextCursor == "" || p.NextCursor == "session-6" || a.feeds.Load() != 6 || e.catalog.disk.Stats().Writes != 0 {
		t.Fatalf("failed to resume %d rows", len(p.Items))
	}
	q.Cursor = p.NextCursor
	if _, err := e.cachedFeed(t.Context(), ModeHongguo, a, q, "", "prefer"); err != nil {
		t.Fatal(err)
	}
	e.catalog.reset()
	q.Cursor = ""
	got, err := e.cachedFeed(t.Context(), ModeHongguo, a, q, "read", "display")
	if err != nil || got.NeedsCursor || len(got.Items) != 70 || got.Items[60].Badge != "TOP 61" {
		t.Fatal("incomplete or endless tail", len(got.Items), err)
	}
}

func TestRankFilterAliasesShareOneAccountWindow(t *testing.T) {
	for parent, def := range rankDefaults {
		t.Run(parent, func(t *testing.T) {
			e := catalogEnv(t, t.TempDir())
			a := &catalogFixture{mode: ModeHongguo, account: "login"}
			a.load = func(n int, q FeedQuery) (FeedPage, error) {
				if n > 1 {
					t.Fatalf("extra fetch %s", q.Filter.Encode())
				}
				p := FeedPage{HasMore: true, NextCursor: "test"}
				for i := 1; i <= 60; i++ {
					p.Items = append(p.Items, MediaCard{Source: ModeHongguo, ID: fmt.Sprint(i), Title: "title", Badge: fmt.Sprintf("TOP %d", i)})
				}
				return p, nil
			}
			q := FeedQuery{Channel: "rank", Filter: url.Values{"content": {parent}, "board": {def}}}
			head := catalogPage(t, e, a, q, "prefer")
			before := e.catalog.disk.Stats().Writes
			for _, board := range []string{"", "ranklist_hot_sc", "ai_playlet_hot_sc", def} {
				e.catalog.reset()
				q.Filter = url.Values{"content": {parent}}
				if board != "" {
					q.Filter.Set("board", board)
				}
				for _, kind := range []string{"read", "prefer"} {
					result := catalogPage(t, e, a, q, kind)
					if result.PositionKey != head.PositionKey || len(result.Items) != 60 || e.catalog.disk.Stats().Writes != before {
						t.Fatal(board, kind, len(result.Items))
					}
				}
			}
			q.Filter.Set("board", "other")
			if len(catalogPage(t, e, a, q, "read").Items) > 0 {
				t.Fatal("merged a different board")
			}
			q.Filter.Set("board", def)
			a.account = "other"
			if len(catalogPage(t, e, a, q, "read").Items) > 0 {
				t.Fatal("merged a different account")
			}
		})
	}
}

func TestCatalogDramaCategoryReopenAfterReordering(t *testing.T) {
	for _, channel := range []string{hgChLive, hgChComic} {
		t.Run(channel, func(t *testing.T) {
			dir := t.TempDir()
			e := catalogEnv(t, dir)
			a := &catalogFixture{mode: ModeHongguo, account: "same"}
			now := time.Now()
			e.catalog.now = func() time.Time { return now }
			q := FeedQuery{Channel: channel}
			a.load = func(n int, q FeedQuery) (FeedPage, error) {
				page := FeedPage{NextCursor: fmt.Sprint(n), HasMore: true}
				for _, id := range [][]string{{"1", "2"}, {"3", "4"}, {"3", "1", "5"}}[n-1] {
					page.Items = append(page.Items, MediaCard{Source: ModeHongguo, ID: id, Title: "剧" + id})
				}
				return page, nil
			}
			q.Cursor = catalogPage(t, e, a, q, "prefer").NextCursor
			catalogPage(t, e, a, q, "prefer")
			q.Cursor = ""
			now = now.Add(16 * time.Minute)
			check := func(p FeedPage) {
				t.Helper()
				if len(p.Items) != 5 {
					t.Fatal(len(p.Items))
				}
				for i, c := range p.Items {
					if c.ID != fmt.Sprint(i+1) {
						t.Fatal("category order changed", i, c.ID)
					}
				}
			}
			check(catalogPage(t, e, a, q, "prefer"))
			e.catalog.disk.Close()
			e = catalogEnv(t, dir)
			e.catalog.now = func() time.Time { return now }
			p, err := e.cachedFeed(t.Context(), ModeHongguo, a, q, "read", "display")
			if err != nil || !p.WarmFresh || !p.NeedsCursor || a.feeds.Load() != 3 {
				t.Fatal(err, p.WarmFresh, p.NeedsCursor)
			}
			check(p)
		})
	}
}

func TestCatalogRepeatedRankLabelsRepairWithoutRewriting(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	const m = ModeHongguo
	h := feedPreview{Scope: "one", Saved: time.Now(), Extended: true}
	for i, badge := range []string{"TOP 1", "TOP 2", "TOP 2", "TOP 5"} {
		h.Items = append(h.Items, MediaCard{Source: m, ID: fmt.Sprint(i + 1), Badge: badge})
	}
	key := catalogKey("rank", h.Scope)
	if !e.catalog.writeSnapshot(m, key, h) {
		t.Fatal("save")
	}
	e.catalog.disk.Close()
	e = catalogEnv(t, dir)
	got, err := e.catalog.readSnapshot(t.Context(), m, key, h.Scope)
	if err != nil || len(got.Items) != 4 || e.catalog.disk.Stats().Writes != 0 {
		t.Fatal(err, len(got.Items))
	}
	for i, c := range got.Items {
		if c.Badge != fmt.Sprintf("TOP %d", i+1) || c.ID != h.Items[i].ID {
			t.Fatal(i, c.Badge)
		}
	}
	e.catalog.beginWindow(m, key, h.Scope, "next", false)
	e.catalog.advanceWindow(t.Context(), m, key, "next", FeedPage{Items: got.Items[:1]})
	end, err := e.catalog.readSnapshot(t.Context(), m, key, h.Scope)
	if err != nil || !end.Complete || len(end.Items) != 4 {
		t.Fatal("duplicate terminal page", err)
	}
}
