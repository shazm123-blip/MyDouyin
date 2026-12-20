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
	if changed.Hits != 22 {
		t.Fatalf("expected one manifest and one pack read per publication, got %d hits", changed.Hits)
	}
	t.Logf("100 cards: first %d bytes, 10 identical publications after restart 0, badge update %d", initial.WrittenBytes, changed.WrittenBytes)
}

func BenchmarkCatalogBadgeUpdate(b *testing.B) {
	s := newCatalogCache(b.TempDir(), 512)
	defer s.disk.Close()
	key := catalogKey("bench")
	h := feedPreview{Scope: "A", Saved: time.Now()}
	for i := range 200 {
		h.Items = append(h.Items, MediaCard{ID: strconv.Itoa(i), Title: "Video " + strconv.Itoa(i), Source: ModeYouTube})
	}
	if !s.writeSnapshot(ModeYouTube, key, h) {
		b.Fatal("seed")
	}
	b.ResetTimer()
	for i := range b.N {
		h.Items[0].Badge = strconv.Itoa(i)
		if !s.writeSnapshot(ModeYouTube, key, h) {
			b.Fatal("update")
		}
	}
	b.StopTimer()
}

func TestCatalogReusesFullLegacyPackWithCompactWriter(t *testing.T) {
	dir := t.TempDir()
	s := catalogEnv(t, dir).catalog
	card := MediaCard{Source: ModeBili, ID: "legacy", Title: "Title", Ref: 1<<54 + 1, IsVertical: true}
	full, err := json.Marshal([]MediaCard{card})
	if err != nil {
		t.Fatal(err)
	}
	pack := catalogKey("cards-v1", string(ModeBili), "A", string(full))
	key := catalogKey("old page")
	page := diskPage{Version: 3, Header: feedPreview{Saved: time.Now(), Scope: "A"}, Batches: []string{pack}, Items: []diskCard{{}}}
	manifest, err := json.Marshal(page)
	if err != nil || !s.disk.Put(pack, full) || !s.disk.PutManifest(key, manifest, page.Batches) {
		t.Fatal("seed")
	}
	s.disk.Close()
	s = catalogEnv(t, dir).catalog
	got, err := s.readSnapshot(t.Context(), ModeBili, key, "A")
	if err != nil || len(got.Items) != 1 || got.Items[0].Ref != card.Ref || !got.Items[0].IsVertical {
		t.Fatal("legacy", err)
	}
	got.Items[0].Badge = "updated"
	if !s.writeSnapshot(ModeBili, key, got) || s.disk.Stats().Writes != 1 {
		t.Fatal("rewrote a legacy pack")
	}
	compact, err := json.Marshal([]packedCard{packedCard(card)})
	if err != nil || len(compact) >= len(full) {
		t.Fatal("compact representation")
	}
	var decoded []MediaCard
	if json.Unmarshal(compact, &decoded) != nil || len(decoded) != 1 || decoded[0].Ref != card.Ref || !decoded[0].IsVertical {
		t.Fatal("compact roundtrip")
	}
}

func TestCatalogDisplaySurvivesEvictedSharedPack(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	a := &catalogFixture{mode: ModeBili, account: "a"}
	scope := previewScope(a, "home")
	write := func(ch string, ids ...string) diskPage {
		t.Helper()
		p := feedPreview{Scope: scope, Saved: time.Now(), Complete: true}
		for _, id := range ids {
			p.Items = append(p.Items, MediaCard{ID: id, Title: id, Source: a.mode, Badge: ch})
		}
		key := feedIdentity(a.mode, FeedQuery{Channel: ch}, scope)
		if !e.catalog.writeSnapshot(a.mode, key, p) {
			t.Fatal("write")
		}
		raw, err := e.catalog.disk.Get(t.Context(), key, nil)
		var manifest diskPage
		if err != nil || json.Unmarshal(raw, &manifest) != nil {
			t.Fatal(err)
		}
		return manifest
	}
	home := write("home", "one", "two")
	hot := write("hot", "two", "three", "one")
	if len(hot.Batches) != 2 || hot.Batches[0] != home.Batches[0] {
		t.Fatal("shared cards duplicated")
	}
	e.catalog.disk.Close()
	if err := os.Remove(filepath.Join(dir, "catalog-v2", home.Batches[0])); err != nil {
		t.Fatal(err)
	}
	e = catalogEnv(t, dir)
	q := FeedQuery{Channel: "hot"}
	if _, err := e.catalog.readSnapshot(t.Context(), a.mode, feedIdentity(a.mode, q, scope), scope); !errors.Is(err, errIncompleteSnapshot) {
		t.Fatal("unsafe partial publication")
	}
	p, err := e.cachedFeed(t.Context(), a.mode, a, q, "read", "display")
	if err != nil || p.WarmFresh || len(p.Items) != 1 || p.Items[0].ID != "three" || p.Items[0].Badge != "hot" || a.feeds.Load() != 0 {
		t.Fatalf("missing offline fallback %#v err %v", p, err)
	}
	a.account = "b"
	p, err = e.cachedFeed(t.Context(), a.mode, a, q, "read", "display")
	if err != nil || len(p.Items) > 0 {
		t.Fatal("scope bypass")
	}
}

