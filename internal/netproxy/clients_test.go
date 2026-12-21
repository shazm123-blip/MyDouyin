package netproxy

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"slices"
	"testing"
	"time"
)

func TestProxyFunc(t *testing.T) {
	if ProxyFunc(true) != nil {
		t.Fatal("ProxyFunc(true) != nil, want nil")
	}
	if ProxyFunc(false) == nil {
		t.Fatal("ProxyFunc(false) = nil, want EnvProxyFunc")
	}
}

func TestLegacyCipherSuitesIncludesRSA(t *testing.T) {
	suites := LegacyCipherSuites()
	if !slices.Contains(suites, tls.TLS_RSA_WITH_AES_128_GCM_SHA256) {
		t.Fatal("missing TLS_RSA_WITH_AES_128_GCM_SHA256")
	}
	if !slices.Contains(suites, tls.TLS_RSA_WITH_AES_256_GCM_SHA384) {
		t.Fatal("missing TLS_RSA_WITH_AES_256_GCM_SHA384")
	}
}

func TestNewAPIMediaClientsSharedAndSeparate(t *testing.T) {
	api, media := NewAPIMediaClients(nil, ClientOptions{})
	if api.Timeout != 20*time.Second {
		t.Fatalf("api.Timeout = %v, want 20s", api.Timeout)
	}
	if media.Timeout != 0 {
		t.Fatalf("media.Timeout = %v, want 0", media.Timeout)
	}
	if api.Transport != media.Transport {
		t.Fatal("expected default options to share one Transport")
	}
	apiTr := api.Transport.(*http.Transport)
	if apiTr.ResponseHeaderTimeout != 15*time.Second || !apiTr.ForceAttemptHTTP2 {
		t.Fatalf("apiTr = header:%v h2:%v", apiTr.ResponseHeaderTimeout, apiTr.ForceAttemptHTTP2)
	}

	h2Off := false
	tlsCfg := &tls.Config{CipherSuites: LegacyCipherSuites()}
	api2, media2 := NewAPIMediaClients(ProxyFunc(false), ClientOptions{
		APITimeout:               12 * time.Second,
		MediaDialTimeout:         5 * time.Second,
		MediaForceHTTP2:          &h2Off,
		MediaMaxIdleConnsPerHost: 32,
		MediaMaxConnsPerHost:     32,
		MediaTLSClientConfig:     tlsCfg,
	})
	if api2.Timeout != 12*time.Second || media2.Timeout != 0 {
		t.Fatalf("timeouts = api:%v media:%v", api2.Timeout, media2.Timeout)
	}
	if api2.Transport == media2.Transport {
		t.Fatal("expected separate Transport when media overrides are set")
	}
	mtr := media2.Transport.(*http.Transport)
	if mtr.TLSHandshakeTimeout != 5*time.Second || mtr.ResponseHeaderTimeout != 5*time.Second {
		t.Fatalf("media timeouts = tls:%v hdr:%v, want 5s/5s", mtr.TLSHandshakeTimeout, mtr.ResponseHeaderTimeout)
	}
	if mtr.ForceAttemptHTTP2 {
		t.Fatal("expected MediaForceHTTP2=false to disable HTTP/2 on media transport")
	}
	if mtr.MaxIdleConnsPerHost != 32 || mtr.MaxConnsPerHost != 32 || mtr.TLSClientConfig != tlsCfg {
		t.Fatalf("media transport config mismatch: %+v", mtr)
	}
}

func TestNewAPIMediaTransportsPreservesCustomDialContextWithMediaTimeout(t *testing.T) {
	sentinel := errors.New("blocked by custom dial guard")
	var (
		calls        int
		gotHasDL     bool
		gotRemaining time.Duration
	)
	customDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		calls++
		dl, ok := ctx.Deadline()
		gotHasDL = ok
		if ok {
			gotRemaining = time.Until(dl)
		}
		return nil, sentinel
	}

	const mediaTimeout = 250 * time.Millisecond
	apiTr, mediaTr := NewAPIMediaTransports(nil, ClientOptions{
		DialContext:      customDial,
		MediaDialTimeout: mediaTimeout,
	})
	if apiTr == mediaTr {
		t.Fatal("expected distinct media transport when MediaDialTimeout is set")
	}

	// API transport preserves custom DialContext without adding MediaDialTimeout.
	if _, err := apiTr.DialContext(context.Background(), "tcp", "example.com:443"); !errors.Is(err, sentinel) {
		t.Fatalf("apiTr.DialContext err = %v, want sentinel", err)
	}
	if calls != 1 || gotHasDL {
		t.Fatalf("apiTr.DialContext calls=%d hasDeadline=%v, want 1/false", calls, gotHasDL)
	}

	// Media transport preserves custom DialContext AND applies MediaDialTimeout.
	if _, err := mediaTr.DialContext(context.Background(), "tcp", "example.com:443"); !errors.Is(err, sentinel) {
		t.Fatalf("mediaTr.DialContext err = %v, want sentinel", err)
	}
	if calls != 2 || !gotHasDL || gotRemaining <= 0 || gotRemaining > mediaTimeout+50*time.Millisecond {
		t.Fatalf("mediaTr.DialContext calls=%d hasDeadline=%v remaining=%v, want 2/true/(0..%v]", calls, gotHasDL, gotRemaining, mediaTimeout)
	}

	// Shorter parent deadline takes precedence over MediaDialTimeout.
	shortCtx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, err := mediaTr.DialContext(shortCtx, "tcp", "example.com:443"); !errors.Is(err, sentinel) {
		t.Fatalf("mediaTr.DialContext(short) err = %v, want sentinel", err)
	}
	if calls != 3 || !gotHasDL || gotRemaining > 80*time.Millisecond {
		t.Fatalf("mediaTr.DialContext(short) calls=%d hasDeadline=%v remaining=%v, want <=80ms", calls, gotHasDL, gotRemaining)
	}
}

func TestSleepContextAndBackoffDelay(t *testing.T) {
	if err := SleepContext(context.Background(), 0); err != nil {
		t.Fatalf("SleepContext(0) = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := SleepContext(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("SleepContext(cancelled, 0) = %v, want Canceled", err)
	}
	if err := SleepContext(ctx, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("SleepContext(cancelled, 1s) = %v, want Canceled", err)
	}
	if err := SleepContext(context.Background(), 2*time.Millisecond); err != nil {
		t.Fatalf("SleepContext(2ms) = %v", err)
	}

	if got := BackoffDelay(100*time.Millisecond, 0, time.Second); got != 100*time.Millisecond {
		t.Fatalf("attempt 0 = %v, want 100ms", got)
	}
	if got := BackoffDelay(100*time.Millisecond, 3, time.Second); got != 800*time.Millisecond {
		t.Fatalf("attempt 3 = %v, want 800ms", got)
	}
	if got := BackoffDelay(100*time.Millisecond, 10, time.Second); got != time.Second {
		t.Fatalf("attempt 10 = %v, want 1s cap", got)
	}
	if got := BackoffDelay(100*time.Millisecond, 100, time.Second); got != time.Second {
		t.Fatalf("attempt 100 = %v, want 1s cap without overflow", got)
	}
}
