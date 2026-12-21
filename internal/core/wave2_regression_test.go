package core

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/bili"
	"douyin/internal/hub"
)

type blockingImageAdapter struct {
	base
	entered chan struct{}
	release chan struct{}
	data    []byte
}

func (a *blockingImageAdapter) Image(ctx context.Context, _ string) ([]byte, string, bool, error) {
	select {
	case a.entered <- struct{}{}:
	default:
	}
	select {
	case <-a.release:
		return a.data, "image/jpeg", true, nil
	case <-ctx.Done():
		return nil, "", true, ctx.Err()
	}
}

func TestPublicPosterAndThumbnailReleaseProfileMuDuringWarmSlotAndFetch(t *testing.T) {
	fakeImageDNS(t, "203.0.113.5")

	for _, tc := range []struct {
		name string
		mode Mode
		id   string
		raw  string
	}{
		{"publicPoster", ModeHongguo, "777001", "https://p3-sign.byteimg.com/poster.jpg"},
		{"thumbnail", ModeBili, testBV, archive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ad := &blockingImageAdapter{
				entered: make(chan struct{}, 1),
				release: make(chan struct{}),
				data:    sampleThumb(t, 640, 360),
			}
			prev := constructors[tc.mode]
			constructors[tc.mode] = func(*env) (adapter, error) { return ad, nil }
			t.Cleanup(func() { constructors[tc.mode] = prev })

			c := startCore(t, Config{DisablePlugins: true, EnabledModes: []Mode{tc.mode}})
			// Hold the speculative warmSlot so the warm request blocks on warmSlot first.
			freeSlot, err := c.env.warmSlot(t.Context(), tc.mode)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if freeSlot != nil {
					freeSlot()
				}
			}()

			target := c.env.coverURL(tc.mode, tc.id, tc.raw) + "&prefetch=1&warm=1"
			done := make(chan int, 1)
			go func() {
				res, _ := coverBytes(t, c, target, "image/jpeg")
				done <- res.StatusCode
			}()

			// Give the request a moment to reach warmSlot wait.
			time.Sleep(40 * time.Millisecond)
			if !c.profileMu.TryLock() {
				close(ad.release)
				freeSlot()
				freeSlot = nil
				t.Fatal("profileMu was held while waiting on warmSlot")
			}
			c.profileMu.Unlock()

			// Release warmSlot; the request should now enter the slow image fetch.
			freeSlot()
			freeSlot = nil
			select {
			case <-ad.entered:
			case <-time.After(3 * time.Second):
				close(ad.release)
				t.Fatal("timed out waiting for image fetch to start")
			}

			if !c.profileMu.TryLock() {
				close(ad.release)
				t.Fatal("profileMu was held during CDN image fetch")
			}
			c.profileMu.Unlock()

			close(ad.release)
			if code := <-done; code != http.StatusOK {
				t.Fatalf("warm fetch status = %d, want 200", code)
			}
		})
	}
}

