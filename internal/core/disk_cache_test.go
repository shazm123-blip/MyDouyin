package core

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/bili"
)

type cacheTestBili struct {
	*fakeBili
	mid atomic.Int64
}

func (b *cacheTestBili) LoggedIn() bool { return b.mid.Load() != 0 }
func (b *cacheTestBili) CurrentAccount() bili.Account {
	return bili.Account{MID: b.mid.Load(), Name: "same-display-name"}
}

func TestDiskCacheVersionAcrossPlaySessions(t *testing.T) {
	var etag atomic.Value
	etag.Store("\"rev-1\"")
	var hits atomic.Int32
	body := bytes.Repeat([]byte("abc"), 400000)
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if tag := etag.Load().(string); tag != "" {
			w.Header().Set("ETag", tag)
		}
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(body))
	}))
	t.Cleanup(cdn.Close) // Release playback routes before waiting for upstream bodies.
	svc := &cacheTestBili{fakeBili: &fakeBili{cdn: cdn.URL}}
	swap(t, &newBiliService, func(bili.Config) tvBiliService { return svc })
	c := startCore(t, Config{AndroidVideoLimits: []VideoDecodeLimit{{Codec: "avc", Width: 1920, Height: 1080, FPS: 30}}})
	type response struct{ StreamURL, SessionID, DiskCacheKey string }
	play := func() response {
		t.Helper()
		var out response
		before := hits.Load()
		if code := call(t, c, "POST", "/api/v1/play", PlayRequest{Source: ModeBili, ID: fakeBV}, &out); code != 200 {
			t.Fatalf("play: HTTP %d", code)
		}
		if hits.Load()-before != 1 {
			t.Fatalf("unexpected extra requests: %d", hits.Load()-before)
		}
		return out
	}
	a, b := play(), play()
	if a.SessionID == b.SessionID || a.StreamURL == b.StreamURL || len(a.DiskCacheKey) != 64 ||
		a.DiskCacheKey != b.DiskCacheKey || strings.Contains(a.DiskCacheKey, "rev-1") {
		t.Fatalf("expected same opaque key on different routes, got %q and %q", a.DiskCacheKey, b.DiskCacheKey)
	}
	base := PlaySession{Source: ModeBili, ID: fakeBV, StreamURL: b.StreamURL, AudioURL: b.StreamURL, StreamType: "progressive"}
	base.setDiskCacheKeys("profile", "guest", PlayRequest{})
	if base.DiskCacheKey == "" || base.AudioDiskCacheKey == "" || base.AudioDiskCacheKey == base.DiskCacheKey {
		t.Fatal("video and audio keys must be separate")
	}
	for _, req := range []PlayRequest{{RouteID: "alt"}, {EpisodeIndex: 1}} {
		s := base
		s.setDiskCacheKeys("profile", "guest", req)
		if s.DiskCacheKey == base.DiskCacheKey || s.AudioDiskCacheKey == base.AudioDiskCacheKey {
			t.Errorf("shared key for %+v", req)
		}
	}
	// Split video and audio tracks decouple quality/track changes so switching
	// video quality keeps the cached audio track and vice versa.
	{
		s := base
		s.setDiskCacheKeys("profile", "guest", PlayRequest{Quality: "1080"})
		if s.DiskCacheKey == base.DiskCacheKey || s.AudioDiskCacheKey != base.AudioDiskCacheKey {
			t.Errorf("video quality change should only vary video key")
		}
	}
	for _, req := range []PlayRequest{{AudioQuality: "high"}, {AudioTrack: "en"}} {
		s := base
		s.setDiskCacheKeys("profile", "guest", req)
		if s.DiskCacheKey != base.DiskCacheKey || s.AudioDiskCacheKey == base.AudioDiskCacheKey {
			t.Errorf("split audio change %+v should only vary audio key", req)
		}
	}
	muxed := PlaySession{Source: ModeBili, ID: fakeBV, StreamURL: b.StreamURL, StreamType: "progressive"}
	muxed.setDiskCacheKeys("profile", "guest", PlayRequest{})
	muxedAlt := muxed
	muxedAlt.setDiskCacheKeys("profile", "guest", PlayRequest{AudioTrack: "en"})
	if muxedAlt.DiskCacheKey == muxed.DiskCacheKey {
		t.Errorf("muxed stream should still vary video key on audio track change")
	}
	for _, kind := range []string{"hls", "dash", ""} {
		s := base
		s.StreamType = kind
		s.setDiskCacheKeys("profile", "guest", PlayRequest{})
		if s.DiskCacheKey != "" || s.AudioDiskCacheKey != "" {
			t.Errorf("unexpected keys for %q", kind)
		}
	}
	svc.mid.Store(101)
	account := play()
	svc.mid.Store(102)
	other := play()
	etag.Store("\"rev-2\"")
	changed := play()
	if account.DiskCacheKey == "" || other.DiskCacheKey == "" || changed.DiskCacheKey == "" ||
		account.DiskCacheKey == a.DiskCacheKey || account.DiskCacheKey == other.DiskCacheKey || changed.DiskCacheKey == other.DiskCacheKey {
		t.Fatal("accounts or revisions shared a cache entry")
	}
	for _, tag := range []string{"", "W/\"rev-2\"", "unquoted", "\"\""} {
		etag.Store(tag)
		if play().DiskCacheKey != "" {
			t.Errorf("unverifiable ETag %q was accepted", tag)
		}
	}
}

func (b *cacheTestBili) VideoRelation(context.Context, string) (bili.VideoRelation, error) {
	return bili.VideoRelation{}, nil
}

func (b *cacheTestBili) AuthorRelation(context.Context, int64) (bool, error) {
	return false, nil
}
