package yt

import (
	"fmt"
	"testing"
)

func TestTransCacheAndOwnersLRUEviction(t *testing.T) {
	c := New(Config{})

	// Fill transCache to capacity, touch entry 0 so entry 1 is LRU, then insert one more.
	for i := range maxTransCache {
		k := fmt.Sprintf("en\x00zh-CN\x00cue-%04d", i)
		c.transCache.Set(k, fmt.Sprintf("译-%04d", i))
	}
	k0 := "en\x00zh-CN\x00cue-0000"
	k1 := "en\x00zh-CN\x00cue-0001"
	if _, ok := c.transCache.Get(k0); !ok {
		t.Fatal("missing transCache entry k0")
	}
	kNew := "en\x00zh-CN\x00cue-new"
	c.transCache.Set(kNew, "译-new")
	if c.transCache.Len() != maxTransCache {
		t.Fatalf("transCache len = %d, want %d", c.transCache.Len(), maxTransCache)
	}
	if _, ok := c.transCache.Get(k0); !ok {
		t.Fatal("touched transCache entry was evicted")
	}
	if _, ok := c.transCache.Get(k1); ok {
		t.Fatal("LRU transCache entry was not evicted")
	}

	// Fill owners cache to capacity, touch author 0 so author 1 is LRU, then insert one more.
	for i := range maxOwnersCache {
		a := fmt.Sprintf("author-%04d", i)
		c.owners.Set(a, owner{channelID: fmt.Sprintf("UC%04d", i), avatar: "https://yt3.ggpht.com/a.jpg"})
	}
	if _, ok := c.owners.Get("author-0000"); !ok {
		t.Fatal("missing owners entry author-0000")
	}
	c.owners.Set("author-new", owner{channelID: "UCnew", avatar: "https://yt3.ggpht.com/new.jpg"})
	if c.owners.Len() != maxOwnersCache {
		t.Fatalf("owners len = %d, want %d", c.owners.Len(), maxOwnersCache)
	}
	if _, ok := c.owners.Get("author-0000"); !ok {
		t.Fatal("touched owners entry was evicted")
	}
	if _, ok := c.owners.Get("author-0001"); ok {
		t.Fatal("LRU owners entry was not evicted")
	}
}
