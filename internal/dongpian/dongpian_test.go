package dongpian

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func verifyHMAC(r *http.Request, secret string) error {
	if got := r.Header.Get("X-AI-Movie-Site-Host"); got != "www.dongpian.ai" {
		return fmt.Errorf("site host = %q", got)
	}
	if got := r.Header.Get("x-ai-movie-client-name"); got != "movie-search-frontend" {
		return fmt.Errorf("client name = %q", got)
	}
	if got := r.Header.Get("x-ai-movie-client-version"); got != "1.0.0" {
		return fmt.Errorf("client version = %q", got)
	}
	if got := r.Header.Get("x-ai-movie-protocol-version"); got != "2026-07-05.library-v2.playback-v1" {
		return fmt.Errorf("protocol version = %q", got)
	}
	ts := r.Header.Get("x-ai-movie-timestamp")
	nonce := r.Header.Get("x-ai-movie-nonce")
	sig := r.Header.Get("x-ai-movie-signature")
	if ts == "" || len(nonce) != 32 || len(sig) != 64 {
		return fmt.Errorf("invalid auth headers ts=%q nonce=%q sig=%q", ts, nonce, sig)
	}
	search := ""
	if r.URL.RawQuery != "" {
		search = "?" + r.URL.RawQuery
	}
	canonical := fmt.Sprintf("%s\n%s%s\n%s\n%s", r.Method, r.URL.EscapedPath(), search, ts, nonce)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(canonical))
	want := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(want)) {
		return fmt.Errorf("signature mismatch: got %s want %s for %q", sig, want, canonical)
	}
	return nil
}

