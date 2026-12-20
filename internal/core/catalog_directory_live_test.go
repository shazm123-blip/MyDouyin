//go:build !applecore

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
)

// Opt in to the public directory only. Compare the actual menu to the
// scheduler, then read the snapshots through the same embedded API as TV.
func TestWarmRenrenDirectoryLive(t *testing.T) {
	if os.Getenv("MYDOUYIN_DIRECTORY_PROBE") != "1" {
		t.Skip("opt-in public directory probe")
	}
	c, err := Start(t.TempDir(), t.TempDir(), Config{
		EnabledModes: []Mode{ModeRenren}, PreserveEnv: true, DisableWebView: true, DisablePlugins: true,
	})
	if err != nil {
		t.Fatal("guest start failed")
	}
	defer c.Stop()
	read := func(path string, out any) int {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		r := httptest.NewRequestWithContext(ctx, "GET", "/api/v1/"+path, nil)
		r.Header.Set("Authorization", "Bearer "+c.env.token)
		w := httptest.NewRecorder()
		c.ServeEmbedded(w, r)
		if w.Code == 200 && json.Unmarshal(w.Body.Bytes(), out) != nil {
			return -1
		}
		return w.Code
	}
	type key struct{ channel, filter string }
	type sample struct {
		Channel, Filter, Title string
		HTTP, Fetched, Local   int
		Millis                 int64
	}
	const plan = "catalog/warmup?mode=renren&stage="
	const api = "modes/renren/"
	var tabs struct{ Channels []ChannelTab }
	var roots, categories []warmJob
	if read(plan, &roots) != 200 || read(plan+"channels", &categories) != 200 || read(api+"channels", &tabs) != 200 {
		t.Fatal("directory unavailable")
	}
	expected := map[key]string{}
	for _, tab := range tabs.Channels {
		if tab.ID != rrChMine {
			expected[key{tab.ID, ""}] = tab.Title
		}
	}
	if len(categories) == 0 {
		t.Error("no dynamic channels")
	}
	var samples []sample
	planned := map[key]bool{}
	path := func(k key) string {
		return api + "feed?prefetch=1&cache=prefer&channel=" + url.QueryEscape(k.channel) + "&filter=" + url.QueryEscape(k.filter) + "&preview="
	}
	load := func(k key) FeedPage {
		var p FeedPage
		if _, ok := expected[k]; !ok || planned[k] {
			t.Errorf("unexpected or duplicate entry %v", k)
			return p
		}
		planned[k] = true
		start := time.Now()
		code := read(path(k)+"save", &p)
		samples = append(samples, sample{Channel: k.channel, Filter: k.filter, Title: expected[k], HTTP: code, Fetched: len(p.Items) + len(p.Shelves), Millis: time.Since(start).Milliseconds()})
		if code == 429 || code == 403 {
			t.Fatalf("provider paused on %v", k)
		}
		return p
	}
	for _, job := range append(roots, categories...) {
		p := load(key{job.Channel, ""})
		if job.Channel != rrChRank && job.Channel != rrChFilter {
			continue
		}
		before := len(expected)
		for _, g := range p.Filters {
			name := strings.ToLower(g.Key)
			if (job.Channel == rrChRank && name != "board") || (job.Channel == rrChFilter && name != "type" && name != "dramatype") {
				continue
			}
			for _, opt := range g.Options {
				if opt.Value != "" {
					expected[key{job.Channel, url.Values{g.Key: {opt.Value}}.Encode()}] = opt.Label
				}
			}
		}
		if len(expected) == before {
			t.Errorf("no options for %s", job.Channel)
		}
	}
	var filters []filteredJob
	if read(plan+"filters", &filters) != 200 {
		t.Fatal("filter plan unavailable")
	}
	for _, job := range filters {
		f := url.Values{}
		for k, v := range job.Filter {
			f.Set(k, v)
		}
		load(key{job.Channel, f.Encode()})
	}
	for k := range expected {
		if !planned[k] {
			t.Errorf("omitted %v", k)
		}
	}
	before := c.env.catalog.disk.Stats().WrittenBytes
	for _, s := range samples {
		var p FeedPage
		code := read(path(key{s.Channel, s.Filter})+"read", &p)
		s.Local = len(p.Items) + len(p.Shelves)
		line, _ := json.Marshal(s)
		t.Log("AUDIT_RR", string(line))
		if code != 200 || s.HTTP != 200 || s.Local == 0 || s.Fetched == 0 {
			t.Errorf("no usable snapshot for %s %s", s.Channel, s.Filter)
		}
	}
	if c.env.catalog.disk.Stats().WrittenBytes != before {
		t.Error("verification rewrote snapshots")
	}
}
