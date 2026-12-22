//go:build !applecore

package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"douyin/internal/tvbox"
)

func TestTVBoxLiveFeedEmptySourceDoesNotPanic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Valid HTTP 200 M3U with zero channels.
		_, _ = w.Write([]byte("#EXTM3U\n# comment only\n"))
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	st := tvbox.NewStore(dir)
	tm := &tvboxMode{
		e:     &env{settings: &settingsStore{}},
		svc:   tvbox.New(tvbox.Config{}),
		store: st,
		dir:   dir,
		lives: []tvboxLive{{ID: "l1", Name: "empty", URL: srv.URL + "/empty.m3u"}},
	}
	if _, err := tm.liveFeed(context.Background(), ""); err == nil {
		t.Fatal("expected error for empty live source, got nil")
	}
}
