package core

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"douyin/internal/hg"
)

func TestHongguoCategoryProbe(t *testing.T) {
	if os.Getenv("MYDOUYIN_HG_CATEGORY") != "1" {
		t.Skip("live guest categories")
	}
	for _, q := range []struct{ channel, genre string }{{"真人剧", "short_play"}, {"漫剧", "comic_series"}} {
		for _, source := range []string{"discover", "category"} {
			t.Run(q.genre+"/"+source, func(t *testing.T) {
				c, err := hg.New(hg.Config{ProfileDir: t.TempDir(), Direct: true})
				if err != nil {
					t.Fatal(err)
				}
				defer c.CloseIdleConnections()
				ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
				defer cancel()
				seen := map[string]bool{}
				cursor := ""
				for i := 1; i <= 2; i++ {
					var page hg.Page[hg.Series]
					start := time.Now()
					if source == "discover" {
						page, err = c.Discover(ctx, q.channel, cursor)
					} else {
						page, err = c.ShortFilter(ctx, q.genre, nil, cursor)
					}
					elapsed := time.Since(start)
					before := len(seen)
					for _, s := range page.Items {
						if s.ID != "" && s.Title != "" {
							seen[s.ID] = true
						}
					}
					t.Logf("CAT_GO,%s,%s,%d,%.2f,%d,%d,%t", q.genre, source, i, elapsed.Seconds()*1000, len(page.Items), len(seen)-before, page.Cursor != "")
					if err != nil || len(seen) == before || (i == 1 && (!page.HasMore || page.Cursor == "")) || page.Cursor == cursor {
						t.Fatalf("bad response %T", err)
					}
					cursor = page.Cursor
				}
			})
		}
	}
}

// Each run uses new guest data, then reopens the same profile and cache.
func TestHongguoQueueProbe(t *testing.T) {
	if os.Getenv("MYDOUYIN_HG_QUEUE") != "1" && os.Getenv("MYDOUYIN_HG_QUEUE") != "tail" {
		t.Skip("live queue and details")
	}
	dir, cache := t.TempDir(), t.TempDir()
	start := func() *Core {
		c, err := Start(dir, cache, Config{EnabledModes: []Mode{ModeHongguo}, PreserveEnv: true, DisableWebView: true, DisablePlugins: true})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := start()
	defer func() { c.Stop() }()
	read := func(path string, dst any) float64 {
		ctx, cancel := context.WithTimeout(t.Context(), 14*time.Second)
		defer cancel()
		r := httptest.NewRequestWithContext(ctx, "GET", "/api/v1/modes/hongguo/"+path, nil)
		r.Header.Set("Authorization", "Bearer "+c.env.token)
		w := httptest.NewRecorder()
		st := time.Now()
		c.ServeEmbedded(w, r)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), dst) != nil {
			t.Fatalf("response %d", w.Code)
		}
		return time.Since(st).Seconds() * 1000
	}
	var initial, next FeedPage
	first := read("feed?channel=recommend&preview=save&cache=prefer&batch=queue", &initial)
	if len(initial.Items) < 3 || initial.NextCursor == "" || initial.PositionKey == "" {
		t.Fatal("invalid first")
	}
	more := read("feed?channel=discover&cache=prefer&cursor="+url.QueryEscape(initial.NextCursor), &next)
	if len(next.Items) == 0 {
		t.Fatal("empty next")
	}
	c.Stop()
	c = start()
	var restored FeedPage
	resume := read("feed?channel=discover&preview=read&cache=prefer", &restored)
	t.Logf("HG_QUEUE,%.2f,%d,%.2f,%d,%.2f,%d", first, len(initial.Items), more, len(next.Items), resume, len(restored.Items))
	if len(restored.Items) <= len(initial.Items) || restored.NextCursor != "" || restored.HasMore || restored.PositionKey != initial.PositionKey {
		t.Fatal("queue not restored")
	}
	for _, ch := range []string{hgChLive, hgChComic} {
		var p, warm, more FeedPage
		path := "feed?cache=prefer&channel=" + ch
		took := read(path+"&preview=save&batch=cat", &p)
		hit := read(path+"&preview=save", &warm)
		if !strings.HasPrefix(p.NextCursor, "category.") || len(warm.Items) != len(p.Items) {
			t.Fatal("category missing")
		}
		moreTime := read(path+"&cursor="+url.QueryEscape(p.NextCursor), &more)
		t.Logf("HG_CHANNEL,%s,%.2f,%d,%.2f,%.2f,%d", ch, took, len(p.Items), hit, moreTime, len(more.Items))
		if len(more.Items) == 0 || p.NextCursor == more.NextCursor {
			t.Fatal("continuation failed")
		}
	}
	index := 1
	if os.Getenv("MYDOUYIN_HG_QUEUE") == "tail" {
		index = len(restored.Items) - 1
	}
	id := restored.Items[index].ID
	path := "detail?cache=prefer&id=" + url.QueryEscape(id)
	var ok map[string]bool
	preload := read(path+"&prefetch=1&channel=recommend&positionKey="+initial.PositionKey, &ok)
	if !ok["ok"] {
		t.Fatal("preload failed")
	}
	var d1, d2 Detail
	hit := read(path, &d1)
	c.Stop()
	dir, cache = t.TempDir(), t.TempDir()
	c = start()
	cold := read(path, &d2)
	if d1.Card.ID != id || d2.Card.ID != id || len(d1.Routes) == 0 || len(d2.Routes) == 0 || len(d1.Routes[0].Episodes) == 0 || len(d1.Routes[0].Episodes) != len(d2.Routes[0].Episodes) {
		t.Fatal("detail mismatch")
	}
	t.Logf("HG_NEXT_DETAIL,%.2f,%.2f,%.2f,%d", cold, preload, hit, len(d1.Routes[0].Episodes))
}
