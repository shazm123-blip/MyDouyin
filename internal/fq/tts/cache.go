// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package tts

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxSafeSegmentLen = 96
	chtimesInterval   = time.Minute
)

var cacheTmpSeq atomic.Uint64

// CacheStats summarizes disk usage of the TTS audio cache.
type CacheStats struct {
	Enabled    bool
	Dir        string
	Bytes      int64
	Files      int
	LimitBytes int64
}

type cacheEntry struct {
	path    string
	size    int64
	atime   time.Time
	chtimed time.Time
}

// Cache is a bounded O(1) LRU disk cache for synthesized TTS audio clips.
// Entries are stored under `<dir>/<bookKey>/<itemID>/<sha256>.<format>` (or
// `<dir>/_shared/<prefix>/<sha256>.<format>` when book metadata is absent).
type Cache struct {
	mu         sync.Mutex
	root       string
	limitBytes int64
	now        func() time.Time
	lru        *list.List
	entries    map[string]*list.Element
	totalBytes int64
	gen        uint64
}

// NewCache opens or initializes a bounded LRU cache rooted at dir.
// Empty dir or limitBytes <= 0 creates a disabled cache.
func NewCache(dir string, limitBytes int64, now func() time.Time) (*Cache, error) {
	if now == nil {
		now = time.Now
	}
	if limitBytes < 0 {
		limitBytes = 0
	}
	c := &Cache{
		limitBytes: limitBytes,
		now:        now,
		lru:        list.New(),
		entries:    make(map[string]*list.Element),
	}
	dir = strings.TrimSpace(dir)
	if dir != "" {
		c.root = filepath.Clean(dir)
		if c.limitBytes > 0 {
			if err := c.scanLocked(); err != nil {
				return nil, err
			}
		}
	}
	return c, nil
}

// CacheKey returns the deterministic SHA-256 hex digest for a synthesis request.
func CacheKey(provider, voice, format, text string) string {
	h := sha256.New()
	h.Write([]byte(strings.ToLower(strings.TrimSpace(provider))))
	h.Write([]byte{0})
	h.Write([]byte(strings.TrimSpace(voice)))
	h.Write([]byte{0})
	h.Write([]byte(NormalizeFormat(format)))
	h.Write([]byte{0})
	h.Write([]byte(NormalizeText(text)))
	return hex.EncodeToString(h.Sum(nil))
}

func safeSegment(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, ":", "_")
	if s == "." || s == ".." || len(s) > maxSafeSegmentLen {
		sum := sha256.Sum256([]byte(s))
		return hex.EncodeToString(sum[:16])
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		ok := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '_' || ch == '-' || ch == '.'
		if !ok {
			sum := sha256.Sum256([]byte(s))
			return hex.EncodeToString(sum[:16])
		}
	}
	if strings.Contains(s, "..") {
		sum := sha256.Sum256([]byte(s))
		return hex.EncodeToString(sum[:16])
	}
	return s
}

func (c *Cache) enabledLocked() bool {
	return c != nil && c.root != "" && c.limitBytes > 0
}

func (c *Cache) entryPathLocked(bookKey, itemID, key, format string) string {
	ext := NormalizeFormat(format)
	bk := safeSegment(bookKey)
	it := safeSegment(itemID)
	if bk != "" && it != "" {
		return filepath.Join(c.root, bk, it, key+"."+ext)
	}
	return filepath.Join(c.root, "_shared", key[:2], key+"."+ext)
}

