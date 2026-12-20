package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"
)

// Snapshot manifests reference immutable batches of redacted cards. One
// atomic file per batch avoids hundreds of tiny files and syncs on a TV.
// The bounded reverse index is only a write accelerator. Readers never need
// it, even after eviction or an interrupted publication.
type entityBatch struct {
	Key string
	IDs []string
}

// Rebuild from packs already read for display. A growing reverse index
// must not be serialized and synced on every catalog update.
type batchIndex struct {
	mu      sync.Mutex
	scope   string
	batches []entityBatch
}

func (s *catalogCache) batchesFor(m Mode, scope string) *batchIndex {
	v, _ := s.cardIndex.LoadOrStore(m, &batchIndex{scope: scope})
	b := v.(*batchIndex)
	if b.scope != scope {
		b = &batchIndex{scope: scope}
		s.cardIndex.Store(m, b)
	}
	return b
}

func (b *batchIndex) remember(key string, cards []MediaCard, ids []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, pack := range b.batches {
		if pack.Key == key {
			return
		}
	}
	if ids == nil {
		for _, c := range cards {
			raw, _ := json.Marshal(c)
			ids = append(ids, catalogKey(string(raw)))
		}
	}
	b.batches = append(b.batches, entityBatch{key, ids})
	for total, i := 0, len(b.batches)-1; i >= 0; i-- {
		total += len(b.batches[i].IDs)
		if total > 4096 || len(b.batches)-i > 24 {
			b.batches = slices.Delete(b.batches, 0, i+1)
			break
		}
	}
}

type diskCard struct {
	Batch    int
	Slot     int
	Badge    string `json:",omitempty"`
	Subtitle string `json:",omitempty"`
}
type diskPage struct {
	Version int
	Header  feedPreview
	Batches []string
	Items   []diskCard
	Shelves [][]diskCard
}

func snapshotDependencies(raw []byte) []string {
	var v struct {
		Version int
		Batches []string
	}
	if json.Unmarshal(raw, &v) != nil || v.Version != 3 || len(v.Batches) > 25 {
		return nil
	}
	return v.Batches
}

var errIncompleteSnapshot = errors.New("incomplete catalog snapshot")

func (s *catalogCache) readSnapshot(ctx context.Context, m Mode, key, scope string) (feedPreview, error) {
	raw, err := s.disk.Get(ctx, key, nil)
	if err != nil {
		return feedPreview{}, err
	}
	var page diskPage
	if json.Unmarshal(raw, &page) != nil {
		return feedPreview{}, errIncompleteSnapshot
	}
	if page.Version == 0 {
		var old feedPreview
		if json.Unmarshal(raw, &old) == nil && old.Scope == scope {
			return old, nil
		}
		return feedPreview{}, errIncompleteSnapshot
	}
	h := page.Header
	if page.Version != 3 || h.Scope != scope || len(page.Shelves) != len(h.Shelves) || len(page.Batches) > 25 || len(page.Items) > 300 || len(h.Shelves) > 24 {
		return feedPreview{}, errIncompleteSnapshot
	}
	age := s.now().Sub(h.Saved)
	if age < 0 || age >= 24*time.Hour {
		return feedPreview{}, errIncompleteSnapshot
	}
	batches := make([][]MediaCard, len(page.Batches))
	for i, id := range page.Batches {
		b, err := s.disk.Get(ctx, id, nil)
		if err != nil || catalogKey("cards-v1", string(m), scope, string(b)) != id || json.Unmarshal(b, &batches[i]) != nil {
			return feedPreview{}, errIncompleteSnapshot
		}
		s.batchesFor(m, scope).remember(id, batches[i], nil)
	}
	restore := func(refs []diskCard) ([]MediaCard, error) {
		if len(refs) == 0 {
			return nil, nil
		}
		rows := make([]MediaCard, 0, len(refs))
		for _, r := range refs {
			if r.Batch < 0 || r.Batch >= len(batches) || r.Slot < 0 || r.Slot >= len(batches[r.Batch]) {
				return nil, errIncompleteSnapshot
			}
			card := batches[r.Batch][r.Slot]
			if card.Source != m || card.ID == "" {
				return nil, errIncompleteSnapshot
			}
			card.Subtitle, card.Badge = r.Subtitle, r.Badge
			rows = append(rows, card)
		}
		return rows, nil
	}
	if h.Items, err = restore(page.Items); err != nil {
		return feedPreview{}, err
	}
	for i, refs := range page.Shelves {
		if len(refs) > 80 {
			return feedPreview{}, errIncompleteSnapshot
		}
		if h.Shelves[i].Items, err = restore(refs); err != nil {
			return feedPreview{}, err
		}
	}
	return h, nil
}

