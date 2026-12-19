package core

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"douyin/internal/media"
)

func TestHundredVODSwitchesRetireProxyRoutes(t *testing.T) {
	// Each clip has a distinct payload even at the same byte offset.
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(r.URL.Query().Get("clip"))
		if err != nil {
			http.Error(w, "missing clip", http.StatusBadRequest)
			return
		}
		http.ServeContent(w, r, "clip.mp4", time.Time{}, bytes.NewReader(bytes.Repeat([]byte{byte(n)}, 4096)))
	}))
	defer origin.Close()
	client := origin.Client()
	client.Timeout = 5 * time.Second
	c := &Core{}
	const switches = 100
	var scopes [switches + 1]*PlayScope
	var urls [switches + 1]string
	var releases [switches + 1]int
	checkRoute := func(i, status int) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, urls[i], nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Range", "bytes=512-527")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		got, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status || (status == 206 && !bytes.Equal(got, bytes.Repeat([]byte{byte(i)}, 16))) {
			t.Fatalf("clip %d: want status %d, got %s, payload %x, err %v", i, status, res.Status, got, err)
		}
	}

	// Delay close notifications past the retention window, as during rapid switching.
	for i := range scopes {
		scope := newScope(nil)
		defer scope.release()
		scopes[i] = scope
		scope.OnRelease(func() { releases[i]++ })
		url, err := scope.Stream(t.Context(), origin.URL+"/clip.mp4?clip="+strconv.Itoa(i), media.StreamOptions{}, true)
		if err != nil {
			t.Fatal(err)
		}
		urls[i] = url
		c.addSession(scope, false)
		if old := i - maxKeepSessions(); old >= 0 {
			if releases[old] != 1 || c.closeSession(scopes[old].id) {
				t.Fatalf("switch %d: clip %d was not retired exactly once", i, old)
			}
			checkRoute(old, http.StatusNotFound)
		}
		if i > 0 && i%25 == 0 {
			c.Trim(15)
		}
		if len(c.sessions) != min(i+1, maxKeepSessions()) || c.sessionScope(scope.id) != scope {
			t.Fatalf("switch %d: unexpected active sessions (%d)", i, len(c.sessions))
		}
		checkRoute(i, http.StatusPartialContent)
	}
	for i := len(scopes) - maxKeepSessions(); i < len(scopes); i++ {
		c.closeSession(scopes[i].id)
		checkRoute(i, http.StatusNotFound)
	}
	for i, count := range releases {
		if count != 1 {
			t.Fatalf("clip %d released %d times", i, count)
		}
	}
	if len(c.sessions) != 0 {
		t.Fatalf("%d sessions remain after exit", len(c.sessions))
	}
}
