package core

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"douyin/internal/assetcache"
	"douyin/internal/hg"
)

type hgCategoryFixture struct {
	hg.Service
	calls  []string
	failed bool
}

func (f *hgCategoryFixture) ShortFilter(_ context.Context, genre string, _ map[string]string, cursor string) (hg.Page[hg.Series], error) {
	f.calls = append(f.calls, genre+"/"+cursor)
	if f.failed {
		return hg.Page[hg.Series]{}, errors.New("unavailable")
	}
	return hg.Page[hg.Series]{Items: []hg.Series{{ID: "1", Title: "分类"}}, Cursor: "next", HasMore: true}, nil
}
func (f *hgCategoryFixture) Discover(_ context.Context, name, cursor string) (hg.Page[hg.Series], error) {
	f.calls = append(f.calls, name+"/"+cursor)
	return hg.Page[hg.Series]{Items: []hg.Series{{ID: "2", Title: "推荐"}}, Cursor: "legacy", HasMore: true}, nil
}
func TestHongguoCategorySource(t *testing.T) {
	f := &hgCategoryFixture{}
	account := &fakeHGSyncAccount{}
	h := &hongguoMode{svc: f, acct: account, e: &env{}}
	ctx := t.Context()
	first, err := h.Feed(ctx, FeedQuery{Channel: hgChLive})
	if err != nil || first.NextCursor != "category.short_play.next" {
		t.Fatal(err, first.NextCursor)
	}
	if _, err = h.Feed(ctx, FeedQuery{Channel: hgChComic, Cursor: first.NextCursor}); err == nil {
		t.Fatal("mixed channels")
	}
	if _, err = h.Feed(ctx, FeedQuery{Channel: hgChLive, Cursor: first.NextCursor}); err != nil {
		t.Fatal(err)
	}
	f.failed = true
	if _, err = h.Feed(ctx, FeedQuery{Channel: hgChLive, Cursor: first.NextCursor}); err == nil {
		t.Fatal("mixed continuations")
	}
	fallback, err := h.Feed(ctx, FeedQuery{Channel: hgChComic})
	if err != nil || fallback.NextCursor != "legacy" {
		t.Fatal(err, fallback.NextCursor)
	}
	f.failed = false
	_, _ = h.Feed(ctx, FeedQuery{Channel: hgChComic, Cursor: fallback.NextCursor})
	account.signedIn.Store(true)
	_, _ = h.Feed(ctx, FeedQuery{Channel: hgChLive})
	if _, err = h.Feed(ctx, FeedQuery{Channel: hgChLive, Cursor: first.NextCursor}); err == nil {
		t.Fatal("guest cursor after login")
	}
	if got := fmt.Sprint(f.calls); got != "[short_play/ short_play/next short_play/next comic_series/ 漫剧/ 漫剧/legacy 真人剧/]" {
		t.Fatal(got)
	}
}

func TestHongguoQueueRestartAndConsumption(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	e := catalogEnv(t, dir)
	e.catalog.now = func() time.Time { return now }
	a := &catalogFixture{mode: ModeHongguo}
	a.load = func(n int, q FeedQuery) (FeedPage, error) {
		p := FeedPage{NextCursor: fmt.Sprint(n), HasMore: true}
		for i := 0; i < 18; i++ {
			id := fmt.Sprint((n-1)*17 + i)
			p.Items = append(p.Items, MediaCard{ID: id, Title: id, Source: a.mode, Cover: "https://test.invalid/private", ProgressSec: 22, Extra: map[string]any{"other": "not persisted"}})
		}
		return p, nil
	}
	q := FeedQuery{Channel: hgChRecommend}
	first := catalogPage(t, e, a, q, "prefer")
	now = now.Add(time.Hour)
	catalogPage(t, e, a, FeedQuery{Channel: hgChDiscover, Cursor: first.NextCursor}, "prefer")
	scope := previewScope(a, q.Channel)
	h := &hongguoMode{e: e}
	h.markPlayed(t.Context(), scope, "6")
	h.markPlayed(t.Context(), scope, "6")
	e.catalog.disk.Close()
	e = catalogEnv(t, dir)
	e.catalog.now = func() time.Time { return now }
	a.account = "other"
	if len(catalogPage(t, e, a, q, "read").Items) != 0 {
		t.Fatal("queue crossed accounts")
	}
	a.account = ""
	read := catalogPage(t, e, a, q, "read")
	if len(read.Items) != 34 || read.Items[0].ID != "0" || read.Items[6].ID != "7" || read.Items[33].ID != "34" || read.HasMore || read.NextCursor != "" {
		t.Fatal("queue order, capacity or consumption", len(read.Items))
	}
	for _, c := range read.Items {
		if c.Cover != "" || c.Extra != nil || c.ProgressSec != 0 {
			t.Fatal("private data retained")
		}
	}
	live := catalogPage(t, e, a, q, "prefer")
	if live.Items[0].ID != "0" || live.NextCursor != "3" {
		t.Fatal("lost restored prefix or cursor")
	}
	now = now.Add(23 * time.Hour)
	if len(catalogPage(t, e, a, q, "read").Items) != 0 {
		t.Fatal("queue lifetime extended")
	}
	p := catalogPage(t, e, a, q, "refresh")
	if p.Items[0].ID != "51" {
		t.Fatal("explicit refresh retained queue")
	}
	catalogPage(t, e, a, FeedQuery{Channel: hgChDiscover, Cursor: live.NextCursor}, "prefer")
	if len(catalogPage(t, e, a, q, "read").Items) != 18 {
		t.Fatal("late continuation replaced fresh queue")
	}
}

