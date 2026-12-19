package core

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"douyin/internal/media"
)

func TestTrimKeepsPlaybackWhilePrefetchCloses(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789"), 120000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	for _, order := range []string{"trim-first", "close-first"} {
		t.Run(order, func(t *testing.T) {
			c := &Core{}
			playing, next := newScope(nil), newScope(nil)
			defer playing.release()
			defer next.release()
			url, err := playing.Stream(context.Background(), srv.URL+"/clip.mp4", media.StreamOptions{}, true)
			if err != nil {
				t.Fatal(err)
			}
			closed := 0
			next.OnRelease(func() { closed++ })
			c.addSession(playing, false)
			c.addSession(next, false)
			if order == "trim-first" {
				c.Trim(10)
			}
			c.closeSession(next.id)
			c.Trim(15)
			if closed != 1 || playing.isReleased() || len(c.sessions) != 1 || c.sessions[0] != playing {
				t.Fatalf("playing released=%v, prefetch releases=%d, remaining=%d", playing.isReleased(), closed, len(c.sessions))
			}
			req, err := http.NewRequest("GET", url, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Range", "bytes=900001-900100")
			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			got, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != 206 || !bytes.Equal(got, data[900001:900101]) {
				t.Fatalf("seek after trim: %s, %d bytes, %v", resp.Status, len(got), err)
			}
		})
	}
}
