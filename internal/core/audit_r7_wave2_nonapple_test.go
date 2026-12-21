//go:build !applecore

package core

import (
	"net/http"
	"testing"

	"douyin/internal/tvbox"
)

func TestDongpianDirectClientEnablesHTTP2(t *testing.T) {
	hc := dongpianDirectClient()
	tr, ok := hc.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("dongpianDirectClient transport = %T, want *http.Transport", hc.Transport)
	}
	if tr.TLSClientConfig == nil {
		t.Fatal("expected custom TLSClientConfig on dongpianDirectClient")
	}
	if !tr.ForceAttemptHTTP2 {
		t.Fatal("expected ForceAttemptHTTP2=true on dongpianDirectClient with custom TLSClientConfig")
	}
}

func TestTVBoxModeTrimForwardsToClient(t *testing.T) {
	svc := tvbox.New(tvbox.Config{})
	t.Cleanup(func() { _ = svc.Close() })
	m := &tvboxMode{
		svc:      svc,
		homes:    map[string]tvboxHome{"k": {}},
		details:  map[string]tvboxDetail{"k": {}},
		liveData: map[string]tvboxLiveData{"k": {}},
		disc:     map[string]tvboxDisc{"k": {}},
	}

	// Smoke-verify Trim clears mode caches and invokes svc.Trim without panic/race.
	m.Trim()

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.homes) != 0 || len(m.details) != 0 || len(m.liveData) != 0 || len(m.disc) != 0 {
		t.Fatalf("tvboxMode.Trim left caches populated: homes=%d details=%d live=%d disc=%d",
			len(m.homes), len(m.details), len(m.liveData), len(m.disc))
	}
}
