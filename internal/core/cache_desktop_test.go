//go:build !applecore && !tvcore

package core

import (
	"fmt"
	"testing"
	"time"
)

func TestCursorPagesClearFencesStaleGeneration(t *testing.T) {
	cp := newCursorPages[string]()
	cp.mu.Lock()
	oldGen := cp.gen
	cp.m["c1"] = &pagerSlot[string]{}
	cp.mu.Unlock()

	cp.clear()
	cp.mu.Lock()
	afterCount := len(cp.m)
	newGen := cp.gen
	cp.mu.Unlock()
	if afterCount != 0 {
		t.Fatalf("expected cursorPages.clear() to empty map, got %d", afterCount)
	}
	if newGen <= oldGen {
		t.Fatalf("expected cursorPages.clear() to advance generation: old=%d new=%d", oldGen, newGen)
	}
}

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

func TestPortChangeInvalidatesDouyinCache(t *testing.T) {
	c := startCore(t, Config{EnabledModes: []Mode{ModeDouyin}})
	dRaw, err := c.mode(ModeDouyin)
	if err != nil {
		t.Fatal(err)
	}
	dm := dRaw.(*dyMode)
	dm.mixes.put("mix-1", Detail{Card: MediaCard{Cover: "http://127.0.0.1:1111/api/v1/image?url=c"}})

	c.invalidatePortBoundCaches()
	if _, ok := dm.mixes.get("mix-1"); ok {
		t.Fatal("douyin mixes survived port change")
	}
}

func TestDesktopProvidersImplementIdleCloser(t *testing.T) {
	type idleConnCloser interface{ CloseIdleConnections() }
	var _ idleConnCloser = (*ximalayaMode)(nil)
	var _ idleConnCloser = (*fanqieMode)(nil)
}
