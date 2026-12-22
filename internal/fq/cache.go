// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cacheSubdirName = "cache"
	dirCacheSubdir  = "dir"
	fontCacheSubdir = "fonts"
	maxSafeIDLen    = 128
	chtimesInterval = time.Minute
)

type cacheEntry struct {
	path    string
	size    int64
	atime   time.Time
	chtimed time.Time
}

// DiskCache manages bounded O(1) LRU disk caching for decoded chapters, book
// directories (with TTL), and unpacked fallback fonts under <dir>/cache/.
type DiskCache struct {
	mu            sync.Mutex
	root          string
	limitBytes    int64
	directoryTTL  time.Duration
	now           func() time.Time
	lru           *list.List
	entries       map[string]*list.Element
	totalBytes    int64
	reservedBytes int64
	scanned       bool
}

// NewDiskCache initializes a disk cache under <dir>/cache/.
// Passing dir == "" or limitBytes <= 0 disables disk caching.
func NewDiskCache(dir string, limitBytes int64, directoryTTL time.Duration, now func() time.Time) (*DiskCache, error) {
	if now == nil {
		now = time.Now
	}
	if directoryTTL <= 0 {
		directoryTTL = DefaultDirectoryTTL
	}
	if limitBytes < 0 {
		limitBytes = 0
	}
	c := &DiskCache{
		limitBytes:   limitBytes,
		directoryTTL: directoryTTL,
		now:          now,
		lru:          list.New(),
		entries:      make(map[string]*list.Element),
	}
	dir = strings.TrimSpace(dir)
	if dir != "" {
		c.root = filepath.Clean(filepath.Join(dir, cacheSubdirName))
		if c.limitBytes > 0 {
			c.scanned = true
			if err := c.scanLocked(); err != nil {
				return nil, err
			}
		}
	}
	return c, nil
}

func (c *DiskCache) ensureScannedLocked() error {
	if c.scanned || !c.enabledLocked() {
		return nil
	}
	c.scanned = true
	return c.scanLocked()
}

func (c *DiskCache) enabledLocked() bool {
	return c != nil && c.root != "" && c.limitBytes > 0
}

func (c *DiskCache) scanLocked() error {
	clear(c.entries)
	c.lru.Init()
	c.totalBytes = 0
	if _, err := os.Stat(c.root); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var scanned []*cacheEntry
	err := filepath.WalkDir(c.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".tmp-") {
			_ = os.Remove(p)
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		clean := filepath.Clean(p)
		mod := info.ModTime()
		scanned = append(scanned, &cacheEntry{
			path:    clean,
			size:    info.Size(),
			atime:   mod,
			chtimed: mod,
		})
		c.totalBytes += info.Size()
		return nil
	})
	if err != nil {
		return err
	}
	// Order MRU at front, LRU (oldest atime, smallest path) at back.
	sort.Slice(scanned, func(i, j int) bool {
		if !scanned[i].atime.Equal(scanned[j].atime) {
			return scanned[i].atime.After(scanned[j].atime)
		}
		return scanned[i].path > scanned[j].path
	})
	for _, e := range scanned {
		c.entries[e.path] = c.lru.PushBack(e)
	}
	return nil
}

func isSafeToken(s string) bool {
	if s == "" || len(s) > maxSafeIDLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		isAlpha := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
		isDigit := ch >= '0' && ch <= '9'
		if !isAlpha && !isDigit && ch != '_' && ch != '-' {
			return false
		}
	}
	return true
}

