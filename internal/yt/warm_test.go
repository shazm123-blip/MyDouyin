package yt

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/assetcache"
)

func TestWarmGuestHomeSerialTopics(t *testing.T) {
	var active, calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if active.Add(1) != 1 {
			t.Error("overlapping background topics")
		}
		defer active.Add(-1)
		var body struct {
			ID string `json:"browseId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		i := int(calls.Add(1)) - 1
		if i >= len(homeTopics) || body.ID != homeTopics[i].ID {
			t.Errorf("unexpected topic %q at %d", body.ID, i)
		}
		time.Sleep(10 * time.Millisecond)
		_, _ = w.Write([]byte(`{"videoRenderer":{"videoId":"M7lc1UVf-VE","title":"Song"}}`))
	}))
	defer srv.Close()
	c := New(Config{HTTPClient: srv.Client(), BaseURL: srv.URL, ProfileDir: t.TempDir()})
	page, err := c.Home(assetcache.Speculative(t.Context()), "")
	if err != nil || len(page.Items) != 1 || int(calls.Load()) != len(homeTopics) {
		t.Fatalf("home: %d calls, %d items, %v", calls.Load(), len(page.Items), err)
	}
}
