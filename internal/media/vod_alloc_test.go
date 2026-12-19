package media

import (
	"bytes"
	"sync"
	"testing"
)

func cachedSpan(size int) *vodRouteCache {
	c := newVODCachePool(16<<20, 8<<20, vodCacheChunkSize).newRoute(2 << 20)
	c.put(0, bytes.Repeat([]byte{0x6a}, size))
	return c
}

func TestVODCachedReadAllocation(t *testing.T) {
	c := cachedSpan(1 << 20)
	defer c.Close()
	dst := make([]byte, 1<<20)
	for _, size := range []int{4096, 1 << 20} {
		allocations := testing.AllocsPerRun(50, func() {
			r := vodHybridReader{cache: c, end: (1 << 20) - 1}
			if n, err := r.Read(dst[:size]); err != nil || n != size || dst[size-1] != 0x6a {
				t.Fatalf("read %d: %d %v", size, n, err)
			}
		})
		if allocations > 0 {
			t.Errorf("%d-byte cached read: %.1f allocations, want zero", size, allocations)
		}
	}
}

func TestVODCachedReadBoundaryAndLifetime(t *testing.T) {
	c := cachedSpan((256 << 10) + 7)
	c.put(512<<10, []byte("other island"))
	r := vodHybridReader{cache: c, pos: (256 << 10) - 5, end: (1 << 20) - 1}
	var dst [64]byte
	if n, err := r.Read(dst[:]); n != 12 || err != nil {
		t.Fatalf("hole read: n=%d err=%v", n, err)
	}
	r = vodHybridReader{cache: c, pos: 3, end: 5}
	if n, err := r.Read(dst[:]); n != 3 || err != nil {
		t.Fatalf("range limit: n=%d err=%v", n, err)
	}
	c.pool.clearAll()
	c.put(0, make([]byte, 256<<10))
	c.Close()
	if !bytes.Equal(dst[:12], bytes.Repeat([]byte{0x6a}, 12)) || dst[12] != 0 {
		t.Fatalf("unexpected bytes after eviction: %x", dst)
	}
}

func BenchmarkVODCachedRead(b *testing.B) {
	for _, tc := range []struct {
		name            string
		size, available int
	}{
		{"32KiB", 32 << 10, 1 << 20}, {"256KiB", 256 << 10, 1 << 20}, {"1MiB", 1 << 20, 1 << 20}, {"fragment", 1 << 20, 17},
	} {
		b.Run(tc.name, func(b *testing.B) {
			c := cachedSpan(tc.available)
			defer c.Close()
			dst := make([]byte, tc.size)
			b.ReportAllocs()
			b.SetBytes(int64(min(tc.size, tc.available)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				r := vodHybridReader{cache: c, end: (1 << 20) - 1}
				if n, err := r.Read(dst); err != nil || n != min(tc.size, tc.available) {
					b.Fatalf("%d %v", n, err)
				}
			}
		})
	}
}

func TestVODCacheReadDuringTrim(t *testing.T) {
	c := cachedSpan(1 << 20)
	defer c.Close()
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			for range 100 {
				data := c.readPrefix(0, make([]byte, 32768))
				for _, v := range data {
					if v != 0x6a {
						t.Errorf("invalid cached byte %d", v)
						return
					}
				}
			}
		})
	}
	src := bytes.Repeat([]byte{0x6a}, 1<<20)
	for range 20 {
		c.pool.clearAll()
		c.put(0, src)
	}
	wg.Wait()
}

// Model short reads of a hot range while another range in the same pool is filled.
func BenchmarkVODConcurrentReadWrite(b *testing.B) {
	c := cachedSpan(1 << 20)
	defer c.Close()
	src := bytes.Repeat([]byte{0x3a}, 32<<10)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		dst := make([]byte, len(src))
		for i := 0; pb.Next(); i++ {
			if i%8 == 7 {
				// Alternate disjoint writes in a separate chunk.
				c.put((1<<20)+int64((i/8)%2)*(64<<10), src)
				continue
			}
			r := vodHybridReader{cache: c, end: (1 << 20) - 1}
			if n, err := r.Read(dst); n != len(dst) || err != nil || dst[0] != 0x6a {
				b.Errorf("bad cache read: %d %v", n, err)
				return
			}
		}
	})
}
