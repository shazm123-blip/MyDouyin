package app

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWatchMainThreadWritesStacksOnlyWhileItStalls(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow playback/wall-clock test in short mode")
	}
	ctx, cancel := context.WithCancel(context.Background())
	file := filepath.Join(t.TempDir(), "main-thread-stall.txt")
	var stuck atomic.Bool
	post := func(fn func()) {
		if !stuck.Load() {
			fn()
		}
	}
	done := make(chan struct{})
	go func() { watchMainThread(ctx, post, file, 100*time.Millisecond); close(done) }()
	defer func() { cancel(); <-done }()

	time.Sleep(400 * time.Millisecond)
	if _, err := os.Stat(file); err == nil {
		t.Fatal("wrote stacks while the main thread answered")
	}
	stuck.Store(true)
	deadline := time.Now().Add(2 * time.Second)
	for {
		b, err := os.ReadFile(file)
		if err == nil && strings.Contains(string(b), "has not answered") && strings.Contains(string(b), "watchMainThread") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no stacks 2 s into a stall: %v %q", err, b)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestWatchMainThreadIntervalAndPermissions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	file := filepath.Join(t.TempDir(), "main-thread-stall.txt")
	var stuck atomic.Bool
	var probes atomic.Int32
	post := func(fn func()) {
		probes.Add(1)
		if !stuck.Load() {
			fn()
		}
	}
	done := make(chan struct{})
	const after = 60 * time.Millisecond
	go func() { watchMainThread(ctx, post, file, after); close(done) }()
	defer func() { cancel(); <-done }()

	// With interval == after (60ms), 150ms allows at most ~2-3 probes (old after/5 would fire ~12).
	time.Sleep(150 * time.Millisecond)
	if got := probes.Load(); got > 4 {
		t.Fatalf("probed %d times in 150ms with after=%v, expected <= 4", got, after)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("wrote stacks while the main thread answered")
	}

	stuck.Store(true)
	deadline := time.Now().Add(time.Second)
	for {
		fi, err := os.Stat(file)
		if err == nil {
			if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
				t.Fatalf("stall file mode = %#o, want 0o600", fi.Mode().Perm())
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("stall file not written within 1s: %v", err)
		}
		time.Sleep(15 * time.Millisecond)
	}
}
