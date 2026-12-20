package core

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestForegroundCatalogDisplay(t *testing.T) {
	for _, m := range []Mode{ModeBili, ModeFanqie, ModeYouTube, ModeXimalaya, ModeHongguo, ModeRenren, ModeDongpian} {
		t.Run(string(m), func(t *testing.T) {
			dir := t.TempDir()
			e := catalogEnv(t, dir)
			now := time.Now()
			e.catalog.now = func() time.Time { return now }
			a := &catalogFixture{mode: m, account: "a"}
			q := FeedQuery{Channel: "hot", Filter: url.Values{"type": {"xx"}}}
			digest := strings.Repeat("c", 64)
			a.load = func(int, FeedQuery) (FeedPage, error) {
				cover := "http://127.0.0.1:8123/api/v1/image?ck=" + digest
				if m == ModeBili || m == ModeYouTube {
					cover += "&cache=thumb-v1"
				}
				return FeedPage{HasMore: true, NextCursor: "private", Items: []MediaCard{{Source: m, ID: "123", Title: "one", Cover: cover}}}, nil
			}
			catalogPage(t, e, a, q, "prefer")
			e.catalog.disk.Close()
			e = catalogEnv(t, dir)
			e.catalog.now = func() time.Time { return now }
			e.apiBase = "http://127.0.0.1:8125"
			read := func() FeedPage {
				p, err := e.cachedFeed(t.Context(), m, a, q, "read", "display")
				if err != nil {
					t.Fatal(err)
				}
				return p
			}
			p := read()
			if len(p.Items) != 1 || !p.WarmFresh || !p.NeedsCursor || p.NextCursor != "" || p.HasMore || !strings.HasPrefix(p.Items[0].Cover, e.apiBase) || !strings.Contains(p.Items[0].Cover, digest) {
				t.Fatalf("bad restore: %#v", p)
			}
			a.account = "other"
			if len(read().Items) > 0 {
				t.Fatal("account leak")
			}
			a.account = "a"
			now = now.Add(15 * time.Minute)
			if read().WarmFresh || a.feeds.Load() != 1 {
				t.Fatal("stale or fetched on read")
			}
			catalogPage(t, e, a, q, "refresh")
			if a.feeds.Load() != 2 {
				t.Fatal("explicit refresh was skipped")
			}
		})
	}
}

func TestSessionReadsScopedAndInvalidated(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeBili, account: "a"}
	now := time.Now()
	e.catalog.now = func() time.Time { return now }
	calls := 0
	read := func(kind string, force bool) int {
		n, err := sessionRead(t.Context(), e, a.mode, a, kind, "same", time.Minute, force, func() (int, error) { calls++; return calls, nil }, func(n int) bool { return true })
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, kind := range []string{"comments", "search", "multi-search", "suggest", "hot", "channels", "browse"} {
		n := read(kind, false)
		if read(kind, false) != n || read(kind, true) != n+1 {
			t.Fatal(kind)
		}
	}
	e.catalog.invalidatePrefix("comments:bili:")
	if n := calls; read("comments", false) != n+1 {
		t.Fatal("stale after post")
	}
	a.account = "b"
	if n := calls; read("comments", false) != n+1 {
		t.Fatal("account leak")
	}
	now = now.Add(time.Minute)
	if n := calls; read("comments", false) != n+1 {
		t.Fatal("expired")
	}
	if e.catalog.disk.Stats().WrittenBytes != 0 {
		t.Fatal("private data persisted")
	}
}

func TestSessionPageRetiresSpentCursorOnly(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeYouTube}
	calls := 0
	read := func(id, cursor string) int {
		n, err := sessionPage(t.Context(), e, a.mode, a, "search", id, cursor, time.Minute, func() (int, error) { calls++; return calls, nil }, func(int) bool { return true })
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if read("a", "") != 1 || read("a", "") != 1 || read("b", "") != 2 || read("a", "once") != 3 || read("b", "") != 2 || read("a", "") != 4 {
		t.Fatal("cursor replay or unrelated eviction")
	}
}

