package fq

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestServiceSingleflightDirectoryAndChapter(t *testing.T) {
	var dirHits, chHits atomic.Int32
	gate := make(chan struct{})
	dirEntered := make(chan struct{}, 8)
	chEntered := make(chan struct{}, 8)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/reader/directory/detail":
			dirHits.Add(1)
			select {
			case dirEntered <- struct{}{}:
			default:
			}
			<-gate
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":{"allItemIds":["101"],"chapterListWithVolume":[[{"itemId":"101","title":"第一章"}]]}}`))
		case "/reader/101":
			chHits.Add(1)
			select {
			case chEntered <- struct{}{}:
			default:
			}
			<-gate
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><script>window.__INITIAL_STATE__={"reader":{"chapterData":{"bookId":"7001","itemId":"101","title":"第一章","content":"<p>第一段正文</p>"}}};</script></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := DefaultConfig(t.TempDir())
	cfg.DisableOHG = true
	cfg.DisableAppChannel = true
	cfg.WebBaseURL = srv.URL
	cfg.HTTPClient = srv.Client()
	cfg.QPS, cfg.Burst = 100, 100
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	const workers = 5
	var wg sync.WaitGroup
	dirs := make([]*Directory, workers)
	chs := make([]*ChapterContent, workers)
	errs := make([]error, workers*2)

	for i := range workers {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			dirs[i], errs[i] = svc.Directory(t.Context(), BuiltinSourceID, "7001", false)
		}(i)
		go func(i int) {
			defer wg.Done()
			chs[i], errs[workers+i] = svc.Chapter(t.Context(), BuiltinSourceID, "7001", "101", false)
		}(i)
	}

	// Wait for each flight to enter upstream, then let all join before releasing.
	waitCh := func(name string, ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			close(gate)
			t.Fatalf("timed out waiting for %s flight", name)
		}
	}
	waitCh("dir", dirEntered)
	waitCh("chapter", chEntered)
	time.Sleep(30 * time.Millisecond)
	close(gate)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", i, err)
		}
	}
	if dirHits.Load() != 1 || chHits.Load() != 1 {
		t.Fatalf("singleflight failed to coalesce: dir=%d ch=%d", dirHits.Load(), chHits.Load())
	}
	// Mutating one caller's result must not affect another caller's clone.
	dirs[0].Chapters[0].Title = "mutated"
	if dirs[1].Chapters[0].Title == "mutated" {
		t.Fatal("Directory clones shared slice backing")
	}
	chs[0].Paragraphs[0] = "mutated"
	if chs[1].Paragraphs[0] == "mutated" {
		t.Fatal("ChapterContent clones shared slice backing")
	}
}

func TestServiceDirectoryMemLRUAndClearCache(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/reader/directory/detail" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"allItemIds":["1"],"chapterListWithVolume":[[{"itemId":"1","title":"第一章"}]]}}`))
	}))
	defer srv.Close()

	cfg := DefaultConfig(t.TempDir())
	cfg.DisableOHG = true
	cfg.DisableAppChannel = true
	cfg.CacheLimitMB = 0 // disable disk cache so hits come strictly from the 8-entry in-memory LRU
	cfg.WebBaseURL = srv.URL
	cfg.HTTPClient = srv.Client()
	cfg.QPS, cfg.Burst = 100, 100
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	// Fill 8 entries in dirMemCache.
	for i := range dirMemCacheMax {
		id := fmt.Sprintf("900%d", i)
		if _, err := svc.Directory(context.Background(), BuiltinSourceID, id, false); err != nil {
			t.Fatal(err)
		}
	}
	if hits.Load() != dirMemCacheMax {
		t.Fatalf("expected %d hits, got %d", dirMemCacheMax, hits.Load())
	}
	// Touch 9000 -> hit from memory LRU (no network), making 9001 the LRU victim.
	d0, err := svc.Directory(context.Background(), BuiltinSourceID, "9000", false)
	if err != nil || !d0.Cached || hits.Load() != dirMemCacheMax {
		t.Fatalf("expected mem LRU hit for 9000: cached=%v hits=%d err=%v", d0.Cached, hits.Load(), err)
	}
	// Insert 9th entry (9008) -> evicts 9001.
	if _, err := svc.Directory(context.Background(), BuiltinSourceID, "9008", false); err != nil {
		t.Fatal(err)
	}
	// 9000 still in memory LRU.
	if _, err := svc.Directory(context.Background(), BuiltinSourceID, "9000", false); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != dirMemCacheMax+1 {
		t.Fatalf("expected 9000 to remain in mem LRU, hits=%d", hits.Load())
	}
	// 9001 was evicted -> fetches again.
	if _, err := svc.Directory(context.Background(), BuiltinSourceID, "9001", false); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != dirMemCacheMax+2 {
		t.Fatalf("expected 9001 to be evicted and refetched, hits=%d", hits.Load())
	}
	// ClearCache clears the in-memory directory LRU as well.
	if err := svc.ClearCache(); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Directory(context.Background(), BuiltinSourceID, "9000", false); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != dirMemCacheMax+3 {
		t.Fatalf("expected ClearCache to evict mem LRU, hits=%d", hits.Load())
	}
}