func TestDiscoveryPreloadPersistsOnReceipt(t *testing.T) {
	for _, mode := range []Mode{ModeHongguo, ModeFanqie} {
		t.Run(string(mode), func(t *testing.T) {
			dir := t.TempDir()
			e := catalogEnv(t, dir)
			a := &catalogFixture{mode: mode}
			a.load = func(n int, q FeedQuery) (FeedPage, error) {
				p := FeedPage{NextCursor: fmt.Sprint(n), HasMore: true}
				for i := 0; i < 18; i++ {
					id := fmt.Sprint((n-1)*18 + i)
					p.Items = append(p.Items, MediaCard{ID: id, Title: id, Source: mode})
				}
				return p, nil
			}
			q := FeedQuery{Channel: "discover"}
			first := catalogPage(t, e, a, q, "prefer")
			before := e.catalog.disk.Stats()
			next, err := e.cachedFeed(assetcache.Speculative(t.Context()), mode, a, FeedQuery{Channel: q.Channel, Cursor: first.NextCursor}, "", "prefer")
			if err != nil || len(next.Items) != 18 {
				t.Fatal("missing continuation", err)
			}
			after := e.catalog.disk.Stats()
			read := catalogPage(t, e, a, q, "read")
			t.Logf("preload wrote %d B, %d files, snapshot %d first id %s", after.WrittenBytes-before.WrittenBytes, after.Writes-before.Writes, len(read.Items), read.Items[0].ID)
			if after.Writes-before.Writes != 2 || len(read.Items) != 36 || read.Items[0].ID != "0" {
				t.Fatal("unseen page displaced first page")
			}
			if mode == ModeHongguo {
				h := &hongguoMode{e: e}
				scope := previewScope(h, hgChRecommend)
				h.markPlayed(t.Context(), scope, "18")
				played := e.catalog.disk.Stats().WrittenBytes
				h.markPlayed(t.Context(), scope, "18")
				if e.catalog.disk.Stats().WrittenBytes != played {
					t.Fatal("repeated playback rewrote the queue")
				}
				e.catalog.disk.Close()
				e = catalogEnv(t, dir)
				p := catalogPage(t, e, a, q, "read")
				if len(p.Items) != 35 || p.Items[len(p.Items)-1].ID != "35" {
					t.Fatal("played page not available after restart")
				}
				for _, card := range p.Items {
					if card.ID == "18" {
						t.Fatal("played episode still pending")
					}
				}
			}
		})
	}
}

func TestHongguoPreloadBoundaries(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeHongguo}
	a.load = func(n int, q FeedQuery) (FeedPage, error) {
		p := FeedPage{NextCursor: fmt.Sprint(n), HasMore: true}
		for i := 0; i < 10; i++ {
			id := fmt.Sprint((n-1)*10 + i)
			p.Items = append(p.Items, MediaCard{ID: id, Title: id, Source: ModeHongguo})
		}
		return p, nil
	}
	h := &hongguoMode{e: e}
	scope := previewScope(h, hgChRecommend)
	q := FeedQuery{Channel: hgChRecommend}
	warm := assetcache.Speculative(t.Context())
	cursor := catalogPage(t, e, a, q, "prefer").NextCursor
	advance := func() {
		t.Helper()
		p, err := e.cachedFeed(warm, ModeHongguo, a, FeedQuery{Channel: hgChDiscover, Cursor: cursor}, "", "prefer")
		if err != nil {
			t.Fatal(err)
		}
		cursor = p.NextCursor
	}
	advance()
	advance()
	before := e.catalog.disk.Stats().WrittenBytes
	h.markPlayed(warm, scope, "10")
	if before != e.catalog.disk.Stats().WrittenBytes {
		t.Fatal("speculative playback consumed a card")
	}
	h.markPlayed(t.Context(), scope, "10")
	p := catalogPage(t, e, a, q, "read")
	if len(p.Items) != 29 || p.Items[28].ID != "29" {
		t.Fatal("preloaded queue shrank after playback")
	}
	for range catalogWindowLimit/10 + 2 {
		advance()
	}
	if len(catalogPage(t, e, a, q, "read").Items) != catalogWindowLimit {
		t.Fatal("unbounded paging")
	}
	catalogPage(t, e, a, q, "refresh")
	before = e.catalog.disk.Stats().WrittenBytes
	advance()
	if e.catalog.disk.Stats().WrittenBytes != before {
		t.Fatal("late append crossed refresh")
	}
}

