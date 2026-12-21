package core

import (
	"context"
	"errors"
	"testing"

	"douyin/internal/media"
)

func TestPlayScopeRejectsReleasedScope(t *testing.T) {
	s := newScope(&env{})
	s.release()

	if _, err := s.Stream(context.Background(), "https://example.com/audio.mp4", media.StreamOptions{}, true); !errors.Is(err, errScopeReleased) {
		t.Fatalf("Stream on released scope = %v, want errScopeReleased", err)
	}
	if _, err := s.CachedStream(context.Background(), "k", "https://example.com/audio.mp4", media.StreamOptions{}, true); !errors.Is(err, errScopeReleased) {
		t.Fatalf("CachedStream on released scope = %v, want errScopeReleased", err)
	}
}
