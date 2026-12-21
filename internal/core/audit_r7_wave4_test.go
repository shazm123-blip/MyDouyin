package core

import (
	"errors"
	"slices"
	"testing"
)

// Forward to the real adapter and record exactly what the core dispatched.
type r7ModeRecorder struct {
	modeLifecycle
	calls []string
}

func (r *r7ModeRecorder) Trim() {
	r.calls = append(r.calls, "trim")
	r.modeLifecycle.Trim()
}
func (r *r7ModeRecorder) CloseIdleConnections() {
	r.calls = append(r.calls, "idle")
	r.modeLifecycle.CloseIdleConnections()
}
func (r *r7ModeRecorder) Flush() error {
	r.calls = append(r.calls, "flush")
	return r.modeLifecycle.Flush()
}
func (r *r7ModeRecorder) Close() {
	r.calls = append(r.calls, "close")
	r.modeLifecycle.Close()
}

func TestR7AllRegisteredModeLifecycles(t *testing.T) {
	c := startCore(t, Config{PreserveEnv: true})
	recorders := make(map[Mode]*r7ModeRecorder)
	for mode := range constructors {
		a, err := c.mode(mode)
		if err != nil {
			t.Fatalf("construct %s: %v", mode, err)
		}
		lifecycle, ok := a.(modeLifecycle)
		if !ok {
			t.Fatalf("registered mode %s (%T) lacks lifecycle support", mode, a)
		}
		r := &r7ModeRecorder{modeLifecycle: lifecycle}
		slot := c.lazyModeOf(mode)
		slot.mu.Lock()
		slot.a = r
		slot.mu.Unlock()
		recorders[mode] = r
	}
	if len(recorders) == 0 {
		t.Fatal("empty registry")
	}
	// This slot is neither in the UI order nor in the compiled constructors.
	cold := &lazyMode{newFn: func(*env) (adapter, error) { t.Fatal("lifecycle constructed a cold mode"); return nil, nil }}
	c.modesMu.Lock()
	c.modes["cold"] = cold
	c.modesMu.Unlock()
	c.Trim(10)
	c.Suspend()
	c.Resume()
	c.Stop()
	c.Stop()
	want := []string{"trim", "idle", "idle", "flush", "idle", "close"}
	for mode, r := range recorders {
		if !slices.Equal(r.calls, want) {
			t.Errorf("%s got %v, want %v", mode, r.calls, want)
		}
		if _, err := c.mode(mode); err == nil {
			t.Errorf("%s rebuilt after Stop", mode)
		}
	}
}

type r7VoidFlusher struct {
	base
	n int
}

func (m *r7VoidFlusher) Flush() { m.n++ }

type r7ErrorFlusher struct {
	base
	err error
}

func (m *r7ErrorFlusher) Flush() error { return m.err }

func TestR7ModeLifecycleOptionalHooks(t *testing.T) {
	failure := errors.New("flush failed")
	f := &r7ErrorFlusher{err: failure}
	if err := flushState(f); err != failure {
		t.Fatalf("flush error = %v", err)
	}
	v := &r7VoidFlusher{}
	c := startCore(t, Config{PreserveEnv: true})
	c.modesMu.Lock()
	c.modes["error"] = &lazyMode{a: f}
	c.modes["void"] = &lazyMode{a: v}
	c.modes["plain"] = &lazyMode{a: base{}}
	c.modesMu.Unlock()
	c.Suspend()
	if v.n != 1 {
		t.Fatalf("void flush count = %d", v.n)
	}
}

func TestR7LifecycleVisitExcludesReset(t *testing.T) {
	c := startCore(t, Config{PreserveEnv: true})
	a, err := c.mode(ModeBili)
	if err != nil {
		t.Fatal(err)
	}
	slot := c.lazyModeOf(ModeBili)
	var seen bool
	c.visitLoadedModes(func(current adapter) {
		if current != a {
			return
		}
		seen = true
		if c.profileMu.TryLock() {
			c.profileMu.Unlock()
			t.Fatal("reset could close a mode during a lifecycle call")
		}
		if !c.modesMu.TryLock() {
			t.Fatal("registry locked during callback")
		}
		c.modesMu.Unlock()
		if !slot.mu.TryLock() {
			t.Fatal("adapter slot locked during callback")
		}
		slot.mu.Unlock()
	})
	if !seen {
		t.Fatal("missed loaded adapter")
	}
	c.profileMu.Lock()
	c.resetModes()
	c.profileMu.Unlock()
	if slot.loaded() != nil {
		t.Fatal("reset did not release the old client")
	}
	if replacement, err := c.mode(ModeBili); err != nil || replacement == a {
		t.Fatalf("profile reset did not recreate client: %v", err)
	}
}
