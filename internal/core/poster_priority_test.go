package core

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/assetcache"
)

func posterFixture(t *testing.T) (*Core, *repairSource) {
	t.Helper()
	fakeImageDNS(t, "203.0.113.5")
	src := &repairSource{raw: "https://p3-sign.byteimg.com/first.jpg"}
	src.data = sampleThumb(t, 320, 480)
	prev := constructors[ModeHongguo]
	constructors[ModeHongguo] = func(*env) (adapter, error) { return src, nil }
	t.Cleanup(func() { constructors[ModeHongguo] = prev })
	return startCore(t, Config{DisablePlugins: true, EnabledModes: []Mode{ModeHongguo}}), src
}

func TestPublicPosterQuotaStopsBeforeRepeatedFetch(t *testing.T) {
	c, src := posterFixture(t)
	store := c.env.thumbnails
	block := int64((len(src.data) + 32 + 4095) &^ 4095)
	store.Resize(15 * block) // 2.25 unused posters.
	cover := func(i int) string { return c.env.coverURL(ModeHongguo, strconv.Itoa(7000+i), src.raw) }
	warm := func(i, status int, receipt string) {
		t.Helper()
		r, b := coverBytes(t, c, cover(i)+"&prefetch=1&warm=1", "image/jpeg")
		if r.StatusCode != status || string(b) != receipt {
			t.Fatalf("poster %d: got %d, %d bytes, want %d %q", i, r.StatusCode, len(b), status, receipt)
		}
	}
	for range 2 {
		warm(0, 200, "ok")
		warm(1, 200, "ok")
		warm(2, http.StatusTooManyRequests, "quota")
	}
	if st := store.Stats(); st.Fetches != 2 || st.Writes != 2 || st.Unused != 2*block {
		t.Fatalf("fetch after budget exhaustion: %+v", st)
	}
	for i := range 12 {
		r, b := coverBytes(t, c, cover(i), "image/jpeg")
		if r.StatusCode != 200 || !bytes.Equal(b, src.data) {
			t.Fatal("lost visible poster", i)
		}
	}
	if st := store.Stats(); st.Hits != 2 || st.Fetches != 12 || st.Writes != 12 || st.Promoted != 2 {
		t.Fatalf("foreground consumption: %+v", st)
	}
	warm(12, 200, "ok") // foreground consumption frees capacity
}

func TestPublicPosterWarmReceiptRequiresStorage(t *testing.T) {
	c, src := posterFixture(t)
	url := c.env.coverURL(ModeHongguo, "123", src.raw)
	// A first unknown image may exceed the remaining quota at commit time.
	c.env.thumbnails.Resize(20 * 4096)
	for _, test := range []struct {
		warm   bool
		status int
	}{{true, 429}, {false, 200}} {
		target := url
		if test.warm {
			target += "&prefetch=1&warm=1"
		}
		r, data := coverBytes(t, c, target, "image/jpeg")
		if r.StatusCode != test.status || (test.warm && string(data) != "quota") || (!test.warm && !bytes.Equal(data, src.data)) {
			t.Fatalf("warm=%t, HTTP %d, len=%d", test.warm, r.StatusCode, len(data))
		}
	}
}

func TestPublicPosterWarmRejectsUncacheableAndLocalMiss(t *testing.T) {
	c, src := posterFixture(t)
	url := c.env.coverURL(ModeHongguo, "124", src.raw) + "&prefetch=1&warm=1"
	r, _ := coverBytes(t, c, url+"&preview=1", "image/jpeg")
	if r.StatusCode != 404 || src.hits.Load() != 0 {
		t.Fatal("preview reached network")
	}
	src.data = src.data[:len(src.data)/2]
	r, data := coverBytes(t, c, url, "image/jpeg")
	if r.StatusCode != http.StatusConflict || string(data) != "not-stored" || c.env.thumbnails.Stats().Writes != 0 {
		t.Fatalf("reported unusable data as stored: %d", r.StatusCode)
	}
}

func TestThumbnailForegroundTakesOverQueuedPrefetch(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	release, err := e.warmSlot(t.Context(), ModeBili)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	s := newThumbnailStore(t.TempDir(), 512)
	defer s.Close()
	key := catalogKey("queued")
	entered := make(chan struct{})
	done := make(chan error, 1)
	var calls atomic.Int32
	go func() {
		_, err := s.Get(assetcache.Speculative(t.Context()), key, func(ctx context.Context) ([]byte, bool, error) {
			ctx, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			close(entered)
			free, err := e.warmSlot(ctx, ModeBili)
			if err != nil {
				return nil, false, err
			}
			defer free()
			calls.Add(1)
			return []byte("visible"), true, nil
		})
		done <- err
	}()
	<-entered
	if _, err := s.Get(t.Context(), key, nil); err != assetcache.ErrMiss {
		t.Fatal("local-only joined network")
	}
	b, err := s.Get(t.Context(), key, func(ctx context.Context) ([]byte, bool, error) {
		calls.Add(1)
		return []byte("duplicate"), true, nil
	})
	warmErr := <-done
	if err != nil || warmErr != nil || string(b) != "visible" || calls.Load() != 1 {
		t.Fatalf("foreground=%q, %v warm=%v calls=%d", b, err, warmErr, calls.Load())
	}
	if st := s.Stats(); st.Joined != 1 || st.Writes != 1 || st.Unused != 0 {
		t.Fatal(st)
	}
	// The slot still belongs to the original, unrelated prefetch.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if free, err := e.warmSlot(ctx, ModeBili); err == nil {
		free()
		t.Fatal("stole another request's slot")
	}
}

func TestPublicPosterStaleRefreshIsNotAStorageReceipt(t *testing.T) {
	s := assetcache.New(t.TempDir(), assetcache.Policy{Limit: 1 << 20, MaxEntry: 1 << 18, Fresh: time.Nanosecond, Retain: time.Hour})
	defer s.Close()
	const id = "204"
	key := publicPosterKey(ModeHongguo, id)
	if !s.Put(key, sampleThumb(t, 320, 480)) {
		t.Fatal("seed")
	}
	c := &Core{env: &env{thumbnails: s, posterURLs: newAdaptCacheWithTTL[string](16, time.Hour)}}
	for _, preview := range []bool{true, false} {
		target := "/api/v1/image?warm=1&ck=" + key
		if preview {
			target += "&preview=1"
		}
		req := httptest.NewRequestWithContext(assetcache.Speculative(t.Context()), "GET", target, nil)
		w := httptest.NewRecorder()
		c.publicPoster(w, req, ModeHongguo, id)
		if preview {
			if w.Code == 200 || s.Stats().Fetches != 0 {
				t.Fatal("stale local preview triggered fetch or success")
			}
		} else if w.Code != 202 || w.Body.String() != "refreshing" || s.Stats().Fetches != 1 {
			t.Fatalf("refresh receipt %d %q", w.Code, w.Body)
		}
	}
}
