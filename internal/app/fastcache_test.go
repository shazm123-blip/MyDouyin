package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/dy"
	"douyin/internal/hg"
)

func TestOrbitFastCacheSavesUnseenRingAndRestoresInstantly(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	orbitPage := &page{title: "精选", grid: true}
	for i := range 16 {
		orbitPage.list = append(orbitPage.list, &slot{
			v: dy.Video{ID: fmt.Sprintf("v%d", i), Desc: fmt.Sprintf("视频 %d", i)},
		})
	}
	a := &app{
		cacheDir:   dir,
		orbitPicks: orbitPage,
		orbit:      orbitState{source: orbitPicks, offset: 0},
	}
	a.saveOrbitCache()

	// Wait for async atomic write to land.
	cachePath := a.orbitCachePath()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(cachePath); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Next launch loads the unseen second ring (v8..v15) immediately.
	next := &app{
		cacheDir:   dir,
		orbitPicks: &page{title: "精选", grid: true},
		orbit:      orbitState{source: orbitPicks},
	}
	next.loadOrbitCache()
	if len(next.orbitPicks.list) != orbitRing {
		t.Fatalf("loaded %d cached videos, want %d", len(next.orbitPicks.list), orbitRing)
	}
	if got := next.orbitPicks.list[0].v.ID; got != "v8" {
		t.Fatalf("first cached video is %s, want v8 (next unseen ring)", got)
	}
	if !next.orbitPicks.list[0].cached {
		t.Fatal("cached slot must be marked cached=true for PlayURL refresh")
	}
}

func TestHGDiscoverStaleWhileRevalidateCache(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// Seed disk cache as a previous session would.
	snap := hgDiscoverSnapshot{
		SavedAt: time.Now(),
		Channel: hgDiscoverChannels[0],
		Items: []hg.Series{
			{ID: "c1", Title: "缓存短剧一"},
			{ID: "c2", Title: "缓存短剧二"},
		},
	}
	writeJSONAtomic(filepath.Join(dir, "hg-discover.json"), snap)

	gate := make(chan struct{})
	svc := &stubHGService{
		discoverFn: func(ctx context.Context, channel, cursor string) (hg.Page[hg.Series], error) {
			<-gate
			return hg.Page[hg.Series]{
				Items: []hg.Series{
					{ID: "f1", Title: "最新短剧一"},
					{ID: "f2", Title: "最新短剧二"},
				},
				Cursor:  "next-cur",
				HasMore: true,
			}, nil
		},
	}
	a := withRoots(&app{
		pages:    []*page{stub("推荐", 1)},
		cacheDir: dir,
		mode:     modeHongguo,
		posted:   make(chan func(), 32),
		newHGService: func(cfg hg.Config) (hg.Service, error) {
			return svc, nil
		},
	})

	h := a.ensureHG()
	h.root = hgRootDiscover
	l := h.discoverList(hgDiscoverChannels[0])
	if len(l.items) != 2 || l.items[0].ID != "c1" || !l.stale {
		t.Fatalf("expected stale cached items on ensureHG: items=%+v stale=%v", l.items, l.stale)
	}

	// Triggering initial load refreshes in background WITHOUT wiping cached items.
	a.hgEnsureActiveLoaded()
	if !l.loading || len(l.items) != 2 || l.items[0].ID != "c1" {
		t.Fatalf("background refresh cleared cached items while loading: loading=%v items=%+v", l.loading, l.items)
	}

	// Release live Discover response -> replaces cached items cleanly.
	close(gate)
	deadline := time.After(2 * time.Second)
	for l.loading {
		select {
		case fn := <-a.posted:
			fn()
		case <-deadline:
			t.Fatal("timed out waiting for background Discover refresh")
		}
	}
	if l.stale || !l.loaded || len(l.items) != 2 || l.items[0].ID != "f1" {
		t.Fatalf("after background refresh: stale=%v loaded=%v items=%+v", l.stale, l.loaded, l.items)
	}
	// Wait for the async cache update to finish before TempDir cleanup.
	writeDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(writeDeadline) {
		if raw, err := os.ReadFile(a.hgDiscoverCachePath(hgDiscoverChannels[0])); err == nil && bytes.Contains(raw, []byte(`"f1"`)) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHGDiscoverStaleCacheKeptOnRefreshError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeJSONAtomic(filepath.Join(dir, "hg-discover.json"), hgDiscoverSnapshot{
		SavedAt: time.Now(),
		Channel: hgDiscoverChannels[0],
		Items:   []hg.Series{{ID: "c1", Title: "离线兜底短剧"}},
	})

	svc := &stubHGService{
		discoverFn: func(ctx context.Context, channel, cursor string) (hg.Page[hg.Series], error) {
			return hg.Page[hg.Series]{}, errors.New("network down")
		},
	}
	a := withRoots(&app{
		pages:    []*page{stub("推荐", 1)},
		cacheDir: dir,
		mode:     modeHongguo,
		posted:   make(chan func(), 32),
		newHGService: func(cfg hg.Config) (hg.Service, error) {
			return svc, nil
		},
	})
	h := a.ensureHG()
	h.root = hgRootDiscover
	l := h.discoverList(hgDiscoverChannels[0])
	a.hgEnsureActiveLoaded()
	deadline := time.After(2 * time.Second)
	for l.loading {
		select {
		case fn := <-a.posted:
			fn()
		case <-deadline:
			t.Fatal("timed out waiting for failed Discover refresh")
		}
	}
	if len(l.items) != 1 || l.items[0].ID != "c1" {
		t.Fatalf("failed background refresh dropped cached items: %+v", l.items)
	}
	if l.err.Kind == hg.ErrKindNone {
		t.Fatal("expected error info recorded for retry")
	}
}

func waitCoverFile(t testing.TB, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("cover cache did not write %s", path)
}

func TestImagesDiskCoverCacheAndPrune(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 120, 120)))

	var fetches atomic.Int32
	done := make(chan func(), 16)
	im1 := newImages(func(url string) ([]byte, error) {
		fetches.Add(1)
		return buf.Bytes(), nil
	}, func(fn func()) { done <- fn })
	im1.cacheDir = dir

	im1.getSized("https://example.com/c1.png", coverEdge)
	(<-done)()
	if fetches.Load() != 1 {
		t.Fatalf("first load fetches=%d, want 1", fetches.Load())
	}

	waitCoverFile(t, coverCacheFile(dir, "https://example.com/c1.png", coverEdge))

	// Second images instance with the same cacheDir serves from disk without fetching.
	im2 := newImages(func(url string) ([]byte, error) {
		fetches.Add(1)
		return buf.Bytes(), nil
	}, func(fn func()) { done <- fn })
	im2.cacheDir = dir

	im2.getSized("https://example.com/c1.png", coverEdge)
	(<-done)()
	if fetches.Load() != 1 {
		t.Fatalf("second load hit network: fetches=%d, want 1", fetches.Load())
	}
	if im2.getSized("https://example.com/c1.png", coverEdge) == nil {
		t.Fatal("disk-cached bitmap not loaded")
	}

	// Prune keeps only the newest keep files.
	for i := range 10 {
		p := coverCacheFile(dir, fmt.Sprintf("f%d", i), coverEdge)
		_ = os.WriteFile(p, []byte("x"), 0o644)
		mt := time.Now().Add(time.Duration(i) * time.Second)
		_ = os.Chtimes(p, mt, mt)
	}
	pruneCoverCache(dir, 4)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 {
		t.Fatalf("after prune: %d files, want 4", len(entries))
	}
}

