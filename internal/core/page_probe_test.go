package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestPageProbe is opt-in because it accesses real providers. Use a disposable,
// signed-out profile. Only timings and counts are emitted, never response data.
func TestPageProbe(t *testing.T) {
	type SearchResponse struct{ Sections []SearchSection }
	if os.Getenv("MYDOUYIN_PAGE_PROBE") != "1" {
		t.Skip("set MYDOUYIN_PAGE_PROBE=1 for live provider timings")
	}
	modes := slices.Clone(AppleProfileModes)
	for _, m := range TVProfileModes {
		if !slices.Contains(modes, m) {
			modes = append(modes, m)
		}
	}
	start := time.Now()
	c, err := Start(t.TempDir(), t.TempDir(), Config{EnabledModes: modes, DisablePlugins: true, DisableWebView: true, PreserveEnv: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	fmt.Printf("PAGE\tcore\tstart\t%.2f\t200\t-\n", time.Since(start).Seconds()*1000)
	info := c.Info()
	get := func(t *testing.T, m Mode, name, path string, out any) bool {
		begin := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.APIBaseURL+"/api/v1/"+path, nil)
		if err != nil {
			t.Error("invalid probe request")
			return false
		}
		req.Header.Set("Authorization", "Bearer "+info.Token)
		resp, err := http.DefaultClient.Do(req)
		status := 0
		count := "-"
		if err == nil {
			defer resp.Body.Close()
			status = resp.StatusCode
			if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
				status = -1
			}
			if status == 200 {
				switch p := out.(type) {
				case *CommentPage:
					count = fmt.Sprint(len(p.Items))
				case *FeedPage:
					n := len(p.Items)
					for _, s := range p.Shelves {
						n += len(s.Items)
					}
					count = fmt.Sprint(n)
				case *SearchResponse:
					n := 0
					for _, s := range p.Sections {
						if s.Error != "" {
							status = -2
						}
						n += len(s.Items)
					}
					count = fmt.Sprint(n)
				}
			}
		}
		fmt.Printf("PAGE\t%s\t%s\t%.2f\t%d\t%s\n", m, name, time.Since(begin).Seconds()*1000, status, count)
		return status == 200
	}
	for _, p := range []string{"health", "modes", "hub/history", "downloads", "auth/status", "settings", "webdav", "companion/status"} {
		get(t, "core", p, p, new(any))
	}
	t.Run("providers", func(t *testing.T) {
		for _, m := range modes {
			t.Run(string(m), func(t *testing.T) {
				t.Parallel()
				base := "modes/" + string(m) + "/"
				fqPage := func(name, ch string, filter url.Values, cursor string) FeedPage {
					path := base + "feed?cache=prefer&channel=" + ch + "&filter=" + url.QueryEscape(filter.Encode()) + "&cursor=" + url.QueryEscape(cursor)
					var p FeedPage
					if ch == "category" && cursor == "" {
						if get(t, m, name, path+"&preview=save", &p) {
							var cached FeedPage
							get(t, m, "preview/"+name, path+"&preview=read", &cached)
							if len(cached.Items) != min(len(p.Items), 300) || len(cached.Filters) != len(p.Filters) || cached.HasMore || cached.NextCursor != "" {
								t.Errorf("unexpected saved preview for %s", name)
							}
						}
					} else {
						get(t, m, name, path, &p)
					}
					return p
				}
				categories := func() {
					for _, gender := range []string{"-1", "0", "1"} {
						groups := fqPage("category/"+gender, "category", url.Values{"gender": {gender}}, "")
						for _, g := range groups.Filters {
							for _, o := range g.Options {
								f := url.Values{"gender": {gender}, "category": {o.Value}, "sort": {"0"}, "words": {"-1"}, "status": {"-1"}}
								name := "category/" + gender + "/" + o.Label
								p := fqPage(name, "category", f, "")
								if gender == "-1" && o.Label == "都市高武" {
									for i := 2; i <= 4 && p.NextCursor != ""; i++ {
										p = fqPage(name+"/page"+strconv.Itoa(i), "category", f, p.NextCursor)
									}
									for _, param := range []struct {
										key    string
										values []string
									}{{"sort", []string{"1", "2"}}, {"words", []string{"0", "1", "2", "3"}}, {"status", []string{"0", "1"}}} {
										original := f.Get(param.key)
										for _, v := range param.values {
											f.Set(param.key, v)
											fqPage(name+"/"+param.key+"="+v, "category", f, "")
										}
										f.Set(param.key, original)
									}
								}
							}
						}
					}
				}
				if os.Getenv("MYDOUYIN_CATEGORY_ONLY") == "1" {
					if m == ModeFanqie {
						categories()
					}
					return
				}
				var tabs struct{ Channels []ChannelTab }
				if !get(t, m, "channels", base+"channels", &tabs) {
					return
				}
				get(t, m, "accounts", "auth/"+string(m)+"/accounts", new(any))
				var card MediaCard
				more := func(name, path string, page FeedPage) {
					if page.HasMore && page.NextCursor != "" {
						get(t, m, name+"/next", path+"&cursor="+url.QueryEscape(page.NextCursor), new(FeedPage))
					}
				}
				for _, ch := range tabs.Channels {
					name := ch.ID + " " + ch.Title
					if m == ModeTVBox && (ch.Kind == "sources" || ch.Kind == "disk" || ch.Kind == "live") {
						path := "tvbox/sources"
						if ch.Kind == "live" {
							path = "tvbox/live/groups"
						}
						get(t, m, name, path, new(any))
						continue
					}
					path := base + "feed?cache=prefer&channel=" + url.QueryEscape(ch.ID)
					var page FeedPage
					if get(t, m, name, path+"&preview=save", &page) {
						get(t, m, "preview/"+ch.ID, path+"&preview=read", new(FeedPage))
						more(ch.ID, path, page)
						for _, group := range page.Filters {
							var labels []string
							for _, o := range group.Options {
								labels = append(labels, o.Label)
							}
							fmt.Printf("FILTER\t%s\t%s\t%s\t%s\n", m, ch.ID, group.Key, strings.Join(labels, "、"))
							if m == ModeFanqie {
								continue
							}
							for idx, opt := range group.Options {
								if os.Getenv("MYDOUYIN_ALL_FILTERS") != "1" && idx != 1 {
									continue
								}
								if opt.Value == "" {
									continue
								} // already timed the default
								filter := url.Values{group.Key: {opt.Value}}
								// One selection at a time. Avoid bursts when the remote responds immediately.
								time.Sleep(350 * time.Millisecond)
								name := ch.ID + "/filter/" + group.Key + "/" + strconv.Itoa(idx) + "/" + opt.Label
								selected := path + "&filter=" + url.QueryEscape(filter.Encode())
								var sub FeedPage
								if !get(t, m, name, selected+"&preview=save", &sub) {
									continue
								}
								get(t, m, "preview/"+name, selected+"&preview=read", new(FeedPage))
								// These parent selections change the set of visible options.
								if os.Getenv("MYDOUYIN_ALL_FILTERS") != "1" || idx == 0 ||
									!(m == ModeBili && ch.ID == "pgc" && group.Key == "type" ||
										m == ModeHongguo && ch.ID == "rank" && group.Key == "content" ||
										m == ModeTVBox && ch.ID == "library" && group.Key == "site") {
									continue
								}
								for _, child := range sub.Filters {
									if child.Key == group.Key {
										continue
									}
									var names []string
									for _, o := range child.Options {
										names = append(names, o.Label)
										if o.Value == "" {
											continue
										}
										time.Sleep(350 * time.Millisecond)
										filter.Set(child.Key, o.Value)
										get(t, m, name+"/"+child.Key+"/"+o.Label, path+"&filter="+url.QueryEscape(filter.Encode()), new(FeedPage))
										filter.Del(child.Key)
									}
									fmt.Printf("FILTER\t%s\t%s\t%s\t%s\n", m, name, child.Key, strings.Join(names, "、"))
								}
							}
						}
						if card.ID == "" {
							if len(page.Items) > 0 {
								card = page.Items[0]
							} else if len(page.Shelves) > 0 && len(page.Shelves[0].Items) > 0 {
								card = page.Shelves[0].Items[0]
							}
						}
					}
				}
				if card.ID != "" {
					extra, _ := json.Marshal(card.Extra)
					path := base + "detail?cache=prefer&id=" + url.QueryEscape(card.ID) + "&extra=" + url.QueryEscape(string(extra))
					var detail Detail
					get(t, m, "detail", path, &detail)
					get(t, m, "detail/revisit", path, new(Detail))
					comments := base + "comments?id=" + url.QueryEscape(card.ID)
					var cp CommentPage
					get(t, m, "comments", comments, &cp)
					if cp.NextCursor != "" {
						get(t, m, "comments/next", comments+"&cursor="+url.QueryEscape(cp.NextCursor), new(CommentPage))
					}
					for _, item := range cp.Items {
						if item.ReplyCount > 0 {
							get(t, m, "comments/replies", comments+"&replyId="+url.QueryEscape(item.ID), new(CommentPage))
							break
						}
					}
					if (m == ModeBili || m == ModeYouTube) && card.AuthorID != "" {
						get(t, m, "author", base+"feed?channel="+url.QueryEscape("author:"+card.AuthorID), new(FeedPage))
					}
					if m == ModeFanqie && len(detail.Routes) > 0 && len(detail.Routes[0].Episodes) > 0 {
						book := "?book=" + url.QueryEscape(card.ID)
						item := "&item=" + url.QueryEscape(detail.Routes[0].Episodes[0].ID)
						for _, page := range []string{"bookmarks", "audio/tones", "chapter"} {
							suffix := book
							if page == "chapter" {
								suffix += item
							}
							get(t, m, page, "fanqie/"+page+suffix, new(any))
						}
						get(t, m, "chapter/comments", comments+item, new(CommentPage))
						get(t, m, "paragraph/comments", comments+item+"&paragraph=0", new(CommentPage))
					}
				}
				get(t, m, "suggest", "search/suggest?mode="+string(m), new(any))
				searchPath := "search?q=" + url.QueryEscape("三体") + "&mode=" + string(m)
				var hits SearchResponse
				get(t, m, "search", searchPath, &hits)
				for _, section := range hits.Sections {
					if section.NextCursor != "" {
						get(t, m, "search/next", searchPath+"&cursor="+url.QueryEscape(section.NextCursor), new(SearchResponse))
						break
					}
				}
				get(t, m, "search/global", searchPath+"&aggregate=part", new(SearchResponse))
				if m != ModeFanqie {
					return
				}
				fqPage("shelf/comic", "shelf", url.Values{"kind": {"comic"}}, "")
				charts := fqPage("charts", "charts", nil, "")
				for _, group := range charts.Filters {
					for _, o := range group.Options {
						for _, kind := range []string{"2", "1"} {
							gender := "0"
							if group.Key == "1" {
								gender = "1"
							}
							board := gender + "_" + kind + "_" + o.Value
							fqPage("charts/"+group.Label+"/"+kind+"/"+o.Label, "charts", url.Values{"board": {board}}, "")
						}
					}
				}
				categories()

			})
		}
	})
}

