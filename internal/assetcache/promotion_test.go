package assetcache

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestPromotedPrefetchSharesResultAndBoundsRetries(t *testing.T) {
	for _, mode := range []string{"success", "retry", "failure", "cancel", "clear"} {
		t.Run(mode, func(t *testing.T) {
			s := New(t.TempDir(), policy())
			defer s.Close()
			started, finish := make(chan struct{}), make(chan struct{})
			done := make(chan error, 1)
			go func() {
				_, err := s.Get(Speculative(t.Context()), key(1), func(ctx context.Context) ([]byte, bool, error) {
					close(started)
					select {
					case <-finish:
					case <-ctx.Done():
						return nil, false, ctx.Err()
					}
					if mode == "success" {
						return []byte("original"), true, nil
					}
					return nil, false, context.DeadlineExceeded
				})
				done <- err
			}()
			<-started
			front, cancel := context.WithCancel(t.Context())
			defer cancel()
			var retries atomic.Int32
			results := make(chan error, 2)
			wantBody := "retry"
			if mode == "success" {
				wantBody = "original"
			}
			for range 2 {
				go func() {
					b, err := s.Get(front, key(1), func(ctx context.Context) ([]byte, bool, error) {
						retries.Add(1)
						if IsSpeculative(ctx) {
							return nil, false, errors.New("retry still speculative")
						}
						if mode == "failure" {
							return nil, false, ErrMiss
						}
						return []byte("retry"), true, nil
					})
					if err == nil && string(b) != wantBody {
						err = errors.New("wrong response")
					}
					results <- err
				}()
			}
			deadline := time.Now().Add(2 * time.Second)
			for s.Stats().Joined != 2 {
				if time.Now().After(deadline) {
					close(finish)
					t.Fatal("foreground never joined")
				}
				time.Sleep(time.Millisecond)
			}
			if mode == "clear" {
				if err := s.Clear(); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "cancel" {
				cancel()
				for range 2 {
					if err := <-results; !errors.Is(err, context.Canceled) {
						t.Fatal(err)
					}
				}
			}
			close(finish)
			warmErr := <-done
			if mode != "cancel" {
				var want error
				switch mode {
				case "clear":
					want = context.Canceled
				case "failure":
					want = ErrMiss
				}
				for range 2 {
					if err := <-results; !errors.Is(err, want) {
						t.Errorf("foreground error %v want %v", err, want)
					}
				}
				if !errors.Is(warmErr, want) {
					t.Errorf("shared error %v want %v", warmErr, want)
				}
			}
			want := int32(0)
			if mode == "retry" || mode == "failure" {
				want = 1
			}
			if retries.Load() != want {
				t.Errorf("%d retries, want %d", retries.Load(), want)
			}
			if s.Fresh(key(1)) != (mode == "success" || mode == "retry") {
				t.Error("unexpected cache contents")
			}
		})
	}
}
