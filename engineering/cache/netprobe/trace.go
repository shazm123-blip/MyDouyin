// Package netprobe measures individual guest requests for opt-in live tests.
// No query strings, credentials, bodies, device identifiers or local addresses.
package netprobe

import (
	"crypto/tls"
	"net/http"
	"net/http/httptrace"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Transport struct {
	Base http.RoundTripper
	Mode string
	Logf func(string, ...any)
}

var timing = regexp.MustCompile(`(inner|origin|edge);\s*dur=([0-9.]+)`)

func (tr Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	start := time.Now()
	var mu sync.Mutex
	var dnsAt, tcpAt, tlsAt time.Time
	var dns, tcp, handshake, write, first time.Duration
	var remote string
	var reused bool
	trace := &httptrace.ClientTrace{
		DNSStart:     func(httptrace.DNSStartInfo) { mu.Lock(); defer mu.Unlock(); dnsAt = time.Now() },
		DNSDone:      func(httptrace.DNSDoneInfo) { mu.Lock(); defer mu.Unlock(); dns = time.Since(dnsAt) },
		ConnectStart: func(string, string) { mu.Lock(); defer mu.Unlock(); tcpAt = time.Now() },
		ConnectDone: func(_, _ string, err error) {
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				tcp = time.Since(tcpAt)
			}
		},
		TLSHandshakeStart: func() { mu.Lock(); defer mu.Unlock(); tlsAt = time.Now() },
		TLSHandshakeDone:  func(tls.ConnectionState, error) { mu.Lock(); defer mu.Unlock(); handshake = time.Since(tlsAt) },
		GotConn: func(i httptrace.GotConnInfo) {
			mu.Lock()
			defer mu.Unlock()
			remote = i.Conn.RemoteAddr().String()
			reused = i.Reused
		},
		WroteRequest:         func(httptrace.WroteRequestInfo) { mu.Lock(); defer mu.Unlock(); write = time.Since(start) },
		GotFirstResponseByte: func() { mu.Lock(); defer mu.Unlock(); first = time.Since(start) },
	}
	resp, err := tr.Base.RoundTrip(r.WithContext(httptrace.WithClientTrace(r.Context(), trace)))
	values := map[string]string{"origin": "-", "inner": "-", "edge": "-"}
	code := 0
	if resp != nil {
		code = resp.StatusCode
		for _, m := range timing.FindAllStringSubmatch(strings.Join(resp.Header.Values("Server-Timing"), ","), -1) {
			values[m[1]] = m[2]
		}
	}
	mu.Lock()
	defer mu.Unlock()
	ms := func(d time.Duration) float64 { return d.Seconds() * 1000 }
	tr.Logf("ROUTE,%s,%s,%s,%s,%t,%.2f,%.2f,%.2f,%.2f,%.2f,%s,%s,%s,%d", tr.Mode, r.URL.Hostname(), r.URL.Path, remote, reused, ms(dns), ms(tcp), ms(handshake), ms(write), ms(first), values["origin"], values["inner"], values["edge"], code)
	return resp, err
}
