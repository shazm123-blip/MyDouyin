package core

import (
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestCoreSuspendAndResumeRecoversClosedAPIListener(t *testing.T) {
	c := startCore(t, Config{})
	info1 := c.Info()
	if info1.APIBaseURL == "" || info1.MediaBaseURL == "" {
		t.Fatalf("initial Info missing URLs: %+v", info1)
	}

	// Simulate iOS backgrounding followed by OS listener reclamation.
	c.Suspend()
	c.mu.Lock()
	ln := c.apiLn
	c.mu.Unlock()
	if ln == nil {
		t.Fatal("expected Core.apiLn to be tracked")
	}
	_ = ln.Close()

	if probeCoreAPIHealth(info1.APIBaseURL, info1.Token, 250*time.Millisecond) {
		t.Fatalf("expected health probe to fail after closing apiLn on %s", info1.APIBaseURL)
	}

	// Occupy the previous API port so Resume exercises fallback to a fresh port.
	u, err := url.Parse(info1.APIBaseURL)
	if err != nil {
		t.Fatal(err)
	}
	blocker, err := net.Listen("tcp", u.Host)
	if err != nil {
		t.Fatalf("occupy previous api port %s: %v", u.Host, err)
	}
	defer blocker.Close()

	info2 := c.Resume()
	if info2.APIBaseURL == "" || info2.APIBaseURL == info1.APIBaseURL {
		t.Fatalf("Resume did not rebind onto a new port: before=%q after=%q", info1.APIBaseURL, info2.APIBaseURL)
	}
	if !probeCoreAPIHealth(info2.APIBaseURL, info2.Token, time.Second) {
		t.Fatalf("recovered API endpoint %s failed /api/v1/health", info2.APIBaseURL)
	}

	var health map[string]any
	if st := call(t, c, http.MethodGet, "/api/v1/health", nil, &health); st != http.StatusOK || health["ok"] != true {
		t.Fatalf("GET /api/v1/health after Resume: status=%d body=%+v", st, health)
	}
}
