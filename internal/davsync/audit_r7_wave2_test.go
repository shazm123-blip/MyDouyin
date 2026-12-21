package davsync_test

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"sync/atomic"
	"testing"

	"douyin/internal/davsync"
)

func TestWebDAVKeepAliveReuseAcrossControlAnd404Responses(t *testing.T) {
	var newConns atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "PROPFIND":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"></d:multistatus>`))
		case http.MethodPut:
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("created-ok-body-padding"))
		case http.MethodDelete:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("deleted-ok-body-padding"))
		case http.MethodGet:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("missing-backup-error-body"))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	srv.Config.ConnState = func(_ net.Conn, st http.ConnState) {
		if st == http.StateNew {
			newConns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	d := davsync.Client{
		Config: davsync.Config{URL: srv.URL + "/dav/", User: "u", Password: "p"},
		HTTP:   &http.Client{Transport: tr},
	}

	var reusedCount atomic.Int32
	ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			if info.Reused {
				reusedCount.Add(1)
			}
		},
	})

	if err := d.Check(ctx); err != nil {
		t.Fatalf("Check: %v", err)
	}
	missingURL, err := url.Parse(srv.URL + "/dav/missing.json")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		_, ok, err := d.GetOptional(ctx, missingURL, 1<<20)
		if err != nil || ok {
			t.Fatalf("GetOptional 404 = (%v, %v), want (false, nil)", ok, err)
		}
	}

	// Check performs PROPFIND + PUT + DELETE (3 requests), followed by 2 GET 404s.
	// With DrainAndClose, all 5 requests share 1 TCP connection (4 reuses).
	if got := newConns.Load(); got != 1 {
		t.Fatalf("server accepted %d TCP connections, want 1 (Keep-Alive broken)", got)
	}
	if got := reusedCount.Load(); got < 4 {
		t.Fatalf("reused connections = %d, want >= 4", got)
	}
}
