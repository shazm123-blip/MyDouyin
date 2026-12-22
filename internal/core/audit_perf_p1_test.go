package core

import (
	"context"
	"net/http"
	"testing"
	"time"
)

type slowReportAdapter struct {
	base
	started  chan struct{}
	canceled chan struct{}
}

func (a *slowReportAdapter) Report(ctx context.Context, _ ProgressReport) error {
	select {
	case a.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	select {
	case a.canceled <- struct{}{}:
	default:
	}
	return ctx.Err()
}

func TestProgressReportDoesNotHoldProfileMuAndCancelsOnStop(t *testing.T) {
	c, err := Start(t.TempDir(), t.TempDir(), Config{PreserveEnv: true})
	if err != nil {
		t.Fatal(err)
	}
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			c.Stop()
		}
	})

	a := &slowReportAdapter{
		started:  make(chan struct{}, 1),
		canceled: make(chan struct{}, 1),
	}
	c.modesMu.Lock()
	c.modes[ModeBili] = &lazyMode{a: a}
	c.modesMu.Unlock()

	code := call(t, c, http.MethodPost, "/api/v1/play/progress", ProgressReport{
		Source:      ModeBili,
		ID:          "BV1test",
		PositionSec: 42,
		DurationSec: 300,
	}, nil)
	if code != http.StatusOK {
		t.Fatalf("POST /api/v1/play/progress status = %d, want 200", code)
	}

	select {
	case <-a.started:
	case <-time.After(2 * time.Second):
		t.Fatal("background Report did not start")
	}

	// Multiple rapid updates for the same item coalesce into the single bounded worker
	// without spawning unbounded goroutines.
	for _, pos := range []int{45, 50, 55} {
		code = call(t, c, http.MethodPost, "/api/v1/play/progress", ProgressReport{
			Source:      ModeBili,
			ID:          "BV1test",
			PositionSec: pos,
			DurationSec: 300,
		}, nil)
		if code != http.StatusOK {
			t.Fatalf("coalesced POST /api/v1/play/progress status = %d, want 200", code)
		}
	}

	// Core.Stop() must cancel the in-flight Report via c.stopCtx instead of hanging for 15s.
	stopDone := make(chan struct{})
	go func() {
		c.Stop()
		stopped = true
		close(stopDone)
	}()

	select {
	case <-a.canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("Core.Stop() did not cancel in-flight Report context")
	}
	select {
	case <-stopDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Core.Stop() blocked on slow progress Report")
	}
}