// ValidateStrictID validates that id consists solely of [A-Za-z0-9_-].
func ValidateStrictID(id string) error {
	if !isSafeToken(id) {
		return fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	return nil
}

func safeBookSegment(sourceID, bookID string) (string, error) {
	if bookID == "" || strings.Contains(bookID, "..") || strings.ContainsRune(bookID, '\x00') {
		return "", ErrInvalidID
	}
	src := normalizeSourceID(sourceID)
	if src == BuiltinSourceID {
		if !isSafeToken(bookID) {
			return "", ErrInvalidID
		}
		lower := strings.ToLower(bookID)
		if lower == dirCacheSubdir || lower == fontCacheSubdir ||
			strings.HasPrefix(lower, "b_") || strings.HasPrefix(lower, "s_") || strings.HasPrefix(lower, "h_") {
			return "b_" + bookID, nil
		}
		return bookID, nil
	}
	if !isSafeToken(src) {
		return "", ErrInvalidID
	}
	sum := sha256.Sum256([]byte(strconv.Itoa(len(src)) + ":" + src + "\x00" + bookID))
	return "s_" + hex.EncodeToString(sum[:]), nil
}

func safeItemSegment(sourceID, itemID string) (string, error) {
	if itemID == "" || strings.Contains(itemID, "..") || strings.ContainsRune(itemID, '\x00') {
		return "", ErrInvalidID
	}
	src := normalizeSourceID(sourceID)
	if src == BuiltinSourceID {
		if !isSafeToken(itemID) {
			return "", ErrInvalidID
		}
		return itemID, nil
	}
	sum := sha256.Sum256([]byte(strconv.Itoa(len(src)) + ":" + src + "\x00" + itemID))
	return "h_" + hex.EncodeToString(sum[:]), nil
}

func (c *DiskCache) safeJoin(parts ...string) (string, error) {
	all := make([]string, 0, len(parts)+1)
	all = append(all, c.root)
	all = append(all, parts...)
	full := filepath.Clean(filepath.Join(all...))
	prefix := c.root + string(filepath.Separator)
	if !strings.HasPrefix(full, prefix) {
		return "", ErrInvalidID
	}
	return full, nil
}

func (c *DiskCache) chapterPath(sourceID, bookID, itemID string) (string, error) {
	bk, err := safeBookSegment(sourceID, bookID)
	if err != nil {
		return "", err
	}
	ik, err := safeItemSegment(sourceID, itemID)
	if err != nil {
		return "", err
	}
	return c.safeJoin(bk, ik+".json")
}

func (c *DiskCache) dirPath(sourceID, bookID string) (string, error) {
	bk, err := safeBookSegment(sourceID, bookID)
	if err != nil {
		return "", err
	}
	return c.safeJoin(dirCacheSubdir, bk+".json")
}

func (c *DiskCache) fontPath(fontID, ext string) (string, error) {
	fontID = strings.ToLower(strings.TrimSpace(fontID))
	if !isSafeToken(fontID) {
		return "", ErrInvalidID
	}
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	if ext != "ttf" && ext != "woff" {
		return "", ErrInvalidID
	}
	return c.safeJoin(fontCacheSubdir, fontID+"."+ext)
}

func (c *DiskCache) detachEntryLocked(path string) *cacheEntry {
	el, ok := c.entries[path]
	if !ok {
		return nil
	}
	prev := el.Value.(*cacheEntry)
	c.totalBytes -= prev.size
	c.lru.Remove(el)
	delete(c.entries, path)
	if c.totalBytes < 0 {
		c.totalBytes = 0
	}
	return prev
}

func (c *DiskCache) removeFile(path, root string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent := filepath.Dir(path)
	if root != "" && parent != root {
		_ = os.Remove(parent) // succeeds only if empty
	}
	return nil
}

func (c *DiskCache) removeVictims(victims []*cacheEntry, root string) error {
	var firstErr error
	var failed []*cacheEntry
	for _, v := range victims {
		if err := c.removeFile(v.path, root); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			failed = append(failed, v)
		}
	}
	if len(failed) > 0 {
		c.mu.Lock()
		for _, v := range failed {
			if _, exists := c.entries[v.path]; !exists {
				c.entries[v.path] = c.lru.PushBack(v)
				c.totalBytes += v.size
			}
		}
		over := c.totalBytes > c.limitBytes
		c.mu.Unlock()
		if over {
			return firstErr
		}
	}
	return nil
}

