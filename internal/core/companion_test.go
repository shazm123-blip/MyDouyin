//go:build !applecore

package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"douyin/internal/companion"
)

func TestOverlappingSyncsKeepNewestSnapshot(t *testing.T) {
	var mu sync.Mutex
	exports := 0
	firstHeld := make(chan struct{})
	release := make(chan struct{})
	srv := companion.NewServer(companion.ServerConfig{StateDir: t.TempDir(), Name: "PC"}, companion.Handlers{
		Export: func(context.Context, []string) (companion.Export, error) {
			mu.Lock()
			exports++
			n := exports
			mu.Unlock()
			if n == 1 {
				close(firstHeld)
				<-release
			}
			return companion.Export{Files: []companion.File{
				{Path: "Douyin/bilibili-session.json", Data: fmt.Appendf(nil, `{"SESSDATA":"snapshot-%d"}`, n)},
			}}, nil
		},
	})
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	c := startCore(t, Config{DeviceID: "tv", DeviceName: "TV"})
	events := dialWS(t, c, "/api/v1/events")
	code, _ := srv.NewCode()
	if st := call(t, c, "POST", "/api/v1/companion/pair", map[string]any{"host": "127.0.0.1", "port": srv.Port(), "code": code}, nil); st != 200 {
		t.Fatalf("pair: %d", st)
	}
	<-firstHeld // the core's own sync after pairing has the older snapshot
	synced := make(chan int, 1)
	go func() { synced <- call(t, c, "POST", "/api/v1/companion/sync", nil, nil) }() // the TV app's sync
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := exports
		mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(release)
	if st := <-synced; st != 200 {
		t.Fatalf("sync: %d", st)
	}
	readEvent(t, events, EvToast) // the pairing's own sync has finished
	mu.Lock()
	want := fmt.Sprintf(`{"SESSDATA":"snapshot-%d"}`, exports)
	mu.Unlock()
	if got, err := os.ReadFile(filepath.Join(c.env.profileDir, "bilibili-session.json")); err != nil || string(got) != want {
		t.Fatalf("session after overlapping syncs = %s, %v; want %s", got, err, want)
	}
}

func TestCompanionPairMessage(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("dial tcp: %w", syscall.EHOSTUNREACH), "无路由"},
		{errors.New("connect: no route to host"), "无路由"},
		{errors.New("connect: EHOSTUNREACH"), "无路由"},
		{errors.New("connect: connection refused"), "拒绝连接"},
		{errors.New("read tcp: i/o timeout"), "超时"},
	} {
		got := companionPairMessage(tc.err)
		for _, part := range []string{tc.want, "同一局域网", "VPN", "AP 隔离", "实体网卡"} {
			if !strings.Contains(got, part) {
				t.Errorf("%v: missing %q in %q", tc.err, part, got)
			}
		}
	}
	if got := companionPairMessage(errors.New("配对码已过期")); got != "配对码已过期" {
		t.Errorf("non-network failure changed: %q", got)
	}
}

