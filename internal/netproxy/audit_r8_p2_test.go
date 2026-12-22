package netproxy

import (
	"net/http"
	"testing"
)

func TestResolverProxyBypassesLoopbackSystemProxyNoProxyAndNil(t *testing.T) {
	t.Cleanup(func() { _ = SetRuntimeSystemProxy("") })
	if err := SetRuntimeSystemProxy("http://10.0.0.1:7890"); err != nil {
		t.Fatal(err)
	}
	var r Resolver
	if u, err := r.Proxy(nil); err != nil || u != nil {
		t.Fatalf("Proxy(nil) = (%v, %v), want (nil, nil)", u, err)
	}
	for _, raw := range []string{"http://localhost:8080/a", "http://127.0.0.1:9090/a", "http://[::1]:9090/a"} {
		req, _ := http.NewRequest(http.MethodGet, raw, nil)
		if u, err := r.Proxy(req); err != nil || u != nil {
			t.Fatalf("System Proxy(%s) = (%v, %v), want loopback bypassed", raw, u, err)
		}
	}
	t.Setenv("NO_PROXY", ".internal.example")
	req, _ := http.NewRequest(http.MethodGet, "https://api.internal.example/", nil)
	if u, err := r.Proxy(req); err != nil || u != nil {
		t.Fatalf("System Proxy(NO_PROXY host) = (%v, %v), want nil", u, err)
	}
	extReq, _ := http.NewRequest(http.MethodGet, "https://www.youtube.com/", nil)
	if u, err := r.Proxy(extReq); err != nil || u == nil || u.Host != "10.0.0.1:7890" {
		t.Fatalf("System Proxy(external) = (%v, %v), want 10.0.0.1:7890", u, err)
	}
}
