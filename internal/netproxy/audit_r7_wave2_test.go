package netproxy

import (
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCloseIdleConnectionsConcurrentWithSharedInit(t *testing.T) {
	// Reset shared client state to exercise the cold-start race window between
	// CloseIdleConnections() and concurrent StreamClient()/DefaultClient() init.
	sharedClientsOnce = sync.Once{}
	streamClient.Store(nil)
	defaultClient.Store(nil)

	// Calling CloseIdleConnections before any shared client is initialized must
	// be a no-op and must not eagerly instantiate streamClient/defaultClient.
	CloseIdleConnections()
	if streamClient.Load() != nil || defaultClient.Load() != nil {
		t.Fatal("CloseIdleConnections eagerly initialized shared clients")
	}

	const workers = 16
	start := make(chan struct{})
	var wg sync.WaitGroup
	transports := make([]http.RoundTripper, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			switch idx % 4 {
			case 0:
				CloseIdleConnections()
				transports[idx] = StreamClient().Transport
			case 1:
				transports[idx] = DefaultClient().Transport
			case 2:
				transports[idx] = ClientWithTimeout(5 * time.Second).Transport
			default:
				sc := StreamClient()
				CloseIdleConnections()
				transports[idx] = sc.Transport
			}
		}(i)
	}
	close(start)
	wg.Wait()

	want := StreamClient().Transport
	if want == nil {
		t.Fatal("expected non-nil shared Transport")
	}
	for i, tr := range transports {
		if tr != want {
			t.Fatalf("worker %d observed distinct Transport %p, want %p", i, tr, want)
		}
	}
}

func TestEnvProxyFuncDynamicEnvChange(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "http://example.com/resource", nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("HTTP_PROXY", "http://127.0.0.1:18080")
	t.Setenv("http_proxy", "")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	u, err := EnvProxyFunc(req)
	if err != nil || u == nil || u.Host != "127.0.0.1:18080" {
		t.Fatalf("first EnvProxyFunc = (%v, %v), want 127.0.0.1:18080", u, err)
	}

	// Updating HTTP_PROXY at runtime must take effect immediately, including on
	// the shared StreamClient transport.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:18081")
	u, err = EnvProxyFunc(req)
	if err != nil || u == nil || u.Host != "127.0.0.1:18081" {
		t.Fatalf("updated EnvProxyFunc = (%v, %v), want 127.0.0.1:18081", u, err)
	}

	tr, ok := StreamClient().Transport.(*http.Transport)
	if !ok || tr.Proxy == nil {
		t.Fatalf("unexpected StreamClient transport: %T", StreamClient().Transport)
	}
	u, err = tr.Proxy(req)
	if err != nil || u == nil || u.Host != "127.0.0.1:18081" {
		t.Fatalf("StreamClient transport proxy = (%v, %v), want 127.0.0.1:18081", u, err)
	}

	t.Setenv("HTTP_PROXY", "")
	u, err = EnvProxyFunc(req)
	if err != nil || u != nil {
		t.Fatalf("cleared EnvProxyFunc = (%v, %v), want nil", u, err)
	}
}

type spyCloseIdleTransport struct {
	closed atomic.Int32
}

func (s *spyCloseIdleTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, nil
}

func (s *spyCloseIdleTransport) CloseIdleConnections() {
	s.closed.Add(1)
}

func TestSensitiveTransportCloseIdleConnections(t *testing.T) {
	spy := &spyCloseIdleTransport{}
	tr := SyncTransport(spy)
	closer, ok := tr.(interface{ CloseIdleConnections() })
	if !ok {
		t.Fatalf("SyncTransport (%T) does not implement CloseIdleConnections", tr)
	}
	closer.CloseIdleConnections()
	if spy.closed.Load() != 1 {
		t.Fatalf("underlying CloseIdleConnections calls = %d, want 1", spy.closed.Load())
	}
}
