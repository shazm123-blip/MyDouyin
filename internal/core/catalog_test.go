package core

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/fq"
	"douyin/internal/hg"
)

type catalogFixture struct {
	base
	mode           Mode
	account        string
	blocked        bool
	feeds, details atomic.Int32
	load           func(int, FeedQuery) (FeedPage, error)
}

func (a *catalogFixture) previewAccount(channel string) (string, bool) { return a.account, !a.blocked }
func (a *catalogFixture) Feed(_ context.Context, q FeedQuery) (FeedPage, error) {
	i := int(a.feeds.Add(1))
	if a.load != nil {
		return a.load(i, q)
	}
	p := FeedPage{HasMore: true, NextCursor: "private-cursor", Filters: []FilterGroup{{Key: "sort", Label: "排序"}}}
	for j := range 23 {
		p.Items = append(p.Items, MediaCard{Source: a.mode, ID: fmt.Sprint(j), Title: fmt.Sprint(i), ProgressSec: 36, Extra: map[string]any{"private": "not-on-disk", "big": int64(9223372036854775806)}})
	}
	return p, nil
}
func (a *catalogFixture) Detail(_ context.Context, q DetailQuery) (Detail, error) {
	return Detail{Card: MediaCard{Source: a.mode, ID: q.ID, Title: fmt.Sprint(a.details.Add(1))}}, nil
}
func catalogEnv(t *testing.T, dir string) *env {
	t.Helper()
	e := &env{catalog: newCatalogCache(dir, defaultSettings.CacheMiB), cacheDir: dir, token: "private-token", apiBase: "http://127.0.0.1:8123"}
	t.Cleanup(e.catalog.disk.Close)
	return e
}
func catalogPage(t *testing.T, e *env, a *catalogFixture, q FeedQuery, action string) FeedPage {
	t.Helper()
	preview := "save"
	if action == "read" {
		preview = "read"
	}
	p, err := e.cachedFeed(t.Context(), a.mode, a, q, preview, action)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func TestCatalogSessionAndRestart(t *testing.T) {
	for _, m := range []Mode{ModeBili, ModeYouTube, ModeHongguo, ModeFanqie, ModeRenren, ModeXimalaya, ModeDongpian} {
		t.Run(string(m), func(t *testing.T) {
			dir := t.TempDir()
			e := catalogEnv(t, dir)
			a := &catalogFixture{mode: m, account: "private-account"}
			q := FeedQuery{Channel: "rank", Filter: url.Values{"sort": {"private-filter"}}}
			p := catalogPage(t, e, a, q, "prefer")
			p.Items[0].Title = "client mutation"
			p = catalogPage(t, e, a, q, "prefer")
			if p.Items[0].Title != "1" || !p.HasMore || p.NextCursor != "private-cursor" || a.feeds.Load() != 1 || fmt.Sprint(p.Items[0].Extra["big"]) != "9223372036854775806" {
				t.Fatal("bad memory copy")
			}
			e.catalog.disk.Close()
			e = catalogEnv(t, dir)
			preview := catalogPage(t, e, a, q, "read")
			if len(preview.Items) != 23 || preview.Items[0].ProgressSec != 0 || preview.Items[0].Extra != nil || len(preview.Filters) != 1 || preview.HasMore || preview.NextCursor != "" {
				t.Fatal("incorrect snapshot")
			}
			other := FeedQuery{Channel: q.Channel, Filter: url.Values{"sort": {"B"}}}
			if len(catalogPage(t, e, a, other, "read").Items) != 0 {
				t.Fatal("filter leak")
			}
			a.account = "account-B"
			if len(catalogPage(t, e, a, q, "read").Items) != 0 {
				t.Fatal("account leak")
			}
			catalogPage(t, e, a, q, "prefer")
			a.account = "private-account"
			if catalogPage(t, e, a, q, "read").Items[0].Title != "1" {
				t.Fatal("lost original account")
			}
			if err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				b, err := os.ReadFile(p)
				for _, word := range []string{"not-on-disk", "private-", "127.0.0.1"} {
					if strings.Contains(string(b), word) {
						t.Errorf("disk leak %s", word)
					}
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCatalogTTLManualRefreshAndPaging(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	now := time.Now()
	e.catalog.now = func() time.Time { return now }
	a := &catalogFixture{mode: ModeFanqie}
	q := FeedQuery{Channel: "category", Filter: url.Values{"category": {"1014"}}}
	catalogPage(t, e, a, q, "prefer")
	for _, cursor := range []string{"app:10", "10", "app:10"} {
		next := q
		next.Cursor = cursor
		catalogPage(t, e, a, next, "prefer")
	}
	if a.feeds.Load() != 3 {
		t.Fatal("offset and web cursor confused")
	}
	catalogPage(t, e, a, q, "refresh")
	next := q
	next.Cursor = "app:10"
	catalogPage(t, e, a, next, "prefer")
	if a.feeds.Load() != 5 {
		t.Fatal("old page appended after refresh")
	}
	now = now.Add(30 * time.Minute)
	catalogPage(t, e, a, q, "prefer")
	if a.feeds.Load() != 6 {
		t.Fatal("expired page reused")
	}
	a.load = func(int, FeedQuery) (FeedPage, error) { return FeedPage{}, errors.New("offline") }
	if _, err := e.cachedFeed(t.Context(), a.mode, a, q, "save", "refresh"); err == nil {
		t.Fatal("missing offline error")
	}
	if p := catalogPage(t, e, a, q, "read"); p.Items[0].Title != "6" {
		t.Fatal("lost good data")
	}
	now = now.Add(24 * time.Hour)
	if p := catalogPage(t, e, a, q, "read"); len(p.Items) != 0 {
		t.Fatal("expired preview")
	}
}

func TestCatalogJoinAndSupersede(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeHongguo}
	started, release := make(chan struct{}), make(chan struct{})
	a.load = func(n int, q FeedQuery) (FeedPage, error) {
		if n == 1 {
			close(started)
			<-release
		}
		return FeedPage{Items: []MediaCard{{Source: a.mode, ID: "1", Title: fmt.Sprint(n)}}}, nil
	}
	done := make(chan error, 2)
	load := func(ch string) {
		_, err := e.cachedFeed(t.Context(), a.mode, a, FeedQuery{Channel: ch}, "save", "prefer")
		done <- err
	}
	go load("recommend")
	<-started
	go load("discover")
	deadline := time.Now().Add(3 * time.Second)
	for e.catalog.metrics().Joined != 1 {
		if time.Now().After(deadline) {
			close(release)
			t.Fatal("requests failed to merge")
		}
		time.Sleep(time.Millisecond)
	}
	q := FeedQuery{Channel: "recommend"}
	catalogPage(t, e, a, q, "refresh")
	close(release)
	for range 2 {
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal("late publish", err)
		}
	}
	if a.feeds.Load() != 2 || catalogPage(t, e, a, q, "read").Items[0].Title != "2" {
		t.Fatal("overwritten by old response")
	}
}

func TestCatalogPrivateAndTVBox(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeTVBox}
	a.load = func(int, FeedQuery) (FeedPage, error) {
		p := FeedPage{}
		for _, id := range []string{"history", "home", "disc-film"} {
			p.Shelves = append(p.Shelves, Shelf{ID: id, Items: []MediaCard{{Source: ModeTVBox, ID: id, Title: id}}})
		}
		return p, nil
	}
	q := FeedQuery{Channel: "discover"}
	catalogPage(t, e, a, q, "prefer")
	writes := e.catalog.disk.Stats().Writes
	catalogPage(t, e, a, q, "prefer")
	if e.catalog.disk.Stats().Writes != writes {
		t.Fatal("unchanged public shelves written twice")
	}
	p := catalogPage(t, e, a, q, "read")
	if a.feeds.Load() != 2 || len(p.Shelves) != 1 || p.Shelves[0].ID != "disc-film" {
		t.Fatal("cached private TV shelves")
	}
	a.blocked = true
	if p = catalogPage(t, e, a, q, "read"); len(p.Shelves) > 0 {
		t.Fatal("blocked preview leaked")
	}
}

func TestCatalogDetailIsolation(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeYouTube}
	q := DetailQuery{ID: "public"}
	get := func() Detail {
		d, err := e.cachedDetail(t.Context(), a.mode, a, q, "prefer")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := get()
	d.ResumePositionSec = 42
	if get().ResumePositionSec != 0 || a.details.Load() != 1 {
		t.Fatal("replayed progress")
	}
	a.account = "other"
	get()
	ev := &events{onAuth: e.catalog.reset}
	ev.Emit(EvAuthUpdated, nil)
	get()
	if a.details.Load() != 3 {
		t.Fatal("wrong identity or invalidation")
	}
}

func TestCatalogBookAndDramaRedaction(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	svc, err := fq.NewService(fq.DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	book := &fanqieMode{e: e, svc: svc, books: newAdaptCache[fq.BookDetail](2), dirs: newAdaptCache[fq.Directory](2)}
	id := "7200000000000000101"
	uri := "https://p3-sign.byteimg.com/cover.jpg?x-signature=secret"
	book.books.put(id, fq.BookDetail{BookSummary: fq.BookSummary{Title: "测试书", BookID: id, CoverURL: uri}})
	book.dirs.put(id, fq.Directory{BookID: id, Chapters: []fq.ChapterMeta{{Title: "第一章", ItemID: "2", URL: uri, Locked: true}}})
	if _, err = book.Detail(t.Context(), DetailQuery{ID: id}); err != nil {
		t.Fatal(err)
	}
	h := &hongguoMode{e: e, series: newAdaptCache[hg.Series](2), episodes: newAdaptCache[[]hg.Episode](2)}
	h.series.put(id, hg.Series{ID: id, Title: "测试剧", CoverURL: uri, RelatedNovel: &hg.RelatedNovel{CoverURL: uri}})
	h.episodes.put(id, []hg.Episode{{ID: "3", CoverURL: uri}})
	if _, err = h.detailContent(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	e.catalog.disk.Close()
	e = catalogEnv(t, dir)
	h.e = e
	book.e = e
	book.books.clear()
	book.dirs.clear()
	h.series.clear()
	h.episodes.clear()
	d, err := book.Detail(t.Context(), DetailQuery{ID: id})
	if err != nil || d.Card.Title != "测试书" || !strings.Contains(d.Card.Cover, "ck=") || strings.Contains(d.Card.Cover, "secret") || d.Routes[0].Episodes[0].Title != "第一章 🔒" {
		t.Fatal("book restart", err)
	}
	v, err := h.detailContent(t.Context(), id)
	if err != nil || v.Series.CoverURL != "" || v.Series.RelatedNovel.CoverURL != "" || v.Episodes[0].CoverURL != "" || v.CoverKey == "" {
		t.Fatal("series restart", err)
	}
}

func TestCatalogBoundedPool(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	s := e.catalog
	s.limit = 10
	now := time.Now()
	s.now = func() time.Time { return now }
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range []string{"a", "b", "c"} {
		s.putLocked(k, []byte("12345"), time.Minute, nil)
		now = now.Add(time.Second)
	}
	s.putLocked("huge", make([]byte, 11), time.Minute, nil)
	if s.entries["a"].data != nil || s.entries["huge"].data != nil || s.stats.Bytes != 10 || s.stats.Evicted != 1 {
		t.Fatal("byte budget not enforced")
	}
	// Test the entry cap separately from expiry and byte pressure.
	s.forgetLocked("b")
	s.forgetLocked("c")
	s.limit = 1024
	for i := range 120 {
		s.putLocked(fmt.Sprint(i), []byte("x"), time.Hour, nil)
		now = now.Add(time.Second)
	}
	if len(s.entries) != 96 || s.stats.Bytes != 96 {
		t.Fatal("entry count not enforced")
	}
}

func TestCatalogScopeChangesDuringFetch(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeFanqie, account: "A"}
	q := FeedQuery{Channel: "category", Filter: url.Values{"category": {"42"}}}
	a.load = func(int, FeedQuery) (FeedPage, error) {
		a.account = "B"
		return FeedPage{Items: []MediaCard{{Source: a.mode, ID: "1", Title: "A"}}}, nil
	}
	if _, err := e.cachedFeed(t.Context(), a.mode, a, q, "save", "prefer"); !errors.Is(err, context.Canceled) {
		t.Fatalf("account change returned %v", err)
	}
	for _, a.account = range []string{"A", "B"} {
		if len(catalogPage(t, e, a, q, "read").Items) != 0 {
			t.Fatal("published across account change")
		}
	}
	a.load = nil
	catalogPage(t, e, a, q, "prefer")
	a.load = func(int, FeedQuery) (FeedPage, error) { return FeedPage{}, nil }
	if _, err := e.cachedFeed(t.Context(), a.mode, a, q, "save", "refresh"); err == nil || len(catalogPage(t, e, a, q, "read").Items) == 0 {
		t.Fatal("empty refresh lost prior books")
	}
}

func TestCatalogSharedVersionsAndAnchors(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeFanqie, account: "one"}
	a.load = func(n int, q FeedQuery) (FeedPage, error) {
		c := MediaCard{Source: a.mode, ID: "same", Title: "book", ProgressSec: n, Badge: q.Channel, Subtitle: q.Channel}
		return FeedPage{Items: []MediaCard{c}, Shelves: []Shelf{{ID: "rank", Items: []MediaCard{c}}}}, nil
	}
	lookup := func(ch string) (FeedPage, pageCard) {
		q := FeedQuery{Channel: ch}
		p := catalogPage(t, e, a, q, "prefer")
		if len(p.PositionKey) != 64 || p.PositionKey != catalogPage(t, e, a, q, "read").PositionKey {
			t.Fatal("missing or unstable anchor namespace")
		}
		rec := e.catalog.entries[catalogKey(p.PositionKey, e.getAPIBase())]
		if rec.page.items[0].version != rec.page.shelves[0][0].version {
			t.Fatal("duplicate in shelf")
		}
		return p, rec.page.items[0]
	}
	p, x := lookup("discover")
	q, y := lookup("charts")
	if p.PositionKey == q.PositionKey || x.version != y.version {
		t.Fatal("expected separate lists referencing one entity")
	}
	hit, _ := lookup("discover")
	if hit.Items[0].ProgressSec != 1 || hit.Shelves[0].Items[0].Badge != "discover" || hit.Items[0].Subtitle != "discover" {
		t.Fatal("list overlay overwritten")
	}
	a.account = "two"
	r, z := lookup("charts")
	if q.PositionKey == r.PositionKey || y.version == z.version {
		t.Fatal("shared between accounts")
	}
	e.catalog.reset()
	if e.catalog.metrics().Bytes != 0 {
		t.Fatal("did not release page references")
	}
}

func TestCatalogBudgetAndSettings(t *testing.T) {
	for os, reserve := range map[string]int{"ios": 50, "darwin": 50, "android": 192} {
		want := 512
		if os == "darwin" {
			want = 2048
		} else if os == "ios" {
			want = 1024
		}
		if defaultCacheMiB(os) != want {
			t.Fatal(os)
		}
		for _, mb := range []int{256, 512, 2048, 8192} {
			covers, pages := cacheShares(os, mb)
			if pages <= 0 || covers <= 0 || covers+pages+int64(reserve)<<20 != int64(mb)<<20 {
				t.Fatal(os, mb)
			}
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	e := catalogEnv(t, dir)
	e.settings = openSettings(path)
	e.thumbnails = newThumbnailStore(dir, defaultSettings.CacheMiB)
	defer e.thumbnails.Close()
	for _, bad := range []string{`{"cacheMiB":255}`, `{"cacheMiB":8193}`} {
		if _, _, err := e.settings.Patch([]byte(bad)); err == nil {
			t.Fatal("accepted invalid budget")
		}
	}
	if _, err := (&Core{env: e}).applySettings([]byte(`{"cacheMiB":768}`)); err != nil {
		t.Fatal(err)
	}
	if openSettings(path).Get().CacheMiB != 768 {
		t.Fatal("lost setting")
	}
	covers, pages := cacheShares(runtime.GOOS, 768)
	if e.catalog.disk.Stats().Limit != pages || e.thumbnails.Stats().Limit != covers {
		t.Fatal("live limits did not change")
	}
}

func TestCatalogStartupSkipsHiddenAndDisabled(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	q := FeedQuery{Channel: "home"}
	for _, m := range []Mode{ModeYouTube, ModeBili, ModeXimalaya} {
		catalogPage(t, e, &catalogFixture{mode: m, account: "A"}, q, "prefer")
	}
	e.catalog.disk.Close()
	e = catalogEnv(t, dir)
	e.settings = openSettings(filepath.Join(dir, "local.json"))
	e.settings.s.HiddenModes = []Mode{ModeYouTube}
	e.preloadCatalog([]Mode{ModeYouTube, ModeBili})
	deadline := time.Now().Add(2 * time.Second)
	for e.catalog.disk.Stats().Preloaded < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	a := &catalogFixture{mode: ModeBili, account: "B"}
	if len(catalogPage(t, e, a, q, "read").Items) != 0 {
		t.Fatal("another account read preloaded data")
	}
	a.account = "A"
	if len(catalogPage(t, e, a, q, "read").Items) == 0 || a.feeds.Load() != 0 {
		t.Fatal("expected local data only")
	}
	e.catalog.disk.Close()
	if stats := e.catalog.disk.Stats(); stats.WarmHits != 2 || stats.Preloaded != 2 {
		t.Fatalf("hidden or disabled mode preloaded %+v", stats)
	}
}

func TestCatalogResumeAcrossTwoRestarts(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	a := &catalogFixture{mode: ModeFanqie, account: "one"}
	q := FeedQuery{Channel: "discover"}
	a.load = func(n int, _ FeedQuery) (FeedPage, error) {
		return FeedPage{Items: []MediaCard{{Source: a.mode, ID: fmt.Sprint(n), Title: "row"}}, NextCursor: fmt.Sprint(n), HasMore: true}, nil
	}
	for n := 1; n <= 3; n++ {
		e := catalogEnv(t, dir)
		e.catalog.now = func() time.Time { return now.Add(time.Duration(n-1) * time.Hour) }
		p := catalogPage(t, e, a, q, "resume")
		if len(p.Items) != n || p.Items[0].ID != "1" || p.NextCursor != fmt.Sprint(n) {
			t.Fatalf("lost restored list %+v", p)
		}
		preview := catalogPage(t, e, a, q, "read")
		if len(preview.Items) != n || preview.NextCursor != "" || strings.Contains(preview.Items[0].Cover, "token") {
			t.Fatal("bad snapshot")
		}
		if n == 3 {
			e.catalog.now = func() time.Time { return now.Add(24 * time.Hour) }
			if len(catalogPage(t, e, a, q, "read").Items) > 0 {
				t.Fatal("resuming extended retention")
			}
			if fresh := catalogPage(t, e, a, q, "refresh"); len(fresh.Items) != 1 || fresh.Items[0].ID != "4" {
				t.Fatal("manual refresh kept old rows")
			}
		}
		e.catalog.disk.Close()
	}
}

func TestCatalogExpiryReclaimsWithoutQuotaPressure(t *testing.T) {
	s := catalogEnv(t, t.TempDir()).catalog
	now := time.Now()
	s.now = func() time.Time { return now }
	s.mu.Lock()
	s.putLocked("short", []byte("1234"), time.Second, nil)
	s.putLocked("long", []byte("12"), time.Hour, nil)
	s.mu.Unlock()
	now = now.Add(time.Second)
	if st := s.metrics(); st.Bytes != 2 || st.Evicted != 1 {
		t.Fatal(st)
	}
	now = now.Add(time.Hour)
	if st := s.metrics(); st.Bytes != 0 || st.Evicted != 2 {
		t.Fatal(st)
	}
}

func warmCatalogScan(t *testing.T, s *catalogCache) {
	t.Helper()
	for i := range catalogSlots {
		key := fmt.Sprintf("old-%03d", i)
		for range 2 {
			_, err := catalogLoad(t.Context(), s, key, func() time.Duration { return time.Hour }, false, func() bool { return true },
				func() (string, error) { return key, nil }, func(string) bool { return true }, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestCatalogBurstAfterRepeatedScan(t *testing.T) {
	for _, limit := range []int{8 << 20, 720} {
		s := catalogEnv(t, t.TempDir()).catalog
		s.limit = limit
		warmCatalogScan(t, s)
		s.mu.Lock()
		for i := range 20 {
			s.putLocked(fmt.Sprint(i), []byte("123456789"), time.Minute, nil)
		}
		for i := range 20 {
			if _, ok := s.entries[fmt.Sprint(i)]; !ok {
				t.Errorf("lost site %d", i)
			}
		}
		if !s.entries["old-095"].reused || s.stats.Bytes > limit {
			t.Error("lost recent hot entry or exceeded capacity")
		}
		s.mu.Unlock()
	}
}
