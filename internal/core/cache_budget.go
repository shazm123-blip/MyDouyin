package core

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"douyin/internal/atomicfile"
)

func defaultCacheMiB(os string) int {
	if os == "darwin" {
		return 2048
	}
	if os == "ios" {
		return 1024
	}
	return 512
}

func validCacheMiB(size int) bool { return size >= 256 && size <= 8192 }

// cacheBookLimitMiB returns the general-pool disk budget allocated to Fanqie's
// temporary book/chapter/directory cache. Android TV does not enable Fanqie.
func cacheBookLimitMiB(goos string, size int) int {
	if goos == "android" {
		return 0
	}
	if !validCacheMiB(size) {
		size = defaultCacheMiB(goos)
	}
	return min(100, size/5)
}

// cacheReservedMiB returns the portion of Settings.CacheMiB reserved outside
// assetcache's thumbnail and catalog stores: native image disk cache, Fanqie's
// temporary book cache, and auxiliary evictable caches (yt-js, score cache,
// alignment cache, and .index metadata).
func cacheReservedMiB(goos string, size int) int {
	native := 50
	aux := 14 // yt-js (~9 MiB) + scores/alignments/index metadata
	if goos == "android" {
		native = 64
		aux = 10 // no Fanqie alignment/score caches on Android TV
	}
	return native + aux + cacheBookLimitMiB(goos, size)
}

// Reserve native artwork, book cache, and auxiliary evictable pools even when
// currently empty so combined disk usage cannot exceed Settings.CacheMiB.
// Playback and user downloads belong to independent pools.
func cacheShares(os string, size int) (covers, pages int64) {
	if !validCacheMiB(size) {
		size = defaultCacheMiB(os)
	}
	reserved := cacheReservedMiB(os, size)
	available := int64(size-reserved) << 20
	pages = available / 3 &^ 4095
	return available - pages, pages
}

type persistedCacheSplit struct {
	CacheMiB int   `json:"cacheMiB"`
	Covers   int64 `json:"covers"`
	Pages    int64 `json:"pages"`
}

func cacheSplitPath(cacheDir string) string {
	if cacheDir == "" {
		return ""
	}
	return filepath.Join(cacheDir, "cache-split.json")
}

// loadCacheShares restores the last persisted adaptive split for (os, size)
// when adaptive mode is enabled, avoiding mass eviction on restart.
func loadCacheShares(cacheDir, goos string, size int, adaptive bool) (covers, pages int64) {
	defCovers, defPages := cacheShares(goos, size)
	if !adaptive || cacheDir == "" {
		return defCovers, defPages
	}
	if !validCacheMiB(size) {
		size = defaultCacheMiB(goos)
	}
	raw, err := os.ReadFile(cacheSplitPath(cacheDir))
	if err != nil {
		return defCovers, defPages
	}
	var saved persistedCacheSplit
	if json.Unmarshal(raw, &saved) != nil || saved.CacheMiB != size {
		return defCovers, defPages
	}
	total := defCovers + defPages
	floor := (total/5 + 4095) &^ 4095
	if saved.Covers+saved.Pages != total || saved.Covers < floor || saved.Pages < floor {
		return defCovers, defPages
	}
	return saved.Covers, saved.Pages
}

func saveCacheShares(cacheDir string, size int, covers, pages int64) {
	path := cacheSplitPath(cacheDir)
	if path == "" {
		return
	}
	if !validCacheMiB(size) {
		size = defaultCacheMiB(runtime.GOOS)
	}
	data, err := json.Marshal(persistedCacheSplit{CacheMiB: size, Covers: covers, Pages: pages})
	if err == nil {
		_ = atomicfile.Write(path, data, 0o600)
	}
}

func (e *env) resizeCache() {
	e.cacheMu.Lock()
	e.budgetGen++
	gen := e.budgetGen
	e.learning = cacheLearning{}
	covers, pages := cacheShares(runtime.GOOS, e.settings.Get().CacheMiB)
	e.allocateLocked(covers, pages)
	path := cacheSplitPath(e.cacheDir)
	e.cacheMu.Unlock()
	if path != "" {
		e.splitFileMu.Lock()
		e.cacheMu.Lock()
		same := e.budgetGen == gen
		e.cacheMu.Unlock()
		if same {
			_ = os.Remove(path)
		}
		e.splitFileMu.Unlock()
	}
}

func (e *env) allocateLocked(covers, pages int64) {
	if e.catalog != nil && e.catalog.disk.Limit() > pages {
		e.catalog.disk.Resize(pages)
	}
	if e.thumbnails != nil {
		e.thumbnails.Resize(covers)
	}
	if e.catalog != nil {
		e.catalog.disk.Resize(pages)
	}
}