func TestVisibleDramaWindowReopensWithoutProvider(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	a := &catalogFixture{mode: ModeHongguo, account: "A"}
	a.load = func(n int, q FeedQuery) (FeedPage, error) {
		p := FeedPage{HasMore: true, NextCursor: fmt.Sprintf("cursor-%d", n)}
		for i := range 9 {
			id := fmt.Sprint((n-1)*9 + i)
			p.Items = append(p.Items, MediaCard{Source: a.mode, ID: id, Title: id, Cover: "https://test.invalid/private", ProgressSec: 11})
		}
		return p, nil
	}
	q := FeedQuery{Channel: hgChRecommend}
	page := catalogPage(t, e, a, q, "prefer")
	for range 3 {
		next, err := e.cachedFeed(assetcache.Speculative(t.Context()), a.mode, a, FeedQuery{Channel: hgChDiscover, Cursor: page.NextCursor}, "", "prefer")
		if err != nil {
			t.Fatal(err)
		}
		page = next
	}
	e.catalog.disk.Close()
	e = catalogEnv(t, dir)
	a.load = func(int, FeedQuery) (FeedPage, error) { t.Fatal("unexpected upstream request"); return FeedPage{}, nil }
	a.account = "B"
	if p := catalogPage(t, e, a, q, "read"); len(p.Items) != 0 {
		t.Fatal("account mismatch")
	}
	a.account = "A"
	p := catalogPage(t, e, a, FeedQuery{Channel: hgChDiscover}, "read")
	if !p.WarmFresh || len(p.Items) != 36 || p.Items[0].ID != "0" || p.Items[35].ID != "35" || p.HasMore || p.NextCursor != "" || a.feeds.Load() != 4 {
		t.Fatalf("reopened %d, fresh %v, calls %d", len(p.Items), p.WarmFresh, a.feeds.Load())
	}
	for _, item := range p.Items {
		if item.Cover != "" || item.ProgressSec != 0 {
			t.Fatal("private fields on disk")
		}
	}
}

func TestHongguoRefreshKeepsPagedWindowAndNewRanks(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	now := time.Now()
	e.catalog.now = func() time.Time { return now }
	a := &catalogFixture{mode: ModeHongguo}
	a.load = func(n int, q FeedQuery) (FeedPage, error) {
		p := FeedPage{NextCursor: fmt.Sprint(n), HasMore: true}
		for i := range 9 {
			id := fmt.Sprint((min(n, 13)-1)*9 + i)
			p.Items = append(p.Items, MediaCard{Source: a.mode, ID: id, Title: id})
		}
		return p, nil
	}
	q := FeedQuery{Channel: hgChRecommend}
	page := catalogPage(t, e, a, q, "prefer")
	for range 12 {
		page = catalogPage(t, e, a, FeedQuery{Channel: hgChDiscover, Cursor: page.NextCursor}, "prefer")
	}
	now = now.Add(16 * time.Minute)
	before := e.catalog.disk.Stats()
	page = catalogPage(t, e, a, q, "refresh")
	if len(page.Items) != 117 || page.Items[0].ID != "108" || page.Items[9].ID != "0" || page.NextCursor != "14" {
		t.Fatal("short refresh lost a page or did not move new ranks")
	}
	if writes := e.catalog.disk.Stats().Writes - before.Writes; writes != 1 {
		t.Fatalf("rank change wrote %d objects", writes)
	}
	now = now.Add(16 * time.Minute)
	catalogPage(t, e, a, q, "refresh")
	e.catalog.disk.Close()
	e = catalogEnv(t, dir)
	e.catalog.now = func() time.Time { return now }
	read := catalogPage(t, e, a, FeedQuery{Channel: hgChDiscover}, "read")
	if !read.WarmFresh || len(read.Items) != 117 || read.Items[9].ID != "0" || read.NextCursor != "" || a.feeds.Load() != 15 {
		t.Fatalf("lost restart grid, count=%d fresh=%v", len(read.Items), read.WarmFresh)
	}
}
