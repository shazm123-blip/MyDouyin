package hg

import (
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestHistoryStoreRecordProgressAsyncThrottlesWithinCooldown(t *testing.T) {
	prev := historySaveCooldown
	historySaveCooldown = 5 * time.Second
	t.Cleanup(func() { historySaveCooldown = prev })

	path := filepath.Join(t.TempDir(), "hongguo-history.json")
	store, err := NewHistoryStore(path)
	if err != nil {
		t.Fatal(err)
	}

	firstDone := make(chan struct{}, 1)
	var writes atomic.Int32
	store.writeFn = func(p string, data []byte) error {
		n := writes.Add(1)
		err := atomicWriteFile(p, data)
		if n == 1 {
			select {
			case firstDone <- struct{}{}:
			default:
			}
		}
		return err
	}

	series := Series{ID: "ser-throttle", Title: "防抖落盘"}
	ep := Episode{ID: "ep-1", Index: 1}
	if err := store.RecordProgressAsync(series, ep, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-firstDone:
	case <-time.After(2 * time.Second):
		t.Fatal("initial async flush did not run")
	}

	// Wait briefly for flushLoop to record lastFlushAt and exit.
	time.Sleep(30 * time.Millisecond)

	// Repeated progress updates inside the cooldown window must not hammer disk immediately.
	for _, pos := range []time.Duration{10 * time.Second, 15 * time.Second, 20 * time.Second} {
		if err := store.RecordProgressAsync(series, ep, pos); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if got := writes.Load(); got != 1 {
		t.Fatalf("writes during cooldown = %d, want 1", got)
	}

	// Explicit Flush immediately coalesces and writes the latest progress.
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := writes.Load(); got != 2 {
		t.Fatalf("writes after Flush = %d, want 2", got)
	}
	reloaded, err := NewHistoryStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if entry, ok := reloaded.Get(series.ID); !ok || entry.Position != 20*time.Second {
		t.Fatalf("reloaded position = %v (ok=%v), want 20s", entry.Position, ok)
	}
}