// The Hub stays local. Only hashed addresses are read, without constructing
// adapters or issuing requests. Normal scope and age checks still gate reads.
func (e *env) preloadCatalog(modes []Mode) {
	hidden := e.settings.Get().HiddenModes
	var names []string
	for _, m := range []Mode{ModeHongguo, ModeFanqie, ModeBili, ModeYouTube, ModeTVBox, ModeXimalaya, ModeRenren, ModeDongpian} {
		if slices.Contains(modes, m) && !slices.Contains(hidden, m) {
			names = append(names, catalogKey("last-page", string(m)))
		}
	}
	e.catalog.disk.PreloadGroup(names, 2<<20, snapshotDependencies)
}

// Only process-local aggregate demand, never account names or content IDs.
type cacheLearning struct {
	demand        [2]float64
	last, checked time.Time
	samples       int
}

func (l *cacheLearning) observe(now time.Time, page bool, elapsed time.Duration, reused bool) bool {
	if !l.last.IsZero() {
		decay := math.Exp2(-now.Sub(l.last).Minutes() / 15)
		for i := range l.demand {
			l.demand[i] *= decay
		}
	}
	l.last = now
	i := 0
	if page {
		i = 1
	}
	value := 1 + min(1, elapsed.Seconds()/2)
	if reused {
		value += 0.75
	}
	l.demand[i] += value
	l.samples++
	if l.samples < 32 || now.Sub(l.checked) < time.Minute {
		return false
	}
	l.samples = 0
	l.checked = now
	return true
}

// Lend slack in 5% steps. Neither class can lose its last 20% or be
// pushed into the store's 90% eviction band by an adaptive transfer.
func (l *cacheLearning) split(covers, pages, artUsed, pageUsed int64) (int64, int64) {
	total := covers + pages
	step := total / 20 &^ 4095
	floor := (total/5 + 4095) &^ 4095
	score := func(i int, used, limit int64) float64 {
		pressure := float64(used) / float64(limit)
		return pressure * (1 + l.demand[i]/max(1, l.demand[0]+l.demand[1]))
	}
	delta := score(1, pageUsed, pages) - score(0, artUsed, covers)
	if delta > 0.15 && pageUsed*10 >= pages*6 && covers-step >= floor && artUsed*10 <= (covers-step)*8 {
		return covers - step, pages + step
	}
	if delta < -0.15 && artUsed*10 >= covers*6 && pages-step >= floor && pageUsed*10 <= (pages-step)*8 {
		return covers + step, pages - step
	}
	return covers, pages
}

func (e *env) cacheAccess(page bool, elapsed time.Duration, reused bool) {
	if e.settings == nil || e.catalog == nil || e.thumbnails == nil || !e.cacheMu.TryLock() {
		return
	}
	if e.stopped || !e.settings.adaptiveEnabled() || !e.learning.observe(time.Now(), page, elapsed, reused) {
		e.cacheMu.Unlock()
		return
	}
	e.bgWg.Add(1)
	e.cacheMu.Unlock()
	go func() {
		defer e.bgWg.Done()
		e.rebalance()
	}()
}

func (e *env) stopBackground() {
	if e == nil {
		return
	}
	e.cacheMu.Lock()
	e.stopped = true
	e.budgetGen++
	e.cacheMu.Unlock()
	e.bgWg.Wait()
}

func (e *env) rebalance() {
	if e.thumbnails == nil || e.catalog == nil || e.catalog.disk == nil {
		return
	}
	e.cacheMu.Lock()
	if e.stopped {
		e.cacheMu.Unlock()
		return
	}
	gen := e.budgetGen
	e.cacheMu.Unlock()
	// Read store stats outside e.cacheMu so cold index loads never block settings updates.
	art, page := e.thumbnails.Stats(), e.catalog.disk.Stats()
	e.cacheMu.Lock()
	if e.stopped || e.budgetGen != gen || !e.settings.adaptiveEnabled() || e.learning.last.IsZero() {
		e.cacheMu.Unlock()
		return
	}
	covers, pages := e.learning.split(art.Limit, page.Limit, art.Used, page.Used)
	changed := pages != page.Limit
	var sizeMiB int
	if changed {
		e.allocateLocked(covers, pages)
		sizeMiB = e.settings.Get().CacheMiB
	}
	cacheDir := e.cacheDir
	e.cacheMu.Unlock()
	if changed {
		e.splitFileMu.Lock()
		e.cacheMu.Lock()
		same := !e.stopped && e.budgetGen == gen
		e.cacheMu.Unlock()
		if same {
			saveCacheShares(cacheDir, sizeMiB, covers, pages)
		}
		e.splitFileMu.Unlock()
	}
}
