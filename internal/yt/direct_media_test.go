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

func TestDirectVideoDeniedOnlyRejectsExplicitRangeFailures(t *testing.T) {
	const video = "https://v.googlevideo.com/file?clen=1000"
	for _, tc := range []struct {
		name, raw     string
		status, calls int
		want          bool
	}{
		{"midpoint denied", video, 403, 1, true},
		{"gone", video, 410, 1, true},
		{"partial", video, 206, 2, false},
		{"transient", video, 503, 1, false},
		{"redirect", video, 302, 1, false},
		{"unknown length", "https://v.googlevideo.com/file", 403, 0, false},
		{"foreign host", "https://v.googlevideo.com.example/file?clen=1000", 403, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: renewalTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				span := "bytes=500-515"
				if calls == 2 {
					span = "bytes=984-999"
				}
				if _, ok := r.Context().Deadline(); !ok || r.UserAgent() != "tv" || r.Header.Get("Range") != span {
					t.Errorf("unexpected probe %v", r.Header)
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"https://elsewhere.example"}}, Body: http.NoBody}, nil
			})}
			if got := DirectVideoDenied(t.Context(), client, tc.raw, "tv"); got != tc.want || calls != tc.calls {
				t.Fatalf("denied=%t calls=%d", got, calls)
			}
		})
	}
}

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

func TestRedirectedURLRetainsRenewalAndSuccessResetsBackoff(t *testing.T) {
	orig := Format{URL: "https://rr1.googlevideo.com/v1", Itag: 315, LastModified: 9, Codecs: "vp09.00"}
	redir := "https://rr4.googlevideo.com/v1-edge"
	renewed1 := "https://rr2.googlevideo.com/v2"
	renewed2 := "https://rr3.googlevideo.com/v3"

	w := &renewalWatcher{replacement: orig, headers: map[string]string{"User-Agent": "fresh-ua"}}
	w.replacement.URL = renewed1

	var step atomic.Int32
	base := &http.Client{Transport: renewalTransport(func(req *http.Request) (*http.Response, error) {
		u := req.URL.String()
		switch step.Load() {
		case 0:
			// First request to original URL returns 302 redirect to edge node.
			if u == orig.URL {
				h := make(http.Header)
				h.Set("Location", redir)
				return &http.Response{StatusCode: http.StatusFound, Body: http.NoBody, Header: h}, nil
			}
			// Followed redirect succeeds initially.
			return &http.Response{StatusCode: http.StatusPartialContent, Body: http.NoBody, Header: make(http.Header)}, nil
		case 1:
			// Seek request sent directly to redirected edge URL gets 403 -> must renew to renewed1.
			if u == renewed1 {
				return &http.Response{StatusCode: http.StatusPartialContent, Body: http.NoBody, Header: make(http.Header)}, nil
			}
			return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody, Header: make(http.Header)}, nil
		default:
			// Later seek gets 403 on renewed1 -> because renewed1 succeeded earlier, must NOT hit 60s lockout.
			if u == renewed2 {
				return &http.Response{StatusCode: http.StatusPartialContent, Body: http.NoBody, Header: make(http.Header)}, nil
			}
			return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody, Header: make(http.Header)}, nil
		}
	})}
	client := DirectMediaClient(base, w, "id", &orig, nil)
	tr := client.Transport.(*directTransport)

	req1, _ := http.NewRequest("GET", orig.URL, nil)
	req1.Header.Set("Range", "bytes=0-100")
	resp1, err := client.Do(req1)
	if err != nil || resp1.StatusCode != http.StatusPartialContent {
		t.Fatalf("initial redirect fetch = %v %v", resp1, err)
	}
	resp1.Body.Close()

	// Step 1: seek hits the redirected edge URL directly and gets 403 -> renews to renewed1.
	step.Store(1)
	req2, _ := http.NewRequest("GET", redir, nil)
	req2.Header.Set("Range", "bytes=500000-501000")
	resp2, err := client.Do(req2)
	if err != nil || resp2.StatusCode != http.StatusPartialContent {
		t.Fatalf("redirected URL 403 renewal failed: %v %v", resp2, err)
	}
	resp2.Body.Close()
	if time.Until(tr.nextRefresh) > 10*time.Second {
		t.Fatalf("successful renewal should use short coalesce window, got %v", time.Until(tr.nextRefresh))
	}

	// Step 2: after short coalesce window elapses, another seek 403 renews again without 60s lockout.
	tr.nextRefresh = time.Time{}
	w.replacement.URL = renewed2
	step.Store(2)
	req3, _ := http.NewRequest("GET", renewed1, nil)
	req3.Header.Set("Range", "bytes=900000-901000")
	resp3, err := client.Do(req3)
	if err != nil || resp3.StatusCode != http.StatusPartialContent {
		t.Fatalf("second seek renewal after success failed: %v %v", resp3, err)
	}
	resp3.Body.Close()
	if w.calls.Load() != 2 {
		t.Fatalf("expected 2 renewals, got %d", w.calls.Load())
	}
}
