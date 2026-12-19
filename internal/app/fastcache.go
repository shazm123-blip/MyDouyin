package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"douyin/internal/dy"
	"douyin/internal/hg"
)

const (
	fastCacheTTL       = 24 * time.Hour
	coverCacheMaxFiles = 96
	coverCacheMaxBytes = 16 << 20
	coverIndexMaxDirs  = 16
	orbitCacheMaxItems = orbitRing
	hgCacheMaxItems    = 16
)

type orbitSnapshot struct {
	SavedAt time.Time  `json:"savedAt"`
	Videos  []dy.Video `json:"videos"`
}

type hgDiscoverSnapshot struct {
	SavedAt time.Time   `json:"savedAt"`
	Channel string      `json:"channel"`
	Items   []hg.Series `json:"items"`
}

func (a *app) orbitCachePath() string {
	if a.cacheDir == "" {
		return ""
	}
	return filepath.Join(a.cacheDir, "orbit-picks.json")
}

func (a *app) hgDiscoverCachePath(channel string) string {
	if a.cacheDir == "" {
		return ""
	}
	switch channel {
	case "", hgDiscoverChannels[0]:
		return filepath.Join(a.cacheDir, "hg-discover.json")
	case "真人剧":
		return filepath.Join(a.cacheDir, "hg-discover-live.json")
	case "漫剧":
		return filepath.Join(a.cacheDir, "hg-discover-comic.json")
	default:
		return ""
	}
}

func (a *app) coverCacheDir() string {
	if a.cacheDir == "" {
		return ""
	}
	return filepath.Join(a.cacheDir, "covers")
}

// loadOrbitCache seeds 引力场's 精选 ring from the last session's unseen videos
// so the opening frame renders immediately while a fresh batch fetches in parallel.
func (a *app) loadOrbitCache() {
	path := a.orbitCachePath()
	if path == "" || a.orbitPicks == nil || len(a.orbitPicks.list) > 0 {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var snap orbitSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return
	}
	if len(snap.Videos) == 0 || snap.SavedAt.IsZero() || time.Since(snap.SavedAt) > fastCacheTTL {
		return
	}
	n := min(len(snap.Videos), orbitCacheMaxItems)
	for _, v := range snap.Videos[:n] {
		if v.Live != nil {
			continue
		}
		a.orbitPicks.list = append(a.orbitPicks.list, &slot{v: v, cached: true})
	}
}

// saveOrbitCache persists the next unseen ring of 引力场 精选 so the next
// launch opens immediately on fresh, unseen covers.
func (a *app) saveOrbitCache() {
	path := a.orbitCachePath()
	if path == "" || a.orbitPicks == nil || len(a.orbitPicks.list) == 0 {
		return
	}
	start := a.orbit.offset + orbitRing
	if start >= len(a.orbitPicks.list) {
		start = a.orbit.offset
	}
	if start >= len(a.orbitPicks.list) {
		start = 0
	}
	var vs []dy.Video
	for _, s := range a.orbitPicks.list[start:] {
		if s.v.Live != nil {
			continue
		}
		vs = append(vs, s.v)
		if len(vs) >= orbitCacheMaxItems {
			break
		}
	}
	if len(vs) == 0 {
		return
	}
	snap := orbitSnapshot{SavedAt: time.Now(), Videos: vs}
	go writeJSONAtomic(path, snap)
}

// loadHGDiscoverCache seeds a MyHongguo discover channel from disk so the
// first open shows cards immediately while refreshing live data in the background.
func (a *app) loadHGDiscoverCache(h *hgApp, channel string) {
	if channel == "" {
		channel = hgDiscoverChannels[0]
	}
	path := a.hgDiscoverCachePath(channel)
	if path == "" || h == nil {
		return
	}
	l := h.discoverList(channel)
	if len(l.items) > 0 || l.loaded {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var snap hgDiscoverSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return
	}
	if snap.Channel != channel || len(snap.Items) == 0 || snap.SavedAt.IsZero() || time.Since(snap.SavedAt) > fastCacheTTL {
		return
	}
	l.appendUnique(snap.Items)
	l.stale = true
}

func (a *app) saveHGDiscoverCache(channel string, items []hg.Series) {
	// These files are shared across logins. Only cache guest results.
	if api := a.hg.auth.api; api != nil && api.LoggedIn() {
		return
	}
	path := a.hgDiscoverCachePath(channel)
	if path == "" || len(items) == 0 {
		return
	}
	n := min(len(items), hgCacheMaxItems)
	snap := hgDiscoverSnapshot{
		SavedAt: time.Now(),
		Channel: channel,
		Items:   append([]hg.Series(nil), items[:n]...),
	}
	go writeJSONAtomic(path, snap)
}

func writeJSONAtomic(path string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, time.Now().UnixNano())
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
	}
}