func TestBiliPGCCoverResizingAndCaching(t *testing.T) {
	fakeImageDNS(t, "203.0.113.5")

	// Verify normalizeArtwork resizes ss\d+ (3:4) and ep\d+ (16:9).
	pgcImg := "http://i0.hdslb.com/bfs/bangumi/image/deadbeef01.jpg"
	if got, want := normalizeArtwork(ModeBili, "ss12345", pgcImg), "https://i0.hdslb.com/bfs/bangumi/image/deadbeef01.jpg@480w_640h_1c.jpg"; got != want {
		t.Fatalf("ss12345 normalizeArtwork = %q, want %q", got, want)
	}
	pgcRoot := "http://i1.hdslb.com/bfs/bangumi/cover02.png"
	if got, want := normalizeArtwork(ModeBili, "ss12345", pgcRoot), "https://i1.hdslb.com/bfs/bangumi/cover02.png@480w_640h_1c.jpg"; got != want {
		t.Fatalf("ss12345 root normalizeArtwork = %q, want %q", got, want)
	}
	if got, want := normalizeArtwork(ModeBili, "ep67890", pgcImg), "https://i0.hdslb.com/bfs/bangumi/image/deadbeef01.jpg@640w_360h_1c.jpg"; got != want {
		t.Fatalf("ep67890 normalizeArtwork = %q, want %q", got, want)
	}

	// Verify thumbnailKey accepts /bfs/bangumi/(image/)? with ss\d+ / ep\d+ and normalizes mirrors.
	k0 := thumbnailKey(ModeBili, "ss12345", "https://i0.hdslb.com/bfs/bangumi/image/deadbeef01.jpg@480w_640h_1c.jpg")
	k2 := thumbnailKey(ModeBili, "ss12345", "https://i2.hdslb.com/bfs/bangumi/image/deadbeef01.jpg@480w_640h_1c.jpg")
	if len(k0) != 64 || k0 != k2 {
		t.Fatalf("PGC mirror keys mismatch: %q vs %q", k0, k2)
	}
	if kRoot := thumbnailKey(ModeBili, "ss12345", "https://i0.hdslb.com/bfs/bangumi/cover02.png"); len(kRoot) != 64 {
		t.Fatalf("PGC /bfs/bangumi/ key rejected: %q", kRoot)
	}
	if kEp := thumbnailKey(ModeBili, "ep67890", "https://i0.hdslb.com/bfs/bangumi/image/deadbeef01.jpg@640w_360h_1c.jpg"); len(kEp) != 64 || kEp == k0 {
		t.Fatalf("ep67890 key invalid or aliased: %q", kEp)
	}
	if bad := thumbnailKey(ModeBili, "ss0", "https://i0.hdslb.com/bfs/bangumi/image/deadbeef01.jpg"); bad != "" {
		t.Fatalf("ss0 should be rejected, got %q", bad)
	}
	if bad := thumbnailKey(ModeBili, "ss12345", "https://i0.hdslb.com/bfs/face/avatar.jpg"); bad != "" {
		t.Fatalf("/bfs/face/ should be rejected, got %q", bad)
	}

	// End-to-end: seasonCard cover hits cache=thumb-v1, fetches once, and reuses across mirrors.
	src := &thumbnailSource{data: sampleThumb(t, 480, 640)}
	prev := constructors[ModeBili]
	constructors[ModeBili] = func(*env) (adapter, error) { return src, nil }
	t.Cleanup(func() { constructors[ModeBili] = prev })

	c := startCore(t, Config{DisablePlugins: true, EnabledModes: []Mode{ModeBili}})
	card := (&biliMode{e: c.env}).seasonCard(bili.PGCSeason{
		SeasonID: 12345,
		Title:    "测试番剧",
		Cover:    pgcImg,
	})
	u, err := url.Parse(card.Cover)
	if err != nil || u.Query().Get("cache") != thumbnailStore || u.Query().Get("ck") != k0 {
		t.Fatalf("PGC coverURL did not bind thumb-v1: %q (err=%v)", card.Cover, err)
	}
	if r, body := coverBytes(t, c, card.Cover, "image/jpeg"); r.StatusCode != 200 || !bytes.Equal(body, src.data) {
		t.Fatalf("first PGC fetch failed: status=%d len=%d", r.StatusCode, len(body))
	}
	mirrorCover := c.env.coverURL(ModeBili, "ss12345", "https://i2.hdslb.com/bfs/bangumi/image/deadbeef01.jpg")
	if r, body := coverBytes(t, c, mirrorCover, "image/jpeg"); r.StatusCode != 200 || !bytes.Equal(body, src.data) {
		t.Fatalf("mirror PGC fetch failed: status=%d len=%d", r.StatusCode, len(body))
	}
	if src.hits.Load() != 1 || c.env.thumbnails.Stats().Hits != 1 {
		t.Fatalf("expected 1 upstream fetch and 1 cache hit, got hits=%d stats=%+v", src.hits.Load(), c.env.thumbnails.Stats())
	}
}

