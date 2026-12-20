package core

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"douyin/internal/assetcache"
)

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
	if h.e == nil || h.e.catalog == nil || scope == "" || id == "" || ctx.Err() != nil || assetcache.IsSpeculative(ctx) {
		return
	}
	s := h.e.catalog
	key := catalogKey(scope, id)
	defer s.beginPublication(ModeHongguo)()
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
	if err == nil && s.disk.PutContext(ctx, catalogKey("hg-played", scope), raw) {
		s.hgLastPlayed = list[len(list)-1]
		// Invalidate the in-memory recommend/discover cache immediately so the
		// just-played drama is filtered out on the very next revisit.
		feedKey := feedIdentity(ModeHongguo, FeedQuery{Channel: hgChDiscover}, scope)
		memKey := catalogKey(feedKey, h.e.getAPIBase())
		s.mu.Lock()
		s.forgetLocked(memKey)
		s.mu.Unlock()
	}
}

func (s *catalogCache) pendingDramas(ctx context.Context, scope string, cards []MediaCard) []MediaCard {
	seen := map[string]bool{}
	for _, v := range s.played(ctx, scope) {
		seen[v.Key] = true
	}
	rows := make([]MediaCard, 0, min(len(cards), catalogWindowLimit))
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
