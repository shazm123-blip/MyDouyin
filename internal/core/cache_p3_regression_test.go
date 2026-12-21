package core

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/assetcache"
	"douyin/internal/hg"
	"douyin/internal/yt"
)

type fakeP3HGAcct struct {
	hgAccount
	userID    string
	bizUserID string
}

func (f fakeP3HGAcct) LoggedIn() bool { return f.userID != "" || f.bizUserID != "" }
func (f fakeP3HGAcct) CurrentAccount() hg.Account {
	return hg.Account{UserID: f.userID, BizUserID: f.bizUserID}
}

type fakeP3HGAdapter struct {
	*hongguoMode
	load func(FeedQuery) (FeedPage, error)
}

func (a *fakeP3HGAdapter) Feed(_ context.Context, q FeedQuery) (FeedPage, error) {
	return a.load(q)
}

func (a *fakeP3HGAdapter) previewAccount(_ string) (string, bool) {
	acct := a.acct.CurrentAccount()
	return acct.UserID + "/" + acct.BizUserID, true
}

func TestHongguoMarkPlayedInvalidatesMemoryAndAllPlayedNotWarmFresh(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	acct := fakeP3HGAcct{userID: "u1", bizUserID: "b1"}
	hm := &hongguoMode{e: e, acct: acct}
	scope := previewScope(hm, hgChRecommend)
	if scope == "" {
		t.Fatal("expected non-empty hongguo preview scope")
	}

	var feeds atomic.Int32
	adapter := &fakeP3HGAdapter{
		hongguoMode: hm,
		load: func(q FeedQuery) (FeedPage, error) {
			n := feeds.Add(1)
			if n == 1 {
				return FeedPage{Items: []MediaCard{
					{Source: ModeHongguo, ID: "1001", Title: "剧1"},
					{Source: ModeHongguo, ID: "1002", Title: "剧2"},
				}}, nil
			}
			return FeedPage{Items: []MediaCard{
				{Source: ModeHongguo, ID: "1003", Title: "剧3"},
			}}, nil
		},
	}

	// Populate both memory and disk for Hongguo discover/recommend.
	first, err := e.cachedFeed(t.Context(), ModeHongguo, adapter, FeedQuery{Channel: hgChRecommend}, "save", "prefer")
	if err != nil || len(first.Items) != 2 {
		t.Fatalf("first load: len=%d err=%v", len(first.Items), err)
	}

	// Confirm in-memory cache is populated under discover's memKey.
	feedKey := feedIdentity(ModeHongguo, FeedQuery{Channel: hgChDiscover}, scope)
	memKey := catalogKey(feedKey, e.getAPIBase())
	e.catalog.mu.Lock()
	_, inMemBefore := e.catalog.entries[memKey]
	e.catalog.mu.Unlock()
	if !inMemBefore {
		t.Fatal("expected hongguo discover entry in memory cache before markPlayed")
	}

	// Mark drama 1001 played: must immediately evict in-memory entry.
	hm.markPlayed(t.Context(), scope, "1001")
	e.catalog.mu.Lock()
	_, inMemAfter := e.catalog.entries[memKey]
	e.catalog.mu.Unlock()
	if inMemAfter {
		t.Fatal("markPlayed did not evict hongguo discover in-memory cache")
	}

	// Mark drama 1002 played as well so all cached snapshot items are consumed.
	hm.markPlayed(t.Context(), scope, "1002")

	// A speculative warm check when all snapshot items are played must NOT report WarmFresh with 0 items.
	warmCtx := assetcache.Speculative(t.Context())
	got, err := e.cachedFeed(warmCtx, ModeHongguo, adapter, FeedQuery{Channel: hgChRecommend}, "save", "prefer")
	if err != nil {
		t.Fatalf("warm check failed: %v", err)
	}
	if got.WarmFresh && len(got.Items) == 0 {
		t.Fatal("all-played hongguo queue snapshot must not return WarmFresh with empty items")
	}
	if len(got.Items) == 0 || got.Items[0].ID != "1003" {
		t.Fatalf("expected fresh queue fetch with 1003, got %+v", got.Items)
	}
}

