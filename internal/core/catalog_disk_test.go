package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func TestCatalogEntityVersionsAndRestart(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	const m = ModeBili
	ctx := t.Context()
	write := func(name, scope, title, tag string) string {
		t.Helper()
		key := catalogKey(name, scope)
		card := MediaCard{Source: m, ID: "same", Title: title, Badge: tag, Subtitle: "in " + name}
		h := feedPreview{Scope: scope, Saved: time.Now(), Items: []MediaCard{card}, Shelves: []Shelf{{ID: "s", Items: []MediaCard{card}}}}
		if !e.catalog.writeSnapshot(m, key, h) {
			t.Fatal("write", name)
		}
		data, err := e.catalog.disk.Get(ctx, key, nil)
		var p diskPage
		if err != nil || json.Unmarshal(data, &p) != nil || len(p.Batches) != 1 || len(p.Header.Items) != 0 || len(p.Header.Shelves[0].Items) != 0 || p.Items[0] != p.Shelves[0][0] {
			t.Fatal("expected one reference and one pack")
		}
		return p.Batches[0]
	}
	pack := write("home", "A", "title", "1")
	e.catalog.disk.Close()
	e = catalogEnv(t, dir)
	if pack != write("hot", "A", "title", "2") {
		t.Fatal("duplicate after restart")
	}
	if e.catalog.disk.Stats().Writes != 1 {
		t.Fatal("identical card pack rewritten after restart")
	}
	if pack == write("home", "B", "title", "1") || pack == write("rank", "A", "changed", "1") {
		t.Fatal("account or version collision")
	}
	for name, tag := range map[string]string{"home": "1", "hot": "2"} {
		h, err := e.catalog.readSnapshot(ctx, m, catalogKey(name, "A"), "A")
		if err != nil || len(h.Items) != 1 || h.Items[0].Badge != tag || h.Items[0].Title != "title" || h.Shelves[0].Items[0].Subtitle != "in "+name {
			t.Fatal("lost local fields", err)
		}
	}
	for _, scope := range []string{"A", "B"} {
		if _, err := e.catalog.readSnapshot(ctx, ModeYouTube, catalogKey("home", "A"), scope); err == nil {
			t.Fatal("cross-scope read")
		}
	}
	if err := os.Remove(filepath.Join(dir, "catalog-v2", pack)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"home", "hot"} {
		if _, err := e.catalog.readSnapshot(ctx, m, catalogKey(name, "A"), "A"); !errors.Is(err, errIncompleteSnapshot) {
			t.Fatal("dangling reference accepted", err)
		}
	}
	if write("hot", "A", "title", "2") != pack {
		t.Fatal("missing pack not repaired")
	}
	if _, err := e.catalog.readSnapshot(ctx, m, catalogKey("home", "A"), "A"); err != nil {
		t.Fatal(err)
	}
}

func TestCatalogLegacyMigration(t *testing.T) {
	s := catalogEnv(t, t.TempDir()).catalog
	key := catalogKey("legacy")
	old := feedPreview{Scope: "a", Saved: time.Now(), Items: []MediaCard{{Source: ModeBili, ID: "b", Title: "title"}}}
	b, _ := json.Marshal(old)
	if !s.disk.Put(key, b) {
		t.Fatal("seed")
	}
	got, err := s.readSnapshot(t.Context(), ModeBili, key, "a")
	if err != nil || got.Items[0].Title != "title" || !s.writeSnapshot(ModeBili, key, got) {
		t.Fatal(err)
	}
	if _, err = s.readSnapshot(t.Context(), ModeBili, key, "b"); err == nil {
		t.Fatal("wrong scope")
	}
}

