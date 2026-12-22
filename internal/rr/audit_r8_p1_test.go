package rr

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProfileFailureDoesNotWipeConcurrentlyReplacedToken(t *testing.T) {
	gate := make(chan struct{})
	inFlight := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(inFlight)
		<-gate
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":1024,"msg":"token expired"}`))
	}))
	t.Cleanup(srv.Close)

	c := New(Config{ProfileDir: t.TempDir()})
	c.apiBase = srv.URL
	c.fallbackBase = srv.URL
	c.mu.Lock()
	c.token = "expired-tok"
	c.mu.Unlock()

	done := make(chan struct{})
	go func() {
		_, _, _ = c.Profile(context.Background())
		close(done)
	}()

	<-inFlight
	// Simulate concurrent fresh login replacing token while old Profile() is in flight.
	c.mu.Lock()
	c.token = "fresh-tok"
	c.mu.Unlock()
	close(gate)
	<-done

	if !c.LoggedIn() {
		t.Fatal("stale Profile expiry wiped newly saved token")
	}
	c.mu.RLock()
	got := c.token
	c.mu.RUnlock()
	if got != "fresh-tok" {
		t.Fatalf("token = %q, want fresh-tok", got)
	}
}
