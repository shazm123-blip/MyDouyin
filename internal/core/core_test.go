package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"douyin/internal/assetcache"
	"douyin/internal/hub"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func startCore(t *testing.T, cfg Config) *Core {
	t.Helper()
	c, err := Start(t.TempDir(), t.TempDir(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c
}

// call does an API request and decodes the answer into out (nil skips).
func call(t *testing.T, c *Core, method, path string, body any, out any) int {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.Info().APIBaseURL+path, rd)
	req.Header.Set("Authorization", "Bearer "+c.Info().Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	return resp.StatusCode
}

func dialWS(t *testing.T, c *Core, path string) *websocket.Conn {
	t.Helper()
	u := strings.Replace(c.Info().APIBaseURL, "http://", "ws://", 1) + path + "?token=" + c.Info().Token
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return conn
}

func readEvent(t *testing.T, conn *websocket.Conn, typ string) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		var ev struct {
			Type    string         `json:"type"`
			Payload map[string]any `json:"payload"`
		}
		if err := wsjson.Read(ctx, conn, &ev); err != nil {
			t.Fatalf("waiting for %s: %v", typ, err)
		}
		if ev.Type == typ {
			return ev.Payload
		}
	}
}

func TestAPIRequiresTheTokenAndAnswersTheEnvelope(t *testing.T) {
	c := startCore(t, Config{})
	resp, err := http.Get(c.Info().APIBaseURL + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Error Error `json:"error"`
	}
	json.NewDecoder(resp.Body).Decode(&env)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || env.Error.Code != "unauthorized" || env.Error.Action != ActionNone {
		t.Fatalf("no token: %d %+v", resp.StatusCode, env.Error)
	}
	if len(c.Info().Token) != 64 || !strings.HasPrefix(c.Info().MediaBaseURL, "http://127.0.0.1:") {
		t.Fatalf("info = %+v", c.Info())
	}
	var health map[string]any
	if call(t, c, "GET", "/api/v1/health", nil, &health) != 200 || health["ok"] != true {
		t.Fatalf("health = %v", health)
	}
	var ms struct{ Modes []ModeInfo }
	call(t, c, "GET", "/api/v1/modes", nil, &ms)
	want := []Mode{ModeTVBox, ModeBili, ModeHongguo, ModeRenren, ModeYouTube, ModeDouyin, ModeTikTok, ModeLive, ModeFanqie, ModeXimalaya}
	if !testingAppleCore {
		want = append(want, ModeDongpian)
		if !testingTVCore {
			want = append(want, ModeWeread)
		}
	}
	if len(ms.Modes) != len(want) {
		t.Fatalf("modes = %+v", ms.Modes)
	}
	for i, mode := range want {
		if ms.Modes[i].ID != mode {
			t.Fatalf("mode %d = %s, want %s", i, ms.Modes[i].ID, mode)
		}
		if (mode == ModeTVBox && ms.Modes[i].AccentColor != "#0EA5E9") || (mode == ModeWeread && ms.Modes[i].AccentColor != "#1B6FF2") {
			t.Fatalf("unexpected accent %+v", ms.Modes[i])
		}
	}
	if st := call(t, c, "GET", "/api/v1/modes/nope/feed", nil, &env); st != 404 || env.Error.Code != "not_found" {
		t.Fatalf("unknown mode: %d %+v", st, env.Error)
	}
}

