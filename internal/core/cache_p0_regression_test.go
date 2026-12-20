package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type detailFixture struct {
	catalogFixture
	detailFn func(DetailQuery) (Detail, error)
}

func (f *detailFixture) Detail(_ context.Context, q DetailQuery) (Detail, error) {
	return f.detailFn(q)
}

func TestCachedDetailRefreshEvictsAndUpdates(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	var calls atomic.Int32
	a := &detailFixture{
		catalogFixture: catalogFixture{mode: ModeBili, account: "acc-1"},
		detailFn: func(q DetailQuery) (Detail, error) {
			n := calls.Add(1)
			return Detail{
				Card: MediaCard{Source: ModeBili, ID: q.ID, Title: fmt.Sprintf("v%d", n)},
				Routes: []Route{{
					ID:       "r1",
					Episodes: []Episode{{Index: 0, Title: "ep1", Extra: map[string]any{"token": ""}}},
				}},
			}, nil
		},
	}

	d1, err := e.cachedDetail(t.Context(), ModeBili, a, DetailQuery{ID: "BV1test"}, "prefer")
	if err != nil || d1.Card.Title != "v1" {
		t.Fatalf("first prefer = %+v, %v", d1.Card.Title, err)
	}
	// Cached hit on second prefer.
	d1b, err := e.cachedDetail(t.Context(), ModeBili, a, DetailQuery{ID: "BV1test"}, "prefer")
	if err != nil || d1b.Card.Title != "v1" || calls.Load() != 1 {
		t.Fatalf("expected cache hit: title=%q calls=%d err=%v", d1b.Card.Title, calls.Load(), err)
	}
	// Explicit refresh must bypass cache, fetch v2, and replace the cached entry.
	d2, err := e.cachedDetail(t.Context(), ModeBili, a, DetailQuery{ID: "BV1test"}, "refresh")
	if err != nil || d2.Card.Title != "v2" || calls.Load() != 2 {
		t.Fatalf("expected refresh v2: title=%q calls=%d err=%v", d2.Card.Title, calls.Load(), err)
	}
	// Subsequent prefer must return the refreshed v2, not stale v1.
	d2b, err := e.cachedDetail(t.Context(), ModeBili, a, DetailQuery{ID: "BV1test"}, "prefer")
	if err != nil || d2b.Card.Title != "v2" || calls.Load() != 2 {
		t.Fatalf("expected cached v2 after refresh: title=%q calls=%d err=%v", d2b.Card.Title, calls.Load(), err)
	}
}