func newTestClient(t *testing.T, baseURL, profileDir string) *Client {
	t.Helper()
	cl, err := NewClient(Config{
		BaseURL:    baseURL,
		ProfileDir: profileDir,
		Direct:     true,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

func TestNewClientZeroSideEffectsMetadataAndOpenMatcher(t *testing.T) {
	profileDir := filepath.Join(t.TempDir(), "nested-profile")

	if len(Channels) != 7 || len(Routes) != 6 || len(CatalogFilters) != 4 || len(ShortSortOptions) != 2 || len(CalendarKinds) != 5 || len(AIExamplePrompts) != 4 {
		t.Fatalf("unexpected metadata counts: ch=%d rt=%d flt=%d sh=%d cal=%d ai=%d",
			len(Channels), len(Routes), len(CatalogFilters), len(ShortSortOptions), len(CalendarKinds), len(AIExamplePrompts))
	}

	// Open matcher coverage.
	for _, tc := range []struct {
		in     string
		wantID string
		wantQ  string
		wantOK bool
	}{
		{"看这部 https://www.dongpian.ai/watch/av_fanren_2026", "av_fanren_2026", "", true},
		{"https://dongpian.ai/short-drama/av_TwPoHBin-TkAiZz60?from=share", "av_TwPoHBin-TkAiZz60", "", true},
		{"https://www.dongpian.ai/player?id=av_QueryVariant12345", "av_QueryVariant12345", "", true},
		{"av_DirectTokenPaste1234", "av_DirectTokenPaste1234", "", true},
		{"https://www.dongpian.ai/?q=凡人修仙传", "", "凡人修仙传", true},
		{"https://example.com/watch/av_12345678", "", "", false},
	} {
		id, _, sq, ok := MatchOpen(tc.in)
		if ok != tc.wantOK || id != tc.wantID || sq != tc.wantQ {
			t.Errorf("MatchOpen(%q) = (%q, %q, %v), want (%q, %q, %v)", tc.in, id, sq, ok, tc.wantID, tc.wantQ, tc.wantOK)
		}
	}

	// Embedded icon invariants.
	if len(IconSVG) == 0 || len(IconPNG) == 0 {
		t.Fatal("expected embedded IconSVG and IconPNG")
	}
	img, err := png.Decode(bytes.NewReader(IconPNG))
	if err != nil {
		t.Fatalf("decode IconPNG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 128 || b.Dy() != 128 {
		t.Fatalf("IconPNG size = %dx%d, want 128x128", b.Dx(), b.Dy())
	}

	runtime.GC()
	before := runtime.NumGoroutine()
	clients := make([]*Client, 20)
	for i := range clients {
		cl, err := NewClient(Config{
			BaseURL:    "http://127.0.0.1:1",
			ProfileDir: profileDir,
			Direct:     true,
		})
		if err != nil {
			t.Fatalf("NewClient[%d]: %v", i, err)
		}
		clients[i] = cl
	}
	defer func() {
		for _, cl := range clients {
			_ = cl.Close()
		}
	}()

	if _, err := os.Stat(profileDir); !os.IsNotExist(err) {
		t.Fatalf("NewClient eagerly created profileDir: err=%v", err)
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Fatalf("goroutines grew from %d to %d", before, after)
	}
}

func TestHMACSigningAndSecretRotationRetry(t *testing.T) {
	t.Parallel()
	const rotatedSecret = "a1b2c3d4e5f60718293a4b5c6d7e8f90112233445566778899aabbccddeeff00"
	var v1Calls, bundleCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<!doctype html><html><head><link rel="modulepreload" href="/assets/movie-card-runtime-Rotated99.js"></head><body></body></html>`)
		case "/assets/movie-card-runtime-Rotated99.js":
			bundleCalls.Add(1)
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = fmt.Fprintf(w, `const Ml="x-ai-movie-signature",Ha="%s".trim()??"";`, rotatedSecret)
		case "/v1/suggest":
			v1Calls.Add(1)
			if err := verifyHMAC(r, rotatedSecret); err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":{"message":"Invalid request signature.","code":"invalid_request_signature"}}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"suggestions":[{"label":"凡人修仙传","subtitle":"2020 · 动漫","target":{"variant_id":"av_fanren","direct_playable":true}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cl := newTestClient(t, srv.URL, "")
	items, err := cl.Suggest(context.Background(), "凡人")
	if err != nil {
		t.Fatalf("Suggest after secret rotation failed: %v", err)
	}
	if len(items) != 1 || items[0].VariantID != "av_fanren" || !items[0].Playable {
		t.Fatalf("unexpected suggestions: %+v", items)
	}
	if v1Calls.Load() != 2 || bundleCalls.Load() != 1 {
		t.Fatalf("expected 2 /v1 calls and 1 bundle fetch, got v1=%d bundle=%d", v1Calls.Load(), bundleCalls.Load())
	}

	if _, err := cl.Suggest(context.Background(), "仙逆"); err != nil {
		t.Fatalf("second Suggest failed: %v", err)
	}
	if v1Calls.Load() != 3 || bundleCalls.Load() != 1 {
		t.Fatalf("expected cached rotated secret, got v1=%d bundle=%d", v1Calls.Load(), bundleCalls.Load())
	}
}

func TestHomeBrowseShortCalendarDetailAndAllEpisodes(t *testing.T) {
	t.Parallel()
	const totalEps = 60

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			if err := verifyHMAC(r, defaultHMACSecret); err != nil {
				http.Error(w, err.Error(), http.StatusUnauthorized)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/feed/home":
			_, _ = io.WriteString(w, `{
				"sections":[{
					"id":"sec_trend","type":"trend","title":"大家都在看","subtitle":"热播片单",
					"cards":[{
						"id":"av_jifeng","work_id":"aw_jifeng","title":"疾风劲草","content_kind":"series",
						"year":2026,"area":"中国大陆","genres":["悬疑"],"poster_url":"https://img.example/jf.webp",
						"remarks":"更新至7集","heat_value":224.16,"availability":{"playable":true}
					}]
				}],
				"next_cursor":"cur_2"
			}`)
		case "/v1/browse/catalog":
			if q := r.URL.Query().Get("q"); q != "" && r.URL.Query().Get("query_mode") != "fast_v3" {
				http.Error(w, "missing fast_v3", http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{
				"cards":[{"id":"av_xianni","work_id":"aw_xianni","title":"仙逆","content_kind":"anime","year":2023,"remarks":"更新至170集","score":9.1,"availability":{"playable":true}}],
				"pagination":{"page":1,"limit":24,"has_more":true}
			}`)
		case "/v1/short-drama/feed":
			_, _ = io.WriteString(w, `{
				"items":[{
					"id":"av_sd1","work_id":"aw_sd1","title":"东北甜心","content_kind":"short_drama","year":2026,"poster_url":"https://img.example/sd1.webp",
					"playback_entry":{"episode_id":"av_ep_sd1","token":"av_tok_sd1","display_name":"第1集","episode_number":1,"provider_id":"official-o","resolve_required":true}
				}],
				"next_cursor":"sd_cur_2"
			}`)
		case "/v1/watch-calendar":
			_, _ = io.WriteString(w, `{
				"days":[{
					"date":"2026-12-07","weekday_label":"周一",
					"groups":{
						"series":{"preview":[{"id":"av_s1","title":"多喜一家人","content_kind":"series","heat_score":242.5}]},
						"anime":{"preview":[{"id":"av_a1","title":"吞噬星空","content_kind":"anime","heat_score":198.3}]}
					}
				}]
			}`)
		case "/v1/catalog/av_jifeng/detail":
			_, _ = io.WriteString(w, `{
				"id":"av_jifeng","work_id":"aw_jifeng","title":"疾风劲草","content_kind":"series","year":2026,
				"description":"国安战线主线剧集。","current_episode_count":7,"total_episode_count":14,
				"episode_progress_text":"更新至7集 / 共14集",
				"variants":[{"id":"av_jifeng","title":"疾风劲草 第一季","season_label":"第一季","available_episode_count":7,"episode_count":14}]
			}`)
		case "/v1/catalog/av_jifeng/episodes":
			off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			lim, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			if lim <= 0 {
				lim = 48
			}
			end := min(totalEps, off+lim)
			var list []map[string]any
			for i := off; i < end; i++ {
				n := i + 1
				list = append(list, map[string]any{
					"id": fmt.Sprintf("av_ep_%d", n), "number": n, "episode_track": "main",
					"key": fmt.Sprintf("e-%04d", n), "title": fmt.Sprintf("第%d集", n),
					"token": fmt.Sprintf("av_tok_%d", n), "playback_count": 10 + n,
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"episodes":           list,
				"episode_pagination": map[string]any{"offset": off, "limit": lim, "total_count": totalEps, "has_more": end < totalEps},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	cl := newTestClient(t, srv.URL, "")

	home, err := cl.HomeFeed(ctx, "")
	if err != nil || !home.HasMore || home.NextCursor != "cur_2" || len(home.Sections) != 1 || home.Sections[0].Cards[0].Title != "疾风劲草" {
		t.Fatalf("unexpected HomeFeed: %+v err=%v", home, err)
	}
	browse, err := cl.BrowseCatalog(ctx, BrowseQuery{Query: "仙逆"})
	if err != nil || !browse.HasMore || len(browse.Cards) != 1 || browse.Cards[0].Score != "9.1" {
		t.Fatalf("unexpected BrowseCatalog: %+v err=%v", browse, err)
	}
	sd, err := cl.ShortDramaFeed(ctx, "latest", "", 6)
	if err != nil || len(sd.Items) != 1 || sd.Items[0].Entry.Token != "av_tok_sd1" {
		t.Fatalf("unexpected ShortDramaFeed: %+v err=%v", sd, err)
	}
	daysAll, err := cl.WatchCalendar(ctx, "")
	if err != nil || len(daysAll) != 1 || len(daysAll[0].Cards) != 2 {
		t.Fatalf("WatchCalendar all: %+v err=%v", daysAll, err)
	}
	daysAnime, err := cl.WatchCalendar(ctx, "anime")
	if err != nil || len(daysAnime) != 1 || len(daysAnime[0].Cards) != 1 || daysAnime[0].Cards[0].ID != "av_a1" {
		t.Fatalf("WatchCalendar anime: %+v err=%v", daysAnime, err)
	}
	detail, err := cl.Detail(ctx, "av_jifeng")
	if err != nil || detail.CurrentEpisodeCount != 7 || detail.TotalEpisodeCount != 14 || detail.Variants[0].Remarks != "更新至7集 / 共14集" {
		t.Fatalf("unexpected Detail: %+v err=%v", detail, err)
	}
	allEps, err := cl.AllEpisodes(ctx, "av_jifeng")
	if err != nil || len(allEps) != totalEps || allEps[0].Track != "main" || allEps[totalEps-1].Number != totalEps {
		t.Fatalf("AllEpisodes count=%d err=%v", len(allEps), err)
	}
}

func TestResolvePlayableOfficialDirectDeadTrackingAndQuotaFallback(t *testing.T) {
	t.Parallel()
	var (
		anonCalls        atomic.Int32
		resolveLineCalls atomic.Int32
		quotaExhausted   atomic.Bool
		notFoundOfficial atomic.Bool
		srvURL           string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := verifyHMAC(r, defaultHMACSecret); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/users/anonymous":
			anonCalls.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "ai_movie_session", Value: "guest_auto_tok", Path: "/"})
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"user":{"id":"u_guest","display_name":"观众"}}`)
		case "/v1/playback/resolve/av_ep_tok1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":           "av_ep_tok1",
				"current_episode": map[string]any{"id": "av_ep_id1", "token": "av_ep_tok1", "display_name": "第1集", "episode_number": 1, "next_episode_token": "av_ep_tok2"},
				"line_options": []map[string]any{
					{"id": "l_m3u8", "provider_id": "mdzy", "label": "魔都资源", "url": "https://cdn.example/direct/index.m3u8", "url_kind": "m3u8", "resolve_required": false, "preference_weight": 400},
					{"id": "l_off_s", "provider_id": "bytevod-lv3", "label": "1080P-官方S", "url": "resolve://av_ticket_s", "url_kind": "resolve_ticket", "resolve_required": true, "preference_weight": 960},
					{"id": "l_off_v", "provider_id": "official-v", "label": "1080P-官方V", "url": "resolve://av_ticket_v", "url_kind": "resolve_ticket", "resolve_required": true, "preference_weight": 995},
				},
			})
		case "/v1/playback/resolve-line":
			resolveLineCalls.Add(1)
			var req struct {
				Ticket string `json:"ticket"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if quotaExhausted.Load() {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"error":{"code":"token_quota_exceeded","message":"今日可用额度已用完"}}`)
				return
			}
			if ck, err := r.Cookie("ai_movie_session"); err != nil || ck.Value == "" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"code":"playback_user_session_required","message":"登录后播放"}`)
				return
			}
			if req.Ticket == "av_ticket_v" && notFoundOfficial.Load() {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"error":{"message":"播放资源暂时不可用"}}`)
				return
			}
			w.WriteHeader(http.StatusCreated)
			if req.Ticket == "av_ticket_v" {
				_, _ = fmt.Fprintf(w, `{"line":{"id":"l_off_v","provider_id":"official-v","label":"1080P-官方V","url":"%s/v.mp4","url_kind":"mp4"}}`, srvURL)
			} else {
				_, _ = fmt.Fprintf(w, `{"line":{"id":"l_off_s","provider_id":"bytevod-lv3","label":"1080P-官方S","url":"%s/s.mp4","url_kind":"mp4"}}`, srvURL)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	ctx := context.Background()
	cl := newTestClient(t, srv.URL, "")

	// 1. Auto guest bootstrap on 401 session-required + resolves official-v.
	res1, err := cl.ResolvePlayable(ctx, "av_ep_tok1", "")
	if err != nil || res1.ProviderID != "official-v" || !res1.SniffContainerMagic || anonCalls.Load() != 1 {
		t.Fatalf("res1 = %+v err=%v anon=%d", res1, err, anonCalls.Load())
	}

	// 2. Provider dead tracking: 404 marks official-v dead so next call picks bytevod-lv3 first without retrying official-v.
	notFoundOfficial.Store(true)
	res2, err := cl.ResolvePlayable(ctx, "av_ep_tok1", "")
	if err != nil || res2.ProviderID != "bytevod-lv3" {
		t.Fatalf("res2 = %+v err=%v", res2, err)
	}
	resolveLineCalls.Store(0)
	res3, err := cl.ResolvePlayable(ctx, "av_ep_tok1", "")
	if err != nil || res3.ProviderID != "bytevod-lv3" || resolveLineCalls.Load() != 1 {
		t.Fatalf("dead provider should be demoted on next call: res3=%+v calls=%d err=%v", res3, resolveLineCalls.Load(), err)
	}

	// 3. Direct route preference.
	resDirect, err := cl.ResolvePlayable(ctx, "av_ep_tok1", "direct")
	if err != nil || resDirect.ProviderID != "mdzy" || resDirect.URLKind != "m3u8" {
		t.Fatalf("direct route = %+v err=%v", resDirect, err)
	}

	// 4. Quota exhaustion short-circuits remaining official lines after 1 failure.
	resolveLineCalls.Store(0)
	quotaExhausted.Store(true)
	resQuota, err := cl.ResolvePlayable(ctx, "av_ep_tok1", "")
	if err != nil || resQuota.ProviderID != "mdzy" || resolveLineCalls.Load() != 1 {
		t.Fatalf("quota fallback = %+v calls=%d err=%v", resQuota, resolveLineCalls.Load(), err)
	}
}

func TestGatewayRetryDanmakuStreamAISearchAndAuthPersistence(t *testing.T) {
	t.Parallel()
	const numWindows = 8
	const perWindowDelay = 40 * time.Millisecond

	var (
		homeAttempts atomic.Int32
		inFlight     atomic.Int32
		maxConc      atomic.Int32
		forceAIFail  atomic.Bool
		srvURL       string
		deltaGate    = make(chan struct{})
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			if err := verifyHMAC(r, defaultHMACSecret); err != nil {
				http.Error(w, err.Error(), http.StatusUnauthorized)
				return
			}
		}
		switch {
		case r.URL.Path == "/v1/feed/home":
			if homeAttempts.Add(1) == 1 {
				http.Error(w, `{"error":"gateway busy"}`, http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"sections":[{"id":"s1","title":"热播","cards":[{"id":"av_retry_ok","title":"重试成功"}]}]}`)
		case r.URL.Path == "/v1/danmuku/episodes/av_ep_big/source":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"status":"ready","manifestUrl":%q}`, srvURL+"/cdn/dm/manifest.json")
		case r.URL.Path == "/cdn/dm/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			var segs []map[string]any
			for i := range numWindows {
				segs = append(segs, map[string]any{"url": fmt.Sprintf("%s/cdn/dm/win_%02d.json", srvURL, i)})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"schema_version": "danmuku.manifest.v1", "timebase": "milliseconds", "segments": segs})
		case strings.HasPrefix(r.URL.Path, "/cdn/dm/win_"):
			cur := inFlight.Add(1)
			for {
				prev := maxConc.Load()
				if cur <= prev || maxConc.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer inFlight.Add(-1)
			time.Sleep(perWindowDelay)

			idxStr := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/cdn/dm/win_"), ".json")
			idx, _ := strconv.Atoi(idxStr)
			baseMs := (numWindows - idx) * 10000
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": [][]any{
					{baseMs + 500, 1, "#00FF00", "u1", fmt.Sprintf("w%02d-b", idx), fmt.Sprintf("dmc_%d_b", idx)},
					{baseMs + 100, 5, 16711680, "u2", fmt.Sprintf("w%02d-a", idx), fmt.Sprintf("dmc_%d_a", idx)},
				},
			})
		case r.URL.Path == "/v1/users/anonymous":
			http.SetCookie(w, &http.Cookie{Name: "ai_movie_session", Value: "guest_tok", Path: "/v1"})
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"user":{"id":"u_guest","display_name":"游客"}}`)
		case r.URL.Path == "/v1/users/me":
			ck, err := r.Cookie("ai_movie_session")
			if err != nil || ck.Value == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if ck.Value == "user_imported_tok" {
				_, _ = io.WriteString(w, `{"id":"u_vip","display_name":"懂片达人","authenticated":true}`)
			} else {
				_, _ = io.WriteString(w, `{"id":"u_guest","display_name":"游客","role":"guest","authenticated":false}`)
			}
		case r.URL.Path == "/v1/users/me/quota":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"used_tokens":120,"limit_tokens":5000}`)
		case r.URL.Path == "/v1/responses":
			if forceAIFail.Load() {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"error":{"code":"insufficient_quota"}}`)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"delta\":\"推荐\"}\n\n")
			if fl != nil {
				fl.Flush()
			}
			select {
			case <-deltaGate:
			case <-r.Context().Done():
				return
			}
			_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"delta\":\"《凡人修仙传》\"}\n\n")
			_, _ = io.WriteString(w, "event: response.completed\ndata: {\"response\":{\"output_text\":\"推荐《凡人修仙传》\",\"movie\":{\"cards\":[{\"id\":\"av_fanren\",\"title\":\"凡人修仙传\",\"content_kind\":\"anime\"}]}}}\n\n")
			if fl != nil {
				fl.Flush()
			}
		case r.URL.Path == "/v1/browse/catalog":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"cards":[{"id":"av_fallback","title":"星际穿越","content_kind":"movie"}],"pagination":{"page":1,"has_more":false}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	ctx := context.Background()
	profileDir := t.TempDir()
	cl := newTestClient(t, srv.URL, profileDir)

	// 503 single retry succeeds.
	hf, err := cl.HomeFeed(ctx, "")
	if err != nil || homeAttempts.Load() != 2 || hf.Sections[0].Cards[0].ID != "av_retry_ok" {
		t.Fatalf("HomeFeed 503 retry = %+v err=%v attempts=%d", hf, err, homeAttempts.Load())
	}

	// Progressive multi-window DanmakuStream.
	var batches []int
	dm, err := cl.DanmakuStream(ctx, "av_ep_big", func(batch []DanmakuItem) {
		batches = append(batches, len(batch))
	})
	if err != nil || len(dm) != numWindows*2 || len(batches) < 2 || maxConc.Load() < 2 {
		t.Fatalf("DanmakuStream len=%d batches=%v maxConc=%d err=%v", len(dm), batches, maxConc.Load(), err)
	}
	for i := 1; i < len(dm); i++ {
		if dm[i].TimeMs < dm[i-1].TimeMs {
			t.Fatalf("danmaku unsorted at %d: %v < %v", i, dm[i].TimeMs, dm[i-1].TimeMs)
		}
	}
	if dm[0].Color != 0xFF0000 || dm[0].Mode != 5 || dm[1].Color != 0x00FF00 {
		t.Fatalf("unexpected danmaku parsed colors/modes: %+v %+v", dm[0], dm[1])
	}

	// Real-time SSE AI search.
	var deltas []string
	var closedGate bool
	aiRes, err := cl.AISearch(ctx, "修仙动漫", func(chunk string) {
		deltas = append(deltas, chunk)
		if !closedGate {
			closedGate = true
			close(deltaGate)
		}
	})
	if err != nil || aiRes.Answer != "推荐《凡人修仙传》" || len(deltas) != 2 || len(aiRes.Cards) != 1 || aiRes.Cards[0].ID != "av_fanren" {
		t.Fatalf("AISearch = %+v deltas=%q err=%v", aiRes, deltas, err)
	}

	// AI search fallback on 429.
	forceAIFail.Store(true)
	fb, err := cl.AISearch(ctx, "太空电影", nil)
	if err != nil || len(fb.Cards) != 1 || fb.Cards[0].ID != "av_fallback" {
		t.Fatalf("AISearch fallback = %+v err=%v", fb, err)
	}

	// Cookie import, reload from disk, and logout.
	if err := cl.ImportCookie("foo=1; ai_movie_session=user_imported_tok; Path=/v1; HttpOnly"); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}
	sessionFile := filepath.Join(profileDir, SessionFileName)
	if _, err := os.Stat(sessionFile); err != nil {
		t.Fatalf("expected persisted session file: %v", err)
	}
	cl2 := newTestClient(t, srv.URL, profileDir)
	auth, err := cl2.AuthStatus(ctx)
	if err != nil || !auth.SignedIn || auth.IsGuest || auth.Nickname != "懂片达人" || auth.QuotaUsed != 120 || auth.QuotaMax != 5000 {
		t.Fatalf("AuthStatus after reload = %+v err=%v", auth, err)
	}
	if err := cl2.Logout(ctx); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := os.Stat(sessionFile); !os.IsNotExist(err) {
		t.Fatalf("expected session file removed on logout, err=%v", err)
	}
}

