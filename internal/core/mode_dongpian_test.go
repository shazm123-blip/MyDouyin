//go:build !applecore

package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"douyin/internal/dongpian"
)

func startDongpianUpstream(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var (
		detailCalls atomic.Int32
		srvURL      string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/feed/home":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"sections":[{
					"id":"sec_hot","title":"热播推荐",
					"cards":[{"id":"av_fanren_s1","title":"凡人修仙传","content_kind":"anime","year":2020,"area":"中国大陆","genres":["奇幻","武侠"],"poster_url":"https://img.example/fr.jpg","remarks":"更新至120集","score":9.5}]
				}],
				"next_cursor":"cur_2","has_more":true
			}`)
		case "/v1/browse/catalog":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"cards":[{"id":"av_movie_1","title":"流浪地球2","content_kind":"movie","year":2023,"area":"中国大陆","genres":["科幻"],"poster_url":"https://img.example/ld2.jpg","remarks":"HD","score":"8.3"}],
				"pagination":{"page":1,"limit":24,"has_more":true}
			}`)
		case "/v1/short-drama/feed":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"items":[{
					"id":"av_short_1","title":"重生逆袭","content_kind":"short_drama","poster_url":"https://img.example/sd.jpg","remarks":"全80集",
					"playback_entry":{"episode_id":"ep_sd_1","token":"tok_sd_1","display_name":"第1集","episode_number":1,"provider_id":"official-v"}
				}],
				"next_cursor":"sd_2","has_more":true
			}`)
		case "/v1/watch-calendar":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"days":[{"date":"2026-12-21","weekday_label":"周一","groups":{"anime":{"preview":[{"id":"av_fanren_s1","title":"凡人修仙传","content_kind":"anime"}]}}}]
			}`)
		case "/v1/suggest":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"suggestions":[{"label":"凡人修仙传","variant_id":"av_fanren_s1","playable":true}]}`)
		case "/v1/catalog/av_fanren_s1/detail", "/v1/catalog/av_cacheable_s1/detail":
			vid := "av_fanren_s1"
			if r.URL.Path == "/v1/catalog/av_cacheable_s1/detail" {
				vid = "av_cacheable_s1"
				detailCalls.Add(1)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{
				"id":%q,"title":"凡人修仙传","content_kind":"anime","year":2020,"area":"中国大陆",
				"genres":["奇幻","武侠"],"actors":["钱文青"],"poster_url":"https://img.example/fr.jpg",
				"description":"韩立修仙之路。","current_episode_count":2,"total_episode_count":120,"episode_progress_text":"更新至2集",
				"variants":[{"id":"av_fanren_s2","title":"凡人修仙传 第二季","season_label":"第二季","remarks":"共52集"}]
			}`, vid)
		case "/v1/catalog/av_cacheable_s1/episodes":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"episodes":[
					{"id":"av_ep_101","number":1,"title":"第1集 七玄门"},
					{"id":"av_ep_102","number":2,"title":"第2集 墨大夫"}
				],
				"episode_pagination":{"offset":0,"limit":48,"total_count":2,"has_more":false}
			}`)
		case "/v1/catalog/av_fanren_s1/episodes":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"episodes":[
					{"id":"av_ep_101","number":1,"title":"第1集 七玄门","token":"tok_ep_1"},
					{"id":"av_ep_102","number":2,"title":"第2集 墨大夫","token":"tok_ep_2"}
				],
				"episode_pagination":{"offset":0,"limit":48,"total_count":2,"has_more":false}
			}`)
		case "/v1/playback/resolve/tok_ep_1", "/v1/playback/resolve/tok_ep_2", "/v1/playback/resolve/tok_sd_1":
			tok := r.URL.Path[len("/v1/playback/resolve/"):]
			epID := "av_ep_101"
			epNum := 1
			if tok == "tok_ep_2" {
				epID = "av_ep_102"
				epNum = 2
			} else if tok == "tok_sd_1" {
				epID = "ep_sd_1"
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"current_episode": map[string]any{"id": epID, "token": tok, "display_name": fmt.Sprintf("第%d集", epNum), "episode_number": epNum},
				"line_options": []map[string]any{
					{"id": "l_4k", "provider_id": "bytevod-lv5", "label": "专享4K-Y", "url": "resolve://tk_4k", "resolve_required": true, "preference_weight": 990, "quality": "4K"},
					{"id": "l_mp4", "provider_id": "official-v", "label": "1080P-官方V", "url": "resolve://tk_mp4", "resolve_required": true, "preference_weight": 980, "quality": "1080P"},
					{"id": "l_direct", "provider_id": "mdzy", "label": "魔都直连", "url": srvURL + "/cdn/ok.m3u8", "url_kind": "m3u8", "resolve_required": false, "preference_weight": 400},
				},
			})
		case "/v1/playback/resolve-line":
			w.Header().Set("Content-Type", "application/json")
			var req struct{ Ticket string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.WriteHeader(http.StatusCreated)
			if req.Ticket == "tk_4k" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"line": map[string]any{"id": "l_4k", "provider_id": "bytevod-lv5", "label": "专享4K-Y", "url": srvURL + "/cdn/ok.mp4", "url_kind": "mp4", "quality": "4K"},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"line": map[string]any{"id": "l_mp4", "provider_id": "official-v", "label": "1080P-官方V", "url": srvURL + "/cdn/ok.mp4", "url_kind": "mp4", "quality": "1080P"},
			})
		case "/cdn/ok.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			// Minimal ftyp box header so media proxy sniffs progressive mp4.
			_, _ = w.Write([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 0, 0, 'i', 's', 'o', 'm', 'm', 'p', '4', '1'})
		case "/cdn/ok.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:6\n#EXTINF:5.0,\n/cdn/seg0.ts\n#EXT-X-ENDLIST\n")
		case "/v1/danmuku/episodes/av_ep_101/source", "/v1/danmuku/episodes/av_ep_102/source":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"status":"ready","manifestUrl":%q}`, srvURL+"/cdn/dm.json")
		case "/cdn/dm.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"items":[{"timeMs":15000,"mode":1,"color":16777215,"content":"韩老魔登场"}]}`)
		case "/v1/users/anonymous":
			http.SetCookie(w, &http.Cookie{Name: "ai_movie_session", Value: "guest_tok", Path: "/"})
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"user":{"id":"u_guest","display_name":"游客"}}`)
		case "/v1/users/me":
			ck, err := r.Cookie("ai_movie_session")
			if err != nil || ck.Value == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if ck.Value == "vip_cookie_tok" {
				_, _ = io.WriteString(w, `{"id":"u_vip","display_name":"原生懂片帝","authenticated":true}`)
			} else {
				_, _ = io.WriteString(w, `{"id":"u_guest","display_name":"游客","role":"guest","authenticated":false}`)
			}
		case "/v1/users/me/quota":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"used_tokens":10,"limit_tokens":1000}`)
		case "/v1/responses":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"delta\":\"推荐《凡人修仙传》\"}\n\n")
			_, _ = io.WriteString(w, "event: response.completed\ndata: {\"response\":{\"output_text\":\"推荐《凡人修仙传》\",\"movie\":{\"cards\":[{\"id\":\"av_fanren_s1\",\"title\":\"凡人修仙传\",\"content_kind\":\"anime\"}]}}}\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	srvURL = srv.URL
	return srv, &detailCalls
}