func TestCachedDetailRejectsNonEmptyTokenOnly(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	var calls atomic.Int32
	token := ""
	a := &detailFixture{
		catalogFixture: catalogFixture{mode: ModeRenren, account: "acc-1"},
		detailFn: func(q DetailQuery) (Detail, error) {
			calls.Add(1)
			return Detail{
				Card: MediaCard{Source: ModeRenren, ID: q.ID, Title: "drama"},
				Routes: []Route{{
					ID:       "r1",
					Episodes: []Episode{{Index: 0, Title: "ep1", Extra: map[string]any{"token": token}}},
				}},
			}, nil
		},
	}

	// Empty token string must be cacheable.
	if _, err := e.cachedDetail(t.Context(), ModeRenren, a, DetailQuery{ID: "d1"}, "prefer"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.cachedDetail(t.Context(), ModeRenren, a, DetailQuery{ID: "d1"}, "prefer"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("empty token should be cached, got %d calls", calls.Load())
	}

	// Non-empty token must NOT be cached.
	token = "secret-playback-token"
	if _, err := e.cachedDetail(t.Context(), ModeRenren, a, DetailQuery{ID: "d2"}, "prefer"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.cachedDetail(t.Context(), ModeRenren, a, DetailQuery{ID: "d2"}, "prefer"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatalf("non-empty token must not be cached, got %d calls", calls.Load())
	}
}

func TestCoreTrimDoesNotCancelInFlightForegroundOrDropPosterURLs(t *testing.T) {
	c, err := Start(t.TempDir(), t.TempDir(), Config{
		EnabledModes:   []Mode{ModeHongguo},
		DisablePlugins: true,
		DisableWebView: true,
		PreserveEnv:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()

	posterKey := publicPosterKey(ModeHongguo, "123456")
	c.env.posterURLs.put(posterKey, "https://p3-novel.byteimg.com/origin/test.jpg")

	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := catalogLoadMode(t.Context(), c.env.catalog, ModeHongguo, "inflight-key",
			func() time.Duration { return time.Minute }, false, func() bool { return true },
			func() (FeedPage, error) {
				close(started)
				<-release
				return FeedPage{Items: []MediaCard{{Source: ModeHongguo, ID: "1", Title: "ok"}}}, nil
			},
			func(p FeedPage) bool { return len(p.Items) > 0 },
			nil, nil)
		done <- err
	}()

	<-started
	c.Trim(15)
	close(release)

	if err := <-done; err != nil {
		t.Fatalf("Core.Trim cancelled active foreground catalog load: %v", err)
	}
	if got, ok := c.env.posterURLs.get(posterKey); !ok || got == "" {
		t.Fatalf("Core.Trim unexpectedly wiped posterURLs")
	}
}

func TestCatalogWindowPreservesHeadBeyond300AndCapsBatches(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeHongguo, account: "acc-1"}
	a.load = func(n int, q FeedQuery) (FeedPage, error) {
		p := FeedPage{HasMore: true, NextCursor: fmt.Sprintf("cur-%d", n)}
		for i := range 20 {
			rank := (n-1)*20 + i + 1
			p.Items = append(p.Items, MediaCard{
				Source: ModeHongguo,
				ID:     fmt.Sprintf("%d", rank),
				Title:  fmt.Sprintf("剧%d", rank),
				Badge:  fmt.Sprintf("TOP %d", rank),
			})
		}
		return p, nil
	}
	q := FeedQuery{Channel: hgChRank}
	// Load 17 pages = 340 items (> 300 catalogWindowLimit).
	for range 17 {
		page, err := e.cachedFeed(t.Context(), ModeHongguo, a, q, "save", "prefer")
		if err != nil {
			t.Fatal(err)
		}
		q.Cursor = page.NextCursor
	}
	e.catalog.reset()
	got, err := e.cachedFeed(t.Context(), ModeHongguo, a, FeedQuery{Channel: hgChRank}, "read", "display")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != catalogWindowLimit {
		t.Fatalf("len(got.Items) = %d, want %d", len(got.Items), catalogWindowLimit)
	}
	if got.Items[0].ID != "1" || got.Items[0].Badge != "TOP 1" {
		t.Fatalf("head was truncated: first=%+v", got.Items[0])
	}
	if got.Items[299].ID != "300" || got.Items[299].Badge != "TOP 300" {
		t.Fatalf("tail mismatch: last=%+v", got.Items[299])
	}
}

func TestCatalogDiskCapsBatchCountAtMaxCatalogPacks(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	scope := "scope-batches"
	// Seed 90 distinct single-card packs so the reverse index has > maxCatalogPacks (80) batches.
	for i := range 90 {
		key := catalogKey("feed", string(ModeBili), scope, "home", fmt.Sprintf("seed=%d", i))
		h := feedPreview{
			Scope: scope,
			Saved: time.Now(),
			Items: []MediaCard{{Source: ModeBili, ID: fmt.Sprintf("BV1%09d", i), Title: fmt.Sprintf("v%d", i)}},
		}
		if !e.catalog.writeSnapshot(ModeBili, key, h) {
			t.Fatalf("seed write %d failed", i)
		}
	}
	// Now publish one page referencing all 90 cards.
	all := make([]MediaCard, 0, 90)
	for i := range 90 {
		all = append(all, MediaCard{Source: ModeBili, ID: fmt.Sprintf("BV1%09d", i), Title: fmt.Sprintf("v%d", i)})
	}
	combinedKey := catalogKey("feed", string(ModeBili), scope, "home", "all")
	if !e.catalog.writeSnapshot(ModeBili, combinedKey, feedPreview{Scope: scope, Saved: time.Now(), Items: all}) {
		t.Fatal("combined writeSnapshot failed")
	}
	got, err := e.catalog.readSnapshot(t.Context(), ModeBili, combinedKey, scope)
	if err != nil {
		t.Fatalf("combined snapshot unreadable (>maxCatalogPacks): %v", err)
	}
	if len(got.Items) != 90 {
		t.Fatalf("got %d items, want 90", len(got.Items))
	}
}

func TestCatalogDiskPreservesInt64Extra(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	scope := "scope-int64"
	const bigID int64 = 9007199254740993 // 2^53 + 1 (loses precision in float64)
	key := catalogKey("feed", string(ModeBili), scope, "home", "")
	h := feedPreview{
		Scope: scope,
		Saved: time.Now(),
		Items: []MediaCard{{
			Source: ModeBili,
			ID:     "BV1big",
			Title:  "big",
			Extra:  map[string]any{"aid": bigID},
		}},
	}
	if !e.catalog.writeSnapshot(ModeBili, key, h) {
		t.Fatal("writeSnapshot failed")
	}
	got, err := e.catalog.readSnapshot(t.Context(), ModeBili, key, scope)
	if err != nil {
		t.Fatal(err)
	}
	num, ok := got.Items[0].Extra["aid"].(json.Number)
	if !ok || num.String() != "9007199254740993" {
		t.Fatalf("expected json.Number 9007199254740993, got %T (%v)", got.Items[0].Extra["aid"], got.Items[0].Extra["aid"])
	}
}

func TestHongguoSeasonPosterBindsValidPublicPosterKey(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	e.thumbnails = newThumbnailStore(dir, 512)
	t.Cleanup(e.thumbnails.Close)
	e.posterURLs = newAdaptCache[string](64)
	e.setAPIBase("http://127.0.0.1:9999")
	e.token = "tok"

	snID := "750000123456"
	legacyKey := coverCacheKey(ModeHongguo, snID, "https://p3-novel.byteimg.com/origin/season1.jpg")
	poster := MediaCard{Source: ModeHongguo, ID: snID, Cover: e.coverURL(ModeHongguo, snID, "")}
	e.bindContentCover(&poster, legacyKey)

	u, err := url.Parse(poster.Cover)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	wantKey := publicPosterKey(ModeHongguo, snID)
	if q.Get("cache") != thumbnailStore || q.Get("ck") != wantKey {
		t.Fatalf("season poster key corrupted (would 400): cache=%q ck=%q want=%q url=%q", q.Get("cache"), q.Get("ck"), wantKey, poster.Cover)
	}
	if q.Get("legacy") != legacyKey {
		t.Fatalf("legacy fallback missing: got %q want %q", q.Get("legacy"), legacyKey)
	}
}

func TestEnvRawCoverRecoversPublicPosterURL(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	e.thumbnails = newThumbnailStore(dir, 512)
	t.Cleanup(e.thumbnails.Close)
	e.posterURLs = newAdaptCache[string](64)
	e.setAPIBase("http://127.0.0.1:9999")
	e.token = "tok"

	upstream := "https://p3-novel.byteimg.com/origin/book1.jpg"
	id := "750000999"
	// Seed posterURLs via normal coverURL, then strip ?url= as displaySnapshot does.
	_ = e.coverURL(ModeHongguo, id, upstream)
	snapshotURL := e.snapshotPoster(ModeHongguo, id, "", false)
	if strings.Contains(snapshotURL, "url=") {
		t.Fatalf("expected snapshot poster without url=, got %q", snapshotURL)
	}
	if got := e.rawCover(snapshotURL); got != upstream {
		t.Fatalf("rawCover(%q) = %q, want %q", snapshotURL, got, upstream)
	}
}

type sameNameAccountsAdapter struct {
	catalogFixture
	activeID string
}

func (a *sameNameAccountsAdapter) Auth(context.Context) AuthState {
	return AuthState{SignedIn: true, Account: "SameName"}
}
func (a *sameNameAccountsAdapter) Accounts(context.Context) []SavedAccount {
	return []SavedAccount{
		{ID: "acct-1", Name: "SameName", Active: a.activeID == "acct-1"},
		{ID: "acct-2", Name: "SameName", Active: a.activeID == "acct-2"},
	}
}
func (a *sameNameAccountsAdapter) SwitchAccount(_ context.Context, id string) error {
	a.activeID = id
	return nil
}
func (a *sameNameAccountsAdapter) RemoveAccount(_ context.Context, id string) error {
	if a.activeID == id {
		a.activeID = "acct-2"
	}
	return nil
}

func TestChangeAccountWithSameDisplayNameStillEmitsAuthUpdated(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	var authResets atomic.Int32
	e.events = &events{
		onAuthMode: func(m Mode) {
			if m == ModeYouTube {
				authResets.Add(1)
			}
		},
	}
	ad := &sameNameAccountsAdapter{
		catalogFixture: catalogFixture{mode: ModeYouTube, account: "acct-1"},
		activeID:       "acct-1",
	}
	lm := &lazyMode{mode: ModeYouTube}
	lm.a = ad
	c := &Core{
		env:      e,
		modes:    map[Mode]*lazyMode{ModeYouTube: lm},
		modeList: []Mode{ModeYouTube},
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/youtube/accounts/acct-2/switch", nil)
	req.SetPathValue("mode", string(ModeYouTube))
	req.SetPathValue("id", "acct-2")
	if _, err := c.switchAccount(req); err != nil {
		t.Fatal(err)
	}
	if authResets.Load() != 1 {
		t.Fatalf("same-display-name account switch failed to emit EvAuthUpdated / resetMode (got %d)", authResets.Load())
	}
}
