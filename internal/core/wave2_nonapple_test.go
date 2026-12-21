//go:build !applecore

package core

import (
	"testing"

	"douyin/internal/rr"
)

type fakeRRDiskAcct struct {
	rr.Service
	loggedIn bool
	acctID   string
}

func (f *fakeRRDiskAcct) LoggedIn() bool             { return f.loggedIn }
func (f *fakeRRDiskAcct) CurrentAccount() rr.Account { return rr.Account{ID: f.acctID} }

func TestDiskCacheAccountTVModes(t *testing.T) {
	c := &Core{env: &env{
		profileDir:         t.TempDir(),
		androidVideoLimits: []VideoDecodeLimit{{Codec: "avc", Width: 1920, Height: 1080, FPS: 30}},
	}}

	if got := c.diskCacheAccount(&tvboxMode{}); got != "guest" {
		t.Fatalf("tvboxMode diskCacheAccount = %q, want guest", got)
	}
	if got := c.diskCacheAccount(&dongpianMode{}); got != "guest" {
		t.Fatalf("dongpianMode diskCacheAccount = %q, want guest", got)
	}

	rrSvc := &fakeRRDiskAcct{}
	rrAdapter := &renrenMode{svc: rrSvc}
	if got := c.diskCacheAccount(rrAdapter); got != "guest" {
		t.Fatalf("logged-out renrenMode diskCacheAccount = %q, want guest", got)
	}
	rrSvc.loggedIn = true
	if got := c.diskCacheAccount(rrAdapter); got != "" {
		t.Fatalf("logged-in renrenMode with empty ID = %q, want empty", got)
	}
	rrSvc.acctID = "rr-user-42"
	if got := c.diskCacheAccount(rrAdapter); got != "user:rr-user-42" {
		t.Fatalf("logged-in renrenMode diskCacheAccount = %q, want user:rr-user-42", got)
	}
}

func TestResumeSecStartsOverWhenBarelyBegunOrPlayedThrough(t *testing.T) {
	for _, tc := range []struct{ pos, dur, want int }{
		{0, 0, 0}, {5, 100, 0}, {6, 100, 6}, {94, 100, 94}, {95, 100, 0},
		{1367, 1440, 1367}, {1368, 1440, 0}, {54, 60, 54}, {55, 60, 0}, {300, 0, 300},
	} {
		if got := resumeSec(tc.pos, tc.dur); got != tc.want {
			t.Errorf("resumeSec(%d, %d) = %d, want %d", tc.pos, tc.dur, got, tc.want)
		}
	}
}
