package fq

import (
	"os"
	"path/filepath"
	"testing"
)

func TestServiceCacheDirSeparationAndClearCache(t *testing.T) {
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	cfg := DefaultConfig(dataDir)
	cfg.CacheDir = cacheDir
	cfg.DisableOHG = true
	cfg.DisableAppChannel = true

	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}

	// Put a chapter and a score entry; both must land under cacheDir, not dataDir.
	if err := svc.cache.PutChapter(BuiltinSourceID, "1001", "ch1", &ChapterContent{
		BookID: "1001", ItemID: "ch1", Title: "第一章", Paragraphs: []string{"hello"},
	}); err != nil {
		t.Fatal(err)
	}
	svc.scoreCache.PutBatch(map[string]string{"1001": "9.2"})

	if _, err := os.Stat(filepath.Join(cacheDir, "cache", "1001", "ch1.json")); err != nil {
		t.Fatalf("expected chapter in cacheDir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, scoreCacheFileName)); err != nil {
		t.Fatalf("expected scores in cacheDir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "cache")); !os.IsNotExist(err) {
		t.Fatalf("dataDir should not contain evictable cache/: %v", err)
	}
	if svc.CacheStats().Bytes == 0 {
		t.Fatal("expected non-zero CacheStats().Bytes")
	}

	if err := svc.ClearCache(); err != nil {
		t.Fatal(err)
	}
	if svc.CacheStats().Bytes != 0 {
		t.Fatalf("expected 0 bytes after ClearCache, got %d", svc.CacheStats().Bytes)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, scoreCacheFileName)); !os.IsNotExist(err) {
		t.Fatalf("ClearCache did not remove scoreCache file: %v", err)
	}
}