func buildTestHEVCTSSegment(videoBytesBeforeAudio int) []byte {
	const (
		pmtPID   = 0x1000
		videoPID = 0x0100
		audioPID = 0x0101
	)
	var out bytes.Buffer
	cc := map[uint16]byte{}
	writePackets := func(pid uint16, payload []byte, psi bool) {
		first := true
		for len(payload) > 0 || first {
			var pkt [188]byte
			pkt[0] = 0x47
			pkt[1] = byte((pid >> 8) & 0x1F)
			if first {
				pkt[1] |= 0x40
			}
			pkt[2] = byte(pid & 0xFF)
			c := cc[pid] & 0x0F
			cc[pid] = (c + 1) & 0x0F

			if psi && first {
				maxPay := 183
				var chunk []byte
				if len(payload) <= maxPay {
					chunk = payload
					payload = nil
				} else {
					chunk = payload[:maxPay]
					payload = payload[maxPay:]
				}
				padLen := 184 - (1 + len(chunk))
				if padLen == 0 {
					pkt[3] = 0x10 | c
					pkt[4] = 0x00
					copy(pkt[5:], chunk)
				} else {
					pkt[3] = 0x30 | c
					pkt[4] = byte(padLen - 1)
					for i := 5; i < 4+padLen; i++ {
						pkt[i] = 0xFF
					}
					pkt[4+padLen] = 0x00
					copy(pkt[5+padLen:], chunk)
				}
			} else {
				if len(payload) >= 184 {
					pkt[3] = 0x10 | c
					copy(pkt[4:], payload[:184])
					payload = payload[184:]
				} else {
					chunk := payload
					payload = nil
					padLen := 184 - len(chunk)
					pkt[3] = 0x30 | c
					pkt[4] = byte(padLen - 1)
					for i := 5; i < 4+padLen; i++ {
						pkt[i] = 0xFF
					}
					copy(pkt[4+padLen:], chunk)
				}
			}
			out.Write(pkt[:])
			first = false
			if len(payload) == 0 {
				break
			}
		}
	}

	pat := []byte{
		0x00, 0xB0, 0x0D, 0x00, 0x01, 0xC1, 0x00, 0x00,
		0x00, 0x01, byte(0xE0 | ((pmtPID >> 8) & 0x1F)), byte(pmtPID & 0xFF),
		0x00, 0x00, 0x00, 0x00,
	}
	writePackets(0x0000, pat, true)

	pmt := []byte{
		0x02, 0xB0, 0x17, 0x00, 0x01, 0xC1, 0x00, 0x00,
		byte(0xE0 | ((videoPID >> 8) & 0x1F)), byte(videoPID & 0xFF),
		0xF0, 0x00,
		0x24, byte(0xE0 | ((videoPID >> 8) & 0x1F)), byte(videoPID & 0xFF), 0xF0, 0x00,
		0x0F, byte(0xE0 | ((audioPID >> 8) & 0x1F)), byte(audioPID & 0xFF), 0xF0, 0x00,
		0x00, 0x00, 0x00, 0x00,
	}
	writePackets(pmtPID, pmt, true)

	var vElem bytes.Buffer
	vElem.Write([]byte{0x00, 0x00, 0x00, 0x01, 0x40, 0x01, 0x0C, 0x01, 0xFF, 0xFF})
	vElem.Write([]byte{0x00, 0x00, 0x00, 0x01, 0x42, 0x01, 0x01, 0x01, 0x60, 0x00, 0x00, 0x03, 0x00, 0x90, 0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00, 0x78})
	vElem.Write([]byte{0x00, 0x00, 0x00, 0x01, 0x44, 0x01, 0xC1, 0x73, 0xD1, 0x89})
	vElem.Write([]byte{0x00, 0x00, 0x00, 0x01, 0x26, 0x01})
	for vElem.Len() < videoBytesBeforeAudio {
		vElem.WriteByte(0x5A)
	}
	vPES := append([]byte{0x00, 0x00, 0x01, 0xE0, 0x00, 0x00, 0x80, 0x80, 0x05, 0x21, 0x00, 0x01, 0x00, 0x01}, vElem.Bytes()...)
	writePackets(videoPID, vPES, false)

	adtsPayload := []byte{0x21, 0x10, 0x04, 0x60, 0x8C, 0x1C}
	frameLen := 7 + len(adtsPayload)
	adts := []byte{
		0xFF, 0xF1, 0x4C,
		byte(0x80 | ((frameLen >> 11) & 0x03)),
		byte((frameLen >> 3) & 0xFF),
		byte(((frameLen & 0x07) << 5) | 0x1F),
		0xFC,
	}
	adts = append(adts, adtsPayload...)
	aPES := append([]byte{0x00, 0x00, 0x01, 0xC0, 0x00, byte(8 + len(adts)), 0x80, 0x80, 0x05, 0x21, 0x00, 0x01, 0x00, 0x01}, adts...)
	writePackets(audioPID, aPES, false)

	return out.Bytes()
}

