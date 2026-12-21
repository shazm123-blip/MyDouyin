package netproxy

import (
	"context"
	"crypto/tls"
	"errors"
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
