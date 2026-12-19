package core

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

// One cold sample per invocation. No real profile, cookies or cached pages.
func TestHongguoColdProbe(t *testing.T) {
	if os.Getenv("MYDOUYIN_HG_COLD") != "1" {
		t.Skip("live guest recommendation")
	}
	c, err := Start(t.TempDir(), t.TempDir(), Config{EnabledModes: []Mode{ModeHongguo}, PreserveEnv: true, DisableWebView: true, DisablePlugins: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	events, unsub := c.env.events.subscribe()
	defer unsub()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	type batch struct {
		at    time.Duration
		stage string
		items []MediaCard
	}
	result := make(chan batch, 2)
	start := time.Now()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-events:
				if !ok {
					return
				}
				if ev.Type != EvHongguoPreview {
					continue
				}
				p := ev.Payload.(map[string]any)
				if p["requestId"] == "cold" {
					result <- batch{time.Since(start), p["stage"].(string), p["items"].([]MediaCard)}
					if p["stage"] == "tab" {
						return
					}
				}
			}
		}
	}()
	read := func(channel, action string) (FeedPage, int) {
		req := httptest.NewRequestWithContext(ctx, "GET", "/api/v1/modes/hongguo/feed?channel="+channel+"&preview="+action+"&batch=cold&cache=prefer", nil)
		req.Header.Set("Authorization", "Bearer "+c.env.token)
		w := httptest.NewRecorder()
		c.ServeEmbedded(w, req)
		var page FeedPage
		if w.Code == 200 && json.Unmarshal(w.Body.Bytes(), &page) != nil {
			t.Fatal("bad page")
		}
		return page, w.Code
	}
	page, status := read("discover", "save")
	full := time.Since(start)
	var first batch
	select {
	case first = <-result:
	case <-time.After(100 * time.Millisecond):
		first.stage = "none"
	}
	var official batch
	if first.stage == "tab" {
		official = first
	} else {
		select {
		case official = <-result:
		default:
		}
	}
	then := time.Now()
	snapshot, _ := read("recommend", "read")
	disk := time.Since(then)
	t.Logf("HG_COLD,%s,%.2f,%d,%.2f,%d,%d,%t,%.2f,%d", first.stage, first.at.Seconds()*1000, len(first.items), full.Seconds()*1000, len(page.Items), status, page.NextCursor != "", disk.Seconds()*1000, len(snapshot.Items))
	t.Logf("HG_TAB,%.2f,%d", official.at.Seconds()*1000, len(official.items))
	if status != 200 || len(first.items) == 0 || len(page.Items) == 0 || len(snapshot.Items) != len(page.Items) || first.at >= full {
		t.Fatal("missing preview, page or snapshot")
	}
	seen := map[string]bool{}
	for _, card := range page.Items {
		if card.ID == "" || seen[card.ID] {
			t.Fatal("invalid or duplicate card")
		}
		seen[card.ID] = true
	}
	for i, card := range first.items {
		if i >= len(page.Items) || card.ID != page.Items[i].ID {
			t.Fatal("preview moved")
		}
	}
	if len(official.items) > 0 {
		if official.at >= full || official.at < first.at || len(official.items) > len(page.Items) {
			t.Fatal("bad tab timing or size")
		}
		for i, v := range official.items {
			if v.ID != page.Items[i].ID {
				t.Fatal("tab prefix changed")
			}
		}
	}
	if first.at >= time.Second {
		t.Error("first batch exceeded 1s")
	}
}

// Simulate a user opening 推荐 two seconds into an allowed 刷剧 preload.
// Keep time since the initial outbound request separate from remaining wait.
func TestHongguoPreloadProbe(t *testing.T) {
	if os.Getenv("MYDOUYIN_HG_COLD") != "1" {
		t.Skip("live guest recommendation")
	}
	c, err := Start(t.TempDir(), t.TempDir(), Config{EnabledModes: []Mode{ModeHongguo}, PreserveEnv: true, DisableWebView: true, DisablePlugins: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	ctx, cancel := context.WithTimeout(t.Context(), 14*time.Second)
	defer cancel()
	events, unsub := c.env.events.subscribe()
	defer unsub()
	start := time.Now()
	load := func(query string) FeedPage {
		r := httptest.NewRequestWithContext(ctx, "GET", "/api/v1/modes/hongguo/feed?preview=save&cache=prefer&"+query, nil)
		r.Header.Set("Authorization", "Bearer "+c.env.token)
		w := httptest.NewRecorder()
		c.ServeEmbedded(w, r)
		var p FeedPage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil {
			t.Errorf("status %d", w.Code)
		}
		return p
	}
	pending := make(chan FeedPage, 1)
	go func() { pending <- load("channel=recommend&batch=pre&prefetch=1") }()
	var first time.Duration
	var stage string
	var cards []MediaCard
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
waiting:
	for {
		select {
		case ev := <-events:
			if ev.Type == EvHongguoPreview {
				p := ev.Payload.(map[string]any)
				if p["requestId"] == "pre" && len(cards) == 0 {
					first = time.Since(start)
					stage = p["stage"].(string)
					cards = p["items"].([]MediaCard)
				}
			}
		case <-timer.C:
			break waiting
		}
	}
	entered := time.Now()
	visible := load("channel=discover&batch=user")
	elapsed := time.Since(entered)
	original := <-pending
	then := time.Now()
	again := load("channel=discover")
	warm := time.Since(then)
	stats := c.env.catalog.metrics()
	t.Logf("HG_PRELOAD,%s,%.2f,%d,%.2f,%.2f,%d,%.2f,%d,%d", stage, first.Seconds()*1000, len(cards), entered.Sub(start).Seconds()*1000, elapsed.Seconds()*1000, len(visible.Items), warm.Seconds()*1000, stats.Joined, stats.Hits)
	if len(cards) == 0 || first >= time.Second || len(visible.Items) < len(cards) || len(original.Items) != len(visible.Items) || len(again.Items) != len(visible.Items) || visible.NextCursor != original.NextCursor || again.NextCursor != original.NextCursor || stats.Misses != 1 {
		t.Fatal("preload mismatch")
	}
	for i, card := range cards {
		if visible.Items[i].ID != card.ID {
			t.Error("moved preview")
		}
	}
}