func TestCompPairHostPortAndAutoProbe(t *testing.T) {
	srv := companion.NewServer(companion.ServerConfig{StateDir: t.TempDir(), Name: "书房电脑"}, companion.Handlers{})
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	t.Run("inline host:port splits port", func(t *testing.T) {
		c := startCore(t, Config{DeviceID: "tv-inline", DeviceName: "TV"})
		code, _ := srv.NewCode()
		var out struct {
			Paired   bool   `json:"paired"`
			PeerName string `json:"peerName"`
		}
		st := call(t, c, "POST", "/api/v1/companion/pair", map[string]any{
			"host": fmt.Sprintf("127.0.0.1:%d", srv.Port()),
			"port": 0,
			"code": code,
		}, &out)
		if st != http.StatusOK || !out.Paired || out.PeerName != "书房电脑" {
			t.Fatalf("pair with host:port = %d %+v", st, out)
		}
	})

	t.Run("port=0 probes host for live port", func(t *testing.T) {
		c := startCore(t, Config{DeviceID: "tv-probe", DeviceName: "TV"})
		probedHost := ""
		c.comp.probeHost = func(_ context.Context, host string, _ time.Duration) (companion.Peer, error) {
			probedHost = host
			return companion.Peer{ID: "p1", Name: "书房电脑", Host: host, Port: srv.Port()}, nil
		}
		code, _ := srv.NewCode()
		var out struct {
			Paired bool `json:"paired"`
		}
		st := call(t, c, "POST", "/api/v1/companion/pair", map[string]any{
			"host": "127.0.0.1",
			"port": 0,
			"code": code,
		}, &out)
		if st != http.StatusOK || !out.Paired || probedHost != "127.0.0.1" {
			t.Fatalf("pair with port=0 = %d %+v probed=%q", st, out, probedHost)
		}
	})

	t.Run("port=0 probe failure returns guidance", func(t *testing.T) {
		c := startCore(t, Config{DeviceID: "tv-probe-fail", DeviceName: "TV"})
		c.comp.probeHost = func(_ context.Context, _ string, _ time.Duration) (companion.Peer, error) {
			return companion.Peer{}, companion.ErrProbeTimeout
		}
		var out struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		st := call(t, c, "POST", "/api/v1/companion/pair", map[string]any{
			"host": "192.168.31.88",
			"port": 0,
			"code": "123456",
		}, &out)
		if st != http.StatusBadGateway || out.Error.Code != "pair_failed" || !strings.Contains(out.Error.Message, "IP:端口") ||
			!strings.Contains(out.Error.Message, "超时") || !strings.Contains(out.Error.Message, "AP 隔离") {
			t.Fatalf("probe fail = %d %+v", st, out)
		}
	})

	t.Run("invalid port returns 400", func(t *testing.T) {
		c := startCore(t, Config{DeviceID: "tv-bad-port", DeviceName: "TV"})
		st := call(t, c, "POST", "/api/v1/companion/pair", map[string]any{
			"host": "192.168.31.88:99999",
			"port": 0,
			"code": "123456",
		}, nil)
		if st != http.StatusBadRequest {
			t.Fatalf("bad port status = %d, want 400", st)
		}
	})
}

func TestCompanionProxyOnlyFillsEmptyDevice(t *testing.T) {
	c := startCore(t, Config{DeviceID: "phone-proxy"})
	const desktop = "http://192.168.1.2:7890"
	snap := companionSnapshot{PeerID: "A", Settings: companionDesktopSettings{
		HasSettings: true, ProxyURL: desktop, TikTokRegion: "JP",
	}}
	apply := func(s companionSnapshot, proxy, region string) {
		t.Helper()
		if err := c.applyCompanionSnapshot(s); err != nil {
			t.Fatal(err)
		}
		if got := c.env.settings.Get(); got.ProxyURL != proxy || got.TikTokRegion != region {
			t.Fatalf("unexpected proxy or region after applying %s", s.PeerID)
		}
	}
	apply(snap, desktop, "JP")
	apply(companionSnapshot{PeerID: "B"}, desktop, "JP")
	files := []companion.File{{Path: "Douyin/settings.json", Data: []byte(`{"proxyUrl":"http://192.168.1.3:8080","tiktokRegion":"US"}`)}}
	if _, err := c.importFiles(files); err != nil {
		t.Fatal(err)
	}
	if got := c.env.settings.Get(); got.ProxyURL != desktop || got.TikTokRegion != "US" {
		t.Fatal("direct import should keep the existing proxy and sync the region")
	}
	if st := call(t, c, "PUT", "/api/v1/settings", map[string]string{"proxyUrl": ""}, nil); st != http.StatusOK {
		t.Fatalf("clear proxy: %d", st)
	}
	apply(companionSnapshot{PeerID: "C", Settings: companionDesktopSettings{HasSettings: true, TikTokRegion: "SG"}}, "", "SG")
	apply(snap, desktop, "JP")
}

