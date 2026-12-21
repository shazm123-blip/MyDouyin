//go:build !applecore && !tvcore

package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"douyin/internal/companion"
	"douyin/internal/fq"
)

func TestCompanionSyncFanqieSessionAndLosslessShelfMerge(t *testing.T) {
	tOlder := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	tNewer := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	// Prepare desktop-exported Fanqie session and shelf files.
	deskSessionJSON, err := fq.EncodeFileSecret(
		fq.AuthSecretKey,
		`{"cookies":{"sessionid":"desk-sess"},"user_id":"1001","nickname":"电脑书友"}`,
	)
	if err != nil {
		t.Fatal(err)
	}
	deskStore, err := fq.NewStore("", func() time.Time { return tOlder })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := deskStore.AddToShelf(fq.ShelfItem{BookID: "7300000001", SourceID: fq.BuiltinSourceID, Title: "共享书"}); err != nil {
		t.Fatal(err)
	}
	if _, err := deskStore.SetProgress(fq.ShelfItem{
		BookID:     "7300000001",
		SourceID:   fq.BuiltinSourceID,
		Title:      "共享书",
		LastItemID: "item-old",
		LastTitle:  "第1章 桌面旧进度",
		LastOrder:  1,
		LastReadAt: tOlder,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := deskStore.AddToShelf(fq.ShelfItem{BookID: "7300000002", SourceID: fq.BuiltinSourceID, Title: "桌面独有书"}); err != nil {
		t.Fatal(err)
	}
	deskShelfJSON, err := deskStore.ExportJSON()
	if err != nil {
		t.Fatal(err)
	}

	// Fake Fanqie backend fails cloud shelf so test strictly verifies local lossless merge.
	srvFQ := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	t.Cleanup(srvFQ.Close)
	old := newFQService
	newFQService = func(cfg fq.Config) (*fq.Service, error) {
		cfg.DisableOHG = true
		cfg.DisableAppChannel = true
		cfg.QPS, cfg.Burst = 1000, 1000
		cfg.WebBaseURL, cfg.SearchBaseURL = srvFQ.URL, srvFQ.URL
		cfg.HTTPClient = srvFQ.Client()
		return fq.NewService(cfg)
	}
	t.Cleanup(func() { newFQService = old })

	compSrv := companion.NewServer(companion.ServerConfig{StateDir: t.TempDir(), Name: "Desktop"}, companion.Handlers{
		Export: func(context.Context, []string) (companion.Export, error) {
			return companion.Export{Files: []companion.File{
				{Path: "Douyin/fanqie/fanqie-session.json", Data: deskSessionJSON},
				{Path: "Douyin/fanqie/fanqie-shelf.json", Data: deskShelfJSON},
			}}, nil
		},
	})
	if err := compSrv.Start(); err != nil {
		t.Fatal(err)
	}
	defer compSrv.Close()

	c := startCore(t, Config{DeviceID: "tv-fq", DeviceName: "客厅电视"})

	// Seed TV-local shelf with newer progress on 7300000001 and a TV-only book 7300000003.
	tvStore, err := fq.NewStore(filepath.Join(c.env.profileDir, "fanqie"), func() time.Time { return tNewer })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tvStore.AddToShelf(fq.ShelfItem{BookID: "7300000001", SourceID: fq.BuiltinSourceID, Title: "共享书"}); err != nil {
		t.Fatal(err)
	}
	if _, err := tvStore.SetProgress(fq.ShelfItem{
		BookID:     "7300000001",
		SourceID:   fq.BuiltinSourceID,
		Title:      "共享书",
		LastItemID: "item-new",
		LastTitle:  "第8章 电视新进度",
		LastOrder:  8,
		LastReadAt: tNewer,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tvStore.AddToShelf(fq.ShelfItem{BookID: "7300000003", SourceID: fq.BuiltinSourceID, Title: "电视独有书"}); err != nil {
		t.Fatal(err)
	}

	code, _ := compSrv.NewCode()
	if st := call(t, c, "POST", "/api/v1/companion/pair", map[string]any{"host": "127.0.0.1", "port": compSrv.Port(), "code": code}, nil); st != http.StatusOK {
		t.Fatalf("pair: HTTP %d", st)
	}
	if st := call(t, c, "POST", "/api/v1/companion/sync", nil, nil); st != http.StatusOK {
		t.Fatalf("sync: HTTP %d", st)
	}

	// Verify TV immediately reports Fanqie signed in (without entering Fanqie first).
	var authResp struct {
		Modes map[Mode]AuthState `json:"modes"`
	}
	call(t, c, "GET", "/api/v1/auth/status", nil, &authResp)
	if !authResp.Modes[ModeFanqie].SignedIn || authResp.Modes[ModeFanqie].Account != "电脑书友" {
		t.Fatalf("fanqie auth after companion sync = %+v", authResp.Modes[ModeFanqie])
	}
	sessInfo, err := os.Stat(filepath.Join(c.env.profileDir, "fanqie", "fanqie-session.json"))
	if err != nil {
		t.Fatalf("synced fanqie-session.json missing: %v", err)
	}
	if runtime.GOOS != "windows" && sessInfo.Mode().Perm() != 0o600 {
		t.Fatalf("synced session perm = %04o, want 0600", sessInfo.Mode().Perm())
	}

	// Verify lossless shelf merge: desktop-only book added, TV-only book kept, TV newer progress preserved.
	var shelf FeedPage
	call(t, c, "GET", "/api/v1/modes/fanqie/feed?channel=shelf", nil, &shelf)
	byID := make(map[string]MediaCard, len(shelf.Items))
	for _, it := range shelf.Items {
		byID[it.ID] = it
	}
	if len(byID) != 3 {
		t.Fatalf("merged shelf count = %d, items = %+v", len(byID), shelf.Items)
	}
	if byID["7300000001"].Subtitle != "读到 第8章 电视新进度" {
		t.Fatalf("TV newer progress overwritten: %+v", byID["7300000001"])
	}
	if byID["7300000002"].Title != "桌面独有书" || byID["7300000003"].Title != "电视独有书" {
		t.Fatalf("missing merged books: %+v", byID)
	}
}
