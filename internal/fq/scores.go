// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	scoreCacheFileName      = "fanqie-scores.json"
	scoreCacheMaxEntries    = 4096
	scoreCacheTTL           = 7 * 24 * time.Hour
	scoreNegCacheTTL        = 1 * time.Hour
	maxScoreExtractDepth    = 16
	maxScoreCacheFileSize   = 2 << 20
	scoreEnrichBatchTimeout = 6 * time.Second
)

// NormalizeBookScore validates a raw Fanqie rating string and formats genuine
// numeric book ratings in (0, 10] with one decimal place (e.g. "9.4").
// Zero values, negative values, and popularity strings (e.g. "2550万热度")
// return "".
func NormalizeBookScore(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.TrimPrefix(s, "★")
	s = strings.TrimSuffix(s, "分")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	val, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		return ""
	}
	if val <= 0 || val > 10.0 {
		return ""
	}
	rounded := math.Round(val*10) / 10
	if rounded <= 0 || rounded > 10.0 {
		return ""
	}
	return fmt.Sprintf("%.1f", rounded)
}

// extractRawBookScores scans an arbitrary Fanqie/OHG JSON payload for book
// objects carrying both a book identifier (book_id / bookId / series_id) and a
// valid numeric rating in "score".
func extractRawBookScores(body []byte, dst map[string]string) {
	if dst == nil || len(body) == 0 || !bytes.Contains(body, []byte(`"score"`)) {
		return
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return
	}
	walkRawBookScores(root, dst, 0)
}

func walkRawBookScores(v any, dst map[string]string, depth int) {
	if depth >= maxScoreExtractDepth || v == nil {
		return
	}
	switch x := v.(type) {
	case map[string]any:
		if rawScore, hasScore := x["score"]; hasScore {
			if score := NormalizeBookScore(jsonScalarString(rawScore)); score != "" {
				id := cmp.Or(
					jsonScalarString(x["book_id"]),
					jsonScalarString(x["bookId"]),
					jsonScalarString(x["series_id"]),
					jsonScalarString(x["seriesId"]),
				)
				if id != "" {
					dst[id] = score
				}
			}
		}
		for _, child := range x {
			switch child.(type) {
			case map[string]any, []any:
				walkRawBookScores(child, dst, depth+1)
			}
		}
	case []any:
		for _, item := range x {
			switch item.(type) {
			case map[string]any, []any:
				walkRawBookScores(item, dst, depth+1)
			}
		}
	}
}

func jsonScalarString(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case json.Number:
		return strings.TrimSpace(x.String())
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	default:
		return ""
	}
}

type bookScoreEntry struct {
	Score string `json:"s"`
	At    int64  `json:"t"`
}

type bookScoreDiskState struct {
	Version int                       `json:"version"`
	Scores  map[string]bookScoreEntry `json:"scores"`
}

const scorePersistDelay = 3 * time.Second

// bookScoreCache keeps a bounded in-memory + disk cache of built-in Fanqie book
// ratings (bookID -> normalized score) plus a short-lived in-memory negative
// cache for books confirmed to have no score yet.
type bookScoreCache struct {
	mu           sync.RWMutex
	persistMu    sync.Mutex
	persistGen   uint64
	flushedGen   uint64
	persistTimer *time.Timer
	path         string
	now          func() time.Time
	entries      map[string]bookScoreEntry
	neg          map[string]int64
}

func newBookScoreCache(dir string, now func() time.Time) *bookScoreCache {
	if now == nil {
		now = time.Now
	}
	c := &bookScoreCache{
		now:     now,
		entries: make(map[string]bookScoreEntry),
		neg:     make(map[string]int64),
	}
	if d := strings.TrimSpace(dir); d != "" {
		c.path = filepath.Join(d, scoreCacheFileName)
		c.load()
	}
	return c
}

func (c *bookScoreCache) load() {
	if c.path == "" {
		return
	}
	raw, err := os.ReadFile(c.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		return
	}
	if len(raw) == 0 || len(raw) > maxScoreCacheFileSize {
		return
	}
	var st bookScoreDiskState
	if err := json.Unmarshal(raw, &st); err != nil {
		return
	}
	cutoff := c.now().UTC().Add(-scoreCacheTTL).Unix()
	for id, ent := range st.Scores {
		id = strings.TrimSpace(id)
		score := NormalizeBookScore(ent.Score)
		if id == "" || score == "" || ent.At < cutoff {
			continue
		}
		c.entries[id] = bookScoreEntry{Score: score, At: ent.At}
	}
	c.pruneLocked()
}