func (c *DiskCache) writeEntry(path string, data []byte) error {
	size := int64(len(data))
	c.mu.Lock()
	if !c.enabledLocked() {
		c.mu.Unlock()
		return nil
	}
	if err := c.ensureScannedLocked(); err != nil {
		c.mu.Unlock()
		return err
	}
	root := c.root
	if size > c.limitBytes {
		prev := c.detachEntryLocked(path)
		c.mu.Unlock()
		if err := c.removeFile(path, root); err != nil {
			if prev != nil {
				c.mu.Lock()
				if _, exists := c.entries[prev.path]; !exists {
					c.entries[prev.path] = c.lru.PushBack(prev)
					c.totalBytes += prev.size
				}
				c.mu.Unlock()
			}
			return err
		}
		return nil
	}
	prevEl, hadPrev := c.entries[path]
	delta := size
	if hadPrev {
		delta = size - prevEl.Value.(*cacheEntry).size
	}
	victims := c.planEvictionLocked(max(int64(0), delta), path)
	// Reserve incoming bytes before unlocking so concurrent writers cannot
	// collectively overshoot limitBytes while staging files off-lock.
	if c.totalBytes+c.reservedBytes+max(int64(0), delta) > c.limitBytes {
		c.mu.Unlock()
		_ = c.removeVictims(victims, root)
		return nil
	}
	reserved := size
	c.reservedBytes += reserved
	c.mu.Unlock()
	defer func() {
		if reserved > 0 {
			c.mu.Lock()
			c.reservedBytes = max(int64(0), c.reservedBytes-reserved)
			c.mu.Unlock()
		}
	}()

	if err := c.removeVictims(victims, root); err != nil {
		return err
	}

	// Perform atomic temp+rename write outside DiskCache.mu without per-file fsync
	// (cache entries are rebuildable and match assetcache's writeTempNoSync policy).
	if err := writeCacheFileNoSync(path, data, 0o600); err != nil {
		return err
	}
	now := c.now()
	c.mu.Lock()
	c.reservedBytes = max(int64(0), c.reservedBytes-reserved)
	reserved = 0
	if !c.enabledLocked() {
		c.mu.Unlock()
		return nil
	}
	if el, ok := c.entries[path]; ok {
		e := el.Value.(*cacheEntry)
		c.totalBytes -= e.size
		e.size = size
		e.atime = now
		e.chtimed = now
		c.lru.MoveToFront(el)
	} else {
		e := &cacheEntry{
			path:    path,
			size:    size,
			atime:   now,
			chtimed: now,
		}
		c.entries[path] = c.lru.PushFront(e)
	}
	c.totalBytes += size
	if c.totalBytes < 0 {
		c.totalBytes = 0
	}
	extra := c.planEvictionLocked(0, path)
	root = c.root
	c.mu.Unlock()
	if len(extra) > 0 {
		_ = c.removeVictims(extra, root)
	}
	return nil
}

func (c *DiskCache) touch(path string) {
	now := c.now()
	needChtimes := false
	c.mu.Lock()
	if el, ok := c.entries[path]; ok {
		e := el.Value.(*cacheEntry)
		e.atime = now
		c.lru.MoveToFront(el)
		if now.Sub(e.chtimed) >= chtimesInterval {
			e.chtimed = now
			needChtimes = true
		}
	} else {
		needChtimes = true
	}
	c.mu.Unlock()
	if needChtimes {
		_ = os.Chtimes(path, now, now)
	}
}

func (c *DiskCache) planEvictionLocked(incoming int64, excludePath string) []*cacheEntry {
	if c.totalBytes+c.reservedBytes+incoming <= c.limitBytes {
		return nil
	}
	var victims []*cacheEntry
	for el := c.lru.Back(); el != nil && c.totalBytes+c.reservedBytes+incoming > c.limitBytes; {
		prev := el.Prev()
		e := el.Value.(*cacheEntry)
		if e.path == excludePath {
			el = prev
			continue
		}
		c.lru.Remove(el)
		delete(c.entries, e.path)
		c.totalBytes -= e.size
		victims = append(victims, e)
		el = prev
	}
	if c.totalBytes < 0 {
		c.totalBytes = 0
	}
	return victims
}

