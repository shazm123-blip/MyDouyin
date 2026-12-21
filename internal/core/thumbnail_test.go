package core

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/bili"
	"douyin/internal/hub"
	"douyin/internal/yt"
)

const (
	testBV  = "BV1xx411c7mD"
	testYT  = "0SXVsOH_HLw"
	archive = "https://i0.hdslb.com/bfs/archive/abc123.jpg"
	artwork = "https://i.ytimg.com/vi/" + testYT + "/hqdefault.jpg"
)

func TestThumbnailLiveArtworkStaysSeparate(t *testing.T) {
	dir := t.TempDir()
	e := &env{apiBase: "http://127.0.0.1:7777", thumbnails: newThumbnailStore(dir, defaultSettings.CacheMiB)}
	defer e.thumbnails.Close()
	live := (&ytMode{e: e}).card(yt.Video{ID: testYT, Cover: artwork, IsLive: true})
	if strings.Contains(live.Cover, thumbnailStore) || thumbnailKey(ModeYouTube, testYT, strings.Replace(artwork, "hqdefault", "hqdefault_live", 1)) != "" {
		t.Fatal("live poster reused as a video")
	}
}

func TestThumbnailIdentity(t *testing.T) {
	for _, tc := range []struct {
		m        Mode
		id, a, b string
		variants []string
	}{
		{ModeBili, testBV, archive, strings.Replace(archive, "i0.", "i2.", 1), []string{archive + "@640w_360h_1c.jpg", archive + "@320w_180h_1c.jpg", strings.Replace(archive, "abc123", "new", 1)}},
		{ModeYouTube, testYT, artwork + "?sqp=1&rs=2", strings.Replace(artwork, "i.", "i3.", 1) + "?rs=9&sqp=2", []string{strings.Replace(artwork, "hqdefault", "mqdefault", 1), strings.Replace(artwork, "hqdefault", "hq720", 1), strings.Replace(artwork, "hqdefault", "hqdefault_custom_1", 1), strings.Replace(strings.Replace(artwork, "/vi/", "/vi_webp/", 1), ".jpg", ".webp", 1)}},
	} {
		k := thumbnailKey(tc.m, tc.id, tc.a)
		if len(k) != 64 || k != thumbnailKey(tc.m, tc.id, tc.b) {
			t.Fatalf("%s mirrors diverged", tc.m)
		}
		seen := map[string]bool{k: true}
		for _, v := range tc.variants {
			other := thumbnailKey(tc.m, tc.id, v)
			if other == "" || seen[other] {
				t.Fatal("missing/aliased variant", v)
			}
			seen[other] = true
		}
	}
	for _, raw := range []string{archive + "?token=secret", artwork + "?auth=secret", strings.Replace(artwork, testYT, "another_id0", 1),
		strings.Replace(archive, "archive", "face", 1), strings.Replace(artwork, "i.ytimg.com", "evil.ytimg.com", 1),
		strings.Replace(archive, "https", "http", 1), strings.Replace(artwork, "i.ytimg.com", "user@i.ytimg.com", 1)} {
		if thumbnailKey(ModeBili, testBV, raw) != "" || thumbnailKey(ModeYouTube, testYT, raw) != "" {
			t.Fatal("unsafe", raw)
		}
	}
}

type thumbnailSource struct {
	base
	data []byte
	hits atomic.Int32
}

func (a *thumbnailSource) Image(_ context.Context, _ string) ([]byte, string, bool, error) {
	a.hits.Add(1)
	return a.data, "image/jpeg", true, nil
}

