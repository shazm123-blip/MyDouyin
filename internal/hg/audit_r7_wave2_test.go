package hg

import (
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
)

type spyHGCloseIdleTransport struct {
	closed atomic.Int32
}

func (s *spyHGCloseIdleTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, nil
}

func (s *spyHGCloseIdleTransport) CloseIdleConnections() {
	s.closed.Add(1)
}

func TestRuntimeSharesAPITransportAcrossPlaybackCfgAndClosesIdle(t *testing.T) {
	c, err := New(Config{
		ProfileDir:        t.TempDir(),
		Direct:            false,
		PlaybackConfigURL: "-",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.CloseIdleConnections)

	c.mu.RLock()
	imgTr := c.imgClient.Transport
	commentTr := c.commentClient.Transport
	fallbackTr := c.fallbackClient.Transport
	pbTr := c.playbackCfg.client.Transport
	c.mu.RUnlock()

	if imgTr == nil {
		t.Fatal("expected non-nil imgClient transport")
	}
	if commentTr != imgTr || fallbackTr != imgTr || pbTr != imgTr {
		t.Fatalf("expected img/comment/fallback/playbackCfg to share one transport: img=%p comment=%p fallback=%p playbackCfg=%p",
			imgTr, commentTr, fallbackTr, pbTr)
	}

	httpTr, ok := pbTr.(*http.Transport)
	if !ok {
		t.Fatalf("shared API transport type = %T, want *http.Transport", pbTr)
	}
	if httpTr.Proxy == nil {
		t.Fatal("expected non-direct playbackCfg transport to honor hongguoProxy")
	}

	// Verify CloseIdleConnections forwards to playbackCfg.client even if swapped.
	spy := &spyHGCloseIdleTransport{}
	c.mu.Lock()
	c.playbackCfg.client = &http.Client{Transport: spy}
	c.mu.Unlock()

	c.CloseIdleConnections()
	if spy.closed.Load() != 1 {
		t.Fatalf("playbackCfg CloseIdleConnections calls = %d, want 1", spy.closed.Load())
	}
}

func TestLazyCommentAndFallbackClientsReuseSingleTransport(t *testing.T) {
	c := &Client{cfg: Config{Direct: true}}
	t.Cleanup(c.CloseIdleConnections)

	const goroutines = 12
	var wg sync.WaitGroup
	comments := make([]*http.Client, goroutines)
	fallbacks := make([]*http.Client, goroutines)
	start := make(chan struct{})
	for i := range goroutines {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			hc, _ := c.commentHTTP()
			comments[idx] = hc
			fallbacks[idx] = c.fallbackHTTP()
		}(i)
	}
	close(start)
	wg.Wait()

	wantComment := comments[0]
	wantFallback := fallbacks[0]
	if wantComment == nil || wantFallback == nil {
		t.Fatal("expected non-nil lazy clients")
	}
	for i := range goroutines {
		if comments[i] != wantComment {
			t.Fatalf("goroutine %d created distinct commentClient %p != %p", i, comments[i], wantComment)
		}
		if fallbacks[i] != wantFallback {
			t.Fatalf("goroutine %d created distinct fallbackClient %p != %p", i, fallbacks[i], wantFallback)
		}
	}
	if wantComment.Transport != wantFallback.Transport {
		t.Fatalf("expected lazy commentClient and fallbackClient to share one Transport: %p vs %p",
			wantComment.Transport, wantFallback.Transport)
	}
}
