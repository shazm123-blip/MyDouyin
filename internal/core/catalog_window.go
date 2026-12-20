package core

import (
	"context"
	"slices"
	"time"

	"douyin/internal/assetcache"
)

// Only keep the digest of the expected continuation. Redacted rows are
// committed on receipt, including idle preloads. Publication is serialized
// per provider. A late response cannot extend a newer head or another scope.
type catalogWindow struct {
	key, scope, next string
	queue            bool
}

const catalogWindowLimit = 300

func (s *catalogCache) beginWindow(m Mode, key, scope, cursor string, queue bool) {
	v, _ := s.windows.Load(m)
	list, _ := v.([]catalogWindow)
	list = slices.DeleteFunc(list, func(w catalogWindow) bool { return w.key == key })
	if cursor != "" {
		list = append(list, catalogWindow{key: key, scope: scope, next: catalogKey(key, cursor), queue: queue})
	}
	if len(list) > catalogSlots {
		list = slices.Delete(list, 0, len(list)-catalogSlots)
	}
	s.windows.Store(m, list)
}

func (s *catalogCache) advanceWindow(ctx context.Context, m Mode, key, cursor string, p FeedPage) {
	if ctx.Err() != nil || cursor == "" {
		return
	}
	defer s.beginPublication(m)()
	v, _ := s.windows.Load(m)
	list, _ := v.([]catalogWindow)
	idx := slices.IndexFunc(list, func(w catalogWindow) bool { return w.key == key })
	if idx < 0 || list[idx].next != catalogKey(key, cursor) {
		return
	}
	w := list[idx]
	nextCursorDigest := catalogKey(key, p.NextCursor)
	rows := previewCards(m, p.Items, catalogWindowLimit)
	if len(rows) == 0 {
		list[idx].next = nextCursorDigest
		return
	}
	// Extending a list does not count as a visit to every older pack.
	inspect := assetcache.Speculative(ctx)
	verified := make(map[string]bool)
	old, err := s.readSnapshotPacks(inspect, m, key, w.scope, verified, false)
	parent := old
	age := s.now().Sub(old.Saved)
	if err != nil || age < 0 || age >= 24*time.Hour || ctx.Err() != nil {
		list[idx].next = ""
		return
	}
	seen := make(map[string]bool, len(old.Items))
	for _, c := range old.Items {
		seen[c.ID] = true
	}
	size := len(old.Items)
	for _, c := range rows {
		if !seen[c.ID] {
			old.Items = append(old.Items, c)
			seen[c.ID] = true
		}
	}
	complete := !p.HasMore && p.NextCursor == "" && len(rows) == len(p.Items)
	if len(old.Items) == size && (!complete || old.Complete) {
		list[idx].next = nextCursorDigest
		return
	}
	if w.queue {
		old.Items = s.pendingDramas(inspect, w.scope, old.Items)
	} else {
		old.Extended = true
	}
	if len(old.Items) > catalogWindowLimit {
		// Preserve the head (including TOP 1..N) instead of slicing it away.
		old.Items = old.Items[:catalogWindowLimit]
		complete = false
	}
	normalizeDramaRanks(m, &old)
	if complete {
		old.Complete = true
	}
	if s.publishCompared(ctx, m, key, old, 0, &parent, verified) {
		list[idx].next = nextCursorDigest
	} else {
		list[idx].next = ""
	}
}
