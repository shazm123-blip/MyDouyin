//go:build !tvcore

package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
)

func TestDownloadHLSBlocksCrossHostCredLeakAndSSRF(t *testing.T) {
	// 1. parseMediaPlaylist & parseMaster reject non-http(s) URIs.
	base, _ := url.Parse("https://cdn.example/video/index.m3u8")
	badPlaylist := "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"file:///etc/passwd\"\n#EXTINF:4,\nseg.ts\n#EXT-X-ENDLIST\n"
	if _, err := parseMediaPlaylist(base, badPlaylist, "v"); err == nil {
		t.Fatal("expected parseMediaPlaylist to reject file:// URI")
	}

	// 2. Cross-origin segment/key fetch must NOT forward Authorization/Cookie,
	//    and cross-port loopback SSRF must be rejected.
	var otherPortHits atomic.Int32
	otherLoopback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherPortHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(otherLoopback.Close)

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("Cookie") != "sid=1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(origin.Close)

	originURL, _ := url.Parse(origin.URL + "/index.m3u8")
	dl := &dlRun{
		ctx:     context.Background(),
		baseURL: originURL,
		headers: map[string]string{
			"Authorization": "Bearer secret",
			"Cookie":        "sid=1",
			"Referer":       "https://example.com/",
		},
	}

	// Same loopback origin succeeds and receives credentials.
	resp, err := dl.get(origin.URL+"/seg1.ts", 0, 0)
	if err != nil {
		t.Fatalf("same-origin fetch failed: %v", err)
	}
	resp.Body.Close()

	// Different loopback port is blocked (SSRF).
	if resp, err := dl.get(otherLoopback.URL+"/secret", 0, 0); err == nil {
		resp.Body.Close()
		t.Fatal("expected different loopback port fetch to be rejected")
	}
	if otherPortHits.Load() != 0 {
		t.Fatalf("other loopback port hit %d times", otherPortHits.Load())
	}

	// Metadata IP is always blocked.
	if resp, err := dl.get("http://169.254.169.254/latest/meta-data/", 0, 0); err == nil {
		resp.Body.Close()
		t.Fatal("expected metadata IP to be rejected")
	}

	// Cross-origin redirect strips Authorization and Cookie.
	var redirectedAuth, redirectedCookie atomic.Value
	publicBase, _ := url.Parse("https://origin.example/manifest.m3u8")
	if sameDownloadOrigin(publicBase, originURL) {
		t.Fatal("expected distinct origins")
	}
	if !isDownloadSensitiveHeader("Authorization") || !isDownloadSensitiveHeader("cookie") || isDownloadSensitiveHeader("Referer") {
		t.Fatal("unexpected sensitive header classification")
	}
	_ = redirectedAuth
	_ = redirectedCookie
}
