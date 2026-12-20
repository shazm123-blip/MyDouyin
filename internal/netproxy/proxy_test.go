package netproxy

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestProxySystemAndResolver(t *testing.T) {
	mac := ParseScutil(`<dictionary> {
  ExceptionsList : <array> {
    0 : *.local
  }
  HTTPEnable : 1
  HTTPPort : 10808
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 10809
  HTTPSProxy : 127.0.0.1
  SOCKSEnable : 0
  SOCKSPort : 1080
  SOCKSProxy : 127.0.0.1
}`)
	for scheme, want := range map[string]string{"https": "http://127.0.0.1:10809", "http": "http://127.0.0.1:10808"} {
		if got := mac.pick(scheme); got == nil || got.String() != want {
			t.Fatalf("macOS %s proxy = %v, want %s", scheme, got, want)
		}
	}
	if got := ParseScutil("  SOCKSEnable : 1\n  SOCKSProxy : ::1\n  SOCKSPort : 1080\n").pick("https"); got == nil || got.String() != "socks5://[::1]:1080" {
		t.Fatalf("macOS SOCKS-only proxy = %v", got)
	}
	if got := ParseScutil("  HTTPEnable : 0\n  HTTPProxy : 127.0.0.1\n  HTTPPort : 8080\n").pick("http"); got != nil {
		t.Fatalf("a proxy switched off was taken: %v", got)
	}

	if got := ParseWinServer("127.0.0.1:7890").pick("https"); got == nil || got.String() != "http://127.0.0.1:7890" {
		t.Fatalf("Windows proxy for all = %v", got)
	}
	win := ParseWinServer("http=127.0.0.1:7890;https=127.0.0.1:7891;socks=127.0.0.1:7892")
	if got := win.pick("https"); got == nil || got.String() != "http://127.0.0.1:7891" {
		t.Fatalf("Windows https proxy = %v", got)
	}
	if got := ParseWinServer("socks=127.0.0.1:7892").pick("https"); got == nil || got.String() != "socks5://127.0.0.1:7892" {
		t.Fatalf("Windows SOCKS-only proxy = %v", got)
	}

	var r Resolver
	if err := r.Set("ftp://127.0.0.1:21"); err == nil {
		t.Fatal("accepted an ftp proxy")
	}
	if err := r.Set("socks5://127.0.0.1:1080"); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, "https://www.youtube.com/", nil)
	if got, _ := r.Proxy(req); got == nil || got.String() != "socks5://127.0.0.1:1080" {
		t.Fatalf("explicit proxy not taken: %v", got)
	}
}

// Android reports its system proxy at run time: it wins over what the OS
// commands read, an explicit setting wins over it, and "" clears it.
func TestRuntimeSystemProxy(t *testing.T) {
	t.Cleanup(func() { SetRuntimeSystemProxy("") })
	if err := SetRuntimeSystemProxy("ftp://x"); err == nil {
		t.Fatal("an ftp proxy was accepted")
	}
	if err := SetRuntimeSystemProxy("http://192.168.1.2:7890"); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, "https://www.youtube.com/", nil)
	var r Resolver
	if u, _ := r.Proxy(req); u == nil || u.Host != "192.168.1.2:7890" {
		t.Fatalf("runtime proxy = %v", u)
	}
	r.Set("socks5://10.0.0.1:1080")
	if u, _ := r.Proxy(req); u == nil || u.Host != "10.0.0.1:1080" {
		t.Fatalf("explicit proxy = %v", u)
	}
	SetRuntimeSystemProxy("")
	if u := System("https"); u != nil && u.Host == "192.168.1.2:7890" {
		t.Fatal("clearing left the runtime proxy")
	}
}

func TestSharedClientsHaveBoundedTransports(t *testing.T) {
	sc := StreamClient()
	dc := DefaultClient()
	cc := ClientWithTimeout(60 * time.Second)
	if sc == http.DefaultClient || dc == http.DefaultClient || cc == http.DefaultClient {
		t.Fatal("shared clients must not alias http.DefaultClient")
	}
	if sc.Timeout != 0 {
		t.Fatalf("StreamClient.Timeout = %v, want 0", sc.Timeout)
	}
	if dc.Timeout != 30*time.Second {
		t.Fatalf("DefaultClient.Timeout = %v, want 30s", dc.Timeout)
	}
	if cc.Timeout != 60*time.Second {
		t.Fatalf("ClientWithTimeout(60s).Timeout = %v, want 60s", cc.Timeout)
	}
	if sc.Transport != dc.Transport || sc.Transport != cc.Transport {
		t.Fatal("shared clients should share the same Transport")
	}
	tr, ok := sc.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Transport type = %T, want *http.Transport", sc.Transport)
	}
	if tr.TLSHandshakeTimeout <= 0 || tr.ResponseHeaderTimeout <= 0 {
		t.Fatalf("missing transport timeouts: TLS=%v Header=%v", tr.TLSHandshakeTimeout, tr.ResponseHeaderTimeout)
	}
}

func TestProxyConfigNoProxyRules(t *testing.T) {
	fn := ProxyConfig{
		HTTPProxy:  "http://10.0.0.1:8080",
		HTTPSProxy: "10.0.0.1:8443",
		NoProxy:    ".corp.local, 192.168.0.0/16, example.org:8080, 10.2.3.4",
	}.ProxyFunc()
	cases := []struct {
		raw  string
		want string
	}{
		{"https://www.youtube.com/watch", "10.0.0.1:8443"},
		{"http://api.example.com/v1", "10.0.0.1:8080"},
		{"http://localhost:8111/api", ""},
		{"http://127.0.0.1:8111/api", ""},
		{"https://a.corp.local/x", ""},
		{"https://corp.local/x", ""},
		{"http://192.168.1.50/nas", ""},
		{"http://example.org:8080/a", ""},
		{"http://example.org:9090/a", "10.0.0.1:8080"},
		{"http://10.2.3.4/a", ""},
	}
	for _, tc := range cases {
		u, err := url.Parse(tc.raw)
		if err != nil {
			t.Fatal(err)
		}
		got, err := fn(u)
		if err != nil {
			t.Fatalf("%s: unexpected err %v", tc.raw, err)
		}
		gotHost := ""
		if got != nil {
			gotHost = got.Host
		}
		if gotHost != tc.want {
			t.Fatalf("%s: got proxy %q, want %q", tc.raw, gotHost, tc.want)
		}
	}
}
