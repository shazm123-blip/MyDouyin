//go:build !tvcore

package media

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Windows plays AV1, which MPEG-TS cannot carry, as one fMP4 stream of both
// tracks: an init and a fragment for each video segment.
func TestSABRProxyMuxedFMP4(t *testing.T) {
	t.Parallel()
	vInit, aInit, vSegs, aSegs := makeSynthSABRMedia()
	vInit = bytes.Replace(vInit, []byte("avc1"), []byte("av01"), 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var parts []umpPart
		parts = append(parts, buildSABRMediaParts(1, "vid-mx", 399, true, 0, 0, 0, vInit)...)
		parts = append(parts, buildSABRMediaParts(2, "vid-mx", 140, true, 0, 0, 0, aInit)...)
		for i := range 3 {
			parts = append(parts, buildSABRMediaParts(byte(10+i), "vid-mx", 399, false, i+1, int64(i*1000), 1000, vSegs[i])...)
			parts = append(parts, buildSABRMediaParts(byte(20+i), "vid-mx", 140, false, i+1, int64(i*1000), 1000, aSegs[i])...)
		}
		w.Header().Set("Content-Type", "application/vnd.yt-ump")
		_, _ = w.Write(writeUMPParts(parts))
	}))
	defer srv.Close()
	src := &SABRSource{
		VideoID: "vid-mx", StreamingURL: srv.URL, UstreamerConfig: []byte("cfg"), PoToken: []byte("pot"),
		Video:          SABRTrack{Itag: 399, Width: 1920, Height: 1080, FPS: 30, Codecs: "av01.0.08M.08"},
		Audio:          &SABRTrack{Itag: 140, AudioChannels: 2, Codecs: "mp4a.40.2"},
		ForceMuxedFMP4: true,
	}
	u, release, err := localProxy.registerOptions(context.Background(), "", StreamOptions{SABR: src, Client: srv.Client()}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	base := strings.TrimSuffix(u, "stream.m3u8")
	get := func(leaf string) []byte {
		r, err := http.Get(base + leaf)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		if r.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", leaf, r.StatusCode, b)
		}
		return b
	}
	pl := string(get("stream.m3u8"))
	if !strings.Contains(pl, `#EXT-X-MAP:URI="init.mp4"`) || !strings.Contains(pl, "seg_2.m4s") || strings.Contains(pl, "seg_3.m4s") {
		t.Fatalf("playlist:\n%s", pl)
	}
	if init := get("init.mp4"); bytes.Count(init, []byte("trak")) != 2 || !bytes.Contains(init, []byte("av01")) {
		t.Fatal("init.mp4 does not hold the AV1 and the audio track")
	}
	for i := range 3 {
		if seg := get(fmt.Sprintf("seg_%d.m4s", i)); string(seg[4:8]) != "moof" || bytes.Count(seg, []byte("traf")) != 2 {
			t.Fatalf("seg_%d.m4s is not one fragment of both tracks", i)
		}
	}
}