// GetChapter returns a cached ChapterContent, or (nil, false, nil) on miss.
func (c *DiskCache) GetChapter(sourceID, bookID, itemID string) (*ChapterContent, bool, error) {
	if _, err := safeBookSegment(sourceID, bookID); err != nil {
		return nil, false, err
	}
	if _, err := safeItemSegment(sourceID, itemID); err != nil {
		return nil, false, err
	}
	c.mu.Lock()
	if !c.enabledLocked() {
		c.mu.Unlock()
		return nil, false, nil
	}
	p, err := c.chapterPath(sourceID, bookID, itemID)
	_, present := c.entries[p]
	c.mu.Unlock()
	if err != nil {
		return nil, false, err
	}
	if !present {
		return nil, false, nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.mu.Lock()
			c.detachEntryLocked(p)
			c.mu.Unlock()
			return nil, false, nil
		}
		return nil, false, err
	}
	var ch ChapterContent
	if err := json.Unmarshal(raw, &ch); err != nil {
		c.mu.Lock()
		c.detachEntryLocked(p)
		root := c.root
		c.mu.Unlock()
		_ = c.removeFile(p, root)
		return nil, false, nil
	}
	c.touch(p)
	ch.Cached = true
	return &ch, true, nil
}

// PutChapter writes a decoded ChapterContent to the bounded LRU cache.
func (c *DiskCache) PutChapter(sourceID, bookID, itemID string, ch *ChapterContent) error {
	if ch == nil {
		return nil
	}
	if _, err := safeBookSegment(sourceID, bookID); err != nil {
		return err
	}
	if _, err := safeItemSegment(sourceID, itemID); err != nil {
		return err
	}
	c.mu.Lock()
	if !c.enabledLocked() {
		c.mu.Unlock()
		return nil
	}
	p, err := c.chapterPath(sourceID, bookID, itemID)
	c.mu.Unlock()
	if err != nil {
		return err
	}
	cp := *ch
	cp.Cached = false
	data, err := json.Marshal(&cp)
	if err != nil {
		return err
	}
	return c.writeEntry(p, data)
}

// ListCachedChapters reads all cached chapters belonging to one book.
func (c *DiskCache) ListCachedChapters(sourceID, bookID string) ([]ChapterContent, error) {
	bk, err := safeBookSegment(sourceID, bookID)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if !c.enabledLocked() {
		c.mu.Unlock()
		return nil, nil
	}
	bookDir, err := c.safeJoin(bk)
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}

	dirEntries, err := os.ReadDir(bookDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]ChapterContent, 0, len(dirEntries))
	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".json") || strings.HasPrefix(de.Name(), ".tmp-") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(bookDir, de.Name()))
		if err != nil {
			continue
		}
		var ch ChapterContent
		if err := json.Unmarshal(raw, &ch); err != nil {
			continue
		}
		ch.Cached = true
		out = append(out, ch)
	}
	sort.Slice(out, func(i, j int) bool {
		oi, oj := out[i].Order, out[j].Order
		if oi == 0 {
			oi = out[i].RealOrder
		}
		if oj == 0 {
			oj = out[j].RealOrder
		}
		if oi != oj {
			return oi < oj
		}
		return out[i].ItemID < out[j].ItemID
	})
	return out, nil
}

// GetDirectory returns a fresh cached Directory if within DirectoryTTL.
func (c *DiskCache) GetDirectory(sourceID, bookID string) (*Directory, bool, error) {
	if _, err := safeBookSegment(sourceID, bookID); err != nil {
		return nil, false, err
	}
	c.mu.Lock()
	if !c.enabledLocked() {
		c.mu.Unlock()
		return nil, false, nil
	}
	p, err := c.dirPath(sourceID, bookID)
	ttl := c.directoryTTL
	_, present := c.entries[p]
	c.mu.Unlock()
	if err != nil {
		return nil, false, err
	}
	if !present {
		return nil, false, nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.mu.Lock()
			c.detachEntryLocked(p)
			c.mu.Unlock()
			return nil, false, nil
		}
		return nil, false, err
	}
	var dir Directory
	if err := json.Unmarshal(raw, &dir); err != nil {
		c.mu.Lock()
		c.detachEntryLocked(p)
		root := c.root
		c.mu.Unlock()
		_ = c.removeFile(p, root)
		return nil, false, nil
	}
	if !dir.FetchedAt.IsZero() && c.now().Sub(dir.FetchedAt) > ttl {
		c.mu.Lock()
		c.detachEntryLocked(p)
		root := c.root
		c.mu.Unlock()
		_ = c.removeFile(p, root)
		return nil, false, nil
	}
	c.touch(p)
	dir.Cached = true
	return &dir, true, nil
}

