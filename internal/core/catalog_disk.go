package core

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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
	plain, err := json.Marshal(h)
	if err != nil || len(plain) > 2<<20 || !safeCatalogJSON(plain) {
		return false
	}
	directory := catalogKey("card-index-v1", string(m), h.Scope)
	var index []entityBatch

	if b, err := s.disk.Get(ctx, directory, nil); err == nil {
		if json.Unmarshal(b, &index) != nil || len(index) > 24 {
			index = nil
		}
	}
	type address struct {
		key  string
		slot int
	}
	existing := map[string]address{}
	for _, entry := range index {
		for slot, id := range entry.IDs {
			existing[id] = address{entry.Key, slot}
		}
	}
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
		if !s.disk.PutContext(ctx, id, b) {
			return false
		}
		page.Batches[batches[""]] = id
		index = append(index, entityBatch{id, ids})
		for total, i := 0, len(index)-1; i >= 0; i-- {
			total += len(index[i].IDs)
			if total > 4096 || len(index)-i > 24 {
				index = index[i+1:]
				break
			}
		}
		if data, err := json.Marshal(index); err == nil {
			s.disk.PutContext(ctx, directory, data)
		}
	}
	data, err := json.Marshal(page)
	return err == nil && s.disk.PutManifestContext(ctx, key, data, page.Batches)
}
