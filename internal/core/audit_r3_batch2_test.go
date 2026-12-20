//go:build !applecore

package core

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"douyin/internal/fq"
)

func TestWebdavHTTPUsesDirectTransportWithTimeout(t *testing.T) {
	if webdavHTTP == nil {
		t.Fatal("webdavHTTP is nil")
	}
	if webdavHTTP.Timeout <= 0 || webdavHTTP.Timeout != webdavTimeout {
		t.Fatalf("webdavHTTP.Timeout = %v, want %v", webdavHTTP.Timeout, webdavTimeout)
	}
	tr, ok := webdavHTTP.Transport.(*http.Transport)
	if !ok || tr == nil {
		t.Fatalf("webdavHTTP.Transport = %T, want *http.Transport", webdavHTTP.Transport)
	}
	if tr.Proxy != nil {
		t.Fatal("webdavHTTP.Transport.Proxy should be nil for direct LAN WebDAV")
	}
}

func TestModesImplementIdleCloser(t *testing.T) {
	type idleConnCloser interface{ CloseIdleConnections() }
	var _ idleConnCloser = (*biliMode)(nil)
	var _ idleConnCloser = (*ytMode)(nil)
	var _ idleConnCloser = (*ximalayaMode)(nil)
	var _ idleConnCloser = (*renrenMode)(nil)
	var _ idleConnCloser = (*tvboxMode)(nil)
	var _ idleConnCloser = (*fanqieMode)(nil)
}

func TestFQDiskCacheConcurrentReadWrite(t *testing.T) {
	cache, err := fq.NewDiskCache(t.TempDir(), 4<<20, time.Hour, time.Now)
	if err != nil {
		t.Fatalf("NewDiskCache: %v", err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 12; i++ {
				itemID := fmt.Sprintf("ch_%d_%d", id, i)
				ch := fq.ChapterContent{
					SourceID:   fq.BuiltinSourceID,
					BookID:     "1001",
					ItemID:     itemID,
					Title:      "Chapter " + itemID,
					Paragraphs: []string{"line 1", "line 2"},
				}
				if err := cache.PutChapter(fq.BuiltinSourceID, "1001", itemID, &ch); err != nil {
					t.Errorf("PutChapter(%s): %v", itemID, err)
					return
				}
				got, ok, err := cache.GetChapter(fq.BuiltinSourceID, "1001", itemID)
				if err != nil || !ok || got.Title != ch.Title || len(got.Paragraphs) != 2 {
					t.Errorf("GetChapter(%s) = (%+v, %v, %v), want match", itemID, got, ok, err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}