// Get returns a fresh cached rating. hit is true for both positive cached
// scores and active in-memory negative entries (score == "").
func (c *bookScoreCache) Get(bookID string) (score string, hit bool) {
	if c == nil {
		return "", false
	}
	bookID = strings.TrimSpace(bookID)
	if bookID == "" {
		return "", false
	}
	nowUnix := c.now().UTC().Unix()
	c.mu.RLock()
	defer c.mu.RUnlock()
	if ent, ok := c.entries[bookID]; ok {
		if nowUnix-ent.At <= int64(scoreCacheTTL.Seconds()) {
			return ent.Score, true
		}
	}
	if negAt, ok := c.neg[bookID]; ok {
		if nowUnix-negAt <= int64(scoreNegCacheTTL.Seconds()) {
			return "", true
		}
	}
	return "", false
}

// GetScore returns a fresh positive rating if cached, or "".
func (c *bookScoreCache) GetScore(bookID string) string {
	score, ok := c.Get(bookID)
	if !ok {
		return ""
	}
	return score
}

// Put stores a single normalized rating. Empty raw scores are ignored.
func (c *bookScoreCache) Put(bookID, rawScore string) {
	if c == nil {
		return
	}
	score := NormalizeBookScore(rawScore)
	if score == "" {
		return
	}
	c.PutBatch(map[string]string{bookID: score})
}

// PutBatch records a batch of bookID -> score results. Non-empty normalized
// scores are persisted; empty scores are recorded in the short-lived in-memory
// negative cache only when no positive score is currently cached.
func (c *bookScoreCache) PutBatch(scores map[string]string) {
	if c == nil || len(scores) == 0 {
		return
	}
	nowUnix := c.now().UTC().Unix()
	c.mu.Lock()
	dirty := false
	for rawID, rawScore := range scores {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		if norm := NormalizeBookScore(rawScore); norm != "" {
			delete(c.neg, id)
			prev, exists := c.entries[id]
			if !exists || prev.Score != norm || nowUnix-prev.At >= int64((6*time.Hour).Seconds()) {
				c.entries[id] = bookScoreEntry{Score: norm, At: nowUnix}
				dirty = true
			}
			continue
		}
		if _, hasPos := c.entries[id]; !hasPos {
			c.neg[id] = nowUnix
		}
	}
	if len(c.neg) > scoreCacheMaxEntries {
		c.pruneLocked()
	}
	if dirty {
		c.pruneLocked()
		c.persistGen++
		if c.path != "" && c.persistTimer == nil {
			c.persistTimer = time.AfterFunc(scorePersistDelay, c.Flush)
		}
	}
	c.mu.Unlock()
}

// Flush synchronously writes any pending dirty score entries to disk.
func (c *bookScoreCache) Flush() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.persistTimer != nil {
		c.persistTimer.Stop()
		c.persistTimer = nil
	}
	if c.path == "" || c.persistGen == c.flushedGen {
		c.mu.Unlock()
		return
	}
	gen := c.persistGen
	path := c.path
	entriesCopy := maps.Clone(c.entries)
	c.mu.Unlock()
	st := bookScoreDiskState{
		Version: 1,
		Scores:  entriesCopy,
	}
	snapshot, err := json.Marshal(st)
	if err != nil || len(snapshot) == 0 {
		return
	}
	c.persistMu.Lock()
	defer c.persistMu.Unlock()
	c.mu.RLock()
	current := c.persistGen == gen
	c.mu.RUnlock()
	if !current {
		return
	}
	if writeCacheFileNoSync(path, snapshot, 0o600) == nil {
		c.mu.Lock()
		if c.persistGen == gen {
			c.flushedGen = gen
		}
		c.mu.Unlock()
	}
}

func writeCacheFileNoSync(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (c *bookScoreCache) Clear() error {
	c.mu.Lock()
	if c.persistTimer != nil {
		c.persistTimer.Stop()
		c.persistTimer = nil
	}
	clear(c.entries)
	clear(c.neg)
	c.persistGen++
	c.flushedGen = c.persistGen
	gen := c.persistGen
	path := c.path
	c.mu.Unlock()
	if path != "" {
		c.persistMu.Lock()
		defer c.persistMu.Unlock()
		c.mu.RLock()
		current := c.persistGen == gen
		c.mu.RUnlock()
		if current {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

func (c *bookScoreCache) pruneLocked() {
	if len(c.neg) > scoreCacheMaxEntries {
		nowUnix := c.now().Unix()
		negTTL := int64(scoreNegCacheTTL.Seconds())
		for id, at := range c.neg {
			if nowUnix-at >= negTTL {
				delete(c.neg, id)
			}
		}
		if len(c.neg) > scoreCacheMaxEntries {
			clear(c.neg)
		}
	}
	if len(c.entries) <= scoreCacheMaxEntries {
		return
	}
	type pair struct {
		id string
		at int64
	}
	all := make([]pair, 0, len(c.entries))
	for id, ent := range c.entries {
		all = append(all, pair{id: id, at: ent.At})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].at != all[j].at {
			return all[i].at < all[j].at
		}
		return all[i].id < all[j].id
	})
	drop := len(c.entries) - scoreCacheMaxEntries
	for i := 0; i < drop; i++ {
		delete(c.entries, all[i].id)
	}
}
