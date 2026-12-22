package core

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"douyin/internal/assetcache"
)

// Snapshot manifests reference immutable batches of redacted cards. One
// atomic file per batch avoids hundreds of tiny files and syncs on a TV.
// The bounded reverse index is only a write accelerator. Readers never need
// it, even after eviction or an interrupted publication.
type entityBatch struct {
	Key string
	IDs [][32]byte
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

func (b *batchIndex) remember(key string, cards []MediaCard, ids [][32]byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, pack := range b.batches {
		if pack.Key == key {
			return
		}
	}
	if ids == nil {
		ids = make([][32]byte, len(cards))
		for i := range cards {
			raw, _ := json.Marshal((*packedCard)(&cards[i]))
			ids[i] = sha256.Sum256(raw)
		}
	}
	b.batches = append(b.batches, entityBatch{key, ids})
	for total, i := 0, len(b.batches)-1; i >= 0; i-- {
		total += len(b.batches[i].IDs)
		if total > 4096 || len(b.batches)-i > maxCatalogPacks {
			b.batches = slices.Delete(b.batches, 0, i+1)
			break
		}
	}
}

// packedCard has exactly the fields of MediaCard with disk-only tags.
// Direct conversion enforces that at compile time. Missing zero values
// decode normally in old readers, and API JSON remains unchanged.
type packedCard struct {
	Source        Mode           `json:"source,omitzero"`
	ID            string         `json:"id,omitzero"`
	Title         string         `json:"title,omitzero"`
	Subtitle      string         `json:"subtitle,omitzero"`
	Author        string         `json:"author,omitzero"`
	AuthorID      string         `json:"authorId,omitzero"`
	Cover         string         `json:"cover,omitzero"`
	CoverFormat   string         `json:"coverFormat,omitzero"`
	Aspect        string         `json:"aspect,omitzero"`
	Badge         string         `json:"badge,omitzero"`
	Score         string         `json:"score,omitzero"`
	DurationSec   int            `json:"durationSec,omitzero"`
	ProgressSec   int            `json:"progressSec,omitzero"`
	Episode       int            `json:"episode,omitzero"`
	TotalEpisodes int            `json:"totalEpisodes,omitzero"`
	Ref           int64          `json:"ref,omitzero"`
	IsLive        bool           `json:"isLive,omitzero"`
	IsVertical    bool           `json:"isVertical,omitzero"`
	WatchedAt     *time.Time     `json:"watchedAt,omitzero"`
	Extra         map[string]any `json:"extra,omitzero"`
}

type diskCard struct {
	Batch    int    `json:",omitempty"`
	Slot     int    `json:",omitempty"`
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

// Allow for a 300-card window arriving in small batches. Dropping the
// first packs from the reverse index too early copies them on every append.
const maxCatalogPacks = 80

// The growing part of a snapshot is its repetitive order and badge list.
// Keep small manifests and all older files readable as plain JSON.
var manifestWriters = sync.Pool{New: func() any {
	w, _ := flate.NewWriter(io.Discard, flate.BestSpeed)
	return w
}}

func encodeManifest(raw []byte) []byte {
	if len(raw) < 2048 || len(raw) > 2<<20 {
		return raw
	}
	var b bytes.Buffer
	b.WriteByte(0)
	w := manifestWriters.Get().(*flate.Writer)
	w.Reset(&b)
	_, err := w.Write(raw)
	end := w.Close()
	w.Reset(io.Discard)
	manifestWriters.Put(w)
	if err != nil || end != nil || b.Len() >= len(raw) {
		return raw
	}
	return b.Bytes()
}

func decodeManifest(raw []byte) []byte {
	if len(raw) == 0 || raw[0] != 0 {
		return raw
	}
	r := flate.NewReader(bytes.NewReader(raw[1:]))
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, (2<<20)+1))
	if err != nil || len(b) > 2<<20 {
		return nil
	}
	return b
}

func snapshotDependencies(raw []byte) []string {
	raw = decodeManifest(raw)
	var v struct {
		Version int
		Batches []string
	}
	if json.Unmarshal(raw, &v) != nil || v.Version != 3 || len(v.Batches) > maxCatalogPacks {
		return nil
	}
	return v.Batches
}

