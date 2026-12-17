//go:build darwin && coreheadless

package main

import (
	"testing"
	"time"
)

func TestStopCancelsAndDrainsRequestsWhileTrimCanRun(t *testing.T) {
	info := startCore(t.TempDir(), t.TempDir(), "{}")
	if running == nil {
		t.Fatalf("start: %s", info)
	}
	ctx := requestContext
	// Model a handler that remains busy until after cancellation.
	requests.Add(1)
	trimmed := make(chan struct{})
	go func() { MyDouyinCoreTrim(10); close(trimmed) }()
	select {
	case <-trimmed:
	case <-time.After(5 * time.Second):
		requests.Done()
		MyDouyinCoreStop()
		t.Fatal("trim blocked by registered request")
	}
	stopped := make(chan struct{})
	go func() { MyDouyinCoreStop(); close(stopped) }()
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		requests.Done()
		t.Fatal("request context was not canceled")
	}
	select {
	case <-stopped:
		requests.Done()
		t.Fatal("stop returned with a request still using the core")
	default:
	}
	requests.Done()
	select {
	case <-stopped:
		if running != nil {
			t.Fatal("core still running")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stop did not finish after request drained")
	}
}
