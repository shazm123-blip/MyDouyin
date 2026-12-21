package netproxy

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"time"
)

// ClientOptions configures NewAPIMediaTransports and NewAPIMediaClients.
// Zero fields fall back to standard adapter defaults (10s dial, 30s keep-alive,
// 15s response headers, 20s API total timeout, no total timeout for media).
type ClientOptions struct {
	DialTimeout           time.Duration
	KeepAlive             time.Duration
	ResponseHeaderTimeout time.Duration
	APITimeout            time.Duration
	DialContext           func(ctx context.Context, network, addr string) (net.Conn, error)

	// MediaDialTimeout, when positive, clones a dedicated media transport whose
	// dial, TLS handshake, and response-header timeouts all equal MediaDialTimeout.
	MediaDialTimeout         time.Duration
	SeparateMediaTransport   bool
	MediaForceHTTP2          *bool
	MediaMaxIdleConnsPerHost int
	MediaMaxConnsPerHost     int
	MediaTLSClientConfig     *tls.Config
}

// ProxyFunc returns nil when direct is true, or EnvProxyFunc otherwise.
func ProxyFunc(direct bool) func(*http.Request) (*url.URL, error) {
	if direct {
		return nil
	}
	return EnvProxyFunc
}

// LegacyCipherSuites returns Go's default TLS cipher suites extended with
// TLS 1.2 RSA-GCM suites still negotiated by legacy Chinese media CDN edges.
func LegacyCipherSuites() []uint16 {
	base := tls.CipherSuites()
	out := make([]uint16, 0, len(base)+2)
	for _, cs := range base {
		out = append(out, cs.ID)
	}
	out = append(out,
		tls.TLS_RSA_WITH_AES_128_GCM_SHA256,
		tls.TLS_RSA_WITH_AES_256_GCM_SHA384,
	)
	return out
}

// NewAPIMediaTransports constructs an API *http.Transport and a media
// *http.Transport sharing the same proxy policy. When no media-specific
// overrides are requested, apiTr and mediaTr point to the same Transport so
// keep-alive sockets are pooled together.
func NewAPIMediaTransports(proxyFn func(*http.Request) (*url.URL, error), opts ClientOptions) (apiTr, mediaTr *http.Transport) {
	dialTimeout := opts.DialTimeout
	if dialTimeout <= 0 {
		dialTimeout = 10 * time.Second
	}
	keepAlive := opts.KeepAlive
	if keepAlive <= 0 {
		keepAlive = 30 * time.Second
	}
	headerTimeout := opts.ResponseHeaderTimeout
	if headerTimeout <= 0 {
		headerTimeout = 15 * time.Second
	}

	apiTr = NewTransport(proxyFn)
	if opts.DialContext != nil {
		apiTr.DialContext = opts.DialContext
	} else {
		apiTr.DialContext = (&net.Dialer{
			Timeout:   dialTimeout,
			KeepAlive: keepAlive,
		}).DialContext
	}
	apiTr.ResponseHeaderTimeout = headerTimeout

	needSeparate := opts.SeparateMediaTransport ||
		opts.MediaDialTimeout > 0 ||
		opts.MediaForceHTTP2 != nil ||
		opts.MediaMaxIdleConnsPerHost > 0 ||
		opts.MediaMaxConnsPerHost > 0 ||
		opts.MediaTLSClientConfig != nil
	if !needSeparate {
		return apiTr, apiTr
	}

	mediaTr = apiTr.Clone()
	if opts.MediaDialTimeout > 0 {
		if opts.DialContext != nil {
			baseDial := opts.DialContext
			timeout := opts.MediaDialTimeout
			mediaTr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				dctx, cancel := context.WithTimeout(ctx, timeout)
				defer cancel()
				return baseDial(dctx, network, addr)
			}
		} else {
			mediaTr.DialContext = (&net.Dialer{
				Timeout:   opts.MediaDialTimeout,
				KeepAlive: keepAlive,
			}).DialContext
		}
		mediaTr.TLSHandshakeTimeout = opts.MediaDialTimeout
		mediaTr.ResponseHeaderTimeout = opts.MediaDialTimeout
	}
	if opts.MediaForceHTTP2 != nil {
		mediaTr.ForceAttemptHTTP2 = *opts.MediaForceHTTP2
	}
	if opts.MediaMaxIdleConnsPerHost > 0 {
		mediaTr.MaxIdleConnsPerHost = opts.MediaMaxIdleConnsPerHost
	}
	if opts.MediaMaxConnsPerHost > 0 {
		mediaTr.MaxConnsPerHost = opts.MediaMaxConnsPerHost
	}
	if opts.MediaTLSClientConfig != nil {
		mediaTr.TLSClientConfig = opts.MediaTLSClientConfig
	}
	return apiTr, mediaTr
}

// NewAPIMediaClients constructs a bounded-timeout API *http.Client and a
// no-total-timeout media streaming *http.Client backed by NewAPIMediaTransports.
func NewAPIMediaClients(proxyFn func(*http.Request) (*url.URL, error), opts ClientOptions) (apiClient, mediaClient *http.Client) {
	apiTr, mediaTr := NewAPIMediaTransports(proxyFn, opts)
	apiTimeout := opts.APITimeout
	if apiTimeout <= 0 {
		apiTimeout = 20 * time.Second
	}
	return &http.Client{
		Transport: apiTr,
		Timeout:   apiTimeout,
	}, &http.Client{
		Transport: mediaTr,
	}
}

// SleepContext waits for d or returns ctx.Err() if ctx is cancelled first.
// A non-positive d returns ctx.Err() immediately without allocating a timer.
func SleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// BackoffDelay computes exponential backoff base * 2^attempt capped at capDelay.
func BackoffDelay(base time.Duration, attempt int, capDelay time.Duration) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	if base <= 0 || capDelay <= 0 {
		return capDelay
	}
	if attempt >= 62 {
		return capDelay
	}
	d := base << attempt
	if d > capDelay || d <= 0 {
		return capDelay
	}
	return d
}
