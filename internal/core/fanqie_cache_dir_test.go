//go:build !tvcore

package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"douyin/internal/fq"
)

func TestFanqieModeUsesCacheDirAndCleansLegacyProfileCache(t *testing.T) {
	profileDir := t.TempDir()
	cacheDir := t.TempDir()
	legacyFile := filepath.Join(profileDir, "fanqie", "cache", "legacy", "ch.json")
	if err := os.MkdirAll(filepath.Dir(legacyFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyFile, []byte(`{"old":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	e := &env{profileDir: profileDir, cacheDir: cacheDir}
	a, err := newFanqieMode(e)
	if err != nil {
		t.Fatal(err)
	}
	f := a.(*fanqieMode)

	if _, err := os.Stat(filepath.Join(profileDir, "fanqie", "cache")); !os.IsNotExist(err) {
		t.Fatalf("legacy profileDir fanqie/cache was not removed: %v", err)
	}
	if err := f.clearDiskCache(); err != nil {
		t.Fatal(err)
	}
	if f.diskCacheBytes() != 0 {
		t.Fatalf("expected 0 book cache bytes after clear, got %d", f.diskCacheBytes())
	}
}

func TestCatalogBookRedaction(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	svc, err := fq.NewService(fq.DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	book := &fanqieMode{e: e, svc: svc, books: newAdaptCache[fq.BookDetail](2), dirs: newAdaptCache[fq.Directory](2)}
	id := "7200000000000000101"
	uri := "https://p3-sign.byteimg.com/cover.jpg?x-signature=secret"
	book.books.put(id, fq.BookDetail{BookSummary: fq.BookSummary{Title: "测试书", BookID: id, CoverURL: uri}})
	book.dirs.put(id, fq.Directory{BookID: id, Chapters: []fq.ChapterMeta{{Title: "第一章", ItemID: "2", URL: uri, Locked: true}}})
	if _, err = book.Detail(t.Context(), DetailQuery{ID: id}); err != nil {
		t.Fatal(err)
	}
	e.catalog.disk.Close()
	e = catalogEnv(t, dir)
	book.e = e
	book.books.clear()
	book.dirs.clear()
	d, err := book.Detail(t.Context(), DetailQuery{ID: id})
	if err != nil || d.Card.Title != "测试书" || !strings.Contains(d.Card.Cover, "ck=") || strings.Contains(d.Card.Cover, "secret") || d.Routes[0].Episodes[0].Title != "第一章 🔒" {
		t.Fatal("book restart", err)
	}
}

func TestWarmFanqiePublicTabs(t *testing.T) {
	checkPublicTabs(t, map[Mode]adapter{ModeFanqie: &fanqieMode{}})
}
