//go:build !applecore

package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"douyin/internal/hub"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestStartWithTVProfile(t *testing.T) {
	c, err := Start(t.TempDir(), t.TempDir(), Config{
		EnabledModes:   TVProfileModes,
		DisablePlugins: true,
		DisableWebView: true,
		PreserveEnv:    true,
	})
	if err != nil {
		t.Fatalf("Start TV profile: %v", err)
	}
	defer c.Stop()

	if !testingTVCore && c.Plugins() == nil {
		t.Fatalf("expected embedded dongpian registry when ModeDongpian is in TVProfileModes")
	}

	var dpChannels struct {
		Channels []ChannelTab `json:"channels"`
	}
	if status := call(t, c, "GET", "/api/v1/modes/dongpian/channels", nil, &dpChannels); status != http.StatusOK {
		t.Fatalf("GET /modes/dongpian/channels status = %d", status)
	}
	hasVariety := false
	for _, ch := range dpChannels.Channels {
		if ch.ID == "variety" {
			hasVariety = true
		}
	}
	if !hasVariety {
		t.Fatalf("dongpian channels missing variety: %+v", dpChannels.Channels)
	}

	var settings Settings
	if status := call(t, c, "GET", "/api/v1/settings", nil, &settings); status != http.StatusOK {
		t.Fatalf("GET /settings status = %d", status)
	}
	if settings.Danmaku || !settings.OLEDBlack || !settings.TVBoxLocalT3 {
		t.Fatalf("fresh TV profile defaults = %+v, want Danmaku=false OLEDBlack=true TVBoxLocalT3=true", settings)
	}

	var list struct {
		Modes []ModeInfo `json:"modes"`
	}
	if status := call(t, c, "GET", "/api/v1/modes", nil, &list); status != http.StatusOK {
		t.Fatalf("GET /modes status = %d", status)
	}
	got := make([]Mode, 0, len(list.Modes))
	for _, m := range list.Modes {
		got = append(got, m.ID)
	}
	if !slices.Equal(got, TVProfileModes) {
		t.Fatalf("TV profile modes = %v, want %v", got, TVProfileModes)
	}

	for _, disabled := range []Mode{ModeFanqie, ModeXimalaya, ModeDouyin, ModeTikTok, ModeLive} {
		var body map[string]any
		if status := call(t, c, "GET", "/api/v1/modes/"+string(disabled)+"/channels", nil, &body); status != http.StatusNotFound {
			t.Errorf("disabled mode %s channels status = %d, want 404", disabled, status)
		}
	}

	var market struct {
		Plugins []MarketPlugin `json:"plugins"`
	}
	if status := call(t, c, "GET", "/api/v1/plugins/market", nil, &market); status != http.StatusOK {
		t.Fatalf("GET /plugins/market status = %d, want 200", status)
	}
	if len(market.Plugins) != 0 {
		t.Fatalf("GET /plugins/market len = %d, want 0 when DisablePlugins is true", len(market.Plugins))
	}

	// History should filter out disabled modes (such as Apple-only Fanqie/Ximalaya synced via WebDAV).
	c.env.hub.Record(hub.Item{Source: hubSource(ModeFanqie), ID: "book-1", Title: "小说"})
	c.env.hub.Record(hub.Item{Source: hubSource(ModeXimalaya), ID: "album-1", Title: "有声书"})
	c.env.hub.Record(hub.Item{Source: hubSource(ModeBili), ID: "BV1xx411c7mD", Title: "B站视频"})
	c.env.hub.Record(hub.Item{Source: hubSource(ModeTVBox), ID: "vod-1", Title: "影视剧"})
	var hist struct {
		Items []MediaCard `json:"items"`
	}
	if status := call(t, c, "GET", "/api/v1/hub/history", nil, &hist); status != http.StatusOK {
		t.Fatalf("GET /history status = %d", status)
	}
	for _, it := range hist.Items {
		if it.Source == ModeFanqie || it.Source == ModeXimalaya {
			t.Errorf("TV profile leaked disabled source in history: %s", it.Source)
		}
	}
	if len(hist.Items) != 2 {
		t.Fatalf("TV history count = %d, want 2", len(hist.Items))
	}
}

