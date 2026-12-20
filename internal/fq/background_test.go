package fq

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestLimiterBackgroundDoesNotReserveAhead(t *testing.T) {
	l := NewHostLimiter(2, 1)
	now := time.Unix(1800000000, 0)
	l.now = func() time.Time { return now }
	const host = "catalog.example"
	if d := l.reserve(host, false); d != 0 {
		t.Fatal(d)
	}
	for range 2 {
		if d := l.reserve(host, false); d != 500*time.Millisecond {
			t.Fatalf("background reserved capacity: %v", d)
		}
	}
	if d := l.reserve(host, true); d != 500*time.Millisecond {
		t.Fatalf("reader delayed by background work: %v", d)
	}
	if d := l.reserve(host, false); d != time.Second {
		t.Fatalf("reservation not respected: %v", d)
	}
	now = now.Add(time.Second)
	if d := l.reserve(host, false); d != 0 {
		t.Fatal(d)
	}
}

func TestLimiterBackgroundPromotionAndCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewHostLimiter(0.1, 1)
		const host = "catalog.example"
		if err := l.Wait(t.Context(), host); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		promote := make(chan struct{})
		done := make(chan error, 1)
		go func() { done <- l.Wait(WithBackground(ctx, promote), host) }()
		synctest.Wait()
		if l.buckets[host].tokens != 0 {
			t.Fatal("bulk queue consumed a future token")
		}
		close(promote)
		synctest.Wait()
		if l.buckets[host].tokens != -1 {
			t.Fatal("promotion did not wake the limiter")
		}
		cancel()
		if !errors.Is(<-done, context.Canceled) || l.buckets[host].tokens != 0 {
			t.Fatal("cancel did not release reservation")
		}
	})
}

func TestLimiterForegroundWaitWithTwoQueuedBooks(t *testing.T) {
	for _, background := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			l := NewHostLimiter(DefaultQPS, DefaultBurst)
			const host = "catalog.example"
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			for range DefaultBurst {
				if err := l.Wait(ctx, host); err != nil {
					t.Fatal(err)
				}
			}
			if background {
				ctx = WithBackground(ctx, make(chan struct{}))
			}
			for range 2 {
				go func() { _ = l.Wait(ctx, host) }()
			}
			synctest.Wait()
			start := time.Now()
			if err := l.Wait(t.Context(), host); err != nil {
				t.Fatal(err)
			}
			elapsed := time.Since(start)
			want := 2 * time.Second
			if background {
				want = time.Second * 2 / 3
			}
			if elapsed != want {
				t.Fatalf("foreground waited %v, want %v", elapsed, want)
			}
			t.Logf("bulk_priority=%v wait=%v", background, elapsed)
		})
	}
}
