package xm

import (
	"net/http"
	"testing"
)

func TestClientDynamicEnvProxy(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:18401")
	t.Setenv("http_proxy", "")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	c := New(Config{Direct: false})
	tr, ok := c.http.Transport.(*http.Transport)
	if !ok || tr.Proxy == nil {
		t.Fatalf("unexpected transport: %T", c.http.Transport)
	}
	req, err := http.NewRequest(http.MethodGet, "http://mobile.ximalaya.com/mobile/v1/album", nil)
	if err != nil {
		t.Fatal(err)
	}
	if u, err := tr.Proxy(req); err != nil || u == nil || u.Host != "127.0.0.1:18401" {
		t.Fatalf("initial proxy = (%v, %v), want 127.0.0.1:18401", u, err)
	}

	t.Setenv("HTTP_PROXY", "http://127.0.0.1:18402")
	if u, err := tr.Proxy(req); err != nil || u == nil || u.Host != "127.0.0.1:18402" {
		t.Fatalf("updated proxy = (%v, %v), want 127.0.0.1:18402", u, err)
	}
}
