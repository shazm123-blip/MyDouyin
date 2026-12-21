package core

import (
	"encoding/json"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"weak"
)

// Only pages own templates. The index cannot keep a card (or its private
// fields) alive after eviction. A late cleanup cannot delete a replacement.
var cardTemplates sync.Map // version digest -> weak.Pointer[cardTemplate]

type cardTemplate struct {
	// Keep one copy of the digest across all list references, too.
	version string
	card    MediaCard
	// Charge an unclaimed template again if a discarded pack is still
	// reachable through the weak index before GC. Never retain its page.
	owner atomic.Pointer[atomic.Bool]
}

func (f *sharedFeed) sharedCard(version string, card MediaCard) (*cardTemplate, bool) {
	for {
		if old, ok := cardTemplates.Load(version); ok {
			if c := old.(weak.Pointer[cardTemplate]).Value(); c != nil {
				owner := c.owner.Load()
				if owner == f.resident || owner.Load() {
					return c, false
				}
				c.owner.CompareAndSwap(owner, f.resident)
				return c, true
			}
			cardTemplates.CompareAndDelete(version, old)
			continue
		}
		c := &cardTemplate{version: version, card: cloneCard(card)}
		c.owner.Store(f.resident)
		ref := weak.Make(c)
		if _, loaded := cardTemplates.LoadOrStore(version, ref); !loaded {
			runtime.AddCleanup(c, func(key string) {
				cardTemplates.CompareAndDelete(key, ref)
			}, version)
			return c, true
		}
	}
}

type pageCard struct {
	version         string
	card            *MediaCard // immutable template without per-list badge/subtitle/progress
	badge, subtitle string
	progress        int
}
type sharedFeed struct {
	resident        *atomic.Bool
	created, shared int
	compactable     bool
	numbers         extraNumbers
	header          FeedPage // immutable header without Items/Shelf.Items
	items           []pageCard
	shelves         [][]pageCard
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

func (f *sharedFeed) shareCards(namespace string, rows []MediaCard) []pageCard {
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
		template, created := f.sharedCard(catalogHashBytes(namespace, b), card)
		ref.version, ref.card = template.version, &template.card
		if created {
			f.created++
		} else {
			f.shared++
		}
		f.observeExtra(card.Extra)
	}
	return refs
}

func shareFeed(namespace string, p FeedPage) *sharedFeed {
	f := &sharedFeed{resident: new(atomic.Bool), compactable: true, shelves: make([][]pageCard, len(p.Shelves))}
	f.items = f.shareCards(namespace, p.Items)
	hdr := p
	hdr.Items = nil
	if hdr.Hero != nil {
		f.observeExtra(hdr.Hero.Extra)
		hero := cloneCard(*hdr.Hero)
		hdr.Hero = &hero
	}
	hdr.Filters = cloneFilters(hdr.Filters)
	hdr.Shelves = slices.Clone(p.Shelves)
	for i := range p.Shelves {
		f.shelves[i] = f.shareCards(namespace, p.Shelves[i].Items)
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
		if err := decodeCatalog(e.data, dst); err != nil {
			return err
		}
		if len(e.numbers) != 0 {
			e.numbers.restore(dst.(*FeedPage))
		}
		return nil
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
