package fq

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScoreCacheCoalescesWritesUntilFlush(t *testing.T) {
	dir := t.TempDir()
	sc := newBookScoreCache(dir, time.Now)
	sc.PutBatch(map[string]string{"1001": "9.1"})
	sc.PutBatch(map[string]string{"1002": "9.4"})

	// Pending write is debounced; Flush persists all coalesced entries cleanly.
	sc.Flush()
	path := filepath.Join(dir, scoreCacheFileName)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected flushed score cache file: %v", err)
	}

	reloaded := newBookScoreCache(dir, time.Now)
	if got := reloaded.GetScore("1001"); got != "9.1" {
		t.Fatalf("reloaded 1001 = %q, want 9.1", got)
	}
	if got := reloaded.GetScore("1002"); got != "9.4" {
		t.Fatalf("reloaded 1002 = %q, want 9.4", got)
	}
}
