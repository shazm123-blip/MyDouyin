package media

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

type blockingReadCloser struct {
	ctx    context.Context
	ch     chan []byte
	closed atomic.Bool
}

func (r *blockingReadCloser) Read(p []byte) (int, error) {
	select {
	case chunk, ok := <-r.ch:
		if !ok {
			return 0, io.EOF
		}
		return copy(p, chunk), nil
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	}
}

func (r *blockingReadCloser) Close() error {
	if r.closed.CompareAndSwap(false, true) {
		close(r.ch)
	}
	return nil
}

func TestIdleBodyFiresOnStalledRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &blockingReadCloser{ctx: ctx, ch: make(chan []byte)}
	ib := newIdleBody(src, cancel, 60*time.Millisecond)
	defer ib.Close()

	done := make(chan error, 1)
	go func() {
		buf := make([]byte, 16)
		_, err := ib.Read(buf)
		done <- err
	}()

	select {
	case err := <-done:
		if !errors.Is(err, errUpstreamIdle) {
			t.Fatalf("stalled Read err = %v, want errUpstreamIdle", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("idleBody did not cancel stalled Read")
	}
	if ctx.Err() == nil {
		t.Fatal("expected cancel func to be invoked on stalled Read")
	}
}

func TestIdleBodyDoesNotExpireWhilePausedBetweenReads(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &blockingReadCloser{ctx: ctx, ch: make(chan []byte, 2)}
	src.ch <- []byte("first")
	src.ch <- []byte("second")

	ib := newIdleBody(src, cancel, 50*time.Millisecond)
	defer ib.Close()

	buf := make([]byte, 16)
	n, err := ib.Read(buf)
	if err != nil || string(buf[:n]) != "first" {
		t.Fatalf("first read = (%q, %v), want (first, nil)", string(buf[:n]), err)
	}

	// Pause longer than idle timeout between reads (simulates paused player).
	time.Sleep(140 * time.Millisecond)

	if ctx.Err() != nil {
		t.Fatalf("idleBody expired while paused between reads: %v", ctx.Err())
	}
	n, err = ib.Read(buf)
	if err != nil || string(buf[:n]) != "second" {
		t.Fatalf("second read = (%q, %v), want (second, nil)", string(buf[:n]), err)
	}
}
