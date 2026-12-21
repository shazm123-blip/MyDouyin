//go:build !applecore && !tvcore

package core

import (
	"fmt"
	"testing"
	"time"
)

func TestXimalayaActiveTracksCappedAndClearedOnReset(t *testing.T) {
	m := &ximalayaMode{
		bundles:      newAdaptCache[xmAlbumBundle](4),
		activeTracks: map[string]string{},
		lastReport:   map[string]time.Time{},
		quotaTracks:  map[string]bool{},
	}
	for i := range 600 {
		m.setActiveTrack(fmt.Sprintf("alb-%d", i), fmt.Sprintf("tr-%d", i))
	}
	m.mu.Lock()
	count := len(m.activeTracks)
	m.mu.Unlock()
	if count > 512 {
		t.Fatalf("activeTracks grew past cap: got %d, want <= 512", count)
	}

	m.resetAccountState()
	m.mu.Lock()
	afterReset := len(m.activeTracks)
	m.mu.Unlock()
	if afterReset != 0 {
		t.Fatalf("resetAccountState did not clear activeTracks: got %d", afterReset)
	}
}

func TestDesktopProvidersImplementIdleCloser(t *testing.T) {
	type idleConnCloser interface{ CloseIdleConnections() }
	var _ idleConnCloser = (*ximalayaMode)(nil)
	var _ idleConnCloser = (*fanqieMode)(nil)
}
