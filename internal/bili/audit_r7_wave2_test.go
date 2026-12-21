package bili

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"sync/atomic"
	"testing"
)

func TestSponsorClientKeepAliveOn404AndTrim(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n == 1 {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "Not Found - no segments for this hash prefix")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[]`)
	}))
	defer srv.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	var reused atomic.Int32
	hc := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
				GotConn: func(info httptrace.GotConnInfo) {
					if info.Reused {
						reused.Add(1)
					}
				},
			}))
			return tr.RoundTrip(req)
		}),
	}

	sc := &SponsorClient{HTTP: hc}
	const bvid = "BV1bY4y1v7Mb"
	if segs, err := sc.Segments(context.Background(), srv.URL, bvid); err != nil || len(segs) != 0 {
		t.Fatalf("first Segments (404) = (%v, %v)", segs, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits after first call = %d, want 1", hits.Load())
	}

	// Second call hits cache without network.
	if _, err := sc.Segments(context.Background(), srv.URL, bvid); err != nil {
		t.Fatalf("cached Segments failed: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected cache hit, got %d requests", hits.Load())
	}

	// Trim clears cached prefix buckets so the next call re-fetches over the
	// same keep-alive connection preserved after the 404 body drain.
	sc.Trim()
	if _, err := sc.Segments(context.Background(), srv.URL, bvid); err != nil {
		t.Fatalf("post-Trim Segments failed: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits after Trim = %d, want 2", hits.Load())
	}
	if reused.Load() < 1 {
		t.Fatal("expected HTTP/1.1 keep-alive connection reuse after 404 response")
	}
}

func TestClientTrimKeepAliveShortLinkAndDynamicEnvProxy(t *testing.T) {
	// 1. Dynamic env proxy on non-direct client.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:18123")
	t.Setenv("http_proxy", "")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	c := New(Config{Direct: false})
	tr, ok := c.http.Transport.(*http.Transport)
	if !ok || tr.Proxy == nil {
		t.Fatalf("unexpected transport: %T", c.http.Transport)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://api.bilibili.com/x/web-interface/nav", nil)
	if u, err := tr.Proxy(req); err != nil || u == nil || u.Host != "127.0.0.1:18123" {
		t.Fatalf("initial proxy = (%v, %v), want 127.0.0.1:18123", u, err)
	}
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:18124")
	if u, err := tr.Proxy(req); err != nil || u == nil || u.Host != "127.0.0.1:18124" {
		t.Fatalf("updated proxy = (%v, %v), want 127.0.0.1:18124", u, err)
	}

	// 2. Client.Trim clears pgcConds while preserving session/device fields.
	c.mu.Lock()
	c.pgcConds = map[int][]PGCFilterGroup{1: {{Key: "area", Label: "地区"}}}
	c.buvid3 = "keep-buvid3"
	c.mu.Unlock()

	c.Trim()

	c.mu.RLock()
	condsLen := len(c.pgcConds)
	b3 := c.buvid3
	c.mu.RUnlock()
	if condsLen != 0 {
		t.Fatalf("pgcConds not cleared by Trim: len=%d", condsLen)
	}
	if b3 != "keep-buvid3" {
		t.Fatalf("buvid3 unexpectedly modified: %q", b3)
	}

	// 3. ResolveShortLink drains 302 body so keep-alive is reused on next request.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "https://www.bilibili.com/video/BV1xx411c7mD")
		w.WriteHeader(http.StatusFound)
		_, _ = io.WriteString(w, "<html><body>Redirecting to bilibili...</body></html>")
	}))
	defer srv.Close()

	directTr := &http.Transport{}
	defer directTr.CloseIdleConnections()
	rc := New(Config{HTTPClient: &http.Client{Transport: directTr}})

	var reused atomic.Bool
	for i := range 2 {
		ctx := t.Context()
		if i == 1 {
			ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
				GotConn: func(info httptrace.GotConnInfo) {
					reused.Store(info.Reused)
				},
			})
		}
		got, err := rc.ResolveShortLink(ctx, srv.URL+"/abc")
		if err != nil || got != "https://www.bilibili.com/video/BV1xx411c7mD" {
			t.Fatalf("ResolveShortLink #%d = (%q, %v)", i, got, err)
		}
	}
	if !reused.Load() {
		t.Fatal("ResolveShortLink did not reuse keep-alive connection across 302 redirect")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
