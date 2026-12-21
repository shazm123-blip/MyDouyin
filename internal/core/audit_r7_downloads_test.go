//go:build !tvcore

package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestR7DownloadExactRanges(t *testing.T) {
	for _, tc := range []struct {
		name, cr, body string
		ok             bool
	}{
		{"ok", "bytes 2-4/10", "cde", true},
		{"ignored", "", "abcdefghij", false},
		{"wrong start", "bytes 1-3/10", "bcd", false},
		{"wrong end", "bytes 2-5/10", "cdef", false},
		{"invalid total", "bytes 2-4/4", "cde", false},
		{"truncated", "bytes 2-4/10", "cd", false},
		{"excess", "bytes 2-4/10", "cdefghij", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Range"); got != "bytes=2-4" {
					t.Errorf("range %q", got)
				}
				if tc.cr != "" {
					w.Header().Set("Content-Range", tc.cr)
					w.WriteHeader(206)
				}
				w.(http.Flusher).Flush() // force chunked so the read itself must be checked
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			for _, workers := range []int{1, 2} {
				r := &dlRun{ctx: t.Context(), d: &downloads{}, j: &dlJob{}}
				f := hlsFile{hlsRef: hlsRef{url: srv.URL, off: 2, n: 3}}
				var mu sync.Mutex
				var parts []*bytes.Buffer
				err := r.fetchAllParallel([]hlsFile{f, f}, func(hlsFile) (io.Writer, func() error, error) {
					b := new(bytes.Buffer)
					mu.Lock()
					parts = append(parts, b)
					mu.Unlock()
					return b, func() error { return nil }, nil
				}, workers)
				if (err == nil) != tc.ok {
					t.Fatalf("workers %d err %v", workers, err)
				}
				if tc.ok && len(parts) != 2 || tc.cr == "" && len(parts) > 0 {
					t.Fatalf("opened %d destinations", len(parts))
				}
				for _, p := range parts {
					if p.Len() > 3 || tc.ok && p.String() != "cde" {
						t.Fatalf("wrote %q", p.String())
					}
				}
			}
		})
	}
}

func TestR7DownloadInvalidRangeAndChangingTotal(t *testing.T) {
	base, _ := url.Parse("https://example.org/m.m3u8")
	for _, tag := range []string{"0@0", "-1@0", "x", "1@-1", "1@", "1@9223372036854775807", "4", "2@9223372036854775805\nx\n#EXT-X-BYTERANGE:1"} {
		if _, err := parseMediaPlaylist(base, "#EXTM3U\n#EXT-X-BYTERANGE:"+tag+"\nx\n#EXT-X-ENDLIST", "m"); err == nil {
			t.Errorf("accepted %q", tag)
		}
	}
	pl, err := parseMediaPlaylist(base, "#EXTM3U\n#EXT-X-MAP:URI=\"x\",BYTERANGE=\"2@0\"\n#EXT-X-BYTERANGE:4\nx\n#EXT-X-ENDLIST", "m")
	if err != nil || len(pl.files) != 2 || pl.files[1].off != 2 {
		t.Fatalf("implicit offset %v %v", pl, err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		total := "10"
		if calls.Add(1) > 1 {
			total = "11"
		}
		w.Header().Set("Content-Range", "bytes 2-4/"+total)
		w.WriteHeader(206)
		_, _ = w.Write([]byte("abc"))
	}))
	defer srv.Close()
	r := &dlRun{ctx: t.Context()}
	for _, span := range [][2]int64{{-1, 3}, {math.MaxInt64, 1}, {1, -1}, {10, 0}} {
		if resp, err := r.get(srv.URL, span[0], span[1]); err == nil {
			resp.Body.Close()
			t.Fatal(span)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("invalid ranges hit upstream")
	}
	resp, err := r.get(srv.URL, 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp, err := r.get(srv.URL, 2, 3); err == nil {
		resp.Body.Close()
		t.Fatal("accepted changed total")
	}
}

func TestR7DownloadIndexPublicationAndLateCancel(t *testing.T) {
	c := startCore(t, Config{DisablePlugins: true})
	d := c.downloads
	_, stop := context.WithCancel(t.Context())
	defer stop()
	j := &dlJob{Item: DownloadItem{JobID: "dl-test", Status: DownloadQueued}, cancel: stop}
	d.mu.Lock()
	d.jobs = append(d.jobs, j)
	d.changedLocked(j)
	d.unlockAndSave()
	first := d.saved
	d.mu.Lock()
	j.Item.Status = DownloadDownloading
	d.changedLocked(j)
	d.mu.Unlock()
	if d.revision != first {
		t.Fatal("downloading required another durable write")
	}

	// Stall the single publisher. Listing must still see the new state.
	d.persistMu.Lock()
	var once sync.Once
	unblock := func() { once.Do(d.persistMu.Unlock) }
	defer unblock()
	done := make(chan error, 1)
	go func() { _, err := d.cancel(j.Item.JobID); done <- err }()
	seen := make(chan struct{})
	go func() {
		for len(d.list().Items) != 0 && d.list().Items[0].Status != DownloadCanceled {
			time.Sleep(time.Millisecond)
		}
		close(seen)
	}()
	select {
	case <-seen:
	case <-time.After(2 * time.Second):
		t.Fatal("publisher blocked list")
	}
	unblock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(d.dir, "dl-test.mp4")
	if err := os.WriteFile(path, []byte("renamed just before cancel"), 0600); err != nil {
		t.Fatal(err)
	}
	d.finish(j, dlResult{file: filepath.Base(path)}, nil)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("orphan", err)
	}
	raw, err := os.ReadFile(filepath.Join(d.dir, "index.json"))
	var jobs []dlJob
	if err != nil || json.Unmarshal(raw, &jobs) != nil || len(jobs) != 1 || jobs[0].Item.Status != DownloadCanceled || jobs[0].File != "" || d.saved != first+1 {
		t.Fatalf("invalid revision %d %s %v", d.saved, raw, err)
	}
}
