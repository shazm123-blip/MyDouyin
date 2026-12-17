package yt

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type renewalWatcher struct {
	calls       atomic.Int32
	replacement Format
	extra       []Format
	headers     map[string]string
}

func (w *renewalWatcher) WatchDirect(_ context.Context, id string) (*WatchSession, map[string]string, error) {
	w.calls.Add(1)
	return &WatchSession{VideoID: id, Formats: append([]Format{w.replacement}, w.extra...)}, w.headers, nil
}

type renewalTransport func(*http.Request) (*http.Response, error)

func (f renewalTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSignedRangeRenewal(t *testing.T) {
	original := Format{Itag: 137, LastModified: 45, URL: "https://a.googlevideo.com/old", IndexRange: "0-123"}
	const freshURL = "https://b.googlevideo.com/new"
	for _, tc := range []struct {
		name   string
		change func(*Format)
		want   int
	}{
		{"renew", func(f *Format) {}, 206},
		{"changed file", func(f *Format) { f.LastModified++ }, 403},
		{"changed index", func(f *Format) { f.IndexRange = "0-987" }, 403},
		{"changed track", func(f *Format) { f.AudioTrackID = "other" }, 403},
		{"untrusted host", func(f *Format) { f.URL = "https://other.example/new" }, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &renewalWatcher{replacement: original, headers: map[string]string{"User-Agent": "updated", "Cookie": "never-forward"}}
			w.replacement.URL = freshURL
			tc.change(&w.replacement)
			base := &http.Client{Transport: renewalTransport(func(req *http.Request) (*http.Response, error) {
				if req.Header.Get("Range") != "bytes=1000-1999" {
					t.Error("range lost")
				}
				code := 403
				switch req.URL.String() {
				case freshURL:
					if req.UserAgent() != "updated" || req.Header.Get("Cookie") != "" {
						t.Error("incorrect refreshed headers")
					}
					code = 206
				case original.URL:
				default:
					t.Error("unexpected target")
				}
				return &http.Response{StatusCode: code, Body: http.NoBody, Header: make(http.Header)}, nil
			})}
			client := DirectMediaClient(base, w, "id", &original, nil)
			var wg sync.WaitGroup
			for i := 0; i < 10; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					req, _ := http.NewRequest("GET", original.URL, nil)
					req.Header.Set("Range", "bytes=1000-1999")
					resp, e := client.Do(req)
					if e != nil {
						t.Error(e)
						return
					}
					resp.Body.Close()
					if resp.StatusCode != tc.want || req.URL.String() != original.URL || req.UserAgent() != "" {
						t.Errorf("status %d, original URL changed %v", resp.StatusCode, req.URL.String() != original.URL)
					}
				}()
			}
			wg.Wait()
			if n := w.calls.Load(); n != 1 {
				t.Fatalf("%d refreshes", n)
			}
		})
	}
}

func TestRangeRenewalBackoff(t *testing.T) {
	f := Format{URL: "https://a.googlevideo.com/v1", Itag: 140, LastModified: 2}
	w := &renewalWatcher{replacement: f}
	w.replacement.URL = "https://a.googlevideo.com/v2"
	tr := DirectMediaClient(http.DefaultClient, w, "id", nil, &f).Transport.(*directTransport)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if tr.renew(ctx, f.URL, f.URL) != "" || w.calls.Load() != 0 {
		t.Fatal("canceled request refreshed")
	}
	ctx = context.Background()
	if tr.renew(ctx, f.URL, f.URL) != w.replacement.URL {
		t.Fatal("initial renewal failed")
	}
	tr.nextRefresh = time.Time{}
	w.replacement.URL = "https://a.googlevideo.com/v3"
	if tr.renew(ctx, f.URL, "https://a.googlevideo.com/v2") != w.replacement.URL || time.Until(tr.nextRefresh) < 50*time.Second {
		t.Fatal("repeated denial should back off")
	}
	if tr.renew(ctx, f.URL, w.replacement.URL) != "" || w.calls.Load() != 2 {
		t.Fatal("unbounded refresh")
	}
}

func TestRangeRenewalPreservesWorkingAudio(t *testing.T) {
	v := Format{URL: "https://a.googlevideo.com/v1", Itag: 137, LastModified: 2}
	a := Format{URL: "https://a.googlevideo.com/a1", Itag: 140, LastModified: 3}
	w := &renewalWatcher{replacement: v, extra: []Format{a}}
	w.replacement.URL = "https://b.googlevideo.com/v2"
	w.extra[0].URL = "https://b.googlevideo.com/a2"
	tr := DirectMediaClient(http.DefaultClient, w, "id", &v, &a).Transport.(*directTransport)
	if tr.renew(context.Background(), v.URL, v.URL) != w.replacement.URL || tr.tracks[a.URL].URL != a.URL {
		t.Fatal("video renewal changed working audio")
	}
	if tr.renew(context.Background(), a.URL, a.URL) != w.extra[0].URL || w.calls.Load() != 1 {
		t.Fatal("audio should use the same metadata response")
	}
}
