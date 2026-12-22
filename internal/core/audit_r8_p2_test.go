package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
)

func TestBridgeReplacementFailsInFlightOldConnectionWaiters(t *testing.T) {
	b := &bridge{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		b.serve(r.Context(), conn)
	}))
	t.Cleanup(srv.Close)

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c1, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial c1: %v", err)
	}
	defer c1.CloseNow()

	deadline := time.Now().Add(2 * time.Second)
	for !b.Connected() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !b.Connected() {
		t.Fatal("bridge did not connect")
	}

	callErr := make(chan error, 1)
	go func() {
		_, err := b.Call(ctx, "test.hang", nil)
		callErr <- err
	}()

	// Wait until pending map records the in-flight request on c1.
	for time.Now().Before(deadline) {
		b.mu.Lock()
		n := len(b.pending)
		b.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Open replacement connection c2; old pending Call on c1 must fail immediately.
	c2, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial c2: %v", err)
	}
	defer c2.CloseNow()

	select {
	case err := <-callErr:
		if err == nil {
			t.Fatal("expected replaced bridge call to fail, got nil")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight bridge Call hung after connection replacement")
	}
}

func TestTruncatePreservesValidUTF8ForWSCloseReason(t *testing.T) {
	msg := strings.Repeat("弹幕连接异常", 30)
	trimmed := truncate(msg, 120)
	if len(trimmed) > 120 || !utf8.ValidString(trimmed) {
		t.Fatalf("trimmed len=%d valid=%v", len(trimmed), utf8.ValidString(trimmed))
	}
	trimmedOdd := truncate(msg, 121)
	if len(trimmedOdd) > 121 || !utf8.ValidString(trimmedOdd) {
		t.Fatalf("trimmedOdd len=%d valid=%v", len(trimmedOdd), utf8.ValidString(trimmedOdd))
	}
}
