package core

import (
	"encoding/json"
	"slices"
	"unique"
)

// Identical immutable card data is shared across channels and filters within
// one account and endpoint. A changed card creates a new version, leaving
// older pages untouched. Handles disappear with the last referencing page.
type cardVersion struct {
	namespace string
	body      string
}
type pageCard struct {
	version         unique.Handle[cardVersion]
	card            *MediaCard // immutable template without per-list badge/subtitle/progress
	badge, subtitle string
	progress        int
}
type sharedFeed struct {
	header  FeedPage // immutable header without Items/Shelf.Items
	items   []pageCard
	shelves [][]pageCard
}

func cloneAny(v any) any {
	switch x := v.(type) {
	case map[string]any:
		if x == nil {
			return nil
		}
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = cloneAny(val)
		}
		return out
	case []any:
		if x == nil {
			return nil
		}
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = cloneAny(val)
		}
		return out
	case []map[string]any:
		if x == nil {
			return nil
		}
		out := make([]map[string]any, len(x))
		for i, m := range x {
			out[i], _ = cloneAny(m).(map[string]any)
		}
		return out
	case []string:
		return slices.Clone(x)
	case map[string]string:
		if x == nil {
			return nil
		}
		out := make(map[string]string, len(x))
		for k, val := range x {
			out[k] = val
		}
		return out
	default:
		return v
	}
}

func cloneCard(c MediaCard) MediaCard {
	if c.WatchedAt != nil {
		t := *c.WatchedAt
		c.WatchedAt = &t
	}
	if c.Extra != nil {
		c.Extra, _ = cloneAny(c.Extra).(map[string]any)
	}
	return c
}

func cloneFilters(groups []FilterGroup) []FilterGroup {
	if groups == nil {
		return nil
	}
	out := make([]FilterGroup, len(groups))
	for i, g := range groups {
		g.Options = slices.Clone(g.Options)
		out[i] = g
	}
	return out
}

func shareCards(namespace string, rows []MediaCard, dedup map[unique.Handle[cardVersion]]*MediaCard) []pageCard {
	if rows == nil {
		return nil
	}
	refs := make([]pageCard, len(rows))
	for i, card := range rows {
		ref := &refs[i]
		ref.badge, ref.subtitle, ref.progress = card.Badge, card.Subtitle, card.ProgressSec
		card.Badge, card.Subtitle, card.ProgressSec = "", "", 0
		// The complete page has already passed JSON encoding.
		b, _ := json.Marshal(card)
		h := unique.Make(cardVersion{namespace, string(b)})
		ref.version = h
		tmpl := dedup[h]
		if tmpl == nil {
			copied := cloneCard(card)
			tmpl = &copied
			dedup[h] = tmpl
		}
		ref.card = tmpl
	}
	return refs
}

func shareFeed(namespace string, p FeedPage) *sharedFeed {
	dedup := make(map[unique.Handle[cardVersion]]*MediaCard, len(p.Items))
	f := &sharedFeed{items: shareCards(namespace, p.Items, dedup), shelves: make([][]pageCard, len(p.Shelves))}
	hdr := p
	hdr.Items = nil
	if hdr.Hero != nil {
		hero := cloneCard(*hdr.Hero)
		hdr.Hero = &hero
	}
	hdr.Filters = cloneFilters(hdr.Filters)
	hdr.Shelves = slices.Clone(p.Shelves)
	for i := range p.Shelves {
		f.shelves[i] = shareCards(namespace, p.Shelves[i].Items, dedup)
		hdr.Shelves[i].Items = nil
	}
	f.header = hdr
	return f
}

func restoreCards(refs []pageCard, rows *[]MediaCard) {
	if refs == nil {
		*rows = nil
		return
	}
	out := make([]MediaCard, len(refs))
	for i, r := range refs {
		card := cloneCard(*r.card)
		card.Badge, card.Subtitle, card.ProgressSec = r.badge, r.subtitle, r.progress
		out[i] = card
	}
	*rows = out
}

func (e catalogEntry) decode(dst any) error {
	if e.page == nil {
		return decodeCatalog(e.data, dst)
	}
	p := dst.(*FeedPage)
	hdr := e.page.header
	if hdr.Hero != nil {
		hero := cloneCard(*hdr.Hero)
		hdr.Hero = &hero
	}
	hdr.Filters = cloneFilters(hdr.Filters)
	if hdr.Shelves != nil {
		hdr.Shelves = slices.Clone(hdr.Shelves)
	}
	*p = hdr
	restoreCards(e.page.items, &p.Items)
	for i, refs := range e.page.shelves {
		restoreCards(refs, &p.Shelves[i].Items)
	}
	return nil
}