func flushCoverWrites() {
	done := make(chan struct{})
	coverWrites() <- func(coverIndex) { close(done) }
	<-done
}

func TestMotionSkipsDiskCoverCache(t *testing.T) {
	dir := t.TempDir()
	for _, file := range []string{"comment-anim.gif", "comment-anim.webp"} {
		raw, err := os.ReadFile(filepath.Join("../../testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		im := newImages(func(string) ([]byte, error) { return raw, nil }, func(fn func()) { fn() })
		im.cacheDir = dir
		key := "@motion:" + file
		path := coverCacheFile(dir, key, commentPicEdge)
		// A legacy still must neither replace the animation nor be rewritten.
		legacy := makeJPEG(8, 8)
		if err := os.WriteFile(path, legacy, 0o600); err != nil {
			t.Fatal(err)
		}
		flushCoverWrites()
		reads, writes := coverCacheReads.Load(), coverCacheWrites.Load()
		for range 3 {
			p := &picture{loading: true}
			im.m[key] = p
			im.slots <- struct{}{}
			im.load(key, file, p, commentPicEdge, true, false, imageLaneMain)
			bmp, player := im.getMotion(file, file, commentPicEdge)
			if bmp == nil || player == nil || p.failed {
				t.Fatalf("%s: lost preview or animation", file)
			}
			im.clear()
		}
		flushCoverWrites()
		if r, w := coverCacheReads.Load()-reads, coverCacheWrites.Load()-writes; r != 0 || w != 0 {
			t.Errorf("%s: %d disk reads, %d disk writes, want neither", file, r, w)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, legacy) {
			t.Errorf("%s: motion load rewrote disk preview (err=%v)", file, err)
		}
	}
}

func seedCover(t *testing.T, dir, key string, size int64, age int) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := coverCacheFile(dir, key, coverEdge)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
	mt := time.Unix(1700000000-int64(age), 0)
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkCoverExists(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Lstat(path)
	if (want && err != nil) || (!want && !os.IsNotExist(err)) {
		t.Errorf("%s: want present=%t, stat error=%v", path, want, err)
	}
}

func TestCoverCacheByteLimitBelowFileLimit(t *testing.T) {
	dir := t.TempDir()
	old := seedCover(t, dir, "old", 1, 3)
	middle := seedCover(t, dir, "middle", 7<<20, 2)
	newest := seedCover(t, dir, "new", 9<<20, 1)
	pruneCoverCache(dir, coverCacheMaxFiles)
	checkCoverExists(t, old, false)
	checkCoverExists(t, middle, true)
	checkCoverExists(t, newest, true)
}

func TestCoverCachePrunePreservesOtherFiles(t *testing.T) {
	dir := t.TempDir()
	old := seedCover(t, dir, "old", 1, 2)
	newest := seedCover(t, dir, "new", 1, 1)
	for _, name := range []string{"notes.json", "other.img", filepath.Base(old) + ".123.tmp"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("other"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pruneCoverCache(dir, 1)
	checkCoverExists(t, old, false)
	checkCoverExists(t, newest, true)
	for _, name := range []string{"notes.json", "other.img", filepath.Base(old) + ".123.tmp"} {
		checkCoverExists(t, filepath.Join(dir, name), true)
	}
}

func TestCoverCacheEnforcesLimitsAcrossDirectories(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"covers", "bili-covers"} {
		dir := filepath.Join(root, name)
		seedCover(t, dir, "old", 16<<20, 1)
		queueCoverWrite(dir, "new", coverEdge, []byte("new"))
	}
	flushCoverWrites()
	for _, name := range []string{"covers", "bili-covers"} {
		dir := filepath.Join(root, name)
		checkCoverExists(t, coverCacheFile(dir, "old", coverEdge), false)
		checkCoverExists(t, coverCacheFile(dir, "new", coverEdge), true)
	}
}

func TestCoverCacheStartupPrunesWithoutWrites(t *testing.T) {
	root := t.TempDir()
	dirs := []string{"covers", "bili-covers", "fq-covers", "live-covers", "rr-covers",
		"tv-covers", "xm-covers", "yt-covers", filepath.Join("plugin-covers", "demo")}
	for _, name := range dirs {
		dir := filepath.Join(root, name)
		seedCover(t, dir, "oversize", 17<<20, 0)
		seedCover(t, dir, "recent", 1, 1)
	}
	for i := range coverCacheMaxFiles {
		seedCover(t, filepath.Join(root, "covers"), fmt.Sprint(i), 1, i+2)
	}
	other := seedCover(t, filepath.Join(root, "videos"), "other", 17<<20, 0)
	queueCoverCacheCleanup(root)
	flushCoverWrites()
	for _, name := range dirs {
		dir := filepath.Join(root, name)
		checkCoverExists(t, coverCacheFile(dir, "oversize", coverEdge), false)
		checkCoverExists(t, coverCacheFile(dir, "recent", coverEdge), true)
	}
	checkCoverExists(t, other, true)
	checkCoverExists(t, coverCacheFile(filepath.Join(root, "covers"), fmt.Sprint(coverCacheMaxFiles-1), coverEdge), false)
	checkCoverExists(t, coverCacheFile(filepath.Join(root, "covers"), fmt.Sprint(coverCacheMaxFiles-2), coverEdge), true)
}

func TestCoverCacheStartupSkipsSymlinks(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	external := seedCover(t, outside, "external", 17<<20, 1)
	if err := os.Symlink(outside, filepath.Join(root, "covers")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(root, "plugin-covers")); err != nil {
		t.Fatal(err)
	}
	queueCoverCacheCleanup(root)
	flushCoverWrites()
	checkCoverExists(t, external, true)
}

func TestCoverCacheOverwriteAndEviction(t *testing.T) {
	dir := t.TempDir()
	old := seedCover(t, dir, "old", 15<<20, 2)
	data := make([]byte, 1<<20)
	for range 3 {
		queueCoverWrite(dir, "same", coverEdge, data)
	}
	flushCoverWrites()
	checkCoverExists(t, old, true)
	queueCoverWrite(dir, "other", coverEdge, []byte("x"))
	flushCoverWrites()
	checkCoverExists(t, old, false)
	checkCoverExists(t, coverCacheFile(dir, "same", coverEdge), true)
}

func TestCoverCacheWarmIndexCountLimit(t *testing.T) {
	dir := t.TempDir()
	for i := range coverCacheMaxFiles + 3 {
		queueCoverWrite(dir, fmt.Sprint(i), coverEdge, []byte("x"))
		if (i+1)%coverWriteQueueSize == 0 {
			flushCoverWrites()
		}
	}
	flushCoverWrites()
	for i := range coverCacheMaxFiles + 3 {
		checkCoverExists(t, coverCacheFile(dir, fmt.Sprint(i), coverEdge), i >= 3)
	}
}

func TestCoverCacheFailedEvictionRescans(t *testing.T) {
	dir := t.TempDir()
	old := seedCover(t, dir, "old", (16<<20)-1, 2)
	queueCoverWrite(dir, "first", coverEdge, []byte("x"))
	flushCoverWrites()
	// A non-empty directory cannot be unlinked, even as an administrator.
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	child := seedCover(t, old, "child", 1, 1)
	queueCoverWrite(dir, "second", coverEdge, []byte("x"))
	flushCoverWrites()
	checkCoverExists(t, child, true)
	if err := os.Remove(child); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	seedCover(t, dir, "old", 16<<20, 2)
	queueCoverWrite(dir, "third", coverEdge, []byte("x"))
	flushCoverWrites()
	checkCoverExists(t, old, false)
}