func TestSessionPersonalRevisit(t *testing.T) {
	for _, tc := range []struct {
		m  Mode
		ch string
	}{
		{ModeBili, "mine"}, {ModeRenren, "mine"}, {ModeXimalaya, "mine"},
		{ModeHongguo, "track"}, {ModeFanqie, "shelf"}, {ModeFanqie, "recent"},
	} {
		t.Run(string(tc.m)+"/"+tc.ch, func(t *testing.T) {
			e := catalogEnv(t, t.TempDir())
			a := &catalogFixture{mode: tc.m, account: "a"}
			now := time.Now()
			e.catalog.now = func() time.Time { return now }
			a.load = func(int, FeedQuery) (FeedPage, error) {
				return FeedPage{Shelves: []Shelf{{Items: []MediaCard{{ID: "private"}}}}}, nil
			}
			read := func(policy string, expected int32) {
				t.Helper()
				page, err := e.sessionFeed(t.Context(), tc.m, a, FeedQuery{Channel: tc.ch}, policy)
				if err != nil || len(page.Shelves) != 1 || a.feeds.Load() != expected {
					t.Fatalf("%s expected %d actual %d err %v", policy, expected, a.feeds.Load(), err)
				}
			}
			read("prefer", 1)
			read("prefer", 1)
			read("refresh", 2)
			a.account = "b"
			read("prefer", 3)
			now = now.Add(30 * time.Second)
			read("prefer", 4)
			e.catalog.invalidateDetails(tc.m)
			read("prefer", 5)
			if tc.m == ModeHongguo {
				e.catalog.resetMode(ModeFanqie)
				read("prefer", 6)
			}
			if e.catalog.disk.Stats().WrittenBytes != 0 {
				t.Fatal("private shelf on disk")
			}
		})
	}
}

func TestCatalogEmptySelectionTTL(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeBili}
	now := time.Now()
	e.catalog.now = func() time.Time { return now }
	a.load = func(i int, q FeedQuery) (FeedPage, error) {
		p := FeedPage{Filters: []FilterGroup{{Key: "year"}}}
		if i == 3 {
			p.Items = []MediaCard{{Source: a.mode, ID: "new"}}
		}
		return p, nil
	}
	q := FeedQuery{Channel: "pgc", Filter: url.Values{"year": {"2027"}}}
	for range 2 {
		catalogPage(t, e, a, q, "prefer")
	}
	if a.feeds.Load() != 1 || e.catalog.disk.Stats().WrittenBytes != 0 {
		t.Fatal("empty selection not confined to memory")
	}
	now = now.Add(31 * time.Second)
	catalogPage(t, e, a, q, "prefer")
	if a.feeds.Load() != 2 || len(catalogPage(t, e, a, q, "refresh").Items) != 1 {
		t.Fatal("expiry or explicit refresh failed")
	}
	catalogPage(t, e, a, q, "refresh")
	if len(catalogPage(t, e, a, q, "read").Items) != 1 {
		t.Fatal("lost old snapshot")
	}
}

func TestCatalogEmptyChartDoesNotReplaceRows(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeFanqie}
	a.load = func(i int, q FeedQuery) (FeedPage, error) {
		if i == 2 {
			return FeedPage{Items: []MediaCard{{Source: a.mode, ID: "1"}}}, nil
		}
		return FeedPage{}, nil
	}
	q := FeedQuery{Channel: "charts", Filter: url.Values{"board": {"0_1_12"}}}
	for range 2 {
		catalogPage(t, e, a, q, "prefer")
	}
	if a.feeds.Load() != 1 || e.catalog.disk.Stats().Writes != 0 {
		t.Fatal("repeated or persisted empty board")
	}
	catalogPage(t, e, a, q, "refresh")
	if _, err := e.cachedFeed(t.Context(), a.mode, a, q, "save", "refresh"); err == nil {
		t.Fatal("empty response replaced board")
	}
	if p := catalogPage(t, e, a, q, "read"); len(p.Items) != 1 {
		t.Fatal("lost existing rows")
	}
}

func TestSessionEmptyComments(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeFanqie}
	now := time.Now()
	e.catalog.now = func() time.Time { return now }
	calls := 0
	for _, want := range []int{1, 1, 2} {
		_, err := sessionPage(t.Context(), e, a.mode, a, "comments:fanqie", "book", "", 2*time.Minute, func() (CommentPage, error) { calls++; return CommentPage{}, nil }, func(p CommentPage) bool { return len(p.Items) > 0 })
		if err != nil || calls != want {
			t.Fatal(calls, err)
		}
		now = now.Add(16 * time.Second)
	}
}
