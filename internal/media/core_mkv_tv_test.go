//go:build tvcore && !applecore

package media

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestR7TVCoreMKVPassthrough(t *testing.T) {
	if coreMKVProbe() != nil {
		t.Fatal("TV core must not configure an MKV remuxer")
	}
	data := buildSyntheticMultiTrackMKV(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/x-matroska")
		http.ServeContent(w, r, "multi.mkv", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	for _, path := range []string{"/multi.mkv", "/download?id=123"} {
		t.Run(path, func(t *testing.T) {
			opts := StreamOptions{Client: srv.Client(), AudioTrack: 3}
			u, release, err := ExposeCoreProxy(t.Context(), srv.URL+path, opts, true)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			r := localProxy.routeOf(u)
			if r == nil || !r.passthrough || r.mkvPlan != nil || strings.Contains(u, ".m3u8") {
				t.Fatalf("expected an unmodified MKV route, got %s", u)
			}
			if !bytes.Equal(get(t, u), data) {
				t.Fatal("proxy changed the multi-track MKV")
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Range", "bytes=4-47")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			b, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != http.StatusPartialContent || !bytes.Equal(b, data[4:48]) {
				t.Fatalf("MKV seek returned %s, %d bytes, err %v", resp.Status, len(b), err)
			}
		})
	}
}
