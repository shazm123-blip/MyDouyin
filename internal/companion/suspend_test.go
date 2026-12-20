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
)

func TestClientSetSuspendedStopsReconnects(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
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

	c.SetSuspended(true)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		c.Run(ctx, nil, nil)
		close(done)
	}()

	time.Sleep(150 * time.Millisecond)
	if got := hits.Load(); got != 0 {
		cancel()
		<-done
		t.Fatalf("suspended companion dialed %d times, want 0", got)
	}

	c.SetSuspended(false)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && hits.Load() == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if hits.Load() == 0 {
		cancel()
		<-done
		t.Fatal("resumed companion did not attempt reconnect")
	}

	cancel()
	<-done
}
