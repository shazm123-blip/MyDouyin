package bili

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNavAccountDoesNotClobberSwitchedSession(t *testing.T) {
	gate := make(chan struct{})
	inFlight := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/x/web-interface/nav" {
			close(inFlight)
			<-gate
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":-101,"message":"not logged in","data":{"isLogin":false}}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	c := New(Config{BaseURL: srv.URL, ProfileDir: t.TempDir()})
	c.SetSession(Session{SESSDATA: "old-sess", BiliJCT: "old-jct", DedeUserID: "111"})

	done := make(chan struct{})
	go func() {
		_, _, _ = c.NavAccount(context.Background())
		close(done)
	}()

	<-inFlight
	// Switch to a brand new session while NavAccount for old-sess is in flight.
	c.SetSession(Session{SESSDATA: "new-sess", BiliJCT: "new-jct", DedeUserID: "222"})
	close(gate)
	<-done

	if !c.LoggedIn() {
		t.Fatal("stale NavAccount failure wiped newly installed session")
	}
	c.mu.RLock()
	got := c.session.SESSDATA
	c.mu.RUnlock()
	if got != "new-sess" {
		t.Fatalf("session SESSDATA = %q, want new-sess", got)
	}
}