func TestStartWithAppleProfilePreservesEnv(t *testing.T) {
	origHome := os.Getenv("HOME")
	c, err := Start(t.TempDir(), t.TempDir(), Config{
		EnabledModes:   AppleProfileModes,
		DisablePlugins: true,
		DisableWebView: true,
		PreserveEnv:    true,
	})
	if err != nil {
		t.Fatalf("Start Apple profile: %v", err)
	}
	defer c.Stop()

	if gotHome := os.Getenv("HOME"); gotHome != origHome {
		t.Fatalf("PreserveEnv mutated HOME from %q to %q", origHome, gotHome)
	}

	var list struct {
		Modes []ModeInfo `json:"modes"`
	}
	if status := call(t, c, "GET", "/api/v1/modes", nil, &list); status != http.StatusOK {
		t.Fatalf("GET /modes status = %d", status)
	}
	got := make([]Mode, 0, len(list.Modes))
	for _, m := range list.Modes {
		got = append(got, m.ID)
	}
	if !slices.Equal(got, AppleProfileModes) {
		t.Fatalf("Apple profile modes = %v, want %v", got, AppleProfileModes)
	}

	for _, disabled := range []Mode{ModeTVBox, ModeRenren, ModeDouyin, ModeTikTok, ModeLive, ModeDongpian} {
		var body map[string]any
		if status := call(t, c, "GET", "/api/v1/modes/"+string(disabled)+"/channels", nil, &body); status != http.StatusNotFound {
			t.Errorf("disabled mode %s channels status = %d, want 404", disabled, status)
		}
	}

	c.env.hub.Record(hub.Item{Source: hubSource(ModeTVBox), ID: "vod-1", Title: "电视影视"})
	c.env.hub.Record(hub.Item{Source: hubSource(ModeFanqie), ID: "book-1", Title: "番茄小说"})
	c.env.hub.Record(hub.Item{Source: hubSource(ModeXimalaya), ID: "album-1", Title: "喜马拉雅"})
	var hist struct {
		Items []MediaCard `json:"items"`
	}
	if status := call(t, c, "GET", "/api/v1/hub/history", nil, &hist); status != http.StatusOK {
		t.Fatalf("GET /history status = %d", status)
	}
	for _, it := range hist.Items {
		if it.Source == ModeTVBox || it.Source == ModeRenren {
			t.Errorf("Apple profile leaked TV-only source in history: %s", it.Source)
		}
	}
	if len(hist.Items) != 2 {
		t.Fatalf("Apple history count = %d, want 2", len(hist.Items))
	}
}

func TestDisableWebViewAllowsSpiderBridgeOnly(t *testing.T) {
	c, err := Start(t.TempDir(), t.TempDir(), Config{
		EnabledModes:   TVProfileModes,
		DisablePlugins: true,
		DisableWebView: true,
		PreserveEnv:    true,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	wsURL := "ws" + strings.TrimPrefix(c.Info().APIBaseURL, "http") + "/api/v1/native/bridge?token=" + c.Info().Token
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial bridge: %v", err)
	}
	defer conn.CloseNow()

	// Wait until bridge registers the connection.
	deadline := time.Now().Add(2 * time.Second)
	for !c.env.bridge.Connected() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !c.env.bridge.Connected() {
		t.Fatalf("bridge did not connect")
	}
	if c.env.bridge.WebViewConnected() {
		t.Fatalf("WebViewConnected must be false when DisableWebView is true")
	}

	// webview.eval must be rejected immediately before touching the socket.
	if _, err := c.env.bridge.Call(ctx, "webview.eval", map[string]any{"url": "https://example.com"}); err == nil {
		t.Fatalf("expected error for webview.eval when DisableWebView is true")
	} else {
		var ce *Error
		if !errors.As(err, &ce) || ce.Code != "unsupported" {
			t.Fatalf("expected unsupported error, got %v", err)
		}
	}

	// Non-webview calls (such as TVBox local SpiderJar) must still work over the bridge.
	go func() {
		var req bridgeRequest
		if err := wsjson.Read(ctx, conn, &req); err != nil {
			return
		}
		_ = wsjson.Write(ctx, conn, bridgeReply{
			ID:     req.ID,
			Result: json.RawMessage(`{"ok":true}`),
		})
	}()

	raw, err := c.env.bridge.Call(ctx, "spider.home", map[string]any{"siteKey": "demo"})
	if err != nil {
		t.Fatalf("spider.home failed with DisableWebView: %v", err)
	}
	if string(raw) != `{"ok":true}` {
		t.Fatalf("spider.home result = %s, want {\"ok\":true}", raw)
	}
}

func TestStartRejectsUnknownEnabledMode(t *testing.T) {
	_, err := Start(t.TempDir(), t.TempDir(), Config{
		EnabledModes: []Mode{"not_a_mode"},
		PreserveEnv:  true,
	})
	if err == nil {
		t.Fatalf("expected error for unknown enabled mode")
	}
}
