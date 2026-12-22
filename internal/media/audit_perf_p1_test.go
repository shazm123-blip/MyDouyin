package media

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

type countingIdleTransport struct {
	closed atomic.Int32
}

func (t *countingIdleTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, nil }
func (t *countingIdleTransport) CloseIdleConnections()                           { t.closed.Add(1) }

func TestMediaRoundTrippersForwardCloseIdleConnections(t *testing.T) {
	base1 := &countingIdleTransport{}
	c1 := &http.Client{Transport: &vodCacheTransport{base: base1}}
	c1.CloseIdleConnections()
	if base1.closed.Load() != 1 {
		t.Fatalf("vodCacheTransport did not forward CloseIdleConnections (got %d)", base1.closed.Load())
	}

	base2 := &countingIdleTransport{}
	c2 := &http.Client{Transport: &progressTransport{base: base2}}
	c2.CloseIdleConnections()
	if base2.closed.Load() != 1 {
		t.Fatalf("progressTransport did not forward CloseIdleConnections (got %d)", base2.closed.Load())
	}
}

func TestRangeFetchRejectsUnbounded200OKSkip(t *testing.T) {
	var bytesServed atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		buf := make([]byte, 32<<10)
		for range 512 { // 16 MiB total if drained
			n, err := w.Write(buf)
			bytesServed.Add(int64(n))
			if err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	farOffset := vodCacheMaxReadSpan + 64<<10
	if _, err := fetchMKVRange(t.Context(), srv.Client(), srv.URL, nil, nil, farOffset, farOffset+1024); err == nil {
		t.Fatal("fetchMKVRange must reject 200 OK when start exceeds vodCacheMaxReadSpan")
	}

	cp := &cencPlan{source: srv.URL, client: srv.Client()}
	if _, _, err := cp.fetchRange(t.Context(), farOffset, farOffset+1024); err == nil {
		t.Fatal("cenc fetchRange must reject 200 OK when start exceeds vodCacheMaxReadSpan")
	}

	if got := bytesServed.Load(); got >= 4<<20 {
		t.Fatalf("expected early abort without draining 16 MiB body, served %d bytes", got)
	}
}
