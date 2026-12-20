package assetcache

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"
)

func TestColdStartContainsAndFreshLoadSnapshot(t *testing.T) {
	dir := t.TempDir()
	pol := Policy{
		Limit:    4 << 20,
		MaxEntry: 1 << 20,
		Fresh:    time.Hour,
		Retain:   24 * time.Hour,
	}
	sum := sha256.Sum256([]byte("cold-start-key"))
	key := hex.EncodeToString(sum[:])

	s1 := New(dir, pol)
	if !s1.Put(key, []byte("hello-world-payload")) {
		t.Fatal("Put failed")
	}
	s1.Close()

	// Reopen on the same directory: Contains and Fresh should observe the
	// persisted snapshot immediately without requiring a prior write.
	s2 := New(dir, pol)
	defer s2.Close()
	if !s2.Contains(key) {
		t.Fatal("cold-start Contains returned false for persisted snapshot entry")
	}
	if !s2.Fresh(key) {
		t.Fatal("cold-start Fresh returned false for persisted snapshot entry")
	}
}
