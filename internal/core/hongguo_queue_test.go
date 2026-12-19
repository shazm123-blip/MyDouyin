package core

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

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
