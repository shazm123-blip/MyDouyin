package core

import (
	"context"
	"strings"
	"time"

	"douyin/internal/assetcache"
)

// Page fragments can carry personal state, local proxy URLs or short-lived
// cursors. Keep them in the bounded session cache only, scoped like the feed.
func sessionRead[T any](ctx context.Context, e *env, m Mode, a adapter, kind, identity string, ttl time.Duration, force bool,
	fetch func() (T, error), accept func(T) bool) (T, error) {
	var result T
	err := readSession(ctx, e, m, a, kind, identity, ttl, force, &result, bindCatalog(&result, fetch, accept))
	return result, err
}

func readSession(ctx context.Context, e *env, m Mode, a adapter, kind, identity string, ttl time.Duration, force bool, dst any, op catalogOp) error {
	if e == nil || e.catalog == nil || m == ModeTVBox {
		return op.fetch()
	}
	home := "home"
	if m == ModeHongguo || m == ModeFanqie {
		home = "discover"
	}
	scope := previewScope(a, home)
	if scope == "" {
		return op.fetch()
	}
	endpoint := e.getAPIBase()
	key := kind + ":" + string(m) + ":" + catalogKey(scope, endpoint, identity)
	valid := func() bool { return scope == previewScope(a, home) && endpoint == e.getAPIBase() }
	refresh, _ := ctx.Value(forceCatalogKey{}).(bool)
	accept := op.accept
	op.accept = func() bool {
		if words, ok := dst.(*[]string); ok && (kind == "suggest" || kind == "hot") && len(*words) == 0 {
			ttl = min(ttl, 30*time.Second)
			return true
		}
		if p, ok := dst.(*CommentPage); ok && len(p.Items) == 0 && !p.HasMore && p.NextCursor == "" && p.Total == 0 && !assetcache.IsSpeculative(ctx) {
			ttl = min(ttl, 30*time.Second)
			return true
		}
		return accept()
	}
	return loadCatalog(ctx, nil, e.catalog, m, key, func() time.Duration { return ttl }, force || refresh, valid, dst, op)
}

func (s *catalogCache) invalidatePrefix(prefix string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.entries {
		if strings.HasPrefix(k, prefix) {
			s.forgetLocked(k)
		}
	}
	for k := range s.loading {
		if strings.HasPrefix(k, prefix) {
			delete(s.loading, k)
		}
	}
}

// Retire the specific first page before spending a service cursor, including
// a speculative continuation. A later visit must never replay a used cursor.
func sessionPage[T any](ctx context.Context, e *env, m Mode, a adapter, kind, id, cursor string, ttl time.Duration, fetch func() (T, error), accept func(T) bool) (T, error) {
	var result T
	err := readSessionPage(ctx, e, m, a, kind, id, cursor, ttl, &result, bindCatalog(&result, fetch, accept))
	return result, err
}

func readSessionPage(ctx context.Context, e *env, m Mode, a adapter, kind, id, cursor string, ttl time.Duration, dst any, op catalogOp) error {
	family := kind + ":" + catalogKey(id)
	if cursor != "" {
		if e != nil {
			e.catalog.invalidatePrefix(family + ":" + string(m) + ":")
		}
		return op.fetch()
	}
	return readSession(ctx, e, m, a, family, "", ttl, false, dst, op)
}

// Keep personal shelves only for a short foreground revisit. Hongguo
// favorites also include Fanqie's cloud favorites.
func (s *catalogCache) invalidatePersonal(m Mode) {
	if m == "" {
		s.invalidatePrefix("personal:")
		return
	}
	s.invalidatePrefix("personal:" + string(m) + ":")
	if m == ModeFanqie {
		s.invalidatePrefix("personal:" + string(ModeHongguo) + ":")
	}
}

func (e *env) sessionFeed(ctx context.Context, m Mode, a adapter, q FeedQuery, policy string) (FeedPage, error) {
	fetch := func() (FeedPage, error) { return a.Feed(ctx, q) }
	if (policy != "prefer" && policy != "refresh") || (assetcache.IsSpeculative(ctx) && q.Cursor == "") {
		return fetch()
	}
	kind, ttl := "personal:", 30*time.Second
	switch {
	case m == ModeBili && q.Channel == biliChDynamic,
		(m == ModeBili || m == ModeYouTube) && strings.HasPrefix(q.Channel, "author:") && len(q.Channel) > len("author:"):
		kind, ttl = "browse:", 2*time.Minute
	case (m == ModeBili || m == ModeXimalaya || m == ModeRenren) && q.Channel == "mine",
		m == ModeHongguo && q.Channel == hgChTrack,
		m == ModeFanqie && (q.Channel == fqChShelf || q.Channel == fqChRecent):
	default:
		// Never replay live responses or a plugin's playback tokens.
		return fetch()
	}
	if policy == "refresh" {
		ctx = context.WithValue(ctx, forceCatalogKey{}, true)
	}
	return sessionPage(ctx, e, m, a, kind+string(m), catalogKey(q.Channel, q.Filter.Encode()), q.Cursor, ttl, fetch, func(p FeedPage) bool {
		if len(p.Items) != 0 {
			return true
		}
		for _, shelf := range p.Shelves {
			if len(shelf.Items) != 0 {
				return true
			}
		}
		return false
	})
}
