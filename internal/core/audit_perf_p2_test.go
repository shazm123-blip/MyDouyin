package core

import (
	"path/filepath"
	"strconv"
	"testing"
)

func TestHiddenStoreEnforcesUpperBound(t *testing.T) {
	h := openHidden(filepath.Join(t.TempDir(), "hidden.json"))
	for i := range maxHiddenEntries + 5 {
		h.hide("bili:" + strconv.Itoa(i))
	}
	h.mu.Lock()
	got := len(h.at)
	h.mu.Unlock()
	if got > maxHiddenEntries {
		t.Fatalf("hiddenStore size = %d, want <= %d", got, maxHiddenEntries)
	}
}
