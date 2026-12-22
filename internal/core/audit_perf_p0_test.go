package core

import (
	"sync/atomic"
	"testing"
)

func TestAddSessionVODReleasesPriorLiveSessions(t *testing.T) {
	c := &Core{}

	var live1Released, live2Released, vod1Released atomic.Bool

	live1 := newScope(nil)
	live1.markLive()
	live1.releases = append(live1.releases, func() { live1Released.Store(true) })

	live2 := newScope(nil)
	live2.markLive()
	live2.releases = append(live2.releases, func() { live2Released.Store(true) })

	// Multi-live grid keeps both live sessions alive.
	c.addSession(live1, true)
	c.addSession(live2, true)
	if live1Released.Load() || live2Released.Load() {
		t.Fatal("keepLive grid unexpectedly released an active live session")
	}

	// Switching from live to VOD must immediately release every prior live session
	// instead of letting live pullers sit in the VOD keep-session slots.
	vod1 := newScope(nil)
	vod1.releases = append(vod1.releases, func() { vod1Released.Store(true) })
	c.addSession(vod1, false)

	if !live1Released.Load() || !live2Released.Load() {
		t.Fatalf("switching to VOD left live sessions alive: live1=%v live2=%v", live1Released.Load(), live2Released.Load())
	}
	if vod1Released.Load() {
		t.Fatal("newly added VOD session was unexpectedly released")
	}

	// Subsequent VODs still retain prior VODs up to maxKeepSessions.
	vod2 := newScope(nil)
	c.addSession(vod2, false)
	if vod1Released.Load() {
		t.Fatal("second VOD prematurely released first VOD")
	}
}
