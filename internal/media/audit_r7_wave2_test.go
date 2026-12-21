package media

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

type r7Transport func(*http.Request) (*http.Response, error)

func (f r7Transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type r7CountReader struct{ read int }

func (r *r7CountReader) Read(p []byte) (int, error) { r.read += len(p); return len(p), nil }

func r7Seek(t *testing.T, total, pos, chunk int64, rt r7Transport) (*httptest.ResponseRecorder, *vodRouteCache) {
	t.Helper()
	cache := newVODCachePool(4096, 4096, 256).newRoute(total)
	route := &proxyRoute{ctx: t.Context(), source: "https://example.org/video", client: &http.Client{Transport: rt}, headTotal: total, headData: []byte("a"), headRanges: true, vodCache: cache, rangeChunk: chunk}
	req := httptest.NewRequest("GET", "/test.mp4", nil)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", pos, pos+5))
	w := httptest.NewRecorder()
	if !new(streamProxy).serveCachedHead(w, req, route) {
		t.Fatal("VOD cache bypassed")
	}
	return w, cache
}

func TestR7ProgressiveRangeValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		cr     string
		pos    int64
	}{
		{"wrong start", 206, "bytes 1-6/3000000", 10},
		{"wrong total", 206, "bytes 10-15/4000000", 10},
		{"ignored deep seek", 200, "", 1<<20 + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := new(r7CountReader)
			w, c := r7Seek(t, 3000000, tc.pos, 0, func(r *http.Request) (*http.Response, error) {
				h := http.Header{}
				if tc.cr != "" {
					h.Set("Content-Range", tc.cr)
				}
				return &http.Response{StatusCode: tc.status, Header: h, ContentLength: -1, Body: io.NopCloser(body)}, nil
			})
			if w.Code != 502 || c.usedBytes() != 0 || body.read != 0 {
				t.Fatalf("status %d cached %d read %d", w.Code, c.usedBytes(), body.read)
			}
		})
	}
	const data = "0123456789abcdef"
	var calls int
	w, c := r7Seek(t, 16, 10, 0, func(r *http.Request) (*http.Response, error) {
		pos := 10 + calls*2
		if got := r.Header.Get("Range"); got != fmt.Sprintf("bytes=%d-15", pos) {
			t.Fatalf("range %s", got)
		}
		calls++
		return &http.Response{StatusCode: 206, Header: http.Header{"Content-Range": {fmt.Sprintf("bytes %d-%d/16", pos, pos+1)}}, ContentLength: 2, Body: io.NopCloser(bytes.NewBufferString(data[pos : pos+2]))}, nil
	})
	if w.Code != 206 || w.Body.String() != "abcdef" || calls != 3 || string(c.readPrefix(10, make([]byte, 6))) != "abcdef" {
		t.Fatalf("status %d body %q calls %d", w.Code, w.Body.String(), calls)
	}
}

func TestR7HoleRetryBudget(t *testing.T) {
	var calls atomic.Int32
	w, _ := r7Seek(t, 16, 10, 6, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
	})
	if n := calls.Load(); n < 3 || n > 4 || w.Code != 502 {
		t.Fatalf("calls %d, code %d", n, w.Code)
	}
}

func TestR7VODPressureDropsBuffers(t *testing.T) {
	p := newVODCachePool(4096, 4096, 256)
	c := p.newRoute(4096)
	c.put(0, make([]byte, 2048))
	p.clearAll()
	if p.usedBytes() != 0 || len(c.chunks) != 0 || p.bufPool.Get() != nil {
		t.Fatal("cleared chunk retained")
	}
}

func TestR7SABROversizedDelivery(t *testing.T) {
	ts := newSABRTrackState(SABRTrack{})
	ts.numSegs, ts.segLimit = 2, 8
	ts.putSeg(1, []byte("cached"))
	p := &sabrPlan{life: t.Context(), video: ts, progress: make(chan struct{})}
	p.fetchMu.Lock()
	defer p.unlockFetch()
	results := make(chan string, 2)
	for range 2 {
		go func() {
			b, err := p.getSegment(t.Context(), ts, 2)
			if err != nil {
				t.Error(err)
			}
			results <- string(b)
		}()
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		ts.mu.Lock()
		d := ts.waiting[2]
		ready := d != nil && d.readers == 2
		ts.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("missing waiters")
		}
		runtime.Gosched()
	}
	before := sabrDeliveryBytes.Load()
	ts.putSeg(2, []byte("oversized"))
	if sabrDeliveryBytes.Load() <= before {
		t.Fatal("delivery not charged")
	}
	p.progMu.Lock()
	p.notifyLocked()
	p.progMu.Unlock()
	for range 2 {
		select {
		case got := <-results:
			if got != "oversized" {
				t.Fatal(got)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("delivery stalled")
		}
	}
	if got, ok := ts.getSeg(1); !ok || string(got) != "cached" || ts.segBytes != 6 || sabrDeliveryBytes.Load() != before {
		t.Fatal("old segment evicted or delivery leaked")
	}
	if _, ok := ts.getSeg(2); ok {
		t.Fatal("oversized segment cached")
	}
}

func TestR7SABRDeliveryLimitAcrossTracks(t *testing.T) {
	first, second := newSABRTrackState(SABRTrack{}), newSABRTrackState(SABRTrack{})
	first.segLimit, second.segLimit = sabrSegCacheBytesMob, sabrSegCacheBytesMob
	second.live = true
	before := sabrDeliveryBytes.Load()
	data := make([]byte, sabrDeliveryLimit/2+1)
	first.waitSegment(1)
	second.waitSegment(2)
	first.putSeg(1, data)
	second.putSeg(2, data)
	b1, e1 := first.segmentResult(1)
	b2, e2 := second.segmentResult(2)
	first.releaseSegment(1)
	second.releaseSegment(2)
	if len(b1) != len(data) || e1 != nil || b2 != nil || e2 == nil || sabrDeliveryBytes.Load() != before {
		t.Fatalf("first %d %v second %d %v", len(b1), e1, len(b2), e2)
	}
	first.putSeg(3, data)
	if first.segBytes != 0 || sabrDeliveryBytes.Load() != before {
		t.Fatal("oversized unrequested segment retained")
	}
}

func TestR7VODProgressRenewsBudget(t *testing.T) {
	calls := 0
	w, _ := r7Seek(t, 16, 10, 6, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls%2 == 1 {
			return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
		}
		pos := 8 + calls
		return &http.Response{StatusCode: 206, Header: http.Header{"Content-Range": {fmt.Sprintf("bytes %d-%d/16", pos, pos+1)}}, ContentLength: 2, Body: io.NopCloser(bytes.NewBufferString("ab"))}, nil
	})
	if w.Code != 206 || calls != 6 || w.Body.String() != "ababab" {
		t.Fatalf("status %d calls %d body %q", w.Code, calls, w.Body.String())
	}
}

func TestR7VODIgnoredRangeAtLimit(t *testing.T) {
	body := new(r7CountReader)
	const size = 2 << 20
	w, c := r7Seek(t, size, vodCacheMaxReadSpan, 0, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, ContentLength: size, Body: io.NopCloser(body)}, nil
	})
	if w.Code != 206 || w.Body.Len() != 6 || body.read != int(vodCacheMaxReadSpan)+6 || c.usedBytes() == 0 {
		t.Fatalf("status %d body %d read %d", w.Code, w.Body.Len(), body.read)
	}
}