func TestLegacyHEVCAudioProbeAndAdSpliceDemotion(t *testing.T) {
	t.Parallel()
	silentSeg := buildTestHEVCTSSegment(310 << 10)
	healthySeg := buildTestHEVCTSSegment(16 << 10)

	var (
		probeHits atomic.Int32
		fourKHits atomic.Int32
		srvURL    string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			if err := verifyHMAC(r, defaultHMACSecret); err != nil {
				http.Error(w, err.Error(), http.StatusUnauthorized)
				return
			}
		}
		switch r.URL.Path {
		case "/v1/playback/resolve/tok_49":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"current_episode": map[string]any{"id": "ep_49", "token": "tok_49", "display_name": "第49集"},
				"line_options": []map[string]any{
					{"id": "l_4k", "provider_id": "bytevod-lv5", "label": "专享4K-Y", "url": "resolve://tk_4k", "resolve_required": true, "preference_weight": 980, "quality": "4K"},
					{"id": "l_1080", "provider_id": "bytevod-lv3", "label": "1080P-官方S", "url": "resolve://tk_1080", "resolve_required": true, "preference_weight": 960, "quality": "1080P"},
					{"id": "l_yy", "provider_id": "yyzy1080", "label": "优酷", "url": srvURL + "/cdn/yyzy.m3u8", "url_kind": "m3u8", "resolve_required": false, "preference_weight": 860},
					{"id": "l_hn", "provider_id": "hongniu", "label": "红牛资源", "url": srvURL + "/cdn/hn.m3u8", "url_kind": "m3u8", "resolve_required": false, "preference_weight": 800},
				},
			})
		case "/v1/playback/resolve-line":
			w.Header().Set("Content-Type", "application/json")
			var req struct{ Ticket string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.WriteHeader(http.StatusCreated)
			switch req.Ticket {
			case "tk_4k":
				fourKHits.Add(1)
				_ = json.NewEncoder(w).Encode(map[string]any{"line": map[string]any{"id": "l_4k", "provider_id": "bytevod-lv5", "label": "专享4K-Y", "url": srvURL + "/cdn/silent_4k.m3u8", "url_kind": "m3u8", "quality": "4K"}})
			case "tk_ok_4k":
				_ = json.NewEncoder(w).Encode(map[string]any{"line": map[string]any{"id": "l_4k", "provider_id": "bytevod-lv5", "label": "专享4K-Y", "url": srvURL + "/cdn/healthy_4k.m3u8", "url_kind": "m3u8", "quality": "4K"}})
			case "tk_1080":
				_ = json.NewEncoder(w).Encode(map[string]any{"line": map[string]any{"id": "l_1080", "provider_id": "bytevod-lv3", "label": "1080P-官方S", "url": srvURL + "/cdn/1080.mp4", "url_kind": "mp4", "quality": "1080P"}})
			}
		case "/cdn/silent_4k.m3u8":
			probeHits.Add(1)
			fmt.Fprintf(w, "#EXTM3U\n#EXTINF:5.0,\n%s/cdn/silent.ts\n#EXT-X-ENDLIST\n", srvURL)
		case "/cdn/silent.ts":
			probeHits.Add(1)
			http.ServeContent(w, r, "silent.ts", time.Time{}, bytes.NewReader(silentSeg))
		case "/cdn/healthy_4k.m3u8":
			fmt.Fprintf(w, "#EXTM3U\n#EXTINF:5.0,\n%s/cdn/healthy.ts\n#EXT-X-ENDLIST\n", srvURL)
		case "/cdn/healthy.ts":
			http.ServeContent(w, r, "healthy.ts", time.Time{}, bytes.NewReader(healthySeg))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	legacy, err := NewClient(Config{BaseURL: srv.URL, Direct: true, LegacyHEVCHost: true})
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()

	ep, err := legacy.ResolveEpisode(context.Background(), "tok_49")
	if err != nil || len(ep.Lines) != 4 || ep.Lines[2].ProviderID != "hongniu" || ep.Lines[3].ProviderID != "yyzy1080" {
		t.Fatalf("expected hongniu sorted ahead of ad-spliced yyzy1080, got %+v err=%v", ep.Lines, err)
	}

	autoRes, err := legacy.ResolvePlayable(context.Background(), "tok_49", "")
	if err != nil || autoRes.ProviderID != "bytevod-lv3" || fourKHits.Load() != 0 {
		t.Fatalf("legacy auto should prefer 1080P without burning 4K ticket: %+v 4k=%d err=%v", autoRes, fourKHits.Load(), err)
	}

	prefRes, err := legacy.ResolvePlayable(context.Background(), "tok_49", "bytevod-lv5")
	if err != nil || prefRes.ProviderID != "bytevod-lv3" || probeHits.Load() < 2 {
		t.Fatalf("legacy preferred silent 4K should fall back to 1080P after TS probe: %+v probeHits=%d err=%v", prefRes, probeHits.Load(), err)
	}

	if _, err := legacy.ResolveLine(context.Background(), "tk_4k"); err == nil {
		t.Fatal("legacy ResolveLine(tk_4k) should reject silent 4K HEVC")
	}
	if okLine, err := legacy.ResolveLine(context.Background(), "tk_ok_4k"); err != nil || okLine.URLKind != "m3u8" {
		t.Fatalf("legacy ResolveLine(tk_ok_4k) should accept healthy HEVC: %+v err=%v", okLine, err)
	}
}

