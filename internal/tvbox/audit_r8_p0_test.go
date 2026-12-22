package tvbox

import (
	"context"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestRelayURLRejectsPathTraversalAndBadPort(t *testing.T) {
	m := &companion{externalURL: "http://192.168.1.50:9978"}
	for _, raw := range []string{
		"http://127.0.0.1:9978/../../spider/reset",
		"http://127.0.0.1:9978/%2e%2e/%2e%2e/spider/reset",
		"http://127.0.0.1:9978/a/..\\b",
		"http://127.0.0.1:99999/ok",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		if got := m.relayURL(u); got != nil {
			t.Fatalf("relayURL(%q) = %q, want nil", raw, got)
		}
	}

	okURL, _ := url.Parse("http://127.0.0.1:9978/proxy?do=test")
	got := m.relayURL(okURL)
	if got == nil || got.String() != "http://192.168.1.50:9978/_loopback/9978/proxy?do=test" {
		t.Fatalf("valid relayURL = %v", got)
	}
}

func TestVerifyAllowingExpiryRejectsEmptyHost(t *testing.T) {
	if err := verifyAllowingExpiry([]*x509.Certificate{{}}, "", nil); err == nil {
		t.Fatal("expected verifyAllowingExpiry to reject empty host")
	}
}

func TestSendNoDowngradeBlocksCrossHostPostRedirect(t *testing.T) {
	var targetHits int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(target.Close)

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(origin.Close)

	c := New(Config{})
	_, _, err := c.sendNoDowngrade(
		context.Background(),
		http.MethodPost,
		origin.URL+"/api/auth/login",
		[]byte(`{"username":"u","password":"p"}`),
		"application/json",
		nil,
		DefaultUserAgent,
		1<<20,
	)
	if err == nil {
		t.Fatal("expected cross-host 307 POST redirect to be refused")
	}
	if targetHits != 0 {
		t.Fatalf("target received %d redirected POST requests", targetHits)
	}
}
