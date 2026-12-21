package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type r7ImageWriter struct {
	*httptest.ResponseRecorder
	image []byte
}

func (w *r7ImageWriter) WriteImmutable(p []byte) (int, error) {
	w.image = p
	return len(p), nil
}

func TestR7EmbeddedImageUsesImmutableBytes(t *testing.T) {
	p := []byte("image bytes")
	w := &r7ImageWriter{ResponseRecorder: httptest.NewRecorder()}
	writeImage(w, "image/jpeg", p)
	if len(w.image) != len(p) || &w.image[0] != &p[0] || w.Body.Len() != 0 {
		t.Fatal("embedded image did not use the original immutable bytes")
	}
	httpWriter := httptest.NewRecorder()
	writeImage(httpWriter, "image/jpeg", p)
	if !bytes.Equal(httpWriter.Body.Bytes(), p) || httpWriter.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatal("ordinary HTTP image changed")
	}
}

// The second account lookup is after both play attempts, just before the
// resolved session gets its disk keys and is committed.
type r7PlayAdapter struct {
	stubLiveAdapter
	account func() string
}

func (a *r7PlayAdapter) diskCacheAccount() string { return a.account() }

func r7PlayRequest(ctx context.Context, c *Core) *http.Request {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/play",
		strings.NewReader(`{"source":"bili","id":"test","maxHeight":720}`))
	req.Header.Set("Authorization", "Bearer "+c.Info().Token)
	return req
}

func TestR7CanceledPlayReleasesEveryAttemptBeforeCommit(t *testing.T) {
	for _, tc := range []struct {
		stage    string
		attempts int
		lookups  int
	}{
		{"queued", 0, 0},
		{"first", 1, 1},
		{"capped-success", 2, 1},
		{"capped-error", 2, 1},
		{"before-commit", 2, 2},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			c := startCore(t, Config{DisablePlugins: true, AndroidVideoLimits: []VideoDecodeLimit{{Codec: "avc"}}})
			// A canceled play must not even transiently displace a valid session.
			first := newScope(c.env)
			c.addSession(first, false)
			for i := 1; i < maxKeepSessions(); i++ {
				c.addSession(newScope(c.env), false)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			attempts, released, lookups := 0, 0, 0
			a := &r7PlayAdapter{account: func() string {
				lookups++
				if tc.stage == "before-commit" && lookups == 2 {
					cancel()
				}
				return "guest"
			}}
			a.playFn = func(_ context.Context, scope *PlayScope, req PlayRequest) (PlaySession, error) {
				attempts++
				scope.OnRelease(func() { released++ })
				scope.Subtitle("vtt", nil)
				if req.Quality == "" {
					if tc.stage == "first" {
						cancel()
					}
					return PlaySession{Qualities: []Quality{
						{ID: "1080P", Active: true}, {ID: "720P"},
					}}, nil
				}
				if req.Quality != "720P" {
					t.Fatalf("second quality = %q", req.Quality)
				}
				if tc.stage == "capped-error" {
					cancel()
					return PlaySession{}, errors.New("quality unavailable")
				}
				if tc.stage == "capped-success" {
					cancel()
				}
				return PlaySession{ID: req.ID}, nil
			}
			c.modes[ModeBili] = &lazyMode{a: a}
			if tc.stage == "queued" {
				cancel()
			}
			w := httptest.NewRecorder()
			c.ServeEmbedded(w, r7PlayRequest(ctx, c))
			if w.Code == http.StatusOK || attempts != tc.attempts || lookups != tc.lookups {
				t.Fatalf("HTTP %d, attempts = %d, account lookups = %d", w.Code, attempts, lookups)
			}
			if released != attempts || len(c.env.subtitles) != 0 || c.sessionScope(first.id) != first || len(c.sessions) != maxKeepSessions() {
				t.Fatalf("released %d/%d attempts, %d subtitle routes, %d sessions, original released = %v",
					released, attempts, len(c.env.subtitles), len(c.sessions), first.isReleased())
			}
		})
	}
}

type r7PlayWriter struct {
	*httptest.ResponseRecorder
	discard func()
}

func (w *r7PlayWriter) OnDiscard(f func()) { w.discard = f }

func TestR7EmbeddedDiscardClosesOnlyUndeliveredPlay(t *testing.T) {
	c := startCore(t, Config{DisablePlugins: true})
	previous := newScope(c.env)
	c.addSession(previous, false)
	released := 0
	c.modes[ModeBili] = &lazyMode{a: &stubLiveAdapter{
		playFn: func(_ context.Context, scope *PlayScope, req PlayRequest) (PlaySession, error) {
			scope.OnRelease(func() { released++ })
			return PlaySession{ID: req.ID}, nil
		},
	}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := &r7PlayWriter{ResponseRecorder: httptest.NewRecorder()}
	c.ServeEmbedded(w, r7PlayRequest(ctx, c))
	var s PlaySession
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &s) != nil || c.sessionScope(s.SessionID) == nil || w.discard == nil {
		t.Fatalf("missing play or discard callback: HTTP %d, %s", w.Code, w.Body)
	}
	cancel()
	w.discard()
	if c.sessionScope(s.SessionID) != nil || released != 1 || c.sessionScope(previous.id) != previous {
		t.Fatalf("discard left %d sessions, %d releases", len(c.sessions), released)
	}
}