func TestHistoryStoreDebounceCapAndReload(t *testing.T) {
	t.Parallel()
	histPath := filepath.Join(t.TempDir(), HistoryFileName)
	store, err := NewHistoryStore(histPath)
	if err != nil {
		t.Fatalf("NewHistoryStore: %v", err)
	}
	base := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	for i := range 310 {
		store.Put(HistoryEntry{
			VariantID:   fmt.Sprintf("av_%03d", i),
			Title:       fmt.Sprintf("Work %d", i),
			PositionSec: float64(i * 5),
			UpdatedAt:   base.Add(time.Duration(i) * time.Minute),
		})
	}
	store.Put(HistoryEntry{
		VariantID:   "av_050",
		Title:       "Work 50 Updated",
		PositionSec: 999,
		UpdatedAt:   base.Add(500 * time.Minute),
	})
	if err := store.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	reloaded, err := NewHistoryStore(histPath)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	list := reloaded.List()
	if len(list) != maxHistoryEntries {
		t.Fatalf("history len = %d, want %d", len(list), maxHistoryEntries)
	}
	if list[0].VariantID != "av_050" || list[0].PositionSec != 999 {
		t.Fatalf("newest entry = %+v", list[0])
	}
	reloaded.Remove("av_050")
	if _, ok := reloaded.Get("av_050"); ok {
		t.Fatal("expected av_050 removed")
	}
}