func sampleThumb(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = byte(i*17 + i/331)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestThumbnailDecodePolicy(t *testing.T) {
	ok := sampleThumb(t, 640, 360)
	if !validThumbnail(ok) {
		t.Fatal("valid photo rejected")
	}
	for _, b := range [][]byte{sampleThumb(t, 120, 90), ok[:len(ok)/2], []byte("<html>"), make([]byte, 2<<20+1)} {
		if validThumbnail(b) {
			t.Fatal("cached placeholder, incomplete or oversized image")
		}
	}
}

func TestThumbnailAcrossEntriesAndRestart(t *testing.T) {
	fakeImageDNS(t, "203.0.113.5")
	for _, m := range []Mode{ModeBili, ModeYouTube} {
		t.Run(string(m), func(t *testing.T) {
			src := &thumbnailSource{data: sampleThumb(t, 640, 360)}
			prev := constructors[m]
			constructors[m] = func(*env) (adapter, error) { return src, nil }
			t.Cleanup(func() { constructors[m] = prev })
			dataDir, cacheDir := t.TempDir(), t.TempDir()
			start := func() *Core {
				c, err := Start(dataDir, cacheDir, Config{DisablePlugins: true, EnabledModes: []Mode{m}})
				if err != nil {
					t.Fatal(err)
				}
				return c
			}
			c := start()
			defer func() {
				if c != nil {
					c.Stop()
				}
			}()
			var card MediaCard
			var history string
			if m == ModeBili {
				card = (&biliMode{e: c.env}).videoCard(bili.Video{BVID: testBV, Cover: archive})
				history = strings.Replace(archive, "https://i0.", "http://i1.", 1)
			} else {
				card = (&ytMode{e: c.env}).card(yt.Video{ID: testYT, Cover: artwork})
				history = strings.Replace(artwork, "i.", "i2.", 1)
			}
			item := hub.Item{Source: hubSource(m), ID: card.ID, Cover: history}
			snapshot := FeedPage{Items: previewCards(m, []MediaCard{card}, 1)}
			b, err := json.Marshal(snapshot)
			if err != nil || bytes.Contains(b, []byte(c.env.token)) || bytes.Contains(b, []byte("http")) || !bytes.Contains(b, []byte(thumbnailStore+":")) {
				t.Fatal("unsafe preview")
			}
			check := func(raw string, code int) {
				t.Helper()
				r, body := coverBytes(t, c, raw, "image/jpeg")
				if r.StatusCode != code || r.Header.Get("Cache-Control") != "no-store" || (code == 200 && !bytes.Equal(body, src.data)) {
					t.Fatalf("response %d, %d bytes", r.StatusCode, len(body))
				}
			}
			check(c.env.bindPreview(snapshot).Items[0].Cover, 404)
			if src.hits.Load() != 0 {
				t.Fatal("preview miss fetched")
			}
			check(card.Cover, 200)
			check(c.itemCard(item).Cover, 200)
			if src.hits.Load() != 1 {
				t.Fatal("history redownloaded")
			}
			c.Stop()
			c = nil
			c = start()
			check(c.env.bindPreview(snapshot).Items[0].Cover, 200)
			live := c.itemCard(item).Cover
			check(live, 200)
			if src.hits.Load() != 1 {
				t.Fatal("restart redownloaded")
			}
			// Measure both clients' transports against the same offline public sample.
			for _, transport := range []string{"embedded", "loopback"} {
				samples := make([]time.Duration, 30)
				for i := range samples {
					begin := time.Now()
					if transport == "embedded" {
						rec := httptest.NewRecorder()
						req := httptest.NewRequest("GET", live, nil)
						req.Header.Set("Authorization", "Bearer "+c.env.token)
						c.ServeEmbedded(rec, req)
						if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), src.data) {
							t.Fatal("embedded miss")
						}
					} else {
						check(live, 200)
					}
					samples[i] = time.Since(begin)
				}
				slices.Sort(samples)
				t.Logf("%s %d B n=30 median=%s p95=%s max=%s", transport, len(src.data), samples[14], samples[28], samples[29])
			}
			if src.hits.Load() != 1 || c.env.thumbnails.Stats().Hits != 62 {
				t.Fatal("duplicate fetch", c.env.thumbnails.Stats())
			}
			u, _ := url.Parse(live)
			q := u.Query()
			// A stale or forged digest cannot select the previous artwork on a live fetch.
			if m == ModeBili {
				q.Set("url", strings.Replace(archive, "abc123", "new", 1))
			} else {
				q.Set("url", strings.Replace(artwork, "hqdefault", "mqdefault", 1))
			}
			u.RawQuery = q.Encode()
			check(u.String(), 200)
			if src.hits.Load() != 2 {
				t.Fatal("replaced artwork not fetched")
			}
		})
	}
}

