package httpbody

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"testing"
)

type trackingReadCloser struct {
	r      io.Reader
	readN  int
	closed bool
}

func (t *trackingReadCloser) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	t.readN += n
	return n, err
}

func (t *trackingReadCloser) Close() error {
	t.closed = true
	return nil
}

func TestDrainAndCloseBoundsAndNilSafety(t *testing.T) {
	// Nil response and nil body must be no-ops.
	DrainAndClose(nil)
	DrainAndClose(&http.Response{})

	// Small body is fully drained and closed.
	small := &trackingReadCloser{r: strings.NewReader("not found")}
	DrainAndClose(&http.Response{Body: small})
	if !small.closed || small.readN != len("not found") {
		t.Fatalf("small body: closed=%v readN=%d, want true/%d", small.closed, small.readN, len("not found"))
	}

	// Oversized body stops at maxDrainBytes (16 KiB) and still closes.
	big := &trackingReadCloser{r: bytes.NewReader(bytes.Repeat([]byte("a"), maxDrainBytes*3))}
	DrainAndClose(&http.Response{Body: big})
	if !big.closed {
		t.Fatal("oversized body was not closed")
	}
	if big.readN != maxDrainBytes {
		t.Fatalf("oversized body drained %d bytes, want %d", big.readN, maxDrainBytes)
	}
}

func TestDrainAndCloseEnablesHTTP11KeepAliveReuse(t *testing.T) {
	body := bytes.Repeat([]byte("error-payload-"), 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr}

	var reused atomic.Bool
	for i := range 2 {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/missing", nil)
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
				GotConn: func(info httptrace.GotConnInfo) {
					reused.Store(info.Reused)
				},
			}))
		}
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatalf("request %d failed: %v", i, err)
		}
		DrainAndClose(resp)
	}
	if !reused.Load() {
		t.Fatal("expected second HTTP/1.1 request to reuse keep-alive connection after DrainAndClose")
	}
}
