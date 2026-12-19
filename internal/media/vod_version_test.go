package media

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestProgressiveCacheVersionGuardsRangeFills(t *testing.T) {
	body := bytes.Repeat([]byte("abcd"), vodHeadCacheSize)
	var changed, conditional atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("ETag", `"rev-1"`)
		if r.URL.Query().Has("private") {
			w.Header().Add("Cache-Control", "private")
			w.Header().Add("Cache-Control", "no-store")
		}
		if changed.Load() {
			conditional.Store(r.Header.Get("If-Match") == `"rev-1"`)
			r.Header.Del("If-Match") // A broken origin ignores the condition.
			w.Header().Set("ETag", `"rev-2"`)
		}
		http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(body))
	}))
	defer srv.Close()
	open := func(query string) string {
		t.Helper()
		u, closeRoute, err := ExposeCoreProxy(t.Context(), srv.URL+"/clip.mp4"+query, StreamOptions{RangeChunk: vodHeadCacheSize}, true)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(closeRoute)
		return u
	}
	u := open("?video=1")
	v := ProgressiveCacheVersion(u)
	if v == "" || v != ProgressiveCacheVersion(open("?video=1")) || v == ProgressiveCacheVersion(open("?video=2")) {
		t.Fatal("version must be scoped to the exact upstream resource")
	}
	if ProgressiveCacheVersion(u+"?unknown") != "" || ProgressiveCacheVersion(open("?private")) != "" {
		t.Error("unexpected version on a different proxy resource or no-store response")
	}
	if status, got := httpGetRange(t, u, "300000-300015"); status != 206 || !bytes.Equal(got, body[300000:300016]) {
		t.Fatalf("verified range: %d %q", status, got)
	}
	changed.Store(true)
	if status, _ := httpGetRange(t, u, "800000-800015"); status != 502 || !conditional.Load() || localProxy.routeOf(u).vodCache.covers(800000, 800015) {
		t.Fatalf("changed range: status=%d conditional=%v", status, conditional.Load())
	}
}