// After a restart only the mode opened is built; a saved login of another
// mode still shows in the mode list and the accounts (#8).
func TestSavedLoginShowsBeforeModeIsOpened(t *testing.T) {
	c := startCore(t, Config{})
	path := filepath.Join(filepath.Dir(c.env.profileDir), "Douyin", "cookies.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`[{"name":"sessionid","value":"fixture"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	var ms struct{ Modes []ModeInfo }
	call(t, c, "GET", "/api/v1/modes", nil, &ms)
	for _, m := range ms.Modes {
		if m.SignedIn != (!testingAppleCore && !testingTVCore && m.ID == ModeDouyin) {
			t.Fatalf("%s signedIn = %v", m.ID, m.SignedIn)
		}
	}
	var auth struct{ Modes map[Mode]AuthState }
	call(t, c, "GET", "/api/v1/auth/status", nil, &auth)
	if auth.Modes[ModeDouyin].SignedIn == (testingAppleCore || testingTVCore) || auth.Modes[ModeBili].SignedIn {
		t.Fatalf("auth = %+v", auth.Modes)
	}
	if c.modes[ModeBili].loaded() != nil {
		t.Fatal("listing logins built a mode never signed in")
	}
}

func TestCacheUsage(t *testing.T) {
	c := startCore(t, Config{})
	check := func(want int64) {
		t.Helper()
		var usage map[string]int64
		status := call(t, c, http.MethodGet, "/api/v1/cache/usage", nil, &usage)
		if got, ok := usage["usedBytes"]; status != http.StatusOK || !ok || got != want {
			t.Fatalf("cache usage: status %d, got %v, want %d bytes", status, usage, want)
		}
	}
	check(0)
	if !c.env.thumbnails.Put(catalogKey("image"), []byte("image")) ||
		!c.env.catalog.disk.Put(catalogKey("page"), make([]byte, 5000)) {
		t.Fatal("could not populate disk caches")
	}
	// The quota charges whole 4 KiB blocks, including the checksum.
	check(3 * 4096)
	if err := c.env.catalog.disk.Clear(); err != nil {
		t.Fatal(err)
	}
	check(4096)
	if !c.env.catalog.disk.PutContext(assetcache.Speculative(t.Context()), catalogKey("warm"), []byte("unused")) {
		t.Fatal("seed")
	}
	var usage map[string]int64
	call(t, c, http.MethodGet, "/api/v1/cache/usage", nil, &usage)
	if usage["usedBytes"] != 8192 || usage["pageBytes"] != 4096 || usage["thumbnailBytes"] != 4096 || usage["unusedPrefetchBytes"] != 4096 {
		t.Fatal(usage)
	}
	if _, err := c.env.catalog.disk.Get(t.Context(), catalogKey("warm"), nil); err != nil {
		t.Fatal(err)
	}
	call(t, c, http.MethodGet, "/api/v1/cache/usage", nil, &usage)
	if usage["usedBytes"] != 8192 || usage["unusedPrefetchBytes"] != 0 {
		t.Fatal(usage)
	}
}

func TestSettingsPatchAndProxyValidation(t *testing.T) {
	c := startCore(t, Config{})
	var s Settings
	call(t, c, "PUT", "/api/v1/settings", map[string]any{"danmakuArea": 0.5, "tiktokRegion": "JP"}, &s)
	if s.DanmakuArea != 0.5 || s.TikTokRegion != "JP" || !s.AutoNext {
		t.Fatalf("patched = %+v", s)
	}
	var env struct{ Error Error }
	if st := call(t, c, "PUT", "/api/v1/settings", map[string]any{"proxyUrl": "ftp://x"}, &env); st != 400 {
		t.Fatalf("bad proxy accepted: %d", st)
	}
	call(t, c, "GET", "/api/v1/settings", nil, &s)
	if s.ProxyURL != "" || s.DanmakuArea != 0.5 {
		t.Fatalf("after a rejected patch: %+v", s)
	}
}

// Danmaku can be held to a few rows on a big TV screen (#748).
func TestSettingsDanmakuLines(t *testing.T) {
	c := startCore(t, Config{})
	var s Settings
	call(t, c, "GET", "/api/v1/settings", nil, &s)
	if s.DanmakuLines != 0 {
		t.Fatalf("default danmakuLines = %d, want 0 (fill the area)", s.DanmakuLines)
	}
	call(t, c, "PUT", "/api/v1/settings", map[string]any{"danmakuLines": 2}, &s)
	for _, bad := range []int{-1, 99} {
		if st := call(t, c, "PUT", "/api/v1/settings", map[string]any{"danmakuLines": bad}, nil); st != 400 {
			t.Fatalf("danmakuLines %d: HTTP %d, want 400", bad, st)
		}
	}
	call(t, c, "GET", "/api/v1/settings", nil, &s)
	if s.DanmakuLines != 2 {
		t.Fatalf("danmakuLines = %d, want 2", s.DanmakuLines)
	}
}

func jsonString(s string) string { b, _ := json.Marshal(s); return string(b) }

func TestOfflineProgressStoresPartWithoutOpeningAdapter(t *testing.T) {
	c := startCore(t, Config{})
	card := MediaCard{Source: ModeHongguo, ID: "offline-test", Title: "离线"}
	p := ProgressReport{Card: card, EpisodeIndex: 1, EpisodeID: "second", PositionSec: 43, DurationSec: 150, LocalOnly: true}
	if call(t, c, "POST", "/api/v1/play/progress", p, nil) != 200 || c.lazyModeOf(ModeHongguo).loaded() != nil {
		t.Fatal("offline progress should only update the hub")
	}
	items := c.env.hub.Recent(0)
	if len(items) != 1 || items[0].Episode != 2 || items[0].Progress != 43*time.Second {
		t.Fatalf("offline history: %+v", items)
	}
}

func TestProgressGoesToHistoryAndDeleteHidesIt(t *testing.T) {
	c := startCore(t, Config{})
	card := MediaCard{Source: ModeBili, ID: "BV1xx411c7mD", Title: "标题", Cover: c.env.ImageURL(ModeBili, "https://i0.hdslb.com/a.jpg")}
	call(t, c, "POST", "/api/v1/play/progress", ProgressReport{Card: card, PositionSec: 145, DurationSec: 620}, nil)
	var h struct{ Items []MediaCard }
	call(t, c, "GET", "/api/v1/hub/history?limit=10", nil, &h)
	if len(h.Items) != 1 || h.Items[0].ProgressSec != 145 || h.Items[0].WatchedAt == nil ||
		!strings.Contains(h.Items[0].Cover, "/api/v1/image?") || !strings.Contains(h.Items[0].Cover, "hdslb.com") {
		t.Fatalf("history = %+v", h.Items)
	}
	if got := c.env.hub.Recent(0)[0].Cover; got != "https://i0.hdslb.com/a.jpg" {
		t.Fatalf("hub keeps %q, want the site's cover", got)
	}
	call(t, c, "DELETE", "/api/v1/hub/history?source=bili&id=BV1xx411c7mD", nil, nil)
	call(t, c, "GET", "/api/v1/hub/history", nil, &h)
	if len(h.Items) != 0 {
		t.Fatalf("after delete: %+v", h.Items)
	}
}

func TestHistoryFiltersUnknownHubSources(t *testing.T) {
	c := startCore(t, Config{})
	now := time.Now()
	c.env.hub.RecordBatch([]hub.Item{
		{Source: hub.Source("manga"), ID: "9001", Title: "漫画", WatchedAt: now},
		{Source: hub.Fanqie, ID: "src:mysrc:7001", Title: "自定义书源", WatchedAt: now},
		{Source: hub.Douyin, ID: "7300000000000000001", Title: "抖音视频", WatchedAt: now.Add(-time.Minute)},
	})
	for _, path := range []string{"/api/v1/hub/history", "/api/v1/hub/history?limit=1"} {
		var h struct{ Items []MediaCard }
		if st := call(t, c, "GET", path, nil, &h); st != http.StatusOK {
			t.Fatalf("%s: status %d", path, st)
		}
		if len(h.Items) != 1 || h.Items[0].Source != ModeDouyin || h.Items[0].ID != "7300000000000000001" {
			t.Fatalf("%s: items = %+v, want only douyin item", path, h.Items)
		}
	}
}

func BenchmarkMergedHistory(b *testing.B) {
	c, err := Start(b.TempDir(), b.TempDir(), Config{})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(c.Stop)
	const total = 1000
	base := time.Now()
	items := make([]hub.Item, total)
	for i := range items {
		src := hubSource(modes[i%len(modes)])
		if i%4 == 0 {
			src = hub.Source("fanqie")
		}
		items[i] = hub.Item{
			Source:    src,
			ID:        fmt.Sprintf("item-%d", i),
			Title:     fmt.Sprintf("title-%d", i),
			WatchedAt: base.Add(-time.Duration(i) * time.Second),
		}
	}
	c.env.hub.RecordBatch(items)
	if err := c.env.hub.Flush(); err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		got := c.mergedHistory(ctx)
		if len(got) == 0 {
			b.Fatal("empty mergedHistory")
		}
	}
}

