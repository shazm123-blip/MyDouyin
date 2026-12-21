package rr

import (
	"net/http"
	"testing"
)

func TestClientDynamicEnvProxy(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:18301")
	t.Setenv("http_proxy", "")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	c := New(Config{Direct: false})
	tr, ok := c.http.Transport.(*http.Transport)
	if !ok || tr.Proxy == nil {
		t.Fatalf("unexpected transport: %T", c.http.Transport)
	}
	req, err := http.NewRequest(http.MethodGet, "http://api.example.com/m-station/app/category", nil)
	if err != nil {
		t.Fatal(err)
	}
	if u, err := tr.Proxy(req); err != nil || u == nil || u.Host != "127.0.0.1:18301" {
		t.Fatalf("initial proxy = (%v, %v), want 127.0.0.1:18301", u, err)
	}

	t.Setenv("HTTP_PROXY", "http://127.0.0.1:18302")
	if u, err := tr.Proxy(req); err != nil || u == nil || u.Host != "127.0.0.1:18302" {
		t.Fatalf("updated proxy = (%v, %v), want 127.0.0.1:18302", u, err)
	}
}