func TestYouTubeRotatingSQPRSHitsSameCacheKey(t *testing.T) {
	fakeImageDNS(t, "203.0.113.5")
	src := &thumbnailSource{data: sampleThumb(t, 640, 360)}
	prev := constructors[ModeYouTube]
	constructors[ModeYouTube] = func(*env) (adapter, error) { return src, nil }
	t.Cleanup(func() { constructors[ModeYouTube] = prev })

	c := startCore(t, Config{DisablePlugins: true, EnabledModes: []Mode{ModeYouTube}})
	url1 := c.env.coverURL(ModeYouTube, testYT, artwork+"?sqp=-oaymwEcCNACELwBSFXyq4qpAw4IARUAAIhCGAFwAcABBg==&rs=AOn4CL_first")
	url2 := c.env.coverURL(ModeYouTube, testYT, strings.Replace(artwork, "i.", "i2.", 1)+"?sqp=-oaymwEcCNAFEJQDSFXyq4qpAw4IARUAAIhCGAFwAcABBg==&rs=AOn4CL_second")
	urlPlain := c.env.coverURL(ModeYouTube, testYT, artwork)

	u1, _ := url.Parse(url1)
	u2, _ := url.Parse(url2)
	u3, _ := url.Parse(urlPlain)
	if u1.Query().Get("cache") != thumbnailStore || u1.Query().Get("ck") == "" ||
		u1.Query().Get("ck") != u2.Query().Get("ck") || u1.Query().Get("ck") != u3.Query().Get("ck") {
		t.Fatalf("rotating sqp/rs produced different cache keys: %q vs %q vs %q", u1.Query().Get("ck"), u2.Query().Get("ck"), u3.Query().Get("ck"))
	}

	for _, raw := range []string{url1, url2, urlPlain} {
		if r, body := coverBytes(t, c, raw, "image/jpeg"); r.StatusCode != 200 || !bytes.Equal(body, src.data) {
			t.Fatalf("fetch %q failed: status=%d len=%d", raw, r.StatusCode, len(body))
		}
	}
	if src.hits.Load() != 1 || c.env.thumbnails.Stats().Hits != 2 {
		t.Fatalf("expected 1 upstream fetch and 2 hits across rotated sqp/rs, got fetches=%d stats=%+v", src.hits.Load(), c.env.thumbnails.Stats())
	}
}

func TestCachedDetailStripsResumeAndOverlaysFreshProgress(t *testing.T) {
	var calls atomic.Int32
	a := &detailFixture{
		catalogFixture: catalogFixture{mode: ModeBili, account: "acc-1"},
		detailFn: func(q DetailQuery) (Detail, error) {
			calls.Add(1)
			return Detail{
				Card:              MediaCard{Source: ModeBili, ID: q.ID, Title: "Started Show"},
				ResumeRouteID:     "route-0",
				ResumePositionSec: 315,
				Routes: []Route{{
					ID: "route-0",
					Episodes: []Episode{
						{Index: 0, ID: "ep1", Title: "第1集", Watched: true},
						{Index: 1, ID: "ep2", Title: "第2集"},
					},
				}},
			}, nil
		},
	}

	prev := constructors[ModeBili]
	constructors[ModeBili] = func(*env) (adapter, error) { return a, nil }
	t.Cleanup(func() { constructors[ModeBili] = prev })

	c := startCore(t, Config{DisablePlugins: true, EnabledModes: []Mode{ModeBili}})

	// Seed hub progress at 120s on ep 2.
	c.env.hub.Record(hub.Item{
		Source:   hubSource(ModeBili),
		ID:       testBV,
		Title:    "Started Show",
		Episode:  2,
		Progress: 120 * time.Second,
		Duration: 1000 * time.Second,
	})

	var d1 Detail
	if st := call(t, c, "GET", "/api/v1/modes/bili/detail?id="+testBV+"&cache=prefer", nil, &d1); st != http.StatusOK {
		t.Fatalf("first detail status = %d", st)
	}
	if d1.ResumePositionSec != 120 || d1.ResumeEpisodeIndex != 1 || d1.Routes[0].Episodes[0].Watched {
		t.Fatalf("first detail unexpected resume/watched: pos=%d ep=%d watched=%v", d1.ResumePositionSec, d1.ResumeEpisodeIndex, d1.Routes[0].Episodes[0].Watched)
	}

	// Update hub progress to 420s; revisit with cache=prefer must hit catalogCache and return fresh 420s.
	c.env.hub.Record(hub.Item{
		Source:   hubSource(ModeBili),
		ID:       testBV,
		Title:    "Started Show",
		Episode:  2,
		Progress: 420 * time.Second,
		Duration: 1000 * time.Second,
	})

	var d2 Detail
	if st := call(t, c, "GET", "/api/v1/modes/bili/detail?id="+testBV+"&cache=prefer", nil, &d2); st != http.StatusOK {
		t.Fatalf("second detail status = %d", st)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected catalogCache hit (1 adapter call), got %d", calls.Load())
	}
	if d2.ResumePositionSec != 420 || d2.ResumeEpisodeIndex != 1 {
		t.Fatalf("second detail stale resume: pos=%d ep=%d, want 420 ep 1", d2.ResumePositionSec, d2.ResumeEpisodeIndex)
	}
}

