package companion

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestClientStreamRapidDisconnectBacksOff(t *testing.T) {
	prevStable := clientMinStableDuration
	clientMinStableDuration = 5 * time.Second
	t.Cleanup(func() { clientMinStableDuration = prevStable })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		// Immediately close after handshake to simulate auth/firewall rapid drop.
		_ = conn.Close(websocket.StatusGoingAway, "bye")
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())

	c := NewClient(filepath.Join(t.TempDir(), "companion.json"), "tv-1", "TV")
	c.mu.Lock()
	c.activeID = "peer-1"
	c.saved = []Pairing{{
		Peer:     Peer{ID: "peer-1", Name: "Mac", Host: u.Hostname(), Port: port},
		Key:      "0123456789abcdef0123456789abcdef",
		DeviceID: "tv-1",
	}}
	c.mu.Unlock()

	announced, err := c.stream(t.Context(), nil, nil)
	if !announced {
		t.Fatal("expected stream to announce online after handshake")
	}
	if err == nil {
		t.Fatal("expected non-nil error on rapid disconnect so Run backs off exponentially")
	}
}

func TestClientStreamStableDisconnectResetsBackoff(t *testing.T) {
	prevStable := clientMinStableDuration
	clientMinStableDuration = 20 * time.Millisecond
	t.Cleanup(func() { clientMinStableDuration = prevStable })

	var closed atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
		closed.Store(true)
		_ = conn.Close(websocket.StatusNormalClosure, "done")
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())

	c := NewClient(filepath.Join(t.TempDir(), "companion.json"), "tv-1", "TV")
	c.mu.Lock()
	c.activeID = "peer-1"
	c.saved = []Pairing{{
		Peer:     Peer{ID: "peer-1", Name: "Mac", Host: u.Hostname(), Port: port},
		Key:      "0123456789abcdef0123456789abcdef",
		DeviceID: "tv-1",
	}}
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	announced, err := c.stream(ctx, nil, nil)
	if !announced || !closed.Load() {
		t.Fatalf("expected stable stream lifecycle, announced=%v closed=%v", announced, closed.Load())
	}
	if err != nil {
		t.Fatalf("expected nil error after stable stream disconnect, got %v", err)
	}
}
