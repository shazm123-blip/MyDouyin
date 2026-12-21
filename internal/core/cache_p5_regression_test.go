//go:build !applecore

package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"douyin/internal/assetcache"
)

func TestCatalogKeyStreamingParityWithJSONMarshal(t *testing.T) {
	cases := [][]string{
		{"catalog", "bili", "home", ""},
		{"catalog", "youtube", "author:UC<1>&2", "q=\"quoted\"\nline2"},
		{"catalog", "hongguo", "discover", "中文&<>标签", ""},
		{""},
	}
	for _, parts := range cases {
		raw, err := json.Marshal(parts)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		want := hex.EncodeToString(sum[:])
		got := catalogKey(parts...)
		if got != want {
			t.Fatalf("catalogKey(%q) = %s, want %s", parts, got, want)
		}
	}
}

func TestCatalogClearDiskUnderBarrierAndBatchPromotion(t *testing.T) {
	now := time.Unix(1700000000, 0)
	cc := newCatalogCacheWithLimit(t.TempDir(), 8<<20)
	cc.now = func() time.Time { return now }
	defer cc.disk.Close()

	cards := make([]MediaCard, 25)
	for i := range cards {
		cards[i] = MediaCard{Source: ModeHongguo, ID: fmt.Sprintf("d-%d", i), Title: fmt.Sprintf("Drama %d", i)}
	}
	key := catalogKey("feed-preview", string(ModeHongguo), "discover")
	entry := feedPreview{
		Scope:     "hg-disc",
		Saved:     now,
		Validated: now,
		Items:     cards,
	}

	// 1) Speculative publish writes manifest + batch pack into unusedLRU.
	specCtx := assetcache.Speculative(context.Background())
	if !cc.publishCompared(specCtx, ModeHongguo, key, entry, 15*time.Minute, nil, nil) {
		t.Fatal("speculative publishCompared returned false")
	}
	if st := cc.disk.Stats(); st.Unused == 0 {
		t.Fatalf("expected speculative batch + manifest in unusedLRU, got %+v", st)
	}

	// 2) Foreground publishCompared of identical page must promote BOTH manifest AND batch packs out of unusedLRU.
	if !cc.publishCompared(context.Background(), ModeHongguo, key, entry, 15*time.Minute, nil, nil) {
		t.Fatal("foreground publishCompared returned false")
	}
	if st := cc.disk.Stats(); st.Unused != 0 {
		t.Fatalf("expected foreground publishCompared to promote referenced batch packs too, got unused=%d (%+v)", st.Unused, st)
	}

	// 3) clearDisk clears both memory cache and underlying disk store atomically under publicationBarrier.
	if err := cc.clearDisk(); err != nil {
		t.Fatalf("clearDisk failed: %v", err)
	}
	if st := cc.disk.Stats(); st.Used != 0 {
		t.Fatalf("expected empty disk store after clearDisk, got %+v", st)
	}
	if _, err := cc.readSnapshot(context.Background(), ModeHongguo, key, "hg-disc"); err == nil {
		t.Fatal("expected snapshot miss after clearDisk")
	}
}

func TestResizeCacheAdvancesBudgetGenAndRemovesSplitFile(t *testing.T) {
	cacheDir := t.TempDir()
	e := &env{
		cacheDir: cacheDir,
		settings: openSettings(filepath.Join(t.TempDir(), "settings.json")),
	}
	e.thumbnails = assetcache.New(filepath.Join(cacheDir, "thumbs-v1"), assetcache.Policy{
		Limit: 64 << 20, MaxEntry: 2 << 20, Fresh: time.Hour, Retain: 24 * time.Hour,
	})
	defer e.thumbnails.Close()
	e.catalog = newCatalogCacheWithLimit(cacheDir, 32<<20)
	defer e.catalog.disk.Close()

	splitPath := filepath.Join(cacheDir, "cache-split.json")
	if err := os.WriteFile(splitPath, []byte(`{"thumbs":200,"catalogs":100}`), 0o600); err != nil {
		t.Fatal(err)
	}
	e.cacheMu.Lock()
	beforeGen := e.budgetGen
	e.cacheMu.Unlock()

	e.resizeCache()

	e.cacheMu.Lock()
	afterGen := e.budgetGen
	e.cacheMu.Unlock()
	if afterGen <= beforeGen {
		t.Fatalf("resizeCache did not advance budgetGen: before=%d after=%d", beforeGen, afterGen)
	}
	if _, err := os.Stat(splitPath); !os.IsNotExist(err) {
		t.Fatalf("resizeCache should remove cache-split.json, stat err=%v", err)
	}
}
