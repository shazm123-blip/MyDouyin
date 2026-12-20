package hg

import (
	"context"
	"net/http"
	"time"
)

type discoverWaitKey struct{}

// A single SDK Discover runs the tab and first change sequentially. Bound
// only the first wait for headers per step, leaving the SDK's own one retry
// and backoff in charge. Never interrupt a body that is already streaming.
type discoverWait struct {
	tab, change bool
	limit       time.Duration
}

func (w *discoverWait) headers(path string, remaining time.Duration) time.Duration {
	if w == nil {
		return 0
	}
	var tried *bool
	var reserve time.Duration
	switch path {
	case mallTabPath:
		tried, reserve = &w.tab, 5*time.Second
	case mallChangePath:
		tried, reserve = &w.change, 2700*time.Millisecond
	default:
		return 0
	}
	if *tried {
		return 0
	}
	*tried = true
	// Keep at least three seconds for a normal response on a slow link.
	if remaining < min(w.limit, 3*time.Second)+reserve {
		return 0
	}
	return min(w.limit, remaining-reserve)
}

func (t *rawHTTPTransport) send(req *http.Request) (*http.Response, context.CancelFunc, error) {
	ctx := req.Context()
	w, _ := ctx.Value(discoverWaitKey{}).(*discoverWait)
	deadline, ok := ctx.Deadline()
	if ok && req.Method == http.MethodGet {
		if delay := w.headers(req.URL.Path, time.Until(deadline)); delay > 0 {
			attempt, cancel := context.WithCancelCause(ctx)
			timer := time.AfterFunc(delay, func() { cancel(context.DeadlineExceeded) })
			resp, err := t.client.Do(req.WithContext(attempt))
			timer.Stop()
			return resp, func() { cancel(nil) }, err
		}
	}
	resp, err := t.client.Do(req)
	return resp, func() {}, err
}