var errIncompleteSnapshot = errors.New("incomplete catalog snapshot")

// Hongguo TOP labels are the SDK's position in the concatenated list.
// Repeated rows and a new head can leave gaps or duplicate positions. Repair
// the projection in memory, without rewriting legacy manifests on a read.
func normalizeDramaRanks(m Mode, h *feedPreview) {
	if m != ModeHongguo || h.Partial || len(h.Items) == 0 || h.Items[0].Badge != "TOP 1" {
		return
	}
	for i := range h.Items {
		if !strings.HasPrefix(h.Items[i].Badge, "TOP ") {
			return
		}
	}
	for i := range h.Items {
		label := "TOP " + strconv.Itoa(i+1)
		if h.Items[i].Badge != label {
			h.Items[i].Badge = label
		}
	}
}

func (s *catalogCache) readSnapshot(ctx context.Context, m Mode, key, scope string) (feedPreview, error) {
	return s.readSnapshotPacks(ctx, m, key, scope, nil, false)
}

// A publication can reuse the packs already verified for its comparison.
// Scope this evidence to one call so later reads still detect file loss.
func (s *catalogCache) readSnapshotPacks(ctx context.Context, m Mode, key, scope string, verified map[string]bool, allowPartial bool) (feedPreview, error) {
	return s.readSnapshotFor(ctx, m, key, scope, verified, allowPartial, nil)
}

// A publication can compare its projected cards with a previously indexed
// pack. IDs are immutable once published, even if the reverse index evicts
// the entry. The caller must verify the file, scope and freshness first.
type packComparison struct {
	incoming []MediaCard
	order    [][32]byte // Also used if a late mismatch requires repacking.
	reused   *diskPage
}

func packedCardID(c MediaCard) ([32]byte, error) {
	c.Badge, c.Subtitle = "", ""
	raw, err := json.Marshal((*packedCard)(&c))
	return sha256.Sum256(raw), err
}

func (s *catalogCache) matchesPack(m Mode, page *diskPage, compare *packComparison) bool {
	rows := compare.incoming
	if len(page.Batches) != 1 || len(page.Shelves) != 0 || page.Header.Extended ||
		len(rows) == 0 || len(rows) != len(page.Items) {
		return false
	}
	v, ok := s.cardIndex.Load(m)
	if !ok || v.(*batchIndex).scope != page.Header.Scope {
		return false
	}
	b := v.(*batchIndex)
	var ids [][32]byte
	b.mu.Lock()
	for _, pack := range b.batches {
		if pack.Key == page.Batches[0] {
			ids = pack.IDs
			break
		}
	}
	b.mu.Unlock()
	if len(ids) == 0 {
		return false
	}
	compare.order = make([][32]byte, 0, len(rows))
	for i, ref := range page.Items {
		c := rows[i]
		if ref.Batch != 0 || ref.Slot < 0 || ref.Slot >= len(ids) || c.Source != m || c.ID == "" {
			return false
		}
		id, err := packedCardID(c)
		if err != nil {
			return false
		}
		compare.order = append(compare.order, id)
		if id != ids[ref.Slot] {
			return false
		}
	}
	return true
}

// The warm planner only consumes filters. Keep manifest validation shared
// with readers, but leave card pack verification to actual consumers.
func (s *catalogCache) readManifest(ctx context.Context, m Mode, key, scope string) (diskPage, error) {
	raw, err := s.disk.Get(ctx, key, nil)
	if err != nil {
		return diskPage{}, err
	}
	raw = decodeManifest(raw)
	var page diskPage
	if decodeCatalog(raw, &page) != nil {
		return diskPage{}, errIncompleteSnapshot
	}
	if page.Version == 0 {
		var old feedPreview
		if decodeCatalog(raw, &old) == nil && old.Scope == scope {
			normalizeDramaRanks(m, &old)
			return diskPage{Header: old}, nil
		}
		return diskPage{}, errIncompleteSnapshot
	}
	h := page.Header
	if page.Version != 3 || h.Scope != scope || len(page.Shelves) != len(h.Shelves) || len(page.Batches) > maxCatalogPacks || len(page.Items) > 300 || len(h.Shelves) > 24 {
		return diskPage{}, errIncompleteSnapshot
	}
	age := s.now().Sub(h.Saved)
	if age < 0 || age >= 24*time.Hour {
		return diskPage{}, errIncompleteSnapshot
	}
	return page, nil
}