func TestCatalogHongguoThirdMovesToTenth(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	const m = ModeHongguo
	const scope = "guest"
	key := catalogKey("grid", scope)
	var cards []MediaCard
	for i := 1; i <= 12; i++ {
		id := strconv.Itoa(i)
		cards = append(cards, MediaCard{Source: m, ID: id, Title: id, Cover: e.coverURL(m, id, "https://p3-sign.byteimg.com/"+id+".jpg?x-signature=first")})
	}
	write := func() {
		if !e.catalog.writeSnapshot(m, key, feedPreview{Scope: scope, Saved: time.Now(), Items: previewCards(m, cards, 12)}) {
			t.Fatal("save")
		}
	}
	write()
	e.catalog.disk.Close()
	e = catalogEnv(t, dir)
	third := cards[2]
	third.Cover = e.coverURL(m, "3", "https://p3-sign.byteimg.com/3.jpg?x-signature=renewed")
	copy(cards[2:9], cards[3:10])
	cards[9] = third
	write()
	p, err := e.catalog.readSnapshot(t.Context(), m, key, scope)
	if err != nil || len(p.Items) != 12 || p.Items[9].ID != "3" || p.Items[9].Cover != "cached-cover:"+coverCacheKey(m, "3", "https://p3-sign.byteimg.com/3.jpg") {
		t.Fatal("lost moved cover", err)
	}
	if writes := e.catalog.disk.Stats().Writes; writes != 1 {
		t.Fatalf("expected manifest only, got %d writes", writes)
	}
}

func TestCatalogDeltaWriteCost(t *testing.T) {
	dir := t.TempDir()
	s := catalogEnv(t, dir).catalog
	const mode = ModeHongguo
	key := catalogKey("rank", "account")
	h := feedPreview{Scope: "account", Saved: time.Now().UTC().Truncate(time.Second)}
	appendRows := func(n int) {
		for range n {
			id := strconv.Itoa(10000000 + len(h.Items))
			h.Items = append(h.Items, MediaCard{Source: mode, ID: id, Title: "第" + id + "部示例短剧", Badge: "TOP " + strconv.Itoa(len(h.Items)+1), Subtitle: "全 80 集", TotalEpisodes: 80, Cover: "cached-cover:" + catalogKey(id)})
		}
	}
	measure := func(name string, n int, want int64) {
		t.Helper()
		before := s.disk.Stats()
		for range n {
			if !s.writeSnapshot(mode, key, h) {
				t.Fatal(name)
			}
		}
		st := s.disk.Stats()
		writes := int64(st.Writes - before.Writes)
		size := st.WrittenBytes - before.WrittenBytes
		if writes != want {
			t.Fatalf("%s: %d writes, want %d", name, writes, want)
		}
		raw, err := s.disk.Get(t.Context(), key, nil)
		if err != nil {
			t.Fatal(err)
		}
		var page diskPage
		if json.Unmarshal(decodeManifest(raw), &page) != nil || len(snapshotDependencies(raw)) != len(page.Batches) {
			t.Fatal("manifest")
		}
		manifest := int64(0)
		if writes > 0 {
			manifest = int64(len(raw) + 32)
		}
		if (writes <= 1 && size != manifest) || (len(h.Items) > 90 && size-manifest > 2500) {
			t.Fatal("rewrote earlier cards", size, manifest)
		}
		t.Logf("%s rows=%d objects=%d bytes=%d manifest=%d cards=%d", name, len(h.Items), writes, size, manifest, size-manifest)
	}
	appendRows(90)
	measure("seed", 1, 2)
	s.disk.Close()
	s = catalogEnv(t, dir).catalog
	measure("ten-reopens", 10, 0)
	third := h.Items[2]
	copy(h.Items[2:9], h.Items[3:10])
	h.Items[9] = third
	for i := range h.Items {
		h.Items[i].Badge = "TOP " + strconv.Itoa(i+1)
	}
	measure("rerank", 1, 1)
	appendRows(9)
	measure("append-nine", 1, 2)
	measure("replay", 1, 0)
	raw, _ := s.disk.Get(t.Context(), key, nil)
	if raw[0] != 0 || decodeManifest(raw[:len(raw)/2]) != nil {
		t.Fatal("compressed manifest truncation")
	}
}

func TestCatalogSameAccountDifferentPageColdStart(t *testing.T) {
	for _, m := range []Mode{ModeHongguo, ModeBili, ModeYouTube, ModeFanqie, ModeXimalaya, ModeDongpian, ModeRenren} {
		t.Run(string(m), func(t *testing.T) {
			dir := t.TempDir()
			e := catalogEnv(t, dir)
			a := &catalogFixture{mode: m, account: "same-login"}
			a.load = func(_ int, q FeedQuery) (FeedPage, error) {
				rows := []MediaCard{{Source: m, ID: "1", Title: "one"}, {Source: m, ID: "2", Title: "two"}}
				if q.Channel == "rank" {
					rows = rows[1:]
					rows[0].Badge = "TOP 1"
				}
				return FeedPage{Items: rows}, nil
			}
			catalogPage(t, e, a, FeedQuery{Channel: "home"}, "prefer")
			e.catalog.disk.Close()
			e = catalogEnv(t, dir)
			q := FeedQuery{Channel: "rank"}
			catalogPage(t, e, a, q, "prefer")
			if writes := e.catalog.disk.Stats().Writes; writes != 2 {
				t.Fatalf("expected only manifest and pointer after restart, got %d", writes)
			}
			e.catalog.reset()
			if p := catalogPage(t, e, a, q, "read"); len(p.Items) != 1 || p.Items[0].Badge != "TOP 1" {
				t.Fatal("wrong rank")
			}
			a.account = "different-login"
			if p := catalogPage(t, e, a, q, "read"); len(p.Items) != 0 {
				t.Fatal("cross-account hit")
			}
			a.account = "same-login"
			if p := catalogPage(t, e, a, q, "read"); len(p.Items) != 1 || a.feeds.Load() != 2 {
				t.Fatal("same-account reuse failed")
			}
		})
	}
}
