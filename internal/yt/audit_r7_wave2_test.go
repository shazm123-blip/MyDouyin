package yt

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"sync/atomic"
	"testing"
)

func TestClientKeepAliveReuseAfter404AndRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/img404":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "image not found error body")
		case "/img200":
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "PNG-DATA")
		case "/redir":
			w.Header().Set("Location", "https://example.com/other")
			w.WriteHeader(http.StatusFound)
			_, _ = io.WriteString(w, "redirecting away")
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "ok")
		}
	}))
	defer srv.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	c := New(Config{BaseURL: srv.URL, HTTPClient: &http.Client{Transport: tr}})

	if _, err := c.Image(t.Context(), srv.URL+"/img404"); err == nil {
		t.Fatal("expected error for 404 image")
	}

	var reusedAfter404 atomic.Bool
	ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { reusedAfter404.Store(info.Reused) },
	})
	if b, err := c.Image(ctx, srv.URL+"/img200"); err != nil || string(b) != "PNG-DATA" {
		t.Fatalf("Image 200 = (%q, %v)", b, err)
	}
	if !reusedAfter404.Load() {
		t.Fatal("expected HTTP/1.1 keep-alive reuse after 404 image response")
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/redir", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.doSensitive(req); err == nil {
		t.Fatal("expected error on 302 from doSensitive")
	}

	var reusedAfter302 atomic.Bool
	ctx2 := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { reusedAfter302.Store(info.Reused) },
	})
	if txt, err := c.FetchText(ctx2, srv.URL+"/ok"); err != nil || txt != "ok" {
		t.Fatalf("FetchText = (%q, %v)", txt, err)
	}
	if !reusedAfter302.Load() {
		t.Fatal("expected HTTP/1.1 keep-alive reuse after doSensitive 302 redirect")
	}
}
