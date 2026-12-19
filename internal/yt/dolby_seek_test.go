package yt

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"douyin/internal/media"
)

// Run with scripts/test-dolby-seek.sh. This exercises the DD+ range check and
// split-track VOD proxy, not YouTube's video selector or hardware rendering.
func TestDolbySeek(t *testing.T) {
	dir := os.Getenv("MYDOUYIN_DOLBY_FIXTURE")
	if dir == "" {
		t.Skip("run scripts/test-dolby-seek.sh to supply Dolby media")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/video.mp4":
			w.Header().Set("Content-Type", "video/mp4")
		case "/audio.mp4", "/plain.mp4":
			w.Header().Set("Content-Type", "audio/mp4")
		default:
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(dir, filepath.Base(r.URL.Path)))
	}))
	defer origin.Close()
	expose := func(name string, chunk int64) string {
		src := origin.URL + "/" + name + ".mp4"
		if name != "video" && !New(Config{HTTPClient: origin.Client()}).readableAudio(ctx, src, "test") {
			t.Fatalf("%s failed DD+ preflight", name)
		}
		u, release, err := media.ExposeCoreProxy(ctx, src, media.StreamOptions{RangeChunk: chunk}, true)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
		return u
	}
	// One ffprobe process per track. Repeated absolute seeks on the same input
	// preserve the demuxer's state across forward and backward jumps.
	targets := []int{43, 10, 54, 3, 65, 20, 38}
	intervals := make([]string, len(targets))
	for i, s := range targets {
		// Read an extra second to flush reordered HEVC frames past the window.
		intervals[i] = fmt.Sprintf("%d%%%d", s, s+4)
	}
	type frame struct {
		PTS      float64 `json:"pts_time,string"`
		Channels int
		Samples  int `json:"nb_samples"`
		Side     []struct {
			Type string `json:"side_data_type"`
		} `json:"side_data_list"`
	}
	probe := func(name string, chunk int64) [][]frame {
		var result struct {
			Streams []struct {
				Codec                   string `json:"codec_name"`
				Width, Height, Channels int
				Rate                    string `json:"sample_rate"`
				Profile                 string
				Side                    []struct {
					Profile int `json:"dv_profile"`
				} `json:"side_data_list"`
			}
			Frames []frame
		}
		cmd := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-read_intervals", strings.Join(intervals, ","),
			"-show_entries", "stream=codec_name,width,height,channels,sample_rate,profile:stream_side_data=dv_profile:frame=pts_time,channels,nb_samples:frame_side_data=side_data_type",
			"-of", "json", expose(name, chunk))
		var stderr strings.Builder
		cmd.Stderr = &stderr
		data, err := cmd.Output()
		if err != nil || stderr.Len() > 0 {
			t.Fatalf("%s probe %v %s", name, err, stderr.String())
		}
		if err = json.Unmarshal(data, &result); err != nil {
			t.Fatal(err)
		}
		if len(result.Streams) != 1 {
			t.Fatalf("%s got %d streams", name, len(result.Streams))
		}
		s := result.Streams[0]
		if name == "video" {
			if s.Codec != "hevc" || s.Width != 3840 || s.Height != 2160 || len(s.Side) == 0 || s.Side[0].Profile != 5 {
				t.Fatalf("expected 4K DV5, got %+v", s)
			}
		} else if s.Codec != "eac3" || s.Channels != 6 || s.Rate != "48000" || strings.Contains(s.Profile, "Atmos") != (name == "audio") {
			t.Fatalf("unexpected DD+ %s %+v", name, s)
		}
		t.Logf("%s %+v", name, s)
		var windows [][]frame
		var prev float64
		for i, f := range result.Frames {
			if i == 0 || math.Abs(f.PTS-prev) > 1 {
				windows = append(windows, nil)
			}
			j := len(windows) - 1
			if j >= len(targets) {
				t.Fatalf("%s unexpected PTS jump to %.6f", name, f.PTS)
			}
			// Ignore keyframe preroll, never count it as output at the target.
			if f.PTS >= float64(targets[j]) && f.PTS < float64(targets[j]+3) {
				windows[j] = append(windows[j], f)
			}
			prev = f.PTS
		}
		if len(windows) != len(targets) {
			t.Fatalf("%s recovered %d of %d windows", name, len(windows), len(targets))
		}
		for j, w := range windows {
			step := 0.032
			if name == "video" {
				step = 1001.0 / 24000
			}
			start := float64(targets[j])
			if len(w) == 0 || w[0].PTS > start+step || w[len(w)-1].PTS < start+3-step-0.000001 || w[len(w)-1].PTS >= start+3 {
				t.Fatalf("%s incomplete interval at %ds (%d frames)", name, targets[j], len(w))
			}
			for i, f := range w {
				if i > 0 && math.Abs(f.PTS-w[i-1].PTS-step) > 0.000002 {
					t.Fatalf("%s PTS discontinuity %.6f -> %.6f", name, w[i-1].PTS, f.PTS)
				}
				if name == "video" {
					rpu := false
					for _, sd := range f.Side {
						if sd.Type == "Dolby Vision RPU Data" {
							rpu = true
						}
					}
					if !rpu {
						t.Fatalf("missing DV RPU at %.6f", f.PTS)
					}
				} else if f.Channels != 6 || f.Samples != 1536 {
					t.Fatalf("%s lost DD+ frame at %.6f", name, f.PTS)
				}
			}
		}
		return windows
	}
	video := probe("video", 2<<20)
	for _, name := range []string{"plain", "audio"} {
		audio := probe(name, 256<<10)
		for i, s := range targets {
			v, a := video[i], audio[i]
			delta := math.Abs(v[0].PTS - a[0].PTS)
			if delta > 1001.0/24000 {
				t.Fatalf("%s %ds PTS mismatch %.6f", name, s, delta)
			}
			t.Logf("%s seek=%ds video=%d audio=%d firstPTSdiff=%.3fms", name, s, len(v), len(a), delta*1000)
		}
	}
}
