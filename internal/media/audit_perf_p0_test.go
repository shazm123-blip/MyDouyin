package media

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

type blockingFrameReader struct {
	closed <-chan struct{}
}

func (b *blockingFrameReader) next() (flvFrame, error) {
	<-b.closed
	return flvFrame{}, io.EOF
}

func (b *blockingFrameReader) tracks() (*InitTrackMeta, *InitTrackMeta) { return nil, nil }

type noopLiveCutter struct{}

func (noopLiveCutter) add(flvFrame, frameReader) (bool, error) { return false, nil }
func (noopLiveCutter) broke()                                  {}

type closeSignalBody struct {
	ch     chan struct{}
	closed atomic.Bool
}

func (b *closeSignalBody) Read([]byte) (int, error) {
	<-b.ch
	return 0, io.EOF
}

func (b *closeSignalBody) Close() error {
	if b.closed.CompareAndSwap(false, true) {
		close(b.ch)
	}
	return nil
}

func TestFLVLiveFollowStopsOnIdleTimeout(t *testing.T) {
	prev := liveIdleTimeout
	liveIdleTimeout = 60 * time.Millisecond
	t.Cleanup(func() { liveIdleTimeout = prev })

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	body := &closeSignalBody{ch: make(chan struct{})}
	p := &flvPlan{ctx: ctx, grew: make(chan struct{}), live: true}
	done := make(chan struct{})
	go func() {
		p.follow(noopLiveCutter{}, &blockingFrameReader{closed: body.ch}, nil, body, true)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("flvPlan.follow did not stop after liveIdleTimeout")
	}
	if !body.closed.Load() {
		t.Fatal("expected upstream body to be closed on idle timeout")
	}
	p.mu.Lock()
	gotErr := p.err
	complete := p.complete
	p.mu.Unlock()
	if !complete || !errors.Is(gotErr, errLiveIdle) {
		t.Fatalf("expected complete=true err=errLiveIdle, got complete=%v err=%v", complete, gotErr)
	}
}

func TestSABRLiveFollowStopsOnIdleTimeout(t *testing.T) {
	prev := liveIdleTimeout
	liveIdleTimeout = 40 * time.Millisecond
	t.Cleanup(func() { liveIdleTimeout = prev })

	p := &sabrPlan{
		video: newSABRTrackState(SABRTrack{Itag: 1}),
	}
	// Mark lastServe already older than liveIdleTimeout.
	p.lastServe.Store(time.Now().Add(-time.Second).UnixNano())

	done := make(chan struct{})
	go func() {
		p.followLive(t.Context())
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("sabrPlan.followLive did not exit when idle")
	}
}

func TestReadBoundedExactAndLimit(t *testing.T) {
	payload := bytes.Repeat([]byte("a"), 1024)

	got, err := readBounded(bytes.NewReader(payload), int64(len(payload)), 2048)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("exact readBounded failed: len=%d err=%v", len(got), err)
	}

	if _, err := readBounded(bytes.NewReader(payload), int64(len(payload)), 512); err == nil {
		t.Fatal("expected ContentLength > limit to be rejected")
	}

	if _, err := readBounded(bytes.NewReader(payload), -1, 512); err == nil {
		t.Fatal("expected unknown-length stream > limit to be rejected")
	}
}

func TestRemuxSlotBoundsConcurrencyAndHonorsCancel(t *testing.T) {
	p := &streamProxy{remuxSem: make(chan struct{}, 1)}

	release, err := p.acquireRemuxSlot(t.Context())
	if err != nil {
		t.Fatalf("first acquire failed: %v", err)
	}
	defer release()

	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel()
	if _, err := p.acquireRemuxSlot(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded while slot held, got %v", err)
	}
}

func TestMKVRemuxCancelsUpstreamWhenAllWaitersLeave(t *testing.T) {
	started := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		select {
		case canceled <- struct{}{}:
		default:
		}
	}))
	defer srv.Close()

	plan := &mkvPlan{
		life:     t.Context(),
		source:   srv.URL,
		client:   srv.Client(),
		segments: []mkvSegment{{start: 0, end: 1024}},
	}

	reqCtx, reqCancel := context.WithCancel(t.Context())
	errCh := make(chan error, 1)
	go func() {
		_, err := plan.remuxSegment(reqCtx, 0)
		errCh <- err
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream MKV fetch never started")
	}
	reqCancel()

	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from remuxSegment, got %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("expected upstream MKV fetch to cancel when sole waiter departed")
	}
}
