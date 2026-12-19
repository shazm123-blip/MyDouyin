package core

import (
	"context"
	"encoding/json"
	"slices"
	"time"
)

// The redacted feed snapshot doubles as the pending queue. No new store,
// private cursor or second copy of a card is needed.
const hgPendingLimit = 30

type hgPlayed struct {
	Key string
	At  time.Time
}

func (s *catalogCache) played(ctx context.Context, scope string) []hgPlayed {
	var entries []hgPlayed
	raw, err := s.disk.Get(ctx, catalogKey("hg-played", scope), nil)
	if err != nil || json.Unmarshal(raw, &entries) != nil || len(entries) > 128 {
		return nil
	}
	now := s.now()
	return slices.DeleteFunc(entries, func(v hgPlayed) bool { age := now.Sub(v.At); return age < 0 || age >= 24*time.Hour })
}

// Only actual playback consumes a pending item. Browsing, opening a detail
// and speculative requests must leave it untouched.
func (h *hongguoMode) markPlayed(ctx context.Context, scope, id string) {
	if h.e == nil || h.e.catalog == nil || scope == "" || id == "" || ctx.Err() != nil {
		return
	}
	s := h.e.catalog
	key := catalogKey(scope, id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if previewScope(h, hgChRecommend) != scope {
		return
	}
	if age := s.now().Sub(s.hgLastPlayed.At); s.hgLastPlayed.Key == key && age >= 0 && age < time.Hour {
		return
	}
	list := s.played(ctx, scope)
	if ctx.Err() != nil {
		return
	}
	list = slices.DeleteFunc(list, func(v hgPlayed) bool { return v.Key == key })
	list = append(list, hgPlayed{key, s.now()})
	raw, err := json.Marshal(list[max(0, len(list)-128):])
	if err == nil && s.disk.Put(catalogKey("hg-played", scope), raw) {
		s.hgLastPlayed = list[len(list)-1]
	}
}

func (s *catalogCache) pendingDramas(ctx context.Context, scope string, cards []MediaCard) []MediaCard {
	seen := map[string]bool{}
	for _, v := range s.played(ctx, scope) {
		seen[v.Key] = true
	}
	rows := make([]MediaCard, 0, min(len(cards), hgPendingLimit))
	for _, c := range cards {
		if c.ID == "" || c.Source != ModeHongguo || c.Badge == "待上线" {
			continue
		}
		id := catalogKey(scope, c.ID)
		if !seen[id] {
			seen[id] = true
			rows = append(rows, c)
		}
	}
	return rows
}

// Only the next cursor of the current successful first page may extend
// the queue. A late page after refresh, logout or cache reset is ignored.
func (s *catalogCache) advanceDramas(ctx context.Context, key, scope, cursor string, p FeedPage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hgNext != catalogKey(key, cursor) || ctx.Err() != nil {
		return
	}
	s.hgNext = catalogKey(key, p.NextCursor)
	prior, err := s.readSnapshot(ctx, ModeHongguo, key, scope)
	if err != nil {
		return
	}
	rows := s.pendingDramas(ctx, scope, append(prior.Items, previewCards(ModeHongguo, p.Items, 300)...))
	prior.Items = rows[max(0, len(rows)-hgPendingLimit):]
	if ctx.Err() == nil {
		s.writeSnapshot(ModeHongguo, key, prior)
	}
}
