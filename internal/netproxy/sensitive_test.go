package netproxy

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAccountBoundary(t *testing.T) {
	for _, where := range []string{"http://service.invalid", "http://127.0.0.1", "https://other.invalid", "https://user@service.invalid"} {
		calls := 0
		base := &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return &http.Response{Request: r, StatusCode: 307, Header: http.Header{"Location": {where}}, Body: http.NoBody}, nil
			}
			return &http.Response{Request: r, StatusCode: 200, Body: http.NoBody}, nil
		})}
		if _, err := AccountClient(base).Post("https://service.invalid", "text/plain", strings.NewReader("dummy")); err == nil || calls != 1 {
			t.Errorf("redirect to %s accepted", where)
		}
		if _, err := AccountClient(base).Get("http://service.invalid"); err == nil || calls != 1 {
			t.Error("accepted plaintext")
		}
		if _, err := base.Get("http://service.invalid"); err != nil || calls != 2 {
			t.Error("mutated shared media transport")
		}
	}
}

// A local-looking name is not sufficient. Check the connected peer before writing.
type publicPeer struct{ net.Conn }

func (publicPeer) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("203.0.113.1"), Port: 80}
}

func TestLANNameMustReachLANPeer(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	tr := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return publicPeer{a}, nil }}
	got := make(chan int, 1)
	go func() { n, _ := b.Read(make([]byte, 128)); got <- n; b.Close() }()
	_, err := LANClient(&http.Client{Transport: tr, Timeout: time.Second}).Post("http://desk.lan/pair", "text/plain", strings.NewReader("dummy"))
	a.Close()
	if n := <-got; err == nil || n > 0 {
		t.Errorf("wrote %d bytes to a public peer", n)
	}
}