func TestImageDNSCacheOldestExpiryEviction(t *testing.T) {
	imageDNSCache.mu.Lock()
	origEntries := imageDNSCache.entries
	origNow := imageDNSCache.now
	base := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	now := base
	imageDNSCache.entries = make(map[string]imageDNSEntry)
	imageDNSCache.now = func() time.Time { return now }
	addr := []netip.Addr{netip.MustParseAddr("203.0.113.10")}
	for i := range imageDNSCacheMax {
		imageDNSCache.entries[fmt.Sprintf("h%03d.example.com", i)] = imageDNSEntry{
			addrs: addr,
			until: base.Add(time.Duration(i+1) * time.Second),
		}
	}
	key := "newest.example.com"
	putImageDNSCacheLocked(key, addr, now)
	gotLen := len(imageDNSCache.entries)
	_, hasOldest := imageDNSCache.entries["h000.example.com"]
	_, hasSecond := imageDNSCache.entries["h001.example.com"]
	_, hasNewest := imageDNSCache.entries[key]
	imageDNSCache.entries = origEntries
	imageDNSCache.now = origNow
	imageDNSCache.mu.Unlock()

	if gotLen != imageDNSCacheMax || hasOldest || !hasSecond || !hasNewest {
		t.Fatalf("unexpected DNS cache eviction: len=%d oldest=%v second=%v newest=%v", gotLen, hasOldest, hasSecond, hasNewest)
	}
}

func TestYTModeCommentsAndRepliesLRUEviction(t *testing.T) {
	m := &ytMode{}
	for i := range 200 {
		m.noteComments(fmt.Sprintf("v%03d", i), fmt.Sprintf("tok%03d", i))
	}
	// Touch v000 so v001 becomes the LRU victim.
	m.mu.Lock()
	firstV, touchedV := m.comments.Get("v000")
	m.mu.Unlock()

	m.noteComments("v200", "tok200")
	m.mu.Lock()
	cLen := m.comments.Len()
	_, hasV0 := m.comments.Get("v000")
	_, hasV1 := m.comments.Get("v001")
	_, hasV200 := m.comments.Get("v200")
	m.mu.Unlock()
	if !touchedV || firstV != "tok000" {
		t.Fatalf("comments failed to return the original token: %q", firstV)
	}
	if cLen != 200 || !hasV0 || hasV1 || !hasV200 {
		t.Fatalf("comments LRU failed: len=%d v0=%v v1=%v v200=%v", cLen, hasV0, hasV1, hasV200)
	}

	for i := range 500 {
		m.noteReplyToken(fmt.Sprintf("r%03d", i), fmt.Sprintf("rtok%03d", i))
	}
	m.mu.Lock()
	firstR, touchedR := m.replies.Get("r000")
	m.mu.Unlock()
	m.noteReplyToken("r500", "rtok500")
	m.mu.Lock()
	rLen := m.replies.Len()
	_, hasR0 := m.replies.Get("r000")
	_, hasR1 := m.replies.Get("r001")
	_, hasR500 := m.replies.Get("r500")
	m.mu.Unlock()
	if !touchedR || firstR != "rtok000" {
		t.Fatalf("replies failed to return the original token: %q", firstR)
	}
	if rLen != 500 || !hasR0 || hasR1 || !hasR500 {
		t.Fatalf("replies LRU failed: len=%d r0=%v r1=%v r500=%v", rLen, hasR0, hasR1, hasR500)
	}
}