func TestCompanionSyncPreservesTTSConfigOnDisk(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	srvTTS := companion.NewServer(companion.ServerConfig{StateDir: t.TempDir(), Name: "NAS-TTS"}, companion.Handlers{
		Export: func(context.Context, []string) (companion.Export, error) {
			return companion.Export{Files: []companion.File{
				{
					Path: "Douyin/settings.json",
					Data: []byte(`{
						"tiktokRegion": "JP",
						"tts": {"provider":"openai","apiUrl":"https://tts.nas.local/v1","apiKey":"sk-nas-tts","model":"tts-1","voice":"nova"},
						"fqTTS": {"provider":"openai","openAIBaseURL":"https://tts.nas.local/v1","openAIModel":"tts-1","openAIVoice":"nova"}
					}`),
				},
			}}, nil
		},
	})
	if err := srvTTS.Start(); err != nil {
		t.Fatal(err)
	}
	defer srvTTS.Close()

	srvNoTTS := companion.NewServer(companion.ServerConfig{StateDir: t.TempDir(), Name: "PC-NoTTS"}, companion.Handlers{
		Export: func(context.Context, []string) (companion.Export, error) {
			return companion.Export{Files: []companion.File{
				{Path: "Douyin/settings.json", Data: []byte(`{"tiktokRegion":"US"}`)},
			}}, nil
		},
	})
	if err := srvNoTTS.Start(); err != nil {
		t.Fatal(err)
	}
	defer srvNoTTS.Close()

	c := startCore(t, Config{DeviceID: "tv-tts", DeviceName: "客厅电视"})
	events := dialWS(t, c, "/api/v1/events")

	// Seed an unrelated key in <profileDir>/settings.json to prove companion sync preserves it.
	settingsPath := filepath.Join(c.env.profileDir, "settings.json")
	if err := writeFileAtomic(settingsPath, []byte(`{"customLocal":"keep-me"}`)); err != nil {
		t.Fatal(err)
	}

	codeA, _ := srvTTS.NewCode()
	var pairA struct {
		PeerID string `json:"peerId"`
	}
	if st := call(t, c, "POST", "/api/v1/companion/pair", map[string]any{"host": "127.0.0.1", "port": srvTTS.Port(), "code": codeA}, &pairA); st != http.StatusOK {
		t.Fatalf("pair A: %d", st)
	}
	_ = readEvent(t, events, EvToast)

	readSettingsDoc := func() map[string]any {
		t.Helper()
		raw, err := os.ReadFile(settingsPath)
		if err != nil {
			t.Fatalf("read %s: %v", settingsPath, err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("unmarshal %s: %v (%s)", settingsPath, err, raw)
		}
		return doc
	}

	doc := readSettingsDoc()
	if doc["customLocal"] != "keep-me" {
		t.Fatalf("unrelated key lost: %+v", doc)
	}
	ttsObj, _ := doc["tts"].(map[string]any)
	fqTTSObj, _ := doc["fqTTS"].(map[string]any)
	if ttsObj["apiUrl"] != "https://tts.nas.local/v1" || ttsObj["apiKey"] != "sk-nas-tts" || ttsObj["voice"] != "nova" {
		t.Fatalf("synced tts = %+v", ttsObj)
	}
	if fqTTSObj["openAIBaseURL"] != "https://tts.nas.local/v1" || fqTTSObj["openAIModel"] != "tts-1" || fqTTSObj["openAIVoice"] != "nova" {
		t.Fatalf("synced fqTTS = %+v", fqTTSObj)
	}

	// Switch to companion without TTS -> clears companion-managed tts/fqTTS while keeping customLocal.
	codeB, _ := srvNoTTS.NewCode()
	if st := call(t, c, "POST", "/api/v1/companion/pair", map[string]any{"host": "127.0.0.1", "port": srvNoTTS.Port(), "code": codeB}, nil); st != http.StatusOK {
		t.Fatalf("pair B: %d", st)
	}
	_ = readEvent(t, events, EvToast)

	doc = readSettingsDoc()
	if doc["customLocal"] != "keep-me" {
		t.Fatalf("unrelated key lost after switch to B: %+v", doc)
	}
	if _, hasTTS := doc["tts"]; hasTTS {
		t.Fatalf("stale tts remained after switching to no-TTS companion: %+v", doc)
	}
	if _, hasFQTTS := doc["fqTTS"]; hasFQTTS {
		t.Fatalf("stale fqTTS remained after switching to no-TTS companion: %+v", doc)
	}

	// Shut down srvTTS and switch back offline via cached snapshot -> TTS restored!
	srvTTS.Close()
	if st := call(t, c, "POST", "/api/v1/companion/activate", map[string]any{"peerId": pairA.PeerID}, nil); st != http.StatusOK {
		t.Fatalf("offline activate A: %d", st)
	}
	doc = readSettingsDoc()
	ttsObj, _ = doc["tts"].(map[string]any)
	if ttsObj["apiUrl"] != "https://tts.nas.local/v1" || ttsObj["voice"] != "nova" {
		t.Fatalf("tts not restored on offline snapshot switch: %+v", doc)
	}
}