func startNativeDongpianCore(t *testing.T, dataDir, upstreamURL string) *Core {
	t.Helper()
	origNewClient := newDongpianClient
	newDongpianClient = func(cfg dongpian.Config) (*dongpian.Client, error) {
		cfg.BaseURL = upstreamURL
		cfg.Direct = true
		return dongpian.NewClient(cfg)
	}
	t.Cleanup(func() { newDongpianClient = origNewClient })

	// On default (!tvcore) builds, register native newDongpianMode into constructors
	// so this test exercises dongpianMode identically on BOTH default and tvcore builds.
	origCtor := constructors[ModeDongpian]
	origMeta, hadMeta := modeMeta[ModeDongpian]
	origSess, hadSess := sessionFiles[ModeDongpian]
	origBuiltins := append([]Mode(nil), builtinModes...)
	constructors[ModeDongpian] = newDongpianMode
	modeMeta[ModeDongpian] = dongpianModeMeta()
	sessionFiles[ModeDongpian] = "Douyin/dongpian-session.json"
	if !slices.Contains(builtinModes, ModeDongpian) {
		builtinModes = append(builtinModes, ModeDongpian)
	}
	t.Cleanup(func() {
		if origCtor == nil {
			delete(constructors, ModeDongpian)
		} else {
			constructors[ModeDongpian] = origCtor
		}
		if hadMeta {
			modeMeta[ModeDongpian] = origMeta
		} else {
			delete(modeMeta, ModeDongpian)
		}
		if hadSess {
			sessionFiles[ModeDongpian] = origSess
		} else {
			delete(sessionFiles, ModeDongpian)
		}
		builtinModes = origBuiltins
	})

	c, err := Start(dataDir, t.TempDir(), Config{
		EnabledModes:       TVProfileModes,
		DisablePlugins:     true,
		DisableWebView:     true,
		PreserveEnv:        true,
		AndroidVideoLimits: []VideoDecodeLimit{{Codec: "avc", Width: 1920, Height: 1080, FPS: 30}},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(c.Stop)
	return c
}

func TestNativeDongpianEndToEnd(t *testing.T) {
	srv, detailCalls := startDongpianUpstream(t)
	dataDir := t.TempDir()
	c := startNativeDongpianCore(t, dataDir, srv.URL)

	// 1. Channels parity.
	var chResp struct {
		Channels []ChannelTab `json:"channels"`
	}
	if st := call(t, c, "GET", "/api/v1/modes/dongpian/channels", nil, &chResp); st != http.StatusOK {
		t.Fatalf("channels status = %d", st)
	}
	wantChs := []string{"home", "short", "movie", "series", "anime", "variety", "calendar"}
	gotChs := make([]string, 0, len(chResp.Channels))
	for _, ch := range chResp.Channels {
		gotChs = append(gotChs, ch.ID)
	}
	if !slices.Equal(gotChs, wantChs) {
		t.Fatalf("channels = %v, want %v", gotChs, wantChs)
	}

	// 2. Home, Browse, Short, Calendar feeds.
	var home FeedPage
	if st := call(t, c, "GET", "/api/v1/modes/dongpian/feed?channel=home", nil, &home); st != http.StatusOK || len(home.Shelves) != 1 || !home.HasMore {
		t.Fatalf("home feed: st=%d home=%+v", st, home)
	}
	var browse FeedPage
	if st := call(t, c, "GET", "/api/v1/modes/dongpian/feed?channel=movie&year=2023", nil, &browse); st != http.StatusOK || len(browse.Items) != 1 {
		t.Fatalf("movie feed: st=%d browse=%+v", st, browse)
	}
	for _, f := range browse.Filters {
		if f.Key == "kind" {
			t.Fatalf("movie channel should omit redundant kind filter: %+v", browse.Filters)
		}
	}
	var short FeedPage
	if st := call(t, c, "GET", "/api/v1/modes/dongpian/feed?channel=short", nil, &short); st != http.StatusOK || len(short.Items) != 1 || !short.Items[0].IsVertical {
		t.Fatalf("short feed: st=%d short=%+v", st, short)
	}
	var cal FeedPage
	if st := call(t, c, "GET", "/api/v1/modes/dongpian/feed?channel=calendar", nil, &cal); st != http.StatusOK || len(cal.Shelves) != 1 {
		t.Fatalf("calendar feed: st=%d cal=%+v", st, cal)
	}

	// 3. Detail + cachedDetail resume overlay (fresh progress after cache hit on token-free detail).
	a, err := c.mode(ModeDongpian)
	if err != nil {
		t.Fatal(err)
	}
	dm, ok := a.(*dongpianMode)
	if !ok {
		t.Fatalf("expected *dongpianMode, got %T", a)
	}
	if got := c.diskCacheAccount(dm); got != "guest" {
		t.Fatalf("diskCacheAccount(dongpianMode) = %q, want guest", got)
	}
	dm.hist().Put(dongpian.HistoryEntry{
		VariantID:   "av_cacheable_s1",
		Title:       "凡人修仙传",
		EpisodeID:   "av_ep_102",
		EpisodeNum:  2,
		ProviderID:  "bytevod-lv5",
		PositionSec: 315,
		DurationSec: 1440,
	})
	var cDet1 Detail
	if st := call(t, c, "GET", "/api/v1/modes/dongpian/detail?id=av_cacheable_s1&cache=prefer", nil, &cDet1); st != http.StatusOK {
		t.Fatalf("first cacheable detail status = %d", st)
	}
	if cDet1.ResumePositionSec != 315 || cDet1.ResumeEpisodeIndex != 1 || cDet1.ResumeRouteID != "bytevod-lv5" || len(cDet1.Routes) != 6 {
		t.Fatalf("first cacheable detail unexpected: route=%q ep=%d pos=%d routes=%d", cDet1.ResumeRouteID, cDet1.ResumeEpisodeIndex, cDet1.ResumePositionSec, len(cDet1.Routes))
	}

	dm.bundles.clear()
	dm.hist().Put(dongpian.HistoryEntry{
		VariantID:   "av_cacheable_s1",
		Title:       "凡人修仙传",
		EpisodeID:   "av_ep_102",
		EpisodeNum:  2,
		ProviderID:  "bytevod-lv5",
		PositionSec: 600,
		DurationSec: 1440,
	})
	var cDet2 Detail
	if st := call(t, c, "GET", "/api/v1/modes/dongpian/detail?id=av_cacheable_s1&cache=prefer", nil, &cDet2); st != http.StatusOK {
		t.Fatalf("second cacheable detail status = %d", st)
	}
	if detailCalls.Load() != 1 {
		t.Fatalf("expected catalogCache hit (1 Detail call), got %d", detailCalls.Load())
	}
	if cDet2.ResumePositionSec != 600 || cDet2.ResumeEpisodeIndex != 1 || cDet2.ResumeRouteID != "bytevod-lv5" {
		t.Fatalf("second cacheable detail stale resume: route=%q ep=%d pos=%d", cDet2.ResumeRouteID, cDet2.ResumeEpisodeIndex, cDet2.ResumePositionSec)
	}

	// Fetch playable work detail (with playback tokens) and seed resume at 600s for Play verification.
	dm.hist().Put(dongpian.HistoryEntry{
		VariantID:   "av_fanren_s1",
		Title:       "凡人修仙传",
		EpisodeID:   "av_ep_102",
		EpisodeNum:  2,
		ProviderID:  "bytevod-lv5",
		PositionSec: 600,
		DurationSec: 1440,
	})
	var d1 Detail
	if st := call(t, c, "GET", "/api/v1/modes/dongpian/detail?id=av_fanren_s1", nil, &d1); st != http.StatusOK {
		t.Fatalf("playable detail status = %d", st)
	}

	// 4. Play + DiskCacheKey + Danmaku.
	var sess PlaySession
	if st := call(t, c, "POST", "/api/v1/play", PlayRequest{
		Source: ModeDongpian, ID: "av_fanren_s1", RouteID: "bytevod-lv5",
		EpisodeIndex: 1, EpisodeID: d1.Routes[3].Episodes[1].ID,
	}, &sess); st != http.StatusOK {
		t.Fatalf("play status = %d", st)
	}
	if sess.StreamURL == "" || sess.ResumePositionSec != 600 || !sess.Danmaku.Supported {
		t.Fatalf("unexpected PlaySession: %+v", sess)
	}
	// DiskCacheKey should be populated for progressive streams (mp4 -> progressive).
	if sess.StreamType == "progressive" && len(sess.DiskCacheKey) != 64 {
		t.Fatalf("expected 64-char DiskCacheKey, got %q", sess.DiskCacheKey)
	}
	var dmResp struct {
		Items []DanmakuItem `json:"items"`
	}
	if st := call(t, c, "GET", sess.Danmaku.Endpoint+"&seg=0", nil, &dmResp); st != http.StatusOK || len(dmResp.Items) != 1 || dmResp.Items[0].Text != "韩老魔登场" {
		t.Fatalf("danmaku: st=%d items=%+v", st, dmResp.Items)
	}

	// 5. Report + debounced history persistence across Suspend / Restart.
	if st := call(t, c, "POST", "/api/v1/play/progress", ProgressReport{
		Source: ModeDongpian, ID: "av_fanren_s1", EpisodeIndex: 1,
		PositionSec: 420, DurationSec: 1440, Flush: true, Card: d1.Card,
	}, nil); st != http.StatusOK {
		t.Fatalf("progress report status = %d", st)
	}
	c.Suspend()
	histFile := filepath.Join(c.env.profileDir, dongpian.HistoryFileName)
	if _, err := os.Stat(histFile); err != nil {
		t.Fatalf("expected flushed history file at %s: %v", histFile, err)
	}

	// 6. Auth import & reload + AI Search + Remote open matching.
	var authRes AuthState
	if st := call(t, c, "POST", "/api/v1/auth/dongpian/import", map[string]string{"cookie": "ai_movie_session=vip_cookie_tok"}, &authRes); st != http.StatusOK || !authRes.SignedIn || authRes.Account != "原生懂片帝" {
		t.Fatalf("auth import: st=%d auth=%+v", st, authRes)
	}
	var searchResp struct {
		Sections []SearchSection `json:"sections"`
	}
	if st := call(t, c, "GET", "/api/v1/search?mode=dongpian&q=修仙", nil, &searchResp); st != http.StatusOK || len(searchResp.Sections) == 0 || len(searchResp.Sections[0].Items) == 0 {
		t.Fatalf("search: st=%d resp=%+v", st, searchResp)
	}
	if testingTVCore {
		var aiResp struct {
			Answer string      `json:"answer"`
			Items  []MediaCard `json:"items"`
		}
		if st := call(t, c, "POST", "/api/v1/modes/dongpian/ai_search", map[string]string{"prompt": "找一部修仙动漫"}, &aiResp); st != http.StatusOK || aiResp.Answer != "推荐《凡人修仙传》" || len(aiResp.Items) != 1 {
			t.Fatalf("tvcore ai_search: st=%d resp=%+v", st, aiResp)
		}
		req, _ := http.NewRequest("GET", c.Info().APIBaseURL+"/api/v1/modes/dongpian/icon", nil)
		req.Header.Set("Authorization", "Bearer "+c.Info().Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		iconBytes, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || len(iconBytes) == 0 {
			t.Fatalf("tvcore dongpian icon: status=%d len=%d", resp.StatusCode, len(iconBytes))
		}
	}

	if target, ok := c.parseOpen("https://www.dongpian.ai/player/av_Rc6xUdcbw0rx-EQBfp6FDpIgOdJrTqYt"); !ok || target.Source != ModeDongpian || target.ID != "av_Rc6xUdcbw0rx-EQBfp6FDpIgOdJrTqYt" {
		t.Fatalf("parseOpen dongpian URL = %+v, %v", target, ok)
	}
	if q, mode := c.parseOpenSearchFallback("https://www.dongpian.ai/?q=凡人修仙传"); q != "凡人修仙传" || mode != "dongpian" {
		t.Fatalf("parseOpenSearchFallback = (%q, %q)", q, mode)
	}

	// Verify Stop + restart reloads persisted dongpian-history.json and dongpian-session.json.
	c.Stop()
	c2 := startNativeDongpianCore(t, dataDir, srv.URL)
	var dAfter Detail
	if st := call(t, c2, "GET", "/api/v1/modes/dongpian/detail?id=av_fanren_s1", nil, &dAfter); st != http.StatusOK {
		t.Fatalf("detail after restart status = %d", st)
	}
	if dAfter.ResumePositionSec != 420 || dAfter.ResumeEpisodeIndex != 1 {
		t.Fatalf("resume after restart = ep:%d pos:%d, want ep:1 pos:420", dAfter.ResumeEpisodeIndex, dAfter.ResumePositionSec)
	}
	a2, _ := c2.mode(ModeDongpian)
	if st := a2.Auth(context.Background()); !st.SignedIn || st.Account != "原生懂片帝" {
		t.Fatalf("auth after restart = %+v", st)
	}
}

func TestR7DongpianDirectClientLifecycle(t *testing.T) {
	var d dongpianMode
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(d.CloseIdleConnections)
		wg.Go(func() {
			if got := dongpianDirectClient(); got == nil || got != dongpianDirectInst.Load() {
				t.Error("direct client was not safely published")
			}
		})
	}
	wg.Wait()
}
