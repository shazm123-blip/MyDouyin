package fq

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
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
	svc.scoreCache.Flush()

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

func TestScoreCacheNegativeBatchPruningAndClearFencing(t *testing.T) {
	dir := t.TempDir()
	sc := newBookScoreCache(dir, time.Now)
	negBatch := make(map[string]string, scoreCacheMaxEntries+40)
	for i := range scoreCacheMaxEntries + 40 {
		negBatch[fmt.Sprintf("neg-%d", i)] = ""
	}
	sc.PutBatch(negBatch)
	sc.mu.Lock()
	negCount := len(sc.neg)
	sc.mu.Unlock()
	if negCount > scoreCacheMaxEntries {
		t.Fatalf("negative-only PutBatch exceeded scoreCacheMaxEntries: got %d, want <= %d", negCount, scoreCacheMaxEntries)
	}

	sc.PutBatch(map[string]string{"pos-1": "9.5"})
	if err := sc.Clear(); err != nil {
		t.Fatalf("scoreCache Clear failed: %v", err)
	}
	if _, ok := sc.Get("pos-1"); ok {
		t.Fatal("expected cache miss after scoreCache Clear")
	}
	if _, err := os.Stat(filepath.Join(dir, scoreCacheFileName)); !os.IsNotExist(err) {
		t.Fatalf("expected scoreCache file removed after Clear: %v", err)
	}
}
