package netproxy

import (
	"net/http"
	"sync/atomic"
	"testing"
)

type spyIdleRT struct {
	closed atomic.Int32
}

func (s *spyIdleRT) RoundTrip(*http.Request) (*http.Response, error) { return nil, nil }
func (s *spyIdleRT) CloseIdleConnections()                           { s.closed.Add(1) }

func TestReleaseMirrorForwardsCloseIdleConnections(t *testing.T) {
	spy := &spyIdleRT{}
	c := &http.Client{Transport: WithReleaseMirror(spy)}
	c.CloseIdleConnections()
	if spy.closed.Load() != 1 {
		t.Fatalf("WithReleaseMirror did not forward CloseIdleConnections (got %d)", spy.closed.Load())
	}
}