func (s *catalogCache) readSnapshotFor(ctx context.Context, m Mode, key, scope string, verified map[string]bool, allowPartial bool, compare *packComparison) (feedPreview, error) {
	page, err := s.readManifest(ctx, m, key, scope)
	if err != nil {
		return feedPreview{}, err
	}
	h := page.Header
	if page.Version == 0 {
		return h, nil
	}
	batches := make([][]MediaCard, len(page.Batches))
	// Cold eviction can remove one shared batch before its parent. Only
	// display readers may salvage other verified cards. Writers, pagination
	// and prefetch must continue to require a complete manifest.
	var lost [maxCatalogPacks]bool
	for i, id := range page.Batches {
		b, err := s.disk.Get(ctx, id, nil)
		valid := err == nil && catalogKeyBytes([]string{"cards-v1", string(m), scope}, b) == id
		if valid && i == 0 && compare != nil && s.matchesPack(m, &page, compare) && s.disk.Fresh(id) {
			// Only page-local fields differ. Keep the caller's cards untouched
			// and retain the old header for the normal TTL/equality checks.
			h.Items = slices.Clone(compare.incoming)
			for j, ref := range page.Items {
				h.Items[j].Badge, h.Items[j].Subtitle = ref.Badge, ref.Subtitle
			}
			normalizeDramaRanks(m, &h)
			if verified != nil {
				verified[id] = true
			}
			compare.reused = &page
			return h, nil
		}
		if !valid || decodeCatalog(b, &batches[i]) != nil {
			if !allowPartial || ctx.Err() != nil {
				return feedPreview{}, errIncompleteSnapshot
			}
			lost[i], h.Partial = true, true
			continue
		}
		s.batchesFor(m, scope).remember(id, batches[i], nil)
		if verified != nil {
			verified[id] = s.disk.Fresh(id)
		}
	}
	restore := func(refs []diskCard) ([]MediaCard, error) {
		if len(refs) == 0 {
			return nil, nil
		}
		rows := make([]MediaCard, 0, len(refs))
		for _, r := range refs {
			if r.Batch < 0 || r.Batch >= len(batches) || r.Slot < 0 {
				return nil, errIncompleteSnapshot
			}
			if lost[r.Batch] {
				continue
			}
			if r.Slot >= len(batches[r.Batch]) {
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
	normalizeDramaRanks(m, &h)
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
	return s.publishCompared(ctx, m, key, h, verifyTTL, nil, nil)
}

// Continuations already read and verified their parent under the publication
// lock. Reuse that evidence instead of rereading every file a second time.
func (s *catalogCache) publishCompared(ctx context.Context, m Mode, key string, h feedPreview, verifyTTL time.Duration, parent *feedPreview, available map[string]bool) bool {
	return s.commitSnapshot(ctx, m, key, h, verifyTTL, parent, available, nil)
}

// A short-lived publication shortcut must expire with the original manifest,
// including when the comparison reuses a previous process's snapshot.
type snapshotReceipt struct {
	saved   time.Time
	batches []string
}

// Labels live in the manifest. A mismatch is enough to avoid encoding
// hundreds of old cards just to discover that the page changed.
func sameProjection(old, next feedPreview, encoded []byte) bool {
	if len(old.Items) != len(next.Items) {
		return false
	}
	for i := range old.Items {
		if old.Items[i].Badge != next.Items[i].Badge || old.Items[i].Subtitle != next.Items[i].Subtitle {
			return false
		}
	}
	old.Saved, old.Validated = next.Saved, next.Validated
	previous, err := json.Marshal(old)
	return err == nil && bytes.Equal(previous, encoded)
}

func (s *catalogCache) commitSnapshot(ctx context.Context, m Mode, key string, h feedPreview, verifyTTL time.Duration, parent *feedPreview, available map[string]bool, receipt *snapshotReceipt) bool {
	plain, err := json.Marshal(h)
	if err != nil || len(plain) > 2<<20 || !safeCatalogJSON(plain) {
		if err == nil && len(plain) <= 2<<20 {
			s.mu.Lock()
			s.stats.Rejected++
			s.mu.Unlock()
		}
		return false
	}
	// Reuse the prior page even after restart. Don't renew the persisted
	// lifetime of an unchanged projection at each launch.
	if available == nil {
		available = map[string]bool{}
	}
	// Comparing bytes for publication is not a user visit.
	inspect := assetcache.Speculative(ctx)
	var old feedPreview
	var comparison packComparison
	if parent != nil {
		old = *parent
	} else {
		if len(h.Shelves) == 0 {
			comparison.incoming = h.Items
		}
		old, err = s.readSnapshotFor(inspect, m, key, h.Scope, available, false, &comparison)
		if _, indexed := s.cardIndex.Load(m); err != nil && !indexed {
			// A different page may be the first request after restart. Seed
			// the in-memory lookup from the last foreground manifest without
			// maintaining a second mutable disk index.
			if last, e := s.disk.Get(inspect, catalogKey("last-page", string(m)), nil); e == nil && len(last) == 64 && string(last) != key {
				_, _ = s.readSnapshotPacks(inspect, m, string(last), h.Scope, available, false)
			}
		}
	}
	if err == nil && !h.Saved.Before(old.Saved) && h.Saved.Sub(old.Saved) < 24*time.Hour {
		// A new head can change rank, but must not erase previously read
		// pages. Preserve the original hard expiry of the older rows.
		if verifyTTL > 0 && old.Extended && !h.Extended && len(h.Items) > 0 && !h.Complete {
			seen := make(map[string]bool, len(h.Items))
			slots := map[string]bool{}
			for _, c := range h.Items {
				if h.Items[0].Badge == "TOP 1" {
					slots[c.Badge] = true
				}
				seen[c.ID] = true
			}
			for _, c := range old.Items {
				if len(h.Items) >= catalogWindowLimit {
					break
				}
				if !seen[c.ID] && !slots[c.Badge] {
					h.Items = append(h.Items, c)
					seen[c.ID] = true
					h.Extended = true
				}
			}
			if h.Extended {
				normalizeDramaRanks(m, &h)
				h.Validated, h.Saved = h.Saved, old.Saved
				plain, err = json.Marshal(h)
				if err != nil || len(plain) > 2<<20 || !safeCatalogJSON(plain) {
					if err == nil && len(plain) <= 2<<20 {
						s.mu.Lock()
						s.stats.Rejected++
						s.mu.Unlock()
					}
					return false
				}
			}
		}
		if sameProjection(old, h, plain) {
			prior := old
			promoteIfForeground := func() {
				if receipt != nil {
					receipt.saved = prior.Saved
					for id := range available {
						receipt.batches = append(receipt.batches, id)
					}
				}
				if !assetcache.IsSpeculative(ctx) {
					// Promote a previously speculative manifest AND its referenced
					// batch packs out of the 15% unused pool without reading payloads
					// or inflating hit stats.
					s.disk.Promote(key)
					for packKey, ok := range available {
						if ok && packKey != "" {
							s.disk.Promote(packKey)
						}
					}
				}
			}
			if verifyTTL > 0 && h.Validated.After(prior.Validated) && h.Validated.After(prior.Saved) {
				// A resumed window carries its original Saved timestamp.
				// Renew only the manifest once its freshness has elapsed.
				if prior.warmAt(h.Validated, verifyTTL) {
					promoteIfForeground()
					return true
				}
			} else if verifyTTL <= 0 || prior.warmAt(h.Saved, verifyTTL) {
				promoteIfForeground()
				return true
			} else {
				// Reuse immutable card packs and only refresh the manifest.
				h.Validated, h.Saved = h.Saved, prior.Saved
			}
		}
	}
	if page := comparison.reused; page != nil {
		page.Header = h
		page.Header.Items = nil
		for i, c := range h.Items {
			page.Items[i].Badge, page.Items[i].Subtitle = c.Badge, c.Subtitle
		}
		return s.writeManifest(ctx, key, page, receipt)
	}
	index := s.batchesFor(m, h.Scope)
	type address struct {
		key  string
		slot int
	}
	// Only allocate positions for this page, not for every remembered
	// card. These binary hashes are process-local. Persisted pack keys and
	// their mode/account binding remain unchanged.
	count := len(h.Items)
	for _, sh := range h.Shelves {
		count += len(sh.Items)
	}
	wanted := make(map[[32]byte]address, count)
	order := comparison.order
	if order == nil {
		order = make([][32]byte, 0, count)
	}
	collect := func(rows []MediaCard) bool {
		for _, c := range rows {
			id, err := packedCardID(c)
			if err != nil {
				return false
			}
			order = append(order, id)
		}
		return true
	}
	if !collect(h.Items[len(order):]) {
		return false
	}
	for _, sh := range h.Shelves {
		if !collect(sh.Items) {
			return false
		}
	}
	for _, id := range order {
		wanted[id] = address{slot: -1}
	}
	index.mu.Lock()
	for _, entry := range index.batches {
		for slot, id := range entry.IDs {
			if _, ok := wanted[id]; ok {
				wanted[id] = address{entry.Key, slot}
			}
		}
	}
	index.mu.Unlock()
	page := diskPage{Version: 3, Header: h, Shelves: make([][]diskCard, len(h.Shelves))}
	page.Header.Items = nil
	page.Header.Shelves = slices.Clone(h.Shelves)
	var additions []packedCard
	var ids [][32]byte
	batches := map[string]int{}
	refs := func(rows []MediaCard) []diskCard {
		links := make([]diskCard, 0, len(rows))
		for _, c := range rows {
			r := diskCard{Badge: c.Badge, Subtitle: c.Subtitle}
			c.Badge, c.Subtitle = "", ""
			id := order[0]
			order = order[1:]
			addr := wanted[id]
			found := addr.slot >= 0
			if found && addr.key != "" {
				ok, checked := available[addr.key]
				if !checked {
					b, err := s.disk.Get(inspect, addr.key, nil)
					// Don't bind a fresh snapshot to a pack near its retention limit.
					ok = err == nil && catalogKeyBytes([]string{"cards-v1", string(m), h.Scope}, b) == addr.key && s.disk.Fresh(addr.key)
					available[addr.key] = ok
				}
				found = ok
			}
			if found && addr.key != "" {
				if _, already := batches[addr.key]; !already {
					// Reserve one slot for newly packed cards so page.Batches
					// can never exceed maxCatalogPacks and become unreadable.
					limit := maxCatalogPacks
					if _, hasNew := batches[""]; !hasNew {
						limit--
					}
					if len(page.Batches) >= limit {
						found = false
					}
				}
			}
			if !found {
				addr = address{"", len(additions)}
				wanted[id] = addr
				ids = append(ids, id)
				additions = append(additions, packedCard(c))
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
		id := catalogKeyBytes([]string{"cards-v1", string(m), h.Scope}, b)
		// id is a SHA-256 content hash of b; skip redundant disk reads when
		// assetcache already reports this content-addressed pack fresh in RAM.
		if !s.disk.Fresh(id) {
			if !s.disk.PutContext(ctx, id, b) {
				return false
			}
		}
		page.Batches[batches[""]] = id
		index.remember(id, nil, ids)
	}
	return s.writeManifest(ctx, key, &page, receipt)
}

func (s *catalogCache) writeManifest(ctx context.Context, key string, page *diskPage, receipt *snapshotReceipt) bool {
	if !assetcache.IsSpeculative(ctx) {
		for _, packKey := range page.Batches {
			if packKey != "" {
				s.disk.Promote(packKey)
			}
		}
	}
	data, err := json.Marshal(page)
	if err != nil || !s.disk.PutManifestContext(ctx, key, encodeManifest(data), page.Batches) {
		return false
	}
	if receipt != nil {
		receipt.saved, receipt.batches = page.Header.Saved, page.Batches
	}
	return true
}