func writeGzipResponse(t *testing.T, w http.ResponseWriter, status int, contentType, body string) {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := io.WriteString(zw, body); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Encoding", "gzip")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func TestGzipTransparentDecompressionJSONAndHTML(t *testing.T) {
	t.Parallel()
	const rotatedSecret = "f0e1d2c3b4a5968778695a4b3c2d1e0f00112233445566778899aabbccddeeff"
	var sawHTMLGzip, sawJSGzip, sawJSONGzip atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ae := strings.ToLower(r.Header.Get("Accept-Encoding"))
		if !strings.Contains(ae, "gzip") {
			t.Errorf("%s: Accept-Encoding = %q, want gzip negotiated by net/http", r.URL.Path, ae)
		}
		if strings.Contains(ae, "br") || strings.Contains(ae, "deflate") {
			t.Errorf("%s: Accept-Encoding = %q, must not advertise unsupported br/deflate", r.URL.Path, ae)
		}

		switch r.URL.Path {
		case "/":
			sawHTMLGzip.Store(true)
			writeGzipResponse(t, w, http.StatusOK, "text/html; charset=utf-8",
				`<!doctype html><html><head><script type="module" src="/assets/movie-card-runtime-GzipTest.js"></script></head><body></body></html>`)
		case "/assets/movie-card-runtime-GzipTest.js":
			sawJSGzip.Store(true)
			writeGzipResponse(t, w, http.StatusOK, "application/javascript",
				fmt.Sprintf(`const Ml="x-ai-movie-signature",Ha="%s".trim()??"";`, rotatedSecret))
		case "/v1/suggest":
			if err := verifyHMAC(r, rotatedSecret); err != nil {
				writeGzipResponse(t, w, http.StatusUnauthorized, "application/json",
					`{"error":{"message":"Invalid request signature.","code":"invalid_request_signature"}}`)
				return
			}
			sawJSONGzip.Store(true)
			writeGzipResponse(t, w, http.StatusOK, "application/json",
				`{"suggestions":[{"label":"三体","subtitle":"2023 · 剧集","target":{"variant_id":"av_santi_gzip","direct_playable":true}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cl := newTestClient(t, srv.URL, "")
	items, err := cl.Suggest(context.Background(), "三体")
	if err != nil {
		t.Fatalf("Suggest over gzip JSON+HTML failed: %v", err)
	}
	if len(items) != 1 || items[0].VariantID != "av_santi_gzip" || items[0].Label != "三体" || !items[0].Playable {
		t.Fatalf("unexpected suggestions: %+v", items)
	}
	if !sawHTMLGzip.Load() || !sawJSGzip.Load() || !sawJSONGzip.Load() {
		t.Fatalf("expected gzip exercised across HTML=%v JS=%v JSON=%v",
			sawHTMLGzip.Load(), sawJSGzip.Load(), sawJSONGzip.Load())
	}
}
