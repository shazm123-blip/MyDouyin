package tts

import (
	"os"
	"sync"
	"testing"
	"time"
)

func TestCacheLRUEvictionAndThrottledChtimes(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	c, err := NewCache(t.TempDir(), 12, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Put("b1", "i1", "p", "v", "mp3", "t1", []byte("12345")); err != nil {
		t.Fatal(err)
	}
	now = now.Add(10 * time.Second)
	if err := c.Put("b1", "i2", "p", "v", "mp3", "t2", []byte("67890")); err != nil {
		t.Fatal(err)
	}
	p1 := c.entryPathLocked("b1", "i1", CacheKey("p", "v", "mp3", "t1"), "mp3")
	beforeInfo, err := os.Stat(p1)
	if err != nil {
		t.Fatal(err)
	}

	// Read t1 within 1 minute: promotes LRU in memory, throttles os.Chtimes.
	now = now.Add(20 * time.Second)
	if got, ok := c.Get("b1", "i1", "p", "v", "mp3", "t1"); !ok || string(got) != "12345" {
		t.Fatalf("Get t1 = %q, %v", got, ok)
	}
	midInfo, err := os.Stat(p1)
	if err != nil {
		t.Fatal(err)
	}
	if !midInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("expected Chtimes throttled within 1m: %v -> %v", beforeInfo.ModTime(), midInfo.ModTime())
	}

	// Put t3 (5 bytes -> total 15 > 12): t2 must be evicted, t1 must survive.
	now = now.Add(time.Second)
	if err := c.Put("b1", "i3", "p", "v", "mp3", "t3", []byte("abcde")); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Get("b1", "i2", "p", "v", "mp3", "t2"); ok {
		t.Fatal("expected t2 (LRU) evicted")
	}
	// Advance past 1 minute and read t1: should refresh mtime on disk.
	now = now.Add(2 * time.Minute)
	if _, ok := c.Get("b1", "i1", "p", "v", "mp3", "t1"); !ok {
		t.Fatal("expected t1 to survive LRU eviction")
	}
	afterInfo, err := os.Stat(p1)
	if err != nil {
		t.Fatal(err)
	}
	if !afterInfo.ModTime().After(beforeInfo.ModTime()) {
		t.Fatalf("expected Chtimes after 1m interval: %v vs %v", afterInfo.ModTime(), beforeInfo.ModTime())
	}
}

func TestCacheConcurrentGetClearDisableRace(t *testing.T) {
	c, err := NewCache(t.TempDir(), 4096, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Put("b1", "i1", "p", "v", "mp3", "hello", []byte("audio-bytes")); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 50 {
				_, _ = c.Get("b1", "i1", "p", "v", "mp3", "hello")
			}
		})
	}
	wg.Go(func() {
		for i := range 20 {
			if i%2 == 0 {
				_ = c.Clear()
			} else {
				_ = c.Put("b1", "i1", "p", "v", "mp3", "hello", []byte("audio-bytes"))
			}
		}
	})
	wg.Wait()
	if err := c.SetLimitBytes(0); err != nil {
		t.Fatal(err)
	}
	if st := c.Stats(); st.Enabled || st.Bytes != 0 || st.Files != 0 {
		t.Fatalf("expected clean disabled stats, got %+v", st)
	}
}