// TestCompanionPairSyncAndHandoff pairs the core with a real desktop
// companion server: the pairing brings the desktop's sessions, settings and
// history over, and the TV plays the episode named by the desktop's handoff.
// A live play releases every older live session; a KeepLive play keeps a
// live grid of up to maxMultiLiveSessions and releases the oldest beyond it.
func TestLivePlayKeepsAGridOnlyWithKeepLive(t *testing.T) {
	for _, tc := range []struct {
		name     string
		keepLive bool
		rooms    int
		released []string
	}{
		{"default", false, 3, []string{"room-1", "room-2"}},
		{"keepLive grid of 4", true, 4, nil},
		{"keepLive 5th", true, 5, []string{"room-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := startCore(t, Config{})
			var mu sync.Mutex
			var released []string
			c.modes[ModeLive] = &lazyMode{a: &stubLiveAdapter{
				playFn: func(ctx context.Context, scope *PlayScope, req PlayRequest) (PlaySession, error) {
					scope.OnRelease(func() {
						mu.Lock()
						released = append(released, req.ID)
						mu.Unlock()
					})
					return PlaySession{ID: req.ID, IsLive: true, StreamURL: "http://127.0.0.1/" + req.ID}, nil
				},
			}}
			for i := 1; i <= tc.rooms; i++ {
				req := PlayRequest{Source: ModeLive, ID: fmt.Sprintf("room-%d", i), KeepLive: tc.keepLive}
				if code := call(t, c, "POST", "/api/v1/play", req, nil); code != http.StatusOK {
					t.Fatalf("play %s: HTTP %d", req.ID, code)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(released, tc.released) {
				t.Fatalf("released %v, want %v", released, tc.released)
			}
		})
	}
}

// On iOS Start takes the process's HOME as it is, so dataDir must be the
// os.UserConfigDir() the packages write under: Application Support. darwin
// resolves os.UserConfigDir() as ios does.
func TestIOSDataDirMustBeApplicationSupport(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "ios" {
		t.Skip("os.UserConfigDir() follows HOME only on darwin and ios")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support")
	other := filepath.Join(home, "Documents")
	for _, d := range []string{support, other} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkIOSDataDir(support); err != nil {
		t.Fatalf("Application Support rejected: %v", err)
	}
	if err := checkIOSDataDir(other); err == nil {
		t.Fatal("dataDir outside Application Support accepted")
	}
}