func (c *Cache) scanLocked() error {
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
		if d.IsDir() || strings.HasPrefix(d.Name(), ".tmp-") {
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

// Get retrieves a cached audio clip and refreshes its LRU timestamp.
func (c *Cache) Get(bookKey, itemID, provider, voice, format, text string) ([]byte, bool) {
	if c == nil {
		return nil, false
	}
	key := CacheKey(provider, voice, format, text)
	c.mu.Lock()
	if !c.enabledLocked() {
		c.mu.Unlock()
		return nil, false
	}
	p := c.entryPathLocked(bookKey, itemID, key, format)
	gen := c.gen
	c.mu.Unlock()

	data, err := os.ReadFile(p)
	if err != nil || len(data) == 0 {
		if errors.Is(err, os.ErrNotExist) {
			c.mu.Lock()
			if c.gen == gen {
				if el, ok := c.entries[p]; ok {
					c.totalBytes -= el.Value.(*cacheEntry).size
					c.lru.Remove(el)
					delete(c.entries, p)
				}
			}
			c.mu.Unlock()
		}
		return nil, false
	}

	now := c.now()
	needChtimes := false
	c.mu.Lock()
	if c.enabledLocked() && c.gen == gen {
		if el, ok := c.entries[p]; ok {
			e := el.Value.(*cacheEntry)
			c.totalBytes -= e.size
			e.size = int64(len(data))
			e.atime = now
			c.totalBytes += e.size
			c.lru.MoveToFront(el)
			if now.Sub(e.chtimed) >= chtimesInterval {
				e.chtimed = now
				needChtimes = true
			}
		} else {
			e := &cacheEntry{path: p, size: int64(len(data)), atime: now, chtimed: now}
			c.entries[p] = c.lru.PushFront(e)
			c.totalBytes += e.size
			needChtimes = true
		}
	}
	c.mu.Unlock()
	if needChtimes {
		_ = os.Chtimes(p, now, now)
	}
	return data, true
}

// Put atomically stores audio bytes and evicts the least-recently-used entries
// until total disk usage fits within limitBytes.
func (c *Cache) Put(bookKey, itemID, provider, voice, format, text string, data []byte) error {
	if c == nil || len(data) == 0 {
		return nil
	}
	key := CacheKey(provider, voice, format, text)

	c.mu.Lock()
	if !c.enabledLocked() || int64(len(data)) > c.limitBytes {
		c.mu.Unlock()
		return nil
	}
	p := c.entryPathLocked(bookKey, itemID, key, format)
	c.mu.Unlock()

	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(dir, fmt.Sprintf(".tmp-%s-%d", key[:12], cacheTmpSeq.Add(1)))
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	now := c.now()
	_ = os.Chtimes(p, now, now)

	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.enabledLocked() {
		_ = os.Remove(p)
		return nil
	}
	if el, ok := c.entries[p]; ok {
		e := el.Value.(*cacheEntry)
		c.totalBytes -= e.size
		e.size = int64(len(data))
		e.atime = now
		e.chtimed = now
		c.lru.MoveToFront(el)
	} else {
		e := &cacheEntry{path: p, size: int64(len(data)), atime: now, chtimed: now}
		c.entries[p] = c.lru.PushFront(e)
	}
	c.totalBytes += int64(len(data))
	c.evictLocked()
	return nil
}

func (c *Cache) evictLocked() {
	if c.totalBytes <= c.limitBytes || c.lru.Len() == 0 {
		return
	}
	for el := c.lru.Back(); el != nil && c.totalBytes > c.limitBytes; {
		prev := el.Prev()
		e := el.Value.(*cacheEntry)
		_ = os.Remove(e.path)
		c.lru.Remove(el)
		delete(c.entries, e.path)
		c.totalBytes -= e.size
		c.pruneEmptyParentsLocked(filepath.Dir(e.path))
		el = prev
	}
	if c.totalBytes < 0 {
		c.totalBytes = 0
	}
}

func (c *Cache) pruneEmptyParentsLocked(dir string) {
	for dir != "" && dir != c.root && strings.HasPrefix(dir, c.root+string(filepath.Separator)) {
		if err := os.Remove(dir); err != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// SetLimitBytes updates the byte budget and immediately evicts excess entries.
func (c *Cache) SetLimitBytes(limitBytes int64) error {
	if c == nil {
		return nil
	}
	if limitBytes < 0 {
		limitBytes = 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	wasDisabled := c.limitBytes == 0
	c.limitBytes = limitBytes
	if c.root == "" {
		return nil
	}
	if limitBytes == 0 {
		c.gen++
		clear(c.entries)
		c.lru.Init()
		c.totalBytes = 0
		return nil
	}
	if wasDisabled {
		if err := c.scanLocked(); err != nil {
			return err
		}
	}
	c.evictLocked()
	return nil
}

// Clear removes all cached audio files under the cache root directory.
func (c *Cache) Clear() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	clear(c.entries)
	c.lru.Init()
	c.totalBytes = 0
	if c.root == "" {
		return nil
	}
	ents, err := os.ReadDir(c.root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var firstErr error
	for _, ent := range ents {
		if err := os.RemoveAll(filepath.Join(c.root, ent.Name())); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Stats returns a snapshot of the cache's configuration and disk usage.
func (c *Cache) Stats() CacheStats {
	if c == nil {
		return CacheStats{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return CacheStats{
		Enabled:    c.enabledLocked(),
		Dir:        c.root,
		Bytes:      c.totalBytes,
		Files:      len(c.entries),
		LimitBytes: c.limitBytes,
	}
}
