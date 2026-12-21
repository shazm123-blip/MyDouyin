package core

import (
	"encoding/json"
	"reflect"
	"strconv"
	"time"
)

// The serialized byte budget still applies to every page. Limit additional
// object storage separately. The estimate includes a card, map, hash key,
// weak index entry and cleanup, based on the distinct-card heap probe.
const templateBytes = 896

// New template counts are an admission estimate, not a heap measurement.
// Reusing a live template does not incur another full object charge.
func (s *catalogCache) templateRoomLocked() int {
	room := s.limit / 5 / templateBytes
	for _, e := range s.entries {
		if e.page != nil && !e.page.highReuse() {
			room -= e.page.created
		}
	}
	return room
}

// With at least 80% reuse the per-list references and remaining new
// templates are comparable to, or smaller than, the encoded page. Keeping
// a second representation would negate the benefit of sharing.
func (f *sharedFeed) highReuse() bool { return f.shared >= 4*f.created }

func (e *catalogEntry) dropPage() {
	if e.page != nil {
		e.page.resident.Store(false)
		e.page = nil
	}
}

func (s *catalogCache) clearEntriesLocked() {
	for _, e := range s.entries {
		e.dropPage()
	}
	clear(s.entries)
	s.nextExpiry = time.Time{}
	s.stats.Bytes = 0
}

// An encoded fallback lets frequently visited pages displace older templates
// without evicting their cache entries or doing any encoding under mu.
func (s *catalogCache) retainPageLocked(e *catalogEntry, page *sharedFeed, promote bool) {
	if page == nil {
		return
	}
	s.stats.NewTemplates += int64(page.created)
	s.stats.SharedTemplates += int64(page.shared)
	if page.highReuse() || !page.compactable {
		page.resident.Store(true)
		e.page, e.data = page, nil
		return
	}
	e.numbers = page.numbers
	if page.created > s.limit/5/templateBytes {
		e.oversize = true
		return
	}
	room := s.templateRoomLocked()
	for room < page.created && promote {
		oldest := ""
		for k, other := range s.entries {
			if other.page == nil || other.data == nil {
				continue
			}
			old := s.entries[oldest]
			if oldest == "" || (!other.reused && old.reused) || (other.reused == old.reused && other.used.Before(old.used)) {
				oldest = k
			}
		}
		if oldest == "" {
			break
		}
		old := s.entries[oldest]
		room += old.page.created
		old.dropPage()
		s.entries[oldest] = old
	}
	if room >= page.created {
		page.resident.Store(true)
		e.page = page
	}
}

// A refresh, eviction or reset may race the out-of-lock decode and packing.
// Never promote a replacement with a stale page or renew the original TTL.
func (s *catalogCache) finishPromotion(key string, revision uint64, page *sharedFeed) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[key]
	if !ok || revision != e.revision {
		return
	}
	e.promoting = false
	if page != nil && s.now().Before(e.until) && e.page == nil && e.reused {
		s.retainPageLocked(&e, page, true)
	}
	s.entries[key] = e
}

// Check both before expensive packing and at commit. A foreground join can
// claim the encoded response even if the speculative owner skipped packing.
func (s *catalogCache) admitsLocked(f *catalogFlight, size int, ttl time.Duration) bool {
	if ttl <= 0 || size > 2<<20 || size > s.limit {
		return false
	}
	if !f.predicted || f.promoted {
		return true
	}
	s.expireLocked(s.now())
	return len(s.entries) < catalogSlots-6 && (s.stats.Bytes+size)*5 <= s.limit*4
}

// UseNumber preserves the wire value, but callers may also expect a native
// integer in Extra. Store one type per numeric field per page. Mixed or
// structured Go types with no lossless JSON round trip stay on the typed path.
type extraNumbers map[string]reflect.Kind

func (f *sharedFeed) observeExtra(extra map[string]any) {
	if !f.compactable {
		return
	}
	for key, x := range extra {
		switch x.(type) {
		case nil, bool, string:
			continue
		case int, int64, uint64, float64, json.Number:
		default:
			f.compactable = false
			return
		}
		kind := reflect.TypeOf(x).Kind()
		if f.numbers == nil {
			f.numbers = make(extraNumbers)
		}
		if prev := f.numbers[key]; prev != 0 && prev != kind {
			f.compactable = false
			return
		}
		f.numbers[key] = kind
	}
}

func (types extraNumbers) restore(p *FeedPage) {
	restore := func(c *MediaCard) {
		for k, v := range c.Extra {
			n, ok := v.(json.Number)
			if !ok {
				continue
			}
			switch types[k] {
			case reflect.Int:
				c.Extra[k], _ = strconv.Atoi(n.String())
			case reflect.Int64:
				c.Extra[k], _ = n.Int64()
			case reflect.Uint64:
				c.Extra[k], _ = strconv.ParseUint(n.String(), 10, 64)
			case reflect.Float64:
				c.Extra[k], _ = n.Float64()
			}
		}
	}
	if p.Hero != nil {
		restore(p.Hero)
	}
	for i := range p.Items {
		restore(&p.Items[i])
	}
	for _, sh := range p.Shelves {
		for i := range sh.Items {
			restore(&sh.Items[i])
		}
	}
}