// Called while holding the catalog publication lock. Account and mode are
// included in every key, even when two accounts return identical artwork.
func (s *catalogCache) writeSnapshot(m Mode, key string, h feedPreview) bool {
	return s.writeSnapshotContext(context.Background(), m, key, h)
}
func (s *catalogCache) writeSnapshotContext(ctx context.Context, m Mode, key string, h feedPreview) bool {
	return s.publishSnapshot(ctx, m, key, h, 0)
}

// Saved bounds the lifetime of the projection even if the server confirms it
// unchanged. Only a successful, complete first page can advance Validated.
func (h feedPreview) warmAt(now time.Time, ttl time.Duration) bool {
	at := h.Saved
	if h.Validated.After(at) && !h.Validated.After(now) {
		at = h.Validated
	}
	return !now.Before(h.Saved) && now.Sub(h.Saved) < 24*time.Hour && now.Sub(at) < ttl
}

func (s *catalogCache) publishSnapshot(ctx context.Context, m Mode, key string, h feedPreview, verifyTTL time.Duration) bool {
	plain, err := json.Marshal(h)
	if err != nil || len(plain) > 2<<20 || !safeCatalogJSON(plain) {
		return false
	}
	// Reuse the prior page even after restart. Don't renew the persisted
	// lifetime of an unchanged projection at each launch.
	if old, err := s.readSnapshot(ctx, m, key, h.Scope); err == nil && !h.Saved.Before(old.Saved) && h.Saved.Sub(old.Saved) < 24*time.Hour {
		prior := old
		old.Saved, old.Validated = h.Saved, h.Validated
		if previous, err := json.Marshal(old); err == nil && bytes.Equal(previous, plain) {
			if verifyTTL <= 0 || prior.warmAt(h.Saved, verifyTTL) {
				return true
			}
			// Reuse immutable card packs and only refresh the manifest.
			h.Validated, h.Saved = h.Saved, prior.Saved
		}
	}
	index := s.batchesFor(m, h.Scope)
	type address struct {
		key  string
		slot int
	}
	existing := map[string]address{}
	index.mu.Lock()
	for _, entry := range index.batches {
		for slot, id := range entry.IDs {
			existing[id] = address{entry.Key, slot}
		}
	}
	index.mu.Unlock()
	page := diskPage{Version: 3, Header: h, Shelves: make([][]diskCard, len(h.Shelves))}
	page.Header.Items = nil
	page.Header.Shelves = slices.Clone(h.Shelves)
	var additions []MediaCard
	var ids []string
	available := map[string]bool{}
	batches := map[string]int{}
	refs := func(rows []MediaCard) []diskCard {
		var links []diskCard
		for _, c := range rows {
			r := diskCard{Badge: c.Badge, Subtitle: c.Subtitle}
			c.Badge, c.Subtitle = "", ""
			raw, _ := json.Marshal(c)
			id := catalogKey(string(raw))
			addr, found := existing[id]
			if found && addr.key != "" {
				ok, checked := available[addr.key]
				if !checked {
					b, err := s.disk.Get(ctx, addr.key, nil)
					// Don't bind a fresh snapshot to a pack near its retention limit.
					ok = err == nil && catalogKey("cards-v1", string(m), h.Scope, string(b)) == addr.key && s.disk.Fresh(addr.key)
					available[addr.key] = ok
				}
				found = ok
			}
			if !found {
				addr = address{"", len(additions)}
				existing[id] = addr
				ids = append(ids, id)
				additions = append(additions, c)
			}
			idx, ok := batches[addr.key]
			if !ok {
				idx = len(page.Batches)
				batches[addr.key] = idx
				page.Batches = append(page.Batches, addr.key)
			}
			r.Batch, r.Slot = idx, addr.slot
			links = append(links, r)
		}
		return links
	}
	page.Items = refs(h.Items)
	for i, sh := range h.Shelves {
		page.Header.Shelves[i].Items = nil
		page.Shelves[i] = refs(sh.Items)
	}
	if len(additions) > 0 {
		b, err := json.Marshal(additions)
		if err != nil {
			return false
		}
		id := catalogKey("cards-v1", string(m), h.Scope, string(b))
		// A different page may already own the exact pack after a restart,
		// even before it has populated this process's reverse index.
		if prior, err := s.disk.Get(ctx, id, nil); err != nil || !bytes.Equal(prior, b) || !s.disk.Fresh(id) {
			if !s.disk.PutContext(ctx, id, b) {
				return false
			}
		}
		page.Batches[batches[""]] = id
		index.remember(id, nil, ids)
	}
	data, err := json.Marshal(page)
	return err == nil && s.disk.PutManifestContext(ctx, key, data, page.Batches)
}