func TestSignedInYouTubePersonalAndAuthorPagesInvalidated(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	a := &catalogFixture{mode: ModeYouTube, account: "yt-user-1"}
	a.load = func(n int, q FeedQuery) (FeedPage, error) {
		return FeedPage{Items: []MediaCard{
			{Source: ModeYouTube, ID: fmt.Sprintf("v-%d", n), Title: "Video"},
		}}, nil
	}

	// Load signed-in personal subs page and author page.
	if _, err := e.cachedFeed(t.Context(), ModeYouTube, a, FeedQuery{Channel: "subs"}, "save", "prefer"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.cachedFeed(t.Context(), ModeYouTube, a, FeedQuery{Channel: "author:UC123"}, "save", "prefer"); err != nil {
		t.Fatal(err)
	}
	if a.feeds.Load() != 2 {
		t.Fatalf("expected 2 initial fetches, got %d", a.feeds.Load())
	}

	// Invalidate personal pages -> subs must miss memory and refetch (or reload from disk? wait: mem invalidated,
	// and disk still holds snapshot unless force refresh; verify memory entry itself was evicted!).
	e.catalog.mu.Lock()
	var hasSubsPersonal, hasAuthorBrowse bool
	for k := range e.catalog.entries {
		if len(k) > len("personal:youtube:") && k[:len("personal:youtube:")] == "personal:youtube:" {
			hasSubsPersonal = true
		}
		if len(k) > len("browse:youtube:") && k[:len("browse:youtube:")] == "browse:youtube:" {
			hasAuthorBrowse = true
		}
	}
	e.catalog.mu.Unlock()
	if !hasSubsPersonal || !hasAuthorBrowse {
		t.Fatalf("expected prefixed memKeys: personal=%v browse=%v", hasSubsPersonal, hasAuthorBrowse)
	}

	e.catalog.invalidatePersonal(ModeYouTube)
	e.catalog.mu.Lock()
	for k := range e.catalog.entries {
		if len(k) > len("personal:youtube:") && k[:len("personal:youtube:")] == "personal:youtube:" {
			e.catalog.mu.Unlock()
			t.Fatalf("personal:youtube entry %q survived invalidatePersonal", k)
		}
	}
	e.catalog.mu.Unlock()

	e.catalog.invalidateDetails(ModeYouTube)
	e.catalog.mu.Lock()
	for k := range e.catalog.entries {
		if len(k) > len("browse:youtube:") && k[:len("browse:youtube:")] == "browse:youtube:" {
			e.catalog.mu.Unlock()
			t.Fatalf("browse:youtube entry %q survived invalidateDetails", k)
		}
	}
	e.catalog.mu.Unlock()
}

func TestFanqieDiscoverResumeTruncatesWithoutSettingPartial(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	a := &catalogFixture{mode: ModeFanqie, account: "fq-user-1"}

	scope := previewScope(a, fqChDiscover)
	// Seed a 295-card discover snapshot.
	base := feedPreview{Scope: scope, Saved: time.Now()}
	for i := 1; i <= 295; i++ {
		base.Items = append(base.Items, MediaCard{
			Source: ModeFanqie, ID: strconv.Itoa(i), Title: fmt.Sprintf("Book %d", i),
		})
	}
	key := feedIdentity(ModeFanqie, FeedQuery{Channel: fqChDiscover}, scope)
	if !e.catalog.writeSnapshot(ModeFanqie, key, base) {
		t.Fatal("failed to seed fanqie discover snapshot")
	}

	// Resuming with 20 new cards exceeds catalogWindowLimit (300); must truncate cleanly with Partial == false.
	a.load = func(_ int, q FeedQuery) (FeedPage, error) {
		p := FeedPage{HasMore: true, NextCursor: "next-cursor"}
		for i := 296; i <= 315; i++ {
			p.Items = append(p.Items, MediaCard{
				Source: ModeFanqie, ID: strconv.Itoa(i), Title: fmt.Sprintf("Book %d", i),
			})
		}
		return p, nil
	}

	got, err := e.cachedFeed(t.Context(), ModeFanqie, a, FeedQuery{Channel: fqChDiscover}, "save", "resume")
	if err != nil {
		t.Fatalf("fanqie resume failed: %v", err)
	}
	saved, err := e.catalog.readSnapshot(t.Context(), ModeFanqie, key, scope)
	if err != nil {
		t.Fatalf("expected updated fanqie discover snapshot on disk: %v", err)
	}
	if len(saved.Items) != catalogWindowLimit {
		t.Fatalf("expected %d items after resume cap, got %d", catalogWindowLimit, len(saved.Items))
	}
	if saved.Partial {
		t.Fatal("fanqie discover resume should truncate cleanly without setting Partial=true")
	}
	// Head items must be preserved (not sliced off).
	if saved.Items[0].ID != "1" || len(got.Items) != catalogWindowLimit {
		t.Fatalf("expected head item 1 preserved and %d returned items, got head=%q len=%d", catalogWindowLimit, saved.Items[0].ID, len(got.Items))
	}
}

func TestForegroundAdoptionPromotesSpeculativeFlightAndManifest(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	a := &catalogFixture{mode: ModeYouTube, account: "yt-promo"}

	started := make(chan struct{})
	release := make(chan struct{})
	a.load = func(_ int, _ FeedQuery) (FeedPage, error) {
		close(started)
		<-release
		return FeedPage{Items: []MediaCard{
			{Source: ModeYouTube, ID: "v1", Title: "Video 1"},
		}}, nil
	}

	// Start a speculative flight, then have a foreground caller join it.
	warmErr := make(chan error, 1)
	go func() {
		_, err := e.cachedFeed(assetcache.Speculative(t.Context()), ModeYouTube, a, FeedQuery{Channel: "home"}, "save", "prefer")
		warmErr <- err
	}()
	<-started

	fgErr := make(chan error, 1)
	go func() {
		_, err := e.cachedFeed(t.Context(), ModeYouTube, a, FeedQuery{Channel: "home"}, "save", "prefer")
		fgErr <- err
	}()
	// Give foreground caller a moment to attach to the pending flight.
	time.Sleep(25 * time.Millisecond)
	close(release)

	if err := <-warmErr; err != nil {
		t.Fatalf("warm caller failed: %v", err)
	}
	if err := <-fgErr; err != nil {
		t.Fatalf("foreground caller failed: %v", err)
	}
	if st := e.catalog.disk.Stats(); st.Unused != 0 {
		t.Fatalf("expected promoted foreground manifest to leave 0 unused bytes, got %+v", st)
	}

	// Also verify publishCompared promotes an already-speculative manifest on unchanged foreground publish.
	key := catalogKey("promo-unchanged")
	h := feedPreview{Scope: "A", Saved: time.Now(), Items: []MediaCard{{Source: ModeYouTube, ID: "v2", Title: "Video 2"}}}
	if !e.catalog.publishCompared(assetcache.Speculative(t.Context()), ModeYouTube, key, h, time.Hour, nil, nil) {
		t.Fatal("speculative publish failed")
	}
	if st := e.catalog.disk.Stats(); st.Unused == 0 {
		t.Fatalf("expected speculative publish to land in unused pool, got %+v", st)
	}
	if !e.catalog.publishCompared(t.Context(), ModeYouTube, key, h, time.Hour, nil, nil) {
		t.Fatal("foreground unchanged publish failed")
	}
	if st := e.catalog.disk.Stats(); st.Promoted < 1 {
		t.Fatalf("expected foreground unchanged publish to promote speculative manifest, got %+v", st)
	}
}

func TestThumbnailPreviewRepairReusesRepairedKeyWithoutTrustingSuppliedDigest(t *testing.T) {
	fakeImageDNS(t, "203.0.113.5")
	// Snapshot has a different variant digest (hq720.jpg) than freshCover's plain hqdefault.jpg.
	src := &repairSource{raw: artwork}
	src.data = sampleThumb(t, 640, 360)
	prev := constructors[ModeYouTube]
	constructors[ModeYouTube] = func(*env) (adapter, error) { return src, nil }
	t.Cleanup(func() { constructors[ModeYouTube] = prev })

	c := startCore(t, Config{EnabledModes: []Mode{ModeYouTube}})
	snapCard := MediaCard{
		Source: ModeYouTube,
		ID:     testYT,
		Cover:  c.env.coverURL(ModeYouTube, testYT, strings.Replace(artwork, "hqdefault", "hq720", 1)+"?sqp=stale-variant&rs=1"),
	}
	previewURL := c.env.displaySnapshot(FeedPage{Items: previewCards(ModeYouTube, []MediaCard{snapCard}, 1)}).Items[0].Cover
	parsed, err := url.Parse(previewURL)
	if err != nil {
		t.Fatal(err)
	}
	staleCK := parsed.Query().Get("ck")

	// First request repairs via freshCover and fetches once.
	r1, b1 := coverBytes(t, c, previewURL, "image/jpeg")
	if r1.StatusCode != 200 || !bytes.Equal(b1, src.data) {
		t.Fatalf("first repair failed: status=%d len=%d", r1.StatusCode, len(b1))
	}
	// Second request with the same stale snapshot URL must reuse the repaired key locally (0 extra resolutions or fetches).
	r2, b2 := coverBytes(t, c, previewURL, "image/jpeg")
	if r2.StatusCode != 200 || !bytes.Equal(b2, src.data) {
		t.Fatalf("second repair failed: status=%d len=%d", r2.StatusCode, len(b2))
	}
	if src.resolutions.Load() != 1 || src.hits.Load() != 1 {
		t.Fatalf("expected 1 resolution and 1 fetch, got resolutions=%d hits=%d", src.resolutions.Load(), src.hits.Load())
	}
	// Security invariant: the untrusted/stale ck must never be stored in thumbnails.
	if c.env.thumbnails.Contains(staleCK) {
		t.Fatal("stale supplied digest was written into thumbnail store")
	}
}

func TestNormalizeArtworkUpgradesHTTPAndCoverCacheKeyLowercasesHost(t *testing.T) {
	for _, tc := range []struct {
		m    Mode
		id   string
		in   string
		want string
	}{
		{ModeBili, testBV, "http://i0.hdslb.com/bfs/archive/abc123.jpg", "https://i0.hdslb.com/bfs/archive/abc123.jpg@640w_360h_1c.jpg"},
		{ModeYouTube, testYT, "http://I.YTIMG.COM/vi/" + testYT + "/hqdefault.jpg", "https://i.ytimg.com/vi/" + testYT + "/hqdefault.jpg"},
		{ModeFanqie, "123", "http://p3-novel.byteimg.com/book.jpg", "https://p3-novel.byteimg.com/book.jpg"},
		{ModeXimalaya, "456", "http://imagev2.xmcdn.com/album.jpg", "https://imagev2.xmcdn.com/album.jpg"},
		{ModeFanqie, "123", "http://127.0.0.1/local.jpg", "http://127.0.0.1/local.jpg"},
	} {
		if got := normalizeArtwork(tc.m, tc.id, tc.in); got != tc.want {
			t.Errorf("normalizeArtwork(%s, %q) = %q, want %q", tc.m, tc.in, got, tc.want)
		}
	}

	kLower := coverCacheKey(ModeBili, testBV, "https://i0.hdslb.com/bfs/archive/abc123.jpg")
	kUpper := coverCacheKey(ModeBili, testBV, "https://I0.HDSLB.COM/bfs/archive/abc123.jpg")
	if kLower == "" || kLower != kUpper {
		t.Fatalf("coverCacheKey diverged on host case: %q vs %q", kLower, kUpper)
	}
}

func TestValidPublicPosterISOBMFFZeroAndExtendedBoxes(t *testing.T) {
	box32 := func(kind string, body []byte) []byte {
		out := make([]byte, 8+len(body))
		binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
		copy(out[4:8], kind)
		copy(out[8:], body)
		return out
	}
	boxZero := func(kind string, body []byte) []byte {
		out := make([]byte, 8+len(body))
		binary.BigEndian.PutUint32(out[0:4], 0)
		copy(out[4:8], kind)
		copy(out[8:], body)
		return out
	}
	box64 := func(kind string, body []byte) []byte {
		out := make([]byte, 16+len(body))
		binary.BigEndian.PutUint32(out[0:4], 1)
		copy(out[4:8], kind)
		binary.BigEndian.PutUint64(out[8:16], uint64(len(out)))
		copy(out[16:], body)
		return out
	}

	ftypHeic := box32("ftyp", []byte("heic\x00\x00\x00\x00mif1heic"))
	ftypAvif := box32("ftyp", []byte("avif\x00\x00\x00\x00mif1avif"))
	metaBody := make([]byte, 16)
	mdatBody := []byte("encoded-heic-payload")

	// Trailing mdat with size=0 (extends to EOF) must be accepted.
	var withZero bytes.Buffer
	withZero.Write(ftypHeic)
	withZero.Write(box32("meta", metaBody))
	withZero.Write(boxZero("mdat", mdatBody))
	if !validPublicPoster(withZero.Bytes()) {
		t.Fatal("valid HEIC with trailing size=0 mdat was rejected")
	}

	// 64-bit extended box sizes (size32=1) must be accepted.
	var with64 bytes.Buffer
	with64.Write(ftypAvif)
	with64.Write(box64("meta", metaBody))
	with64.Write(box64("mdat", mdatBody))
	if !validPublicPoster(with64.Bytes()) {
		t.Fatal("valid AVIF with 64-bit extended boxes was rejected")
	}

	// Corrupt 64-bit size < 16 or exceeding buffer must still be rejected.
	bad64 := append([]byte(nil), ftypHeic...)
	bad64 = append(bad64, box32("meta", metaBody)...)
	hdr := make([]byte, 16)
	binary.BigEndian.PutUint32(hdr[0:4], 1)
	copy(hdr[4:8], "mdat")
	binary.BigEndian.PutUint64(hdr[8:16], 12) // invalid: < 16
	bad64 = append(bad64, hdr...)
	if validPublicPoster(bad64) {
		t.Fatal("corrupt 64-bit box with size < 16 was accepted")
	}
}

type fakeP3YTAccountSvc struct {
	fakeYT
	accounts []yt.SavedAccount
}

func (f *fakeP3YTAccountSvc) HasSession() bool            { return true }
func (f *fakeP3YTAccountSvc) CurrentAccount() yt.Account  { return yt.Account{ChannelID: ""} }
func (f *fakeP3YTAccountSvc) Accounts() []yt.SavedAccount { return f.accounts }
func (f *fakeP3YTAccountSvc) SwitchAccount(string) error  { return nil }
func (f *fakeP3YTAccountSvc) RemoveAccount(string) error  { return nil }

func TestDiskCacheAccountFallbacksMatchPreviewScope(t *testing.T) {
	c := &Core{env: &env{androidVideoLimits: []VideoDecodeLimit{{Codec: "avc", Width: 1920, Height: 1080, FPS: 30}}}}

	// YouTube signed-in account with empty ChannelID falls back to active saved login ID.
	ytAdapter := &ytMode{svc: &fakeP3YTAccountSvc{accounts: []yt.SavedAccount{
		{ID: "acct-1", Active: false},
		{ID: "acct-2", Active: true},
	}}}
	if got := c.diskCacheAccount(ytAdapter); got != "user:login:acct-2" {
		t.Fatalf("youtube diskCacheAccount = %q, want %q", got, "user:login:acct-2")
	}

	// Hongguo signed-in account with empty UserID but non-empty BizUserID still produces stable key.
	hgAdapter := &hongguoMode{acct: fakeP3HGAcct{userID: "", bizUserID: "biz-99"}}
	if got := c.diskCacheAccount(hgAdapter); got != "user:/biz-99" {
		t.Fatalf("hongguo diskCacheAccount = %q, want %q", got, "user:/biz-99")
	}
}
