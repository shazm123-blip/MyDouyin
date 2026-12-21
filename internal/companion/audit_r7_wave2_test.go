package companion

import (
	"context"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"testing"

	"douyin/internal/netproxy"
)

type spyCloseIdleRT struct {
	closed atomic.Int32
}

func (s *spyCloseIdleRT) RoundTrip(*http.Request) (*http.Response, error) { return nil, nil }
func (s *spyCloseIdleRT) CloseIdleConnections()                           { s.closed.Add(1) }

func TestClientCloseIdleConnectionsPropagates(t *testing.T) {
	// 1. Unit check: companionTransport forwards CloseIdleConnections to both
	// paired and pairing (SyncTransport-wrapped) transports.
	pairedSpy := &spyCloseIdleRT{}
	pairingSpy := &spyCloseIdleRT{}
	tr := companionTransport{
		pairing: netproxy.SyncTransport(pairingSpy),
		paired:  pairedSpy,
	}
	c := &Client{http: &http.Client{Transport: tr}}
	c.CloseIdleConnections()
	if pairedSpy.closed.Load() != 1 || pairingSpy.closed.Load() != 1 {
		t.Fatalf("CloseIdleConnections counts = paired:%d pairing:%d, want 1/1",
			pairedSpy.closed.Load(), pairingSpy.closed.Load())
	}

	// Nil safety.
	var nilClient *Client
	nilClient.CloseIdleConnections()

	// 2. Real HTTP pool check: after Ping populates an idle socket,
	// CloseIdleConnections drops it so the next Ping dials a fresh connection.
	_, realClient := startPair(t, Handlers{})
	if _, err := realClient.Ping(context.Background()); err != nil {
		t.Fatalf("first Ping: %v", err)
	}

	var reusedBefore atomic.Bool
	ctx1 := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { reusedBefore.Store(info.Reused) },
	})
	if _, err := realClient.Ping(ctx1); err != nil {
		t.Fatalf("second Ping: %v", err)
	}
	if !reusedBefore.Load() {
		t.Fatal("expected second Ping to reuse idle connection before CloseIdleConnections")
	}

	realClient.CloseIdleConnections()

	var reusedAfter atomic.Bool
	ctx2 := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { reusedAfter.Store(info.Reused) },
	})
	if _, err := realClient.Ping(ctx2); err != nil {
		t.Fatalf("third Ping: %v", err)
	}
	if reusedAfter.Load() {
		t.Fatal("expected CloseIdleConnections to drop idle sockets so next Ping opens a new connection")
	}
}
