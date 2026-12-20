package core

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"
)

// Use a temporary guest profile and report only counts and timings.
func TestCatalogLiveProbe(t *testing.T) {
	if os.Getenv("MYDOUYIN_CATALOG_PROBE") != "1" {
		t.Skip("opt-in public catalog probe")
	}
	type sample struct {
		mode    Mode
		channel string
		filter  url.Values
		detail  string
		id      string
		anchor  string
	}
	cases := []sample{
		{mode: ModeHongguo, channel: "recommend"}, {mode: ModeHongguo, channel: "rank"},
		{mode: ModeFanqie, channel: "discover"}, {mode: ModeFanqie, channel: "category", filter: url.Values{"gender": {"-1"}}},
		{mode: ModeFanqie, channel: "category", id: "books"}, {mode: ModeFanqie, channel: "charts"},
		{mode: ModeBili, channel: "home"}, {mode: ModeYouTube, channel: "home"}, {mode: ModeXimalaya, channel: "home"},
		{mode: ModeRenren, channel: "home"}, {mode: ModeDongpian, channel: "home"}, {mode: ModeTVBox, channel: "discover"},
	}
	data, cache := t.TempDir(), t.TempDir()
	modes := slices.Clone(AppleProfileModes)
	for _, m := range TVProfileModes {
		if !slices.Contains(modes, m) {
			modes = append(modes, m)
		}
	}
	start := func() *Core {
		c, err := Start(data, cache, Config{EnabledModes: modes, PreserveEnv: true, DisableWebView: true, DisablePlugins: true})
		if err != nil {
			t.Fatal("guest start failed")
		}
		return c
	}
	c := start()
	defer func() {
		if c != nil {
			c.Stop()
		}
	}()
	read := func(path string, out any) (time.Duration, int) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		r := httptest.NewRequestWithContext(ctx, "GET", "/api/v1/modes/"+path, nil)
		r.Header.Set("Authorization", "Bearer "+c.env.token)
		w := httptest.NewRecorder()
		then := time.Now()
		c.ServeEmbedded(w, r)
		code := w.Code
		if code == 200 && json.Unmarshal(w.Body.Bytes(), out) != nil {
			code = -1
		}
		return time.Since(then), code
	}
	var category string
	for _, phase := range []string{"first", "restart"} {
		for i := range cases {
			tc := &cases[i]
			if tc.id == "books" {
				if category == "" {
					t.Log("fanqie books unavailable")
					continue
				}
				tc.filter = url.Values{"category": {category}, "gender": {"-1"}, "sort": {"0"}, "words": {"-1"}, "status": {"-1"}}
			}
			base := string(tc.mode) + "/"
			feed := base + "feed?channel=" + tc.channel + "&filter=" + url.QueryEscape(tc.filter.Encode()) + "&cache=prefer&preview="
			count := func(p FeedPage) int {
				n := len(p.Items)
				for _, s := range p.Shelves {
					n += len(s.Items)
				}
				return n
			}
			if phase == "first" {
				var page FeedPage
				path := feed + "save"
				var next func() time.Duration
				if tc.mode == ModeTVBox {
					path += "&batch=probe"
					frames, unsub := c.env.events.subscribe()
					startAt := time.Now()
					elapsed := make(chan time.Duration, 1)
					stop := make(chan struct{})
					go func() {
						for {
							select {
							case ev := <-frames:
								if ev.Type == EvTVBoxPreview {
									elapsed <- time.Since(startAt)
									return
								}
							case <-stop:
								return
							}
						}
					}()
					next = func() time.Duration {
						defer close(stop)
						defer unsub()
						select {
						case d := <-elapsed:
							return d
						default:
							return 0
						}
					}
				}
				cold, code := read(path, &page)
				if next != nil {
					t.Logf("tvbox first public shelf=%s", next())
				}
				if code != 200 {
					t.Logf("%s%s failed HTTP %d elapsed=%s", base, tc.channel, code, cold)
					continue
				}
				if tc.mode == ModeFanqie && tc.channel == "category" && tc.id == "" {
					for _, g := range page.Filters {
						for _, o := range g.Options {
							if o.Label == "都市高武" {
								category = o.Value
							}
						}
					}
				}
				tc.anchor = page.PositionKey
				var repeat FeedPage
				stats := c.env.catalog.metrics()
				d, status := read(feed+"save", &repeat)
				t.Logf("feed %s%s%s count=%d filters=%d first=%s repeat=%s status=%d hits=%d", base, tc.channel, tc.id, count(page), len(page.Filters), cold, d, status, c.env.catalog.metrics().Hits-stats.Hits)
				if tc.mode == ModeTVBox {
					continue
				}
				if len(page.Items) > 0 && !page.Items[0].IsLive {
					tc.detail = page.Items[0].ID
				}
				if tc.id == "books" && page.HasMore && page.NextCursor != "" {
					path := feed + "save&cursor=" + url.QueryEscape(page.NextCursor)
					var next, again FeedPage
					a, code := read(path, &next)
					b, againCode := read(path, &again)
					if againCode != code || len(again.Items) != len(next.Items) {
						t.Error("pagination repeat mismatch")
					}
					t.Logf("category page 2 status=%d rows=%d first=%s repeat=%s", code, len(next.Items), a, b)
				}
			} else {
				var page FeedPage
				d, status := read(feed+"read", &page)
				t.Logf("disk %s%s%s rows=%d filters=%d status=%d read=%s", base, tc.channel, tc.id, count(page), len(page.Filters), status, d)
				if tc.anchor != "" && count(page)+len(page.Filters) > 0 && page.PositionKey != tc.anchor {
					t.Error("preview position scope mismatch")
				}
				if page.NextCursor != "" || page.HasMore {
					t.Error("preview returned a cursor")
				}
			}
			if tc.detail == "" || (phase == "restart" && tc.mode != ModeFanqie && tc.mode != ModeHongguo) {
				continue
			}
			var detail, repeat Detail
			path := base + "detail?cache=prefer&id=" + url.QueryEscape(tc.detail)
			a, status := read(path, &detail)
			if status != 200 {
				t.Logf("detail %s %s%s%s status=%d", phase, base, tc.channel, tc.id, status)
				continue
			}
			b, status := read(path, &repeat)
			t.Logf("detail %s %s%s%s routes=%d first=%s repeat=%s status=%d", phase, base, tc.channel, tc.id, len(detail.Routes), a, b, status)
		}
		if phase == "first" {
			c.Stop()
			c = nil
			then := time.Now()
			c = start()
			t.Logf("core restart=%s", time.Since(then))
		} else {
			stats := c.env.catalog.disk.Stats()
			t.Logf("catalog preloaded=%d consumed=%d used=%d limit=%d", stats.Preloaded, stats.WarmHits, stats.Used, stats.Limit)
		}
	}
}