var coverCacheReads, coverCacheWrites atomic.Int64

const (
	coverWriteQueueSize = 8
	maxQueuedCoverBytes = 2 << 20
)

type coverFile struct {
	name string
	size int64
	mod  time.Time
}

// Only the serial disk worker owns these newest-first lists. Keep a bounded
// set of active directories so writes need no directory scan on the hot path.
type coverIndex map[string][]coverFile

var coverWrites = sync.OnceValue(func() chan func(coverIndex) {
	q := make(chan func(coverIndex), coverWriteQueueSize)
	go func() {
		index := make(coverIndex)
		for work := range q {
			work(index)
		}
	}()
	return q
})

func queueCoverWrite(dir, url string, maxEdge int, data []byte) {
	if dir == "" || maxEdge > coverEdge || len(data) == 0 || cap(data) > maxQueuedCoverBytes {
		return
	}
	// This cache is optional. Under load the next visit can refill skipped entries.
	select {
	case coverWrites() <- func(index coverIndex) { index.write(dir, url, maxEdge, data) }:
	default:
	}
}

func coverCacheFile(dir, url string, maxEdge int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d|%s", maxEdge, url)))
	return filepath.Join(dir, hex.EncodeToString(sum[:8])+".img")
}

func readCoverCache(dir, url string, maxEdge int) []byte {
	if dir == "" || url == "" {
		return nil
	}
	coverCacheReads.Add(1)
	b, err := os.ReadFile(coverCacheFile(dir, url, maxEdge))
	if err != nil || len(b) == 0 {
		return nil
	}
	return b
}

func (index coverIndex) write(dir, url string, maxEdge int, data []byte) {
	if dir == "" || url == "" || len(data) == 0 {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	dst := coverCacheFile(dir, url, maxEdge)
	tmp := fmt.Sprintf("%s.%d.tmp", dst, time.Now().UnixNano())
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		_ = os.Remove(tmp)
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return
	}
	coverCacheWrites.Add(1)
	files := index[dir]
	if files == nil {
		if len(index) >= coverIndexMaxDirs {
			clear(index)
		}
		index[dir] = pruneCoverCache(dir, coverCacheMaxFiles)
		return
	}
	name := filepath.Base(dst)
	files = slices.DeleteFunc(files, func(f coverFile) bool { return f.name == name })
	files = slices.Insert(files, 0, coverFile{name: name, size: int64(len(data))})
	index[dir] = trimCoverCache(dir, files, coverCacheMaxFiles)
}

// queueCoverCacheCleanup runs off the UI thread. Submit just one directory at
// a time so ordinary cover writes can run between maintenance jobs.
func queueCoverCacheCleanup(root string) {
	if root == "" {
		return
	}
	clean := func(dir string) {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return
		}
		done := make(chan struct{})
		coverWrites() <- func(index coverIndex) {
			files := pruneCoverCache(dir, coverCacheMaxFiles)
			if _, active := index[dir]; active {
				index[dir] = files
			}
			close(done)
		}
		<-done
	}
	for _, name := range []string{"covers", "bili-covers", "fq-covers", "live-covers", "rr-covers", "tv-covers", "xm-covers", "yt-covers"} {
		clean(filepath.Join(root, name))
	}
	plugins := filepath.Join(root, "plugin-covers")
	if info, err := os.Lstat(plugins); err == nil && info.IsDir() {
		entries, _ := os.ReadDir(plugins)
		for _, e := range entries {
			if e.IsDir() {
				clean(filepath.Join(plugins, e.Name()))
			}
		}
	}
}

func pruneCoverCache(dir string, keep int) []coverFile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var files []coverFile
	for _, e := range entries {
		name := e.Name()
		// Only coverCacheFile's 16-hex-digit names, never temporary files or links.
		if len(name) != 20 || filepath.Ext(name) != ".img" || !e.Type().IsRegular() {
			continue
		}
		if _, err := hex.DecodeString(name[:16]); err != nil {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, coverFile{name: name, mod: info.ModTime(), size: info.Size()})
	}
	slices.SortStableFunc(files, func(a, b coverFile) int { return b.mod.Compare(a.mod) })
	return slices.Clone(trimCoverCache(dir, files, keep))
}

func trimCoverCache(dir string, files []coverFile, keep int) []coverFile {
	remaining := int64(coverCacheMaxBytes)
	kept := files[:0]
	rescan := false
	for _, f := range files {
		if len(kept) >= keep || f.size > remaining {
			// A cached path may have changed since the last scan. Never remove
			// a replacement directory or link, and retry failed evictions later.
			path := filepath.Join(dir, f.name)
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() || info.Size() != f.size || os.Remove(path) != nil {
				rescan = true
			}
			continue
		}
		remaining -= f.size
		kept = append(kept, f)
	}
	if rescan {
		return nil
	}
	return kept
}
