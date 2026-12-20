package xm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestHistoryEntryForScopedByUIDAndDoesNotCacheErrors(t *testing.T) {
	var fail atomic.Bool
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ret":0,"data":{"hasMore":false,"listenModels":[{"type":1,"itemId":"100","itemTitle":"A","childId":"200","childTitle":"T","breakSecond":42,"length":100,"endedAt":1700000600000}]}}`))
	}))
	defer srv.Close()

	c := New(Config{
		ProfileDir: t.TempDir(),
		Client:     srv.Client(),
		BaseURLs: map[string]string{
			HostMobwsa: srv.URL,
		},
	})
	c.mu.Lock()
	c.session = Session{UID: "userA", Token: "tokA", DeviceID: "dev1"}
	c.mu.Unlock()

	// 1) Transient upstream error must NOT be cached as negative hit.
	fail.Store(true)
	if _, found, err := c.HistoryEntryFor(context.Background(), "100"); err == nil || found {
		t.Fatalf("expected error on failed nyx scan, got found=%v err=%v", found, err)
	}
	fail.Store(false)
	ent, found, err := c.HistoryEntryFor(context.Background(), "100")
	if err != nil || !found || ent.AlbumID != "100" {
		t.Fatalf("error poisoned HistoryEntryFor cache: ent=%+v found=%v err=%v", ent, found, err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 calls after transient failure, got %d", calls.Load())
	}

	// 2) Switching UID (or Logout) must NOT leak userA's cached entry to userB.
	c.mu.Lock()
	c.session = Session{UID: "userB", Token: "tokB", DeviceID: "dev1"}
	c.mu.Unlock()
	if _, _, err := c.HistoryEntryFor(context.Background(), "100"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatalf("switching UID reused previous user's cloudHistLookup (calls=%d)", calls.Load())
	}

	// 3) Logout clears cached lookup immediately.
	if err := c.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	if c.cloudHistLookup.albumID != "" {
		t.Fatalf("Logout did not clear cloudHistLookup: %+v", c.cloudHistLookup)
	}
	c.mu.Unlock()
}

func TestReportHistoryAndTrimInvalidateCloudHistLookup(t *testing.T) {
	c := New(Config{ProfileDir: t.TempDir()})
	c.mu.Lock()
	c.session = Session{UID: "u1", Token: "t1", DeviceID: "d1"}
	c.cloudHistLookup = cloudHistLookup{
		uid:     "u1",
		albumID: "500",
		found:   true,
		at:      c.now(),
	}
	c.mu.Unlock()

	c.Trim()
	c.mu.Lock()
	if c.cloudHistLookup.albumID != "" {
		t.Fatalf("Trim did not clear cloudHistLookup: %+v", c.cloudHistLookup)
	}
	// Repopulate and verify ReportHistory invalidates matching album lookup even if upstream fails.
	c.cloudHistLookup = cloudHistLookup{
		uid:     "u1",
		albumID: "500",
		found:   true,
		at:      c.now(),
	}
	c.mu.Unlock()

	_ = c.ReportHistory(context.Background(), HistoryEntry{
		AlbumID: "500", TrackID: "track-1", PositionSec: 12, DurationSec: 100,
	})
	c.mu.Lock()
	if c.cloudHistLookup.albumID != "" {
		t.Fatalf("ReportHistory did not invalidate cloudHistLookup: %+v", c.cloudHistLookup)
	}
	c.mu.Unlock()
}