// PutDirectory writes a Directory snapshot to cache/dir/<bookID>.json.
func (c *DiskCache) PutDirectory(sourceID, bookID string, dir *Directory) error {
	if dir == nil {
		return nil
	}
	if _, err := safeBookSegment(sourceID, bookID); err != nil {
		return err
	}
	c.mu.Lock()
	if !c.enabledLocked() {
		c.mu.Unlock()
		return nil
	}
	p, err := c.dirPath(sourceID, bookID)
	c.mu.Unlock()
	if err != nil {
		return err
	}
	cp := *dir
	cp.Cached = false
	if cp.FetchedAt.IsZero() {
		cp.FetchedAt = c.now().UTC()
	}
	data, err := json.Marshal(&cp)
	if err != nil {
		return err
	}
	return c.writeEntry(p, data)
}

// GetFont returns cached font bytes (.ttf or .woff) for fontID.
func (c *DiskCache) GetFont(fontID, ext string) ([]byte, bool, error) {
	c.mu.Lock()
	if !c.enabledLocked() {
		c.mu.Unlock()
		return nil, false, nil
	}
	p, err := c.fontPath(fontID, ext)
	_, present := c.entries[p]
	c.mu.Unlock()
	if err != nil {
		return nil, false, err
	}
	if !present {
		return nil, false, nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.mu.Lock()
			c.detachEntryLocked(p)
			c.mu.Unlock()
			return nil, false, nil
		}
		return nil, false, err
	}
	c.touch(p)
	return raw, true, nil
}

// PutFont writes font bytes (.ttf or .woff) into the bounded LRU cache.
func (c *DiskCache) PutFont(fontID, ext string, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	c.mu.Lock()
	if !c.enabledLocked() {
		c.mu.Unlock()
		return nil
	}
	p, err := c.fontPath(fontID, ext)
	c.mu.Unlock()
	if err != nil {
		return err
	}
	return c.writeEntry(p, data)
}

// Clear removes all cached files under <dir>/cache/.
// Renames the cache directory atomically under mu and removes it off-lock so
// concurrent readers/writers are never stalled by large directory removals.
func (c *DiskCache) Clear() error {
	c.mu.Lock()
	clear(c.entries)
	c.lru.Init()
	c.totalBytes = 0
	c.scanned = true
	root := c.root
	var trash string
	if root != "" {
		candidate := fmt.Sprintf("%s.trash-%d", root, time.Now().UnixNano())
		if err := os.Rename(root, candidate); err == nil {
			trash = candidate
		} else if !errors.Is(err, os.ErrNotExist) {
			// Fallback to direct removal off-lock if rename failed across mounts.
			trash = root
		}
	}
	c.mu.Unlock()
	if trash != "" {
		if err := os.RemoveAll(trash); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Stats returns current cache size, file count, configured limit, and enabled flag.
func (c *DiskCache) Stats() CacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.ensureScannedLocked()
	return CacheStats{
		Bytes:      c.totalBytes,
		Files:      len(c.entries),
		LimitBytes: c.limitBytes,
		Enabled:    c.enabledLocked(),
	}
}

// SetLimitBytes updates the cache byte limit, evicting older entries if needed.
func (c *DiskCache) SetLimitBytes(limitBytes int64) error {
	if limitBytes < 0 {
		limitBytes = 0
	}
	c.mu.Lock()
	wasEnabled := c.enabledLocked()
	c.limitBytes = limitBytes
	if !c.enabledLocked() {
		c.mu.Unlock()
		return nil
	}
	if !wasEnabled || !c.scanned {
		c.scanned = true
		if err := c.scanLocked(); err != nil {
			c.mu.Unlock()
			return err
		}
	}
	victims := c.planEvictionLocked(0, "")
	root := c.root
	c.mu.Unlock()
	return c.removeVictims(victims, root)
}