// TestSlowEntryProbe measures the first usable response separately from completion.
func TestSlowEntryProbe(t *testing.T) {
	if os.Getenv("MYDOUYIN_PAGE_PROBE") != "1" {
		t.Skip("live providers")
	}
	c, err := Start(t.TempDir(), t.TempDir(), Config{EnabledModes: []Mode{ModeTVBox, ModeFanqie, ModeHongguo}, DisablePlugins: true, DisableWebView: true, PreserveEnv: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	info := c.Info()
	get := func(path string) *http.Response {
		req, _ := http.NewRequestWithContext(t.Context(), "GET", info.APIBaseURL+"/api/v1/"+path, nil)
		req.Header.Set("Authorization", "Bearer "+info.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}

		return resp
	}
	begin := time.Now()
	resp := get("search?mode=tvbox&stream=1&q=" + url.QueryEscape("三体"))
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("tvbox search status %d", resp.StatusCode)
	}
	d := json.NewDecoder(resp.Body)
	total := 0
	for {
		var part struct{ Sections []SearchSection }
		if err := d.Decode(&part); err != nil {
			t.Fatal(err)
		}
		if len(part.Sections) != 1 || part.Sections[0].Error != "" {
			t.Fatal("unexpected search error")
		}
		count := len(part.Sections[0].Items)
		total += count
		fmt.Printf("STREAM\ttvbox\t%d\t%.2f\t%d\n", count, time.Since(begin).Seconds()*1000, total)
		if count == 0 {
			break
		}
	}
	events, unsub := c.env.events.subscribe()
	defer unsub()
	for _, entry := range []struct {
		mode    Mode
		channel string
	}{{ModeHongguo, "discover"}, {ModeFanqie, "discover"}, {ModeHongguo, "live_action"}, {ModeHongguo, "comic"}} {
		m := entry.mode
		label := string(m) + "/" + entry.channel
		start := time.Now()
		path := "modes/" + string(m) + "/feed?channel=" + entry.channel + "&preview="
		done := make(chan struct{})
		go func() {
			defer close(done)
			if m == ModeFanqie {
				req, _ := http.NewRequestWithContext(t.Context(), "GET", info.APIBaseURL+"/api/v1/"+path+"public", nil)
				req.Header.Set("Authorization", "Bearer "+info.Token)
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Error(err)
					return
				}
				defer resp.Body.Close()
				var pg FeedPage
				if err := json.NewDecoder(resp.Body).Decode(&pg); err != nil || len(pg.Items) == 0 || pg.HasMore {
					t.Errorf("empty public page, status %d", resp.StatusCode)
					return
				}
				fmt.Printf("ENTRY\t%s\tpublic\t%.2f\t%d\n", label, time.Since(start).Seconds()*1000, len(pg.Items))
				return
			}
			timer := time.NewTimer(7 * time.Second)
			defer timer.Stop()
			for {
				select {
				case ev := <-events:
					if ev.Type == EvHongguoPreview && ev.Payload.(map[string]any)["channel"] == entry.channel {
						cards := ev.Payload.(map[string]any)["items"].([]MediaCard)
						fmt.Printf("ENTRY\t%s\t%s\t%.2f\t%d\n", label, ev.Payload.(map[string]any)["stage"], time.Since(start).Seconds()*1000, len(cards))
						return
					}
				case <-timer.C:
					t.Log("no initial cards")
					return
				}
			}
		}()
		for _, action := range []string{"save", "read"} {
			requestStart := time.Now()
			resp := get(path + action + "&batch=probe")
			var page FeedPage
			err := json.NewDecoder(resp.Body).Decode(&page)
			resp.Body.Close()
			if err != nil || len(page.Items) == 0 {
				fmt.Printf("ENTRY_ERROR\t%s\t%s\t%.2f\t%d\n", label, action, time.Since(requestStart).Seconds()*1000, resp.StatusCode)
				t.Errorf("%s %s no results, status %d", label, action, resp.StatusCode)
				break
			}
			fmt.Printf("ENTRY\t%s\t%s\t%.2f\t%d\n", label, action, time.Since(requestStart).Seconds()*1000, len(page.Items))
		}
		<-done
	}
	// The failing endpoints in the full sweep. Retain upstream failures
	// as measurements; verify that the prior good source remains usable.
	for _, key := range []string{"zy360", "myzy", "zuid", ""} {
		start := time.Now()
		resp := get("modes/tvbox/feed?channel=library&filter=" + url.QueryEscape("site="+key))
		var page FeedPage
		err := json.NewDecoder(resp.Body).Decode(&page)
		resp.Body.Close()
		fmt.Printf("SITE\t%q\t%.2f\t%d\t%d\n", key, time.Since(start).Seconds()*1000, resp.StatusCode, len(page.Items))
		if key == "" && (err != nil || resp.StatusCode != 200 || len(page.Items) == 0) {
			t.Error("default source unusable after switch")
		}
	}
}
