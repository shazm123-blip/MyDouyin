package core

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"douyin/internal/hub"
)

func TestDeleteCacheEndpointClearsPoolsAndPreservesUserData(t *testing.T) {
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	c, err := Start(dataDir, cacheDir, Config{
		EnabledModes:   []Mode{ModeBili, ModeFanqie},
		DisablePlugins: true,
		DisableWebView: true,
		PreserveEnv:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()

	// Seed durable user data (history + settings).
	c.env.hub.Record(hub.Item{Source: hub.Bili, ID: "BV1keep", Title: "Keep Me", WatchedAt: time.Now()})

	// Seed evictable disk caches: thumbnail, catalog page, legacy recommendations, yt-js, fanqie book cache.
	if !c.env.thumbnails.Put(catalogKey("thumb-seed"), []byte("img")) {
		t.Fatal("seed thumbnail")
	}
	if !c.env.catalog.disk.Put(catalogKey("page-seed"), []byte("page")) {
		t.Fatal("seed page")
	}
	for _, rel := range []string{
		filepath.Join("recommendations", "legacy.json"),
		filepath.Join("yt-js", "player.js"),
		filepath.Join("fanqie", "cache", "b1", "ch1.json"),
	} {
		full := filepath.Join(cacheDir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("cached-bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Verify initial usage includes all three classes.
	var usage map[string]int64
	if status := call(t, c, http.MethodGet, "/api/v1/cache/usage", nil, &usage); status != http.StatusOK {
		t.Fatalf("usage status = %d", status)
	}
	if usage["thumbnailBytes"] == 0 || usage["pageBytes"] == 0 || usage["bookCacheBytes"] == 0 {
		t.Fatalf("expected non-zero usage across pools, got %+v", usage)
	}

	// 1) Invalid scope returns 400.
	if status := call(t, c, http.MethodDelete, "/api/v1/cache?scope=unknown", nil, nil); status != http.StatusBadRequest {
		t.Fatalf("invalid scope status = %d, want 400", status)
	}

	// 2) Scoped clear ("covers") wipes thumbnails only.
	usage = nil
	if status := call(t, c, http.MethodDelete, "/api/v1/cache?scope=covers", nil, &usage); status != http.StatusOK {
		t.Fatalf("clear covers status = %d", status)
	}
	if usage["thumbnailBytes"] != 0 || usage["pageBytes"] == 0 || usage["bookCacheBytes"] == 0 {
		t.Fatalf("scoped covers clear affected wrong pools: %+v", usage)
	}

	// 3) Full clear ("all") wipes remaining caches & legacy dirs, preserving durable hub history.
	usage = nil
	if status := call(t, c, http.MethodDelete, "/api/v1/cache?scope=all", nil, &usage); status != http.StatusOK {
		t.Fatalf("clear all status = %d", status)
	}
	if usage["usedBytes"] != 0 || usage["pageBytes"] != 0 || usage["thumbnailBytes"] != 0 || usage["bookCacheBytes"] != 0 {
		t.Fatalf("clear all left cached bytes: %+v", usage)
	}
	for _, rel := range []string{"recommendations", "yt-js", "fanqie"} {
		if _, err := os.Stat(filepath.Join(cacheDir, rel)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed, err=%v", rel, err)
		}
	}
	if _, ok := c.env.hub.Get(hub.Bili, "BV1keep"); !ok {
		t.Fatal("clearCache wiped durable hub history")
	}
}

func TestAdaptiveCacheSplitPersistsAcrossRestartsAndResetsOnResize(t *testing.T) {
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	size := defaultCacheMiB(runtime.GOOS)
	defCovers, defPages := cacheShares(runtime.GOOS, size)
	step := (defCovers + defPages) / 20 &^ 4095
	shiftedCovers := defCovers - step
	shiftedPages := defPages + step

	saveCacheShares(cacheDir, size, shiftedCovers, shiftedPages)

	c, err := Start(dataDir, cacheDir, Config{
		EnabledModes:   []Mode{ModeBili},
		DisablePlugins: true,
		DisableWebView: true,
		PreserveEnv:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()

	if got := c.env.thumbnails.Limit(); got != shiftedCovers {
		t.Fatalf("thumbnails limit = %d, want persisted %d", got, shiftedCovers)
	}
	if got := c.env.catalog.disk.Limit(); got != shiftedPages {
		t.Fatalf("catalog disk limit = %d, want persisted %d", got, shiftedPages)
	}

	// Disabling adaptive cache resets limits and removes persisted split file.
	if status := call(t, c, http.MethodPut, "/api/v1/settings", map[string]any{"adaptiveCache": false}, nil); status != http.StatusOK {
		t.Fatalf("settings status = %d", status)
	}
	if got := c.env.thumbnails.Limit(); got != defCovers {
		t.Fatalf("thumbnails limit after reset = %d, want default %d", got, defCovers)
	}
	if _, err := os.Stat(cacheSplitPath(cacheDir)); !os.IsNotExist(err) {
		t.Fatalf("cache-split.json should be removed on reset, err=%v", err)
	}
}

func TestClearCacheScopesPreservePosterURLsAndAdaptiveSplit(t *testing.T) {
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	size := defaultCacheMiB(runtime.GOOS)
	defCovers, defPages := cacheShares(runtime.GOOS, size)
	step := (defCovers + defPages) / 20 &^ 4095
	shiftedCovers := defCovers - step
	shiftedPages := defPages + step
	saveCacheShares(cacheDir, size, shiftedCovers, shiftedPages)

	c, err := Start(dataDir, cacheDir, Config{
		EnabledModes:   []Mode{ModeBili, ModeHongguo},
		DisablePlugins: true,
		DisableWebView: true,
		PreserveEnv:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()

	// Seed posterURLs and a yt-js auxiliary file.
	posterKey := publicPosterKey(ModeHongguo, "123456")
	c.env.posterURLs.put(posterKey, "https://p3-novel.byteimg.com/origin/hg.jpg")
	jsPath := filepath.Join(cacheDir, "yt-js", "base.js")
	if err := os.MkdirAll(filepath.Dir(jsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jsPath, []byte("var player=1;"), 0o600); err != nil {
		t.Fatal(err)
	}

	var usage map[string]int64
	if status := call(t, c, http.MethodGet, "/api/v1/cache/usage", nil, &usage); status != http.StatusOK {
		t.Fatalf("usage status = %d", status)
	}
	if usage["auxCacheBytes"] == 0 || usage["usedBytes"] < usage["auxCacheBytes"] {
		t.Fatalf("expected yt-js counted in auxCacheBytes and usedBytes, got %+v", usage)
	}

	// Scoped covers clear must retain posterURLs so visible Hongguo/Fanqie/Ximalaya
	// cards can re-fetch directly without per-card detail API repair storms.
	if status := call(t, c, http.MethodDelete, "/api/v1/cache?scope=covers", nil, nil); status != http.StatusOK {
		t.Fatalf("clear covers status = %d", status)
	}
	if got, ok := c.env.posterURLs.get(posterKey); !ok || got == "" {
		t.Fatal("scoped covers clear wiped posterURLs")
	}

	// Full cache clear must NOT reset the learned adaptive split.
	if status := call(t, c, http.MethodDelete, "/api/v1/cache?scope=all", nil, nil); status != http.StatusOK {
		t.Fatalf("clear all status = %d", status)
	}
	if got := c.env.thumbnails.Limit(); got != shiftedCovers {
		t.Fatalf("clear all reset adaptive thumbnails limit: got %d, want %d", got, shiftedCovers)
	}
	if _, err := os.Stat(cacheSplitPath(cacheDir)); err != nil {
		t.Fatalf("clear all unexpectedly removed cache-split.json: %v", err)
	}
}
