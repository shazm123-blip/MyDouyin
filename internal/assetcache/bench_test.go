package assetcache

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func benchPolicy(limit int64) Policy {
	return Policy{
		Limit:    limit,
		MaxEntry: 2 << 20,
		Fresh:    7 * 24 * time.Hour,
		Retain:   30 * 24 * time.Hour,
	}
}

// seedDirect writes valid checksummed files directly without per-file fsync
// during benchmark setup, then opens/closes a Store once so any persistent
// index is materialized before timing begins.
func seedDirect(tb testing.TB, dir string, n, payloadSize int, limit int64, sharded bool) {
	tb.Helper()
	payload := make([]byte, payloadSize)
	for i := range payload {
		payload[i] = byte(i*31 + 7)
	}
	if sharded {
		for b := range 256 {
			if err := os.MkdirAll(filepath.Join(dir, fmt.Sprintf("%02x", b)), 0o700); err != nil {
				tb.Fatal(err)
			}
		}
	}
	for i := range n {
		k := key(i + 1)
		payload[0] = byte(i)
		payload[1] = byte(i >> 8)
		buf := append(checksum(k, payload), payload...)
		p := filepath.Join(dir, k)
		if sharded {
			p = filepath.Join(dir, k[:2], k)
		}
		if err := os.WriteFile(p, buf, 0o600); err != nil {
			tb.Fatal(err)
		}
	}
	s := New(dir, benchPolicy(limit))
	_ = s.Stats()
	s.Close()
}

// BenchmarkColdIndexLoad10K measures restart index initialization (first Stats)
// with 10,000 persisted entries.
func BenchmarkColdIndexLoad10K(b *testing.B) {
	const (
		n           = 10000
		payloadSize = 2048
		limit       = int64(n+2000) * 4096
	)
	dir := b.TempDir()
	seedDirect(b, dir, n, payloadSize, limit, true)
	b.ResetTimer()
	for range b.N {
		s := New(dir, benchPolicy(limit))
		st := s.Stats()
		if st.Used != int64(n)*4096 {
			b.Fatalf("expected Used=%d, got %+v", int64(n)*4096, st)
		}
		b.StopTimer()
		s.Close()
		b.StartTimer()
	}
}

// BenchmarkColdIndexLoad10K_Flat measures restart index initialization in Flat mode
// (used by catalog-v2) with 10,000 persisted entries.
func BenchmarkColdIndexLoad10K_Flat(b *testing.B) {
	const (
		n           = 10000
		payloadSize = 2048
		limit       = int64(n+2000) * 4096
	)
	p := benchPolicy(limit)
	p.Flat = true
	dir := b.TempDir()
	seedDirect(b, dir, n, payloadSize, limit, false)
	b.ResetTimer()
	for range b.N {
		s := New(dir, p)
		st := s.Stats()
		if st.Used != int64(n)*4096 {
			b.Fatalf("expected Used=%d, got %+v", int64(n)*4096, st)
		}
		b.StopTimer()
		s.Close()
		b.StartTimer()
	}
}

// BenchmarkEvictionTrim10K measures triggering a 90% -> 75% trim over 10,000 entries.
func BenchmarkEvictionTrim10K(b *testing.B) {
	const (
		n           = 10000
		payloadSize = 2048 // 4096 charged block per entry
		limit       = int64(n) * 4096
	)
	payload := make([]byte, payloadSize)
	for range b.N {
		b.StopTimer()
		dir := b.TempDir()
		fill := int(limit * 9 / 10 / 4096)
		seedDirect(b, dir, fill, payloadSize, limit, true)
		s := New(dir, benchPolicy(limit))
		_ = s.Stats()
		b.StartTimer()
		if !s.Put(key(fill+10), payload) {
			b.Fatalf("trimming Put failed")
		}
		b.StopTimer()
		if st := s.Stats(); st.Evictions == 0 {
			b.Fatalf("expected evictions, got %+v", st)
		}
		s.Close()
	}
}

// BenchmarkConcurrentReadHit measures parallel local cache hits over 2,000 16 KiB entries.
func BenchmarkConcurrentReadHit(b *testing.B) {
	const (
		n           = 2000
		payloadSize = 16 << 10
		limit       = int64(n+500) * (32 << 10)
	)
	dir := b.TempDir()
	seedDirect(b, dir, n, payloadSize, limit, true)
	s := New(dir, benchPolicy(limit))
	defer s.Close()
	_ = s.Stats()
	keys := make([]string, n)
	for i := range n {
		keys[i] = key(i + 1)
	}
	var seq atomic.Uint64
	ctx := context.Background()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			k := keys[seq.Add(1)%n]
			data, err := s.Get(ctx, k, nil)
			if err != nil || len(data) != payloadSize {
				b.Errorf("Get(%s) = %d, %v", k, len(data), err)
				return
			}
		}
	})
	b.StopTimer()
}

// BenchmarkReadUnderBackgroundWrite measures foreground read hits while a background
// writer continuously persists new 16 KiB entries (simulating warmup vs foreground UI).
func BenchmarkReadUnderBackgroundWrite(b *testing.B) {
	const (
		n           = 1000
		payloadSize = 16 << 10
		limit       = 256 << 20
	)
	dir := b.TempDir()
	seedDirect(b, dir, n, payloadSize, limit, true)
	s := New(dir, benchPolicy(limit))
	defer s.Close()
	_ = s.Stats()
	keys := make([]string, n)
	for i := range n {
		keys[i] = key(i + 1)
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, payloadSize)
		for i := n + 1; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			buf[0] = byte(i)
			buf[1] = byte(i >> 8)
			s.Put(key(i), buf)
		}
	}()

	var seq atomic.Uint64
	ctx := context.Background()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			k := keys[seq.Add(1)%n]
			if _, err := s.Get(ctx, k, nil); err != nil {
				b.Errorf("Get(%s): %v", k, err)
				return
			}
		}
	})
	b.StopTimer()
	close(stop)
	<-done
}

// BenchmarkPutThroughput measures steady-state Put throughput with 16 KiB entries.
func BenchmarkPutThroughput(b *testing.B) {
	const payloadSize = 16 << 10
	dir := b.TempDir()
	s := New(dir, benchPolicy(512<<20))
	defer s.Close()
	payload := make([]byte, payloadSize)
	b.ResetTimer()
	for i := range b.N {
		k := fmt.Sprintf("%064x", i+1)
		payload[0] = byte(i)
		payload[1] = byte(i >> 8)
		if !s.Put(k, payload) {
			b.Fatalf("Put %d failed", i)
		}
	}
	b.StopTimer()
}

// Multiple views decoding the same public cover at different sizes.
func BenchmarkSharedReadHit(b *testing.B) {
	s := New(b.TempDir(), benchPolicy(16<<20))
	defer s.Close()
	k := key(1)
	const size = 128 << 10
	if !s.Put(k, make([]byte, size)) {
		b.Fatal("seed")
	}
	ctx := context.Background()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if data, err := s.Get(ctx, k, nil); err != nil || len(data) != size {
				b.Errorf("Get = %d, %v", len(data), err)
				return
			}
		}
	})
	b.StopTimer()
}
