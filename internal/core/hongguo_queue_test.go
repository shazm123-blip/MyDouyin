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
	if len(read.Items) != 29 || read.Items[0].ID != "5" || read.Items[1].ID != "7" || read.Items[28].ID != "34" || read.HasMore || read.NextCursor != "" {
		t.Fatal("queue order, capacity or consumption", len(read.Items))
	}
	for _, c := range read.Items {
		if c.Cover != "" || c.Extra != nil || c.ProgressSec != 0 {
			t.Fatal("private data retained")
		}
	}
	live := catalogPage(t, e, a, q, "prefer")
	if live.Items[0].ID != "5" || live.NextCursor != "3" {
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

func TestDiscoveryPreloadStaysInMemory(t *testing.T) {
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
			if after.WrittenBytes != before.WrittenBytes || after.Writes != before.Writes || len(read.Items) != 18 || read.Items[0].ID != "0" {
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
				if len(p.Items) != hgPendingLimit || p.Items[len(p.Items)-1].ID != "35" {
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

func TestHongguoStagedBoundaries(t *testing.T) {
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
	before := e.catalog.disk.Stats().WrittenBytes
	advance()
	advance()
	h.markPlayed(warm, scope, "10")
	if before != e.catalog.disk.Stats().WrittenBytes {
		t.Fatal("speculative progress persisted")
	}
	h.markPlayed(t.Context(), scope, "10")
	p := catalogPage(t, e, a, q, "read")
	if len(p.Items) != 19 || p.Items[18].ID != "19" {
		t.Fatal("playing one page promoted a later page")
	}
	before = e.catalog.disk.Stats().WrittenBytes
	for i := 0; i < hgStagedLimit/10+2; i++ {
		advance()
	}
	if before != e.catalog.disk.Stats().WrittenBytes || len(e.catalog.hgStaged) != hgStagedLimit/10 {
		t.Fatal("unbounded or persisted prefetch")
	}
	catalogPage(t, e, a, q, "refresh")
	advance()
	if len(e.catalog.hgStaged) != 0 {
		t.Fatal("old continuation restored after refresh")
	}
}
