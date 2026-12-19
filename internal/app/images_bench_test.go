package app

import (
	"fmt"
	"os"
	"sync/atomic"
	"testing"
)

func BenchmarkColdImagePost(b *testing.B) {
	dir := b.TempDir()
	raw := makeJPEG(160, 100)
	seed := func() {
		for i := range coverCacheMaxFiles + 1 {
			if err := os.WriteFile(coverCacheFile(dir, fmt.Sprintf("seed-%d", i), coverEdge), raw, 0o600); err != nil {
				b.Fatal(err)
			}
		}
	}
	seed()
	done := make(chan func(), 1)
	loaded := make(chan struct{}, 1)
	var fetches atomic.Int64
	im := newImages(func(string) ([]byte, error) {
		fetches.Add(1)
		return raw, nil
	}, func(fn func()) { done <- fn })
	im.cacheDir = dir
	var i int
	startReads, startWrites := coverCacheReads.Load(), coverCacheWrites.Load()
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		i++
		url := fmt.Sprintf("https://fixture.test/%d.jpg", i)
		p := &picture{loading: true}
		im.m[url] = p
		im.slots <- struct{}{}
		b.StartTimer()
		go func() {
			im.load(url, url, p, coverEdge, false, false, imageLaneMain)
			loaded <- struct{}{}
		}()
		fn := <-done
		b.StopTimer()
		fn()
		<-loaded
		if p.failed || p.bmp == nil || p.bytes != 160*100*4 {
			b.Fatal("bitmap not delivered")
		}
		im.clear()
		b.StartTimer()
	}
	if fetches.Load() != int64(b.N) {
		b.Fatal("fixture hit the disk cache")
	}
	flushCoverWrites()
	b.ReportMetric(float64(coverCacheReads.Load()-startReads)/float64(b.N), "disk-reads/op")
	b.ReportMetric(float64(coverCacheWrites.Load()-startWrites)/float64(b.N), "disk-writes/op")
	b.ReportMetric(160*100*4, "pixel-bytes")
}