type repairSource struct {
	thumbnailSource
	raw         string
	resolutions atomic.Int32
}

func (s *repairSource) freshCover(_ context.Context, _, _ string) string {
	s.resolutions.Add(1)
	return s.raw
}

func TestThumbnailRepairCrossPage(t *testing.T) {
	fakeImageDNS(t, "203.0.113.5")
	for _, tc := range []struct {
		m       Mode
		id, raw string
	}{{ModeBili, testBV, archive}, {ModeYouTube, testYT, artwork}} {
		t.Run(string(tc.m), func(t *testing.T) {
			src := &repairSource{raw: tc.raw}
			src.data = sampleThumb(t, 640, 360)
			old := constructors[tc.m]
			constructors[tc.m] = func(*env) (adapter, error) { return src, nil }
			defer func() { constructors[tc.m] = old }()
			data, cache := t.TempDir(), t.TempDir()
			start := func() *Core {
				c, err := Start(data, cache, Config{DisablePlugins: true, EnabledModes: []Mode{tc.m}})
				if err != nil {
					t.Fatal(err)
				}
				return c
			}
			c := start()
			defer func() { c.Stop() }()
			card := MediaCard{Source: tc.m, ID: tc.id, Cover: c.env.coverURL(tc.m, tc.id, tc.raw)}
			preview := func() string {
				return c.env.displaySnapshot(FeedPage{Items: previewCards(tc.m, []MediaCard{card}, 1)}).Items[0].Cover
			}
			check := func(u string, want int) {
				t.Helper()
				r, b := coverBytes(t, c, u, "image/jpeg")
				if r.StatusCode != want || (want == 200 && !bytes.Equal(b, src.data)) {
					t.Fatalf("got %d expected %d", r.StatusCode, want)
				}
			}
			check(preview()+"&prefetch=1", 404)
			if src.resolutions.Load() != 0 {
				t.Fatal("speculative repair")
			}
			check(preview(), 200)
			check(card.Cover, 200)
			c.Stop()
			c = start()
			check(preview(), 200)
			if src.hits.Load() != 1 || src.resolutions.Load() != 1 {
				t.Fatalf("fetch=%d resolution=%d", src.hits.Load(), src.resolutions.Load())
			}
			u, _ := url.Parse(preview())
			q := u.Query()
			wrong := strings.Repeat("d", 64)
			q.Set("ck", wrong)
			u.RawQuery = q.Encode()
			check(u.String(), 200)
			if c.env.thumbnails.Contains(wrong) || src.hits.Load() != 1 {
				t.Fatal("trusted a supplied digest or redownloaded")
			}
		})
	}
}

