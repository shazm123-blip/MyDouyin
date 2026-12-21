package assetcache

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestFreshnessCheckTracksFilesWithoutReading(t *testing.T) {
	now := time.Now()
	s := New(t.TempDir(), Policy{Limit: 1 << 20, MaxEntry: 1 << 16, Fresh: time.Hour, Retain: 24 * time.Hour, Flat: true})
	defer s.Close()
	s.now = func() time.Time { return now }
	a, b, c := strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64)
	if !s.Put(a, []byte("first")) || !s.Put(b, []byte("second")) {
		t.Fatal("fixture")
	}
	if s.FreshnessCheck([]string{a, c}) != nil || s.FreshnessCheck([]string{"invalid"}) != nil {
		t.Fatal("untracked files")
	}
	check := s.FreshnessCheck([]string{a, b})
	stats := s.Stats()
	if check == nil || !check() || !check() {
		t.Fatal("fresh group rejected")
	}
	if got := s.Stats(); got.Hits != stats.Hits || got.Writes != stats.Writes || got.Misses != stats.Misses {
		t.Fatal("check changed cache counters")
	}
	if !s.Put(c, []byte("unrelated")) || !check() {
		t.Fatal("unrelated eviction")
	}
	if !s.Put(b, []byte("second")) || check() {
		t.Fatal("replacement ignored")
	}
	check = s.FreshnessCheck([]string{a, b})
	now = now.Add(time.Hour)
	if check == nil || check() || s.FreshnessCheck([]string{a, b}) != nil {
		t.Fatal("expired group accepted")
	}
}

func TestReceiptRechecksSizeWithoutReadingOrPromoting(t *testing.T) {
	for _, flat := range []bool{true, false} {
		p := policy()
		p.Flat = flat
		p.Limit = 512 << 10
		s := New(t.TempDir(), p)
		k := key(1)
		if s.FreshFile(k) || s.FreshFile("invalid") || !s.PutContext(Speculative(t.Context()), k, make([]byte, 5000)) {
			t.Fatal("unexpected initial state")
		}
		d, _ := parseKey(k)
		path := s.pathFor(k, d, true, flat)
		prev := s.Stats()
		if !s.FreshFile(k) || prev != s.Stats() {
			t.Fatal("receipt changed object state")
		}
		// Losing a single byte does not change the billed block count.
		if err := os.Truncate(path, 5031); err != nil {
			t.Fatal(err)
		}
		if s.FreshFile(k) {
			t.Fatal("one-byte truncation reported ready")
		}
		if err := os.Truncate(path, 128); err != nil {
			t.Fatal(err)
		}
		if !s.Fresh(k) || s.FreshFile(k) {
			t.Fatal("truncation not detected")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if s.FreshFile(k) {
			t.Fatal("missing object")
		}
		s.Close()
	}
}