func TestDiskCacheConcurrentTouchAndEvictionOffLock(t *testing.T) {
	sample := &ChapterContent{
		BookID:     "7001",
		ItemID:     "1",
		Title:      "第1章",
		Paragraphs: []string{string(bytes.Repeat([]byte("文"), 300))},
	}
	raw, _ := json.Marshal(sample)
	c, err := NewDiskCache(t.TempDir(), int64(len(raw)*4), DefaultDirectoryTTL, nil)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ch := *sample
			ch.ItemID = fmt.Sprintf("%d", i+1)
			_ = c.PutChapter(BuiltinSourceID, "7001", ch.ItemID, &ch)
			_, _, _ = c.GetChapter(BuiltinSourceID, "7001", ch.ItemID)
		}(i)
	}
	wg.Wait()

	if err := c.SetLimitBytes(int64(len(raw) * 2)); err != nil {
		t.Fatal(err)
	}
	if st := c.Stats(); st.Bytes > int64(len(raw)*2) {
		t.Fatalf("cache exceeded reduced limit: %+v", st)
	}
}

func TestDiskCacheDetachesMissingReclaimsExpiredAndCleansTempFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	clock := func() time.Time { return now }

	// Seed an orphaned temp file before startup scan.
	cacheRoot := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cacheRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(cacheRoot, ".tmp-orphan")
	if err := os.WriteFile(orphan, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}

	c, err := NewDiskCache(dir, 1<<20, time.Hour, clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("expected scanLocked to remove orphan temp file, err=%v", err)
	}

	// Put chapter and simulate external file deletion: GetChapter must detach phantom bytes.
	ch := &ChapterContent{BookID: "8001", ItemID: "1", Title: "Ch1", Paragraphs: []string{"hello"}}
	if err := c.PutChapter(BuiltinSourceID, "8001", "1", ch); err != nil {
		t.Fatal(err)
	}
	if c.Stats().Bytes == 0 {
		t.Fatal("expected non-zero stats after PutChapter")
	}
	p, err := c.chapterPath(BuiltinSourceID, "8001", "1")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := c.GetChapter(BuiltinSourceID, "8001", "1"); err != nil || ok {
		t.Fatalf("expected miss after external removal, ok=%v err=%v", ok, err)
	}
	if st := c.Stats(); st.Bytes != 0 || st.Files != 0 {
		t.Fatalf("expected phantom bytes detached, got %+v", st)
	}

	// Put directory and advance past TTL: GetDirectory must evict the expired file and reclaim quota.
	if err := c.PutDirectory(BuiltinSourceID, "8001", &Directory{BookID: "8001", FetchedAt: now}); err != nil {
		t.Fatal(err)
	}
	if c.Stats().Bytes == 0 {
		t.Fatal("expected non-zero stats after PutDirectory")
	}
	now = now.Add(2 * time.Hour)
	if _, ok, err := c.GetDirectory(BuiltinSourceID, "8001"); err != nil || ok {
		t.Fatalf("expected expired directory miss, ok=%v err=%v", ok, err)
	}
	if st := c.Stats(); st.Bytes != 0 || st.Files != 0 {
		t.Fatalf("expected expired directory removed from stats, got %+v", st)
	}
}
