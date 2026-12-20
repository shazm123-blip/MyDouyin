package core

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"douyin/internal/assetcache"
	"douyin/internal/yt"
)

type snapshotYT struct {
	yt.Service
	account string
	calls   atomic.Int32
}

func (s *snapshotYT) HasSession() bool           { return s.account != "" }
func (s *snapshotYT) CurrentAccount() yt.Account { return yt.Account{ChannelID: s.account} }
func (s *snapshotYT) Subscriptions(context.Context, string) (yt.FeedPage, error) {
	s.calls.Add(1)
	return yt.FeedPage{Items: []yt.Video{{ID: "M7lc1UVf-VE", Title: "saved", Author: "owner", ChannelID: "UCtest"}}}, nil
}
func (s *snapshotYT) LibraryFeed(ctx context.Context, _, cursor string) (yt.FeedPage, error) {
	return s.Subscriptions(ctx, cursor)
}
func (s *snapshotYT) Channel(ctx context.Context, _, cursor string) (yt.ChannelInfo, error) {
	p, err := s.Subscriptions(ctx, cursor)
	return yt.ChannelInfo{ID: "UCtest", Videos: p.Items, Continuation: "private-cursor"}, err
}

func TestYouTubePersonalSnapshots(t *testing.T) {
	for _, ch := range []string{"subs", "library", "author:UCtest"} {
		t.Run(ch, func(t *testing.T) {
			dir := t.TempDir()
			e := catalogEnv(t, dir)
			svc := &snapshotYT{account: "account-a"}
			a := &ytMode{svc: svc, e: e}
			q := FeedQuery{Channel: ch}
			if _, err := e.cachedFeed(t.Context(), ModeYouTube, a, q, "save", "prefer"); err != nil {
				t.Fatal(err)
			}
			calls := svc.calls.Load()
			e.catalog.disk.Close()
			e = catalogEnv(t, dir)
			a.e = e
			ctx := assetcache.Speculative(t.Context())
			for _, account := range []string{"account-b", "", "account-a"} {
				svc.account = account
				p, err := e.cachedFeed(ctx, ModeYouTube, a, q, "read", "")
				if err != nil || (len(p.Items)+len(p.Shelves) > 0) != (account == "account-a") || p.NextCursor != "" || p.HasMore {
					t.Fatalf("wrong snapshot for %q: %+v %v", account, p, err)
				}
				if ch == "library" && account == "account-a" && len(p.Shelves) != 3 {
					t.Fatal("missing shelves")
				}
				if _, err = e.cachedFeed(ctx, ModeYouTube, a, q, "save", "prefer"); err != nil {
					t.Fatal(err)
				}
				if svc.calls.Load() != calls {
					t.Fatal("background accessed private feed")
				}
			}
		})
	}
}

type savedSnapshotYT struct {
	*snapshotYT
	active string
}

func (s *savedSnapshotYT) Home(ctx context.Context, cursor string) (yt.FeedPage, error) {
	return s.Subscriptions(ctx, cursor)
}

func TestYouTubeHomeWarmupWithoutChannelID(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	svc := &savedSnapshotYT{snapshotYT: &snapshotYT{account: "signed"}}
	a := &ytMode{svc: svc, e: e}
	q := FeedQuery{Channel: "home"}
	warm := assetcache.Speculative(t.Context())
	// Without any trustworthy identifier only a foreground request may go live.
	if p, err := e.cachedFeed(warm, ModeYouTube, a, q, "save", "prefer"); err != nil || len(p.Items) != 0 || svc.calls.Load() != 0 {
		t.Fatal("unscoped warmup accessed home", err)
	}
	if p, err := e.cachedFeed(t.Context(), ModeYouTube, a, q, "save", "prefer"); err != nil || len(p.Items) != 1 || e.catalog.disk.Stats().WrittenBytes != 0 {
		t.Fatal("unscoped foreground home must be available without persistence", err)
	}
	svc.active = "one"
	if p, err := e.cachedFeed(warm, ModeYouTube, a, q, "save", "prefer"); err != nil || len(p.Items) != 1 || svc.calls.Load() != 2 {
		t.Fatal("saved login did not warm home", err)
	}
	e.catalog.disk.Close()
	e = catalogEnv(t, dir)
	a.e = e
	for _, id := range []string{"two", "", "one"} {
		svc.active = id
		p, err := e.cachedFeed(warm, ModeYouTube, a, q, "read", "")
		if err != nil || (len(p.Items) == 1 && p.WarmFresh) != (id == "one") || (id != "one" && len(p.Items) > 0) {
			t.Fatal("incorrect home snapshot after restart", err)
		}
	}
	if svc.calls.Load() != 2 || e.catalog.disk.Stats().WrittenBytes != 0 {
		t.Fatal("repeat read fetched or wrote data")
	}
}

func (s *savedSnapshotYT) CurrentAccount() yt.Account { return yt.Account{Name: "shared name"} }
func (s *savedSnapshotYT) Accounts() []yt.SavedAccount {
	return []yt.SavedAccount{{ID: s.active, Active: true}}
}
func (s *savedSnapshotYT) SwitchAccount(id string) error { s.active = id; return nil }
func (s *savedSnapshotYT) RemoveAccount(string) error    { s.active = ""; return nil }
func TestYouTubePersonalScopeWithoutChannelID(t *testing.T) {
	svc := &savedSnapshotYT{snapshotYT: &snapshotYT{account: "signed"}, active: "one"}
	a := &ytMode{svc: svc}
	first := previewScope(a, "subs")
	svc.active = "two"
	if first == "" || first == previewScope(a, "subs") {
		t.Fatal("missing or shared scope")
	}
	svc.active = ""
	if previewScope(a, "subs") != "" {
		t.Fatal("unsafe anonymous scope")
	}
}

