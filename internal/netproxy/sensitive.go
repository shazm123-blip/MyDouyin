package netproxy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// sensitiveURL permits cleartext only for local endpoints. Never resolve an
// arbitrary DNS name here: a later dial could resolve it to another address.
func sensitiveURL(u *url.URL, allowLAN bool) bool {
	if u == nil || u.Hostname() == "" || u.User != nil {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return strings.EqualFold(u.Hostname(), "localhost") || ip.IsLoopback() ||
		allowLAN && (ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

// Check every hop, including after a local HTTP -> HTTPS upgrade. Account
// requests can contain credentials in bodies and nonstandard headers.
func SensitiveRedirect(next *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("重定向次数过多")
	}
	if !strings.EqualFold(next.URL.Host, via[0].URL.Host) || next.URL.User != nil ||
		(next.URL.Scheme != via[len(via)-1].URL.Scheme && next.URL.Scheme != "https") {
		return errors.New("拒绝敏感请求跨站或降级重定向")
	}
	return nil
}

// AccountClient leaves the shared media transport and existing redirect
// restrictions intact. Only explicitly configured sync services allow LAN HTTP.
func AccountClient(base *http.Client) *http.Client {
	if base == nil {
		return nil
	}
	client := *base
	client.Transport = sensitiveTransport{base.Transport, false}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if base.CheckRedirect != nil {
			if err := base.CheckRedirect(req, via); err != nil {
				return err
			}
		}
		return SensitiveRedirect(req, via)
	}
	return &client
}

// LANClient is for paired/local services only. Never replay pairing codes or
// serialized sync data on a redirect, even to another local port.
func LANClient(base *http.Client) *http.Client {
	client := *base
	client.Transport = SyncTransport(base.Transport)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("拒绝转发配对或同步请求") }
	return &client
}

type sensitiveTransport struct {
	http.RoundTripper
	allowLAN bool
}

// SyncTransport also supports local DNS names. A dedicated direct connection
// checks the actual peer, so a second DNS lookup or HTTP proxy cannot bypass it.
func SyncTransport(base http.RoundTripper) http.RoundTripper {
	return sensitiveTransport{base, true}
}

// CloseIdleConnections forwards idle socket reclamation to the wrapped
// RoundTripper when it supports closing idle connections.
func (a sensitiveTransport) CloseIdleConnections() {
	tr := a.RoundTripper
	if tr == nil {
		tr = http.DefaultTransport
	}
	if closer, ok := tr.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

func (a sensitiveTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr := a.RoundTripper
	if tr == nil {
		tr = http.DefaultTransport
	}
	if a.allowLAN && req.URL.Scheme == "http" && req.URL.User == nil {
		host := strings.ToLower(req.URL.Hostname())
		localName := strings.HasSuffix(host, ".lan") || strings.HasSuffix(host, ".local") || (host != "" && !strings.ContainsAny(host, ".:"))
		if base, ok := tr.(*http.Transport); ok && (localName || sensitiveURL(req.URL, true)) {
			// Use a separate pool only when the transport could proxy, or a local
			// hostname needs its peer checked. Do not mutate the shared transport.
			if localName || base.Proxy != nil {
				direct := base.Clone()
				direct.Proxy = nil
				direct.DisableKeepAlives = true
				dial := direct.DialContext
				if dial == nil {
					dial = (&net.Dialer{}).DialContext
				}
				direct.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
					conn, err := dial(ctx, network, address)
					if err != nil {
						return nil, err
					}
					peer, ok := conn.RemoteAddr().(*net.TCPAddr)
					if !ok || !(peer.IP.IsLoopback() || peer.IP.IsPrivate() || peer.IP.IsLinkLocalUnicast()) {
						conn.Close()
						return nil, errors.New("明文同步仅支持内网地址")
					}
					return conn, nil
				}
				return direct.RoundTrip(req)
			}
		}
	}
	if !sensitiveURL(req.URL, a.allowLAN) {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, errors.New("敏感请求需要 HTTPS 或受支持的本地地址")
	}
	return tr.RoundTrip(req)
}