func TestHongguoPosterCrossPageRestart(t *testing.T) {
	fakeImageDNS(t, "203.0.113.5")
	src := &repairSource{raw: "https://p3-sign.byteimg.com/first.jpg"}
	src.data = sampleThumb(t, 320, 480)
	old := constructors[ModeHongguo]
	constructors[ModeHongguo] = func(*env) (adapter, error) { return src, nil }
	t.Cleanup(func() { constructors[ModeHongguo] = old })
	dir, cache := t.TempDir(), t.TempDir()
	start := func() *Core {
		c, err := Start(dir, cache, Config{DisablePlugins: true, EnabledModes: []Mode{ModeHongguo}})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := start()
	defer func() { c.Stop() }()
	const id = "321"
	oldDigest := coverCacheKey(ModeHongguo, id, src.raw)
	saved := FeedPage{Items: []MediaCard{{ID: id, Source: ModeHongguo, Cover: "cached-cover:" + oldDigest}}}
	check := func(raw string, want int) {
		t.Helper()
		r, data := coverBytes(t, c, raw, "image/jpeg")
		if r.StatusCode != want || (want == 200 && !bytes.Equal(data, src.data) && string(data) != "ok") {
			t.Fatalf("poster %d (%d bytes)", r.StatusCode, len(data))
		}
	}
	check(c.env.bindPreview(saved).Items[0].Cover, 404)
	live := c.env.coverURL(ModeHongguo, id, src.raw)
	check(live+"&prefetch=1&warm=1", 200)
	check(c.env.coverURL(ModeHongguo, id, "https://p9-sign.byteimg.com/alternate.jpg"), 200)
	check(c.env.displaySnapshot(saved).Items[0].Cover, 200)
	if src.hits.Load() != 1 || c.env.thumbnails.Stats().Writes != 1 {
		t.Fatalf("prefetch did not persist once: %+v", c.env.thumbnails.Stats())
	}
	c.Stop()
	c = start()
	saved.Items[0].Cover = "cached-cover:" + oldDigest
	check(c.env.bindPreview(saved).Items[0].Cover, 200)
	check(c.env.displaySnapshot(saved).Items[0].Cover, 200)
	check(c.env.coverURL(ModeHongguo, id, "https://p9-sign.byteimg.com/alternate.jpg")+"&prefetch=1&warm=1", 200)
	if src.hits.Load() != 1 || c.env.thumbnails.Stats().Writes != 0 || c.env.thumbnails.Stats().Fetches != 0 {
		t.Fatal("restart redownloaded poster")
	}
	check(strings.Replace(c.env.coverURL(ModeHongguo, id, "https://p9-sign.byteimg.com/alternate.jpg"), "cover=321", "cover=322", 1), 400)
}

func TestPublicPosterScopesAndLegacySnapshots(t *testing.T) {
	fakeImageDNS(t, "203.0.113.5")
	const id = "7200000000000000099"
	seen := make(map[string]bool)
	for m, raw := range map[Mode]string{ModeHongguo: "https://p3-sign.byteimg.com/series.jpg", ModeFanqie: "https://p3-novel-sign.byteimg.com/book.jpg", ModeXimalaya: "https://imagev2.xmcdn.com/album.jpg"} {
		t.Run(string(m), func(t *testing.T) {
			src := &repairSource{raw: raw}
			src.data = sampleThumb(t, 360, 480)
			prev := constructors[m]
			constructors[m] = func(*env) (adapter, error) { return src, nil }
			t.Cleanup(func() { constructors[m] = prev })
			c := startCore(t, Config{EnabledModes: []Mode{m}})
			live := c.env.coverURL(m, id, raw)
			key := publicPosterKey(m, id)
			if seen[key] || key == "" || !strings.Contains(live, key) {
				t.Fatal("invalid poster scope")
			}
			seen[key] = true
			legacy := "cached-cover:" + coverCacheKey(m, id, raw)
			saved := previewCards(m, []MediaCard{{Source: m, ID: id, Cover: live}}, 1)
			if len(saved) != 1 || saved[0].Cover != legacy || previewCards(m, saved, 1)[0].Cover != legacy {
				t.Fatal("lost legacy reference")
			}
			page := FeedPage{Items: saved}
			local := c.env.bindPreview(page).Items[0].Cover
			display := c.env.displaySnapshot(page).Items[0].Cover
			for _, tc := range []struct {
				url    string
				status int
			}{{local, 404}, {display + "&prefetch=1&warm=1", 200}, {local, 200}, {live, 200}, {display, 200}} {
				r, _ := coverBytes(t, c, tc.url, "image/jpeg")
				if r.StatusCode != tc.status {
					t.Fatalf("got %d, want %d", r.StatusCode, tc.status)
				}
			}
			if src.hits.Load() != 1 || c.env.thumbnails.Stats().Writes != 1 {
				t.Fatalf("duplicate work %+v", c.env.thumbnails.Stats())
			}
		})
	}
	if publicPosterKey(ModeTVBox, id) != "" || publicPosterKey(ModeFanqie, "non-public") != "" {
		t.Fatal("untrusted poster")
	}
}