func TestCatalogAdaptiveBudget(t *testing.T) {
	now := time.Now()
	var l cacheLearning
	for i := 0; i < 32; i++ {
		if l.observe(now, true, time.Minute, true) != (i == 31) {
			t.Fatal("unbounded evaluation")
		}
	}
	if l.demand[1] != 88 {
		t.Fatal("cost not capped")
	}
	l.observe(now.Add(15*time.Minute), false, 0, false)
	if l.demand[1] != 44 {
		t.Fatal("no decay")
	}
	for _, platform := range []string{"ios", "darwin", "android"} {
		for _, mb := range []int{256, 512, 2048, 8192} {
			a, p := cacheShares(platform, mb)
			total := a + p
			if x, y := l.split(a, p, 1, 2); x != a || y != p {
				t.Fatal("idle drift")
			}
			if x, y := l.split(a, p, a, p); x != a || y != p {
				t.Fatal("donor eviction")
			}
			for _, hot := range []bool{true, false} {
				prior := p
				for range 25 {
					au, pu := int64(0), p
					if !hot {
						au, pu = a, 0
					}
					a, p = l.split(a, p, au, pu)
					if a+p != total || min(a, p) < total/5 || (a|p)&4095 != 0 {
						t.Fatal("invalid split", platform, a, p)
					}
				}
				if hot && p <= prior || !hot && p >= prior {
					t.Fatal("no adaptation", platform)
				}
			}
		}
	}
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	path := filepath.Join(dir, "settings.json")
	e.settings = openSettings(path)
	if !e.settings.Get().AdaptiveCache {
		t.Fatal("default")
	}
	e.thumbnails = newThumbnailStore(dir, defaultSettings.CacheMiB)
	defer e.thumbnails.Close()
	e.learning = l
	a, p := cacheShares(runtime.GOOS, defaultSettings.CacheMiB)
	e.allocateLocked(a-4096, p+4096)
	if _, err := (&Core{env: e}).applySettings([]byte(`{"adaptiveCache":false}`)); err != nil {
		t.Fatal(err)
	}
	e.cacheAccess(true, 0, true)
	if openSettings(path).Get().AdaptiveCache || e.learning != (cacheLearning{}) || e.catalog.disk.Limit() != p || e.thumbnails.Limit() != a {
		t.Fatal("learning not reset")
	}
}

// Compare the same redacted projection and the same 4 KiB accounting
// (including checksum) with the legacy one-file-per-page representation.
func TestCatalogDiskEntityCharge(t *testing.T) {
	s := catalogEnv(t, t.TempDir()).catalog
	var previous int64
	for i := range 10 {
		h := feedPreview{Scope: "account", Saved: time.Now()}
		for j := range 200 {
			id := strconv.Itoa(j + i*10)
			h.Items = append(h.Items, MediaCard{Source: ModeBili, ID: id, Title: "Title " + id, Badge: strconv.Itoa(i), Author: "Author " + id})
		}
		b, _ := json.Marshal(h)
		previous += (int64(len(b)) + 32 + 4095) &^ 4095
		if !s.writeSnapshot(ModeBili, catalogKey(strconv.Itoa(i)), h) {
			t.Fatal("write")
		}
	}
	stats := s.disk.Stats()
	if stats.Used >= previous || stats.Evictions != 0 {
		t.Fatal("no savings", stats)
	}
	for i := range 10 {
		h, err := s.readSnapshot(t.Context(), ModeBili, catalogKey(strconv.Itoa(i)), "account")
		if err != nil || len(h.Items) != 200 || h.Items[0].ID != strconv.Itoa(i*10) || h.Items[199].Badge != strconv.Itoa(i) {
			t.Fatal("unreadable", i, err)
		}
	}
	t.Logf("10x200 overlapping cards: previous=%d charged=%d saved=%.1f%%", previous, stats.Used, 100*(1-float64(stats.Used)/float64(previous)))
}

func TestCatalogRepeatWriteBudget(t *testing.T) {
	dir := t.TempDir()
	s := catalogEnv(t, dir).catalog
	key := catalogKey("repeat")
	h := feedPreview{Scope: "A", Saved: time.Now()}
	for i := range 100 {
		h.Items = append(h.Items, MediaCard{ID: strconv.Itoa(i), Title: "Video " + strconv.Itoa(i), Source: ModeYouTube})
	}
	if !s.writeSnapshot(ModeYouTube, key, h) {
		t.Fatal("initial publication")
	}
	initial := s.disk.Stats()
	if initial.Writes != 2 {
		t.Fatal("expected one pack and one manifest", initial)
	}
	s.disk.Close()
	s = catalogEnv(t, dir).catalog
	for range 10 {
		h.Saved = h.Saved.Add(time.Second)
		if !s.writeSnapshot(ModeYouTube, key, h) {
			t.Fatal("repeat")
		}
	}
	if stats := s.disk.Stats(); stats.Writes != 0 || stats.WrittenBytes != 0 {
		t.Fatal("unchanged snapshot rewritten", stats)
	}
	h.Items[0].Badge = "changed"
	if !s.writeSnapshot(ModeYouTube, key, h) || s.disk.Stats().Writes != 1 {
		t.Fatal("local field rewrote card pack")
	}
	changed := s.disk.Stats()
	t.Logf("100 cards: first %d bytes, 10 identical publications after restart 0, badge update %d", initial.WrittenBytes, changed.WrittenBytes)
}