type windowYT struct{ *snapshotYT }

func (s *windowYT) slice(cursor string) (yt.FeedPage, error) {
	s.calls.Add(1)
	p := yt.FeedPage{Items: []yt.Video{{ID: "video" + cursor, Title: "window"}}}
	if cursor == "" {
		p.Continuation = "next"
		for i := 0; i < 15; i++ {
			p.Items = append(p.Items, yt.Video{ID: fmt.Sprint(i), Title: "first"})
		}
	}
	return p, nil
}
func (s *windowYT) Subscriptions(_ context.Context, cursor string) (yt.FeedPage, error) {
	return s.slice(cursor)
}
func (s *windowYT) TopicFeed(_ context.Context, _, cursor string) (yt.FeedPage, error) {
	return s.slice(cursor)
}
func (s *windowYT) LibraryFeed(_ context.Context, _, cursor string) (yt.FeedPage, error) {
	return s.slice(cursor)
}
func (s *windowYT) Channel(_ context.Context, id, cursor string) (yt.ChannelInfo, error) {
	p, _ := s.slice(cursor)
	return yt.ChannelInfo{ID: id, Videos: p.Items, Continuation: p.Continuation}, nil
}
func TestYouTubeWindowContinuation(t *testing.T) {
	for _, tc := range []struct{ channel, shelf string }{
		{"subs", ""}, {"author:UCtest", ""}, {"live", ""}, {"library", yt.BrowseWatchLater}, {"library", yt.BrowseLiked}, {"library", yt.BrowseHistory},
	} {
		t.Run(tc.channel+tc.shelf, func(t *testing.T) {
			e := catalogEnv(t, t.TempDir())
			svc := &windowYT{&snapshotYT{account: "a"}}
			a := &ytMode{svc: svc, e: e}
			get := func(ctx context.Context, cursor string) (FeedPage, error) {
				return e.cachedFeed(ctx, ModeYouTube, a, FeedQuery{Channel: tc.channel, Cursor: cursor}, "save", "prefer")
			}
			warm := assetcache.Speculative(t.Context())
			get(warm, "")
			if svc.calls.Load() != 0 {
				t.Fatal("unopened page accessed")
			}
			p, err := get(t.Context(), "")
			if err != nil {
				t.Fatal(err)
			}
			cursor := p.NextCursor
			for _, sh := range p.Shelves {
				if sh.ID == tc.shelf {
					cursor = sh.Cursor
				}
			}
			if cursor == "" {
				t.Fatal("no cursor from interactive visit")
			}
			before := svc.calls.Load()
			bytes := e.catalog.disk.Stats().WrittenBytes
			get(warm, cursor+"wrong")
			svc.account = "b"
			get(warm, cursor)
			svc.account = "a"
			if svc.calls.Load() != before {
				t.Fatal("wrong cursor or account reached upstream")
			}
			next, err := get(warm, cursor)
			if tc.shelf == yt.BrowseHistory {
				if svc.calls.Load() != before || len(next.Items) != 0 {
					t.Fatal("speculative history request")
				}
				next, err = get(t.Context(), cursor)
			}
			if err != nil || len(next.Items) != 1 {
				t.Fatal("missing continuation", err)
			}
			get(warm, cursor)
			if svc.calls.Load() != before+1 || e.catalog.disk.Stats().WrittenBytes != bytes {
				t.Fatal("cursor replay or disk write")
			}
			t.Logf("cursor consumed once, page writes 0 B")
		})
	}
}

type repeatedTopicYT struct{ *windowYT }

func (s *repeatedTopicYT) TopicFeed(_ context.Context, _, cursor string) (yt.FeedPage, error) {
	page, err := s.slice(cursor)
	page.Items = append(page.Items, page.Items[0])
	return page, err
}

func TestYouTubeTopicWindowUniqueIDs(t *testing.T) {
	svc := &repeatedTopicYT{&windowYT{&snapshotYT{}}}
	m := &ytMode{svc: svc, e: catalogEnv(t, t.TempDir())}
	p, err := m.Feed(t.Context(), FeedQuery{Channel: "music"})
	if err != nil || len(p.Items) != 16 || p.Items[0].ID != "video" || p.Items[15].ID != "14" || p.NextCursor != "next" {
		t.Fatalf("duplicate changed the first viewport: %d %q %v", len(p.Items), p.NextCursor, err)
	}
}

func TestSessionGuestAuthorOnly(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	svc := &windowYT{&snapshotYT{}}
	a := &ytMode{svc: svc, e: e}
	read := func(ctx context.Context, cursor string) FeedPage {
		p, err := e.cachedFeed(ctx, ModeYouTube, a, FeedQuery{Channel: "author:UCtest", Cursor: cursor}, "save", "prefer")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := read(t.Context(), "")
	read(t.Context(), "")
	if svc.calls.Load() != 1 || len(p.Items) == 0 || e.catalog.disk.Stats().WrittenBytes != 0 {
		t.Fatal("guest revisit hit network or persisted")
	}
	read(assetcache.Speculative(t.Context()), p.NextCursor)
	read(t.Context(), "")
	if svc.calls.Load() != 3 {
		t.Fatal("consumed cursor reused", svc.calls.Load())
	}
}
