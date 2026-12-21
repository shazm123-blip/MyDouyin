package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"douyin/internal/assetcache"
)

func TestCatalogProjectionReusesOnlyVerifiedPacks(t *testing.T) {
	dir := t.TempDir()
	s := newCatalogCache(dir, 512)
	defer s.disk.Close()
	ctx := t.Context()
	key := catalogKey("projection")
	const m = ModeBili
	h := feedPreview{Scope: "A", Saved: time.Now()}
	for i := range 200 {
		h.Items = append(h.Items, MediaCard{Source: m, ID: strconv.Itoa(i), Title: "节目", Ref: 1<<54 + int64(i), Extra: map[string]any{"n": json.Number("9007199254740993")}})
	}
	if !s.writeSnapshot(m, key, h) {
		t.Fatal("seed")
	}
	check := func(writes int64) {
		t.Helper()
		before := s.disk.Stats().Writes
		if !s.writeSnapshot(m, key, h) || s.disk.Stats().Writes-before != writes {
			t.Fatalf("expected %d writes, got %d", writes, s.disk.Stats().Writes-before)
		}
		got, err := s.readSnapshot(ctx, m, key, "A")
		if err != nil || len(got.Items) != len(h.Items) {
			t.Fatal("incomplete snapshot", err)
		}
		gotJSON, _ := json.Marshal(got.Items)
		wantJSON, _ := json.Marshal(h.Items)
		if string(gotJSON) != string(wantJSON) {
			t.Fatal("lost order, labels or payload")
		}
	}
	h.Items[5].Badge = "新"
	h.Items[1].Subtitle = "更新"
	compare := packComparison{incoming: h.Items}
	old, err := s.readSnapshotFor(assetcache.Speculative(ctx), m, key, h.Scope, map[string]bool{}, false, &compare)
	if err != nil || compare.reused == nil || old.Items[5].Badge != "" || h.Items[5].Badge != "新" {
		t.Fatal("could not reuse the immutable pack", err)
	}
	check(1)
	check(0)
	pack := compare.reused.Batches[0]
	path := filepath.Join(dir, "catalog-v2", pack)
	if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	h.Items[0].Badge = "repair"
	check(2)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check(2)
	h.Items[0], h.Items[4] = h.Items[4], h.Items[0]
	check(1)
	h.Items[70].Title = "改名"
	check(2)
	h.Items[70].Extra = map[string]any{"n": json.Number("9007199254740997")}
	check(2)
	if _, err := s.readSnapshot(ctx, m, key, "B"); err == nil {
		t.Fatal("wrong scope")
	}
}

func TestThumbnailUsageSeparatesReadsFromQuotaPromotions(t *testing.T) {
	c := startCore(t, Config{})
	s := c.env.thumbnails
	k := catalogKey("prediction")
	if !s.PutContext(assetcache.Speculative(t.Context()), k, []byte("x")) {
		t.Fatal("write")
	}
	s.Promote(k)
	if p := c.cacheUsageSnapshot(); p["thumbnailPrefetchWrites"] != 1 || p["thumbnailPrefetchConsumed"] != 0 {
		t.Fatal(p)
	}
	for range 2 {
		if _, err := s.Get(t.Context(), k, nil); err != nil {
			t.Fatal(err)
		}
	}
	if p := c.cacheUsageSnapshot(); p["thumbnailPrefetchWrites"] != 1 || p["thumbnailPrefetchConsumed"] != 1 || p["thumbnailPrefetchQuotaSkips"] != 0 {
		t.Fatal(p)
	}
}
