package core

import (
	"context"
	"crypto/sha256"

	"strconv"
	"strings"
	"time"
)

type tvboxPreviewKey struct{}

func pageTTL(m Mode, q FeedQuery) time.Duration {
	switch {
	case m == ModeFanqie && q.Channel == "category":
		if q.Filter.Get("category") == "" {
			return 24 * time.Hour
		}
		return 30 * time.Minute
	case q.Channel == "rank" || q.Channel == "charts":
		return 15 * time.Minute
	default:
		return 5 * time.Minute
	}
}

func feedIdentity(m Mode, q FeedQuery, scope string) string {
	ch := q.Channel
	if m == ModeHongguo && ch == hgChRecommend {
		ch = hgChDiscover
	}
	return catalogKey("feed", string(m), scope, ch, q.Filter.Encode())
}

func (e *env) cachedFeed(ctx context.Context, m Mode, a adapter, q FeedQuery, preview, policy string) (FeedPage, error) {
	s := e.catalog
	if s == nil || preview == "public" || (preview != "read" && policy != "prefer" && policy != "resume" && policy != "refresh" && preview != "save") {
		return e.recommendationFeed(ctx, m, a, q, preview)
	}
	scope := previewScope(a, q.Channel)
	if scope == "" || q.Channel == "live" {
		if preview == "read" {
			return FeedPage{}, nil
		}
		return a.Feed(ctx, q)
	}
	key := feedIdentity(m, q, scope)
	endpoint := e.getAPIBase()
	memKey := catalogKey(key, endpoint)
	valid := func() bool { return scope == previewScope(a, q.Channel) && endpoint == e.getAPIBase() }
	if preview == "read" {
		if q.Cursor != "" {
			return FeedPage{}, nil
		}
		if p, err := s.readSnapshot(ctx, m, key, scope); err == nil {
			if valid() {
				age := s.now().Sub(p.Saved)
				if age >= 0 && age < 24*time.Hour {
					return e.bindPreview(FeedPage{PositionKey: key, Items: p.Items, Shelves: p.Shelves, Filters: p.Filters}), nil
				}
			}
			return FeedPage{}, nil
		}
		// Old releases wrote a single account-checked file per channel.
		return e.recommendationFeed(ctx, m, a, q, "read")
	}
	category := m == ModeFanqie && q.Channel == "category"
	if q.Cursor != "" && !category {
		// Continuations may be single-use. Don't hand a consumed cursor to a
		// subsequent session or reuse the response to another page.
		s.mu.Lock()
		if s.loading[memKey] == nil {
			s.forgetLocked(memKey)
		}
		s.mu.Unlock()
		return a.Feed(ctx, q)
	}
	ttl := pageTTL(m, q)
	if q.Cursor != "" {
		// Fanqie category offsets are repeatable. Bind each page to the full
		// filter plus the actual app:offset or web page number.
		s.mu.Lock()
		parent, ok := s.entries[memKey]
		s.mu.Unlock()
		if !ok || !s.now().Before(parent.until) {
			return a.Feed(ctx, q)
		}
		memKey = catalogKey(memKey, strconv.FormatUint(parent.revision, 10), q.Cursor)
		ttl = 3 * time.Minute
	}
	// A live home also carries private source and history shelves.
	if m == ModeTVBox {
		ttl = 0
	}
	var restored time.Time
	resume := policy == "resume" && q.Cursor == "" && len(q.Filter) == 0 &&
		((m == ModeHongguo && (q.Channel == hgChRecommend || q.Channel == hgChDiscover)) || (m == ModeFanqie && q.Channel == fqChDiscover))
	fetch := func() (FeedPage, error) {
		p, err := a.Feed(ctx, q)
		if err == nil && category && q.Filter.Get("category") != "" && q.Cursor == "" && len(p.Items) == 0 && ctx.Err() == nil {
			if _, readErr := s.readSnapshot(ctx, m, key, scope); readErr == nil {
				return FeedPage{}, errBadRequest("本次未收到书目，保留上次结果，请稍后重试")
			}
		}
		if resume && err == nil && len(p.Items) > 0 && valid() {
			if old, readErr := s.readSnapshot(ctx, m, key, scope); readErr == nil {
				if len(old.Items) > 0 {
					age := s.now().Sub(old.Saved)
					if age >= 0 && age < 24*time.Hour {
						p.Items = e.resumeRecommendations(m, old.Items, p.Items)
						restored = old.Saved
						ttl = min(ttl, 24*time.Hour-age)
					}
				}
			}
		}
		return p, err
	}
	accept := func(p FeedPage) bool {
		if len(p.Items)+len(p.Shelves) == 0 {
			return ((category && q.Filter.Get("category") == "") || q.Channel == "charts") && len(p.Filters) > 0
		}
		for _, card := range p.Items {
			if card.IsLive {
				ttl = min(ttl, 10*time.Second)
			}
			if card.Extra["token"] != nil {
				return false
			}
		}
		return true
	}
	publish := func(p FeedPage, encoded []byte) {
		if q.Cursor != "" {
			return
		}
		// TVBox recomposes private shelves on each request. Skip rewriting
		// the public projection when the adapter returned identical data.
		now := s.now()
		var fingerprint [32]byte
		if m == ModeTVBox {
			fingerprint = sha256.Sum256(encoded)
			age := now.Sub(s.tvPublishedAt)
			if policy == "prefer" && age >= 0 && age < 5*time.Minute && s.tvPublished == fingerprint && s.disk.Contains(key) {
				return
			}
		}
		snapshot := feedPreview{Scope: scope, Saved: now, Items: previewCards(m, p.Items, 300)}
		// A resumed list may contain earlier recommendations. Never renew
		// their 24-hour retention merely because a later page was appended.
		if !restored.IsZero() {
			snapshot.Saved = restored
		}
		for _, sh := range p.Shelves {
			if m == ModeTVBox && !strings.HasPrefix(sh.ID, "disc-") {
				continue
			}
			if items := previewCards(m, sh.Items, 80); len(items) > 0 {
				snapshot.Shelves = append(snapshot.Shelves, Shelf{ID: sh.ID, Title: sh.Title, Aspect: sh.Aspect, Items: items})
			}
			if len(snapshot.Shelves) == 24 {
				break
			}
		}
		if m != ModeTVBox {
			snapshot.Filters = p.Filters
		}
		if len(snapshot.Items)+len(snapshot.Shelves)+len(snapshot.Filters) == 0 {
			return
		}
		if s.writeSnapshot(m, key, snapshot) {
			s.disk.Put(catalogKey("last-page", string(m)), []byte(key))
			if m == ModeTVBox {
				s.tvPublished, s.tvPublishedAt = fingerprint, now
			}
		}
	}
	page, err := catalogLoad(ctx, s, memKey, func() time.Duration { return ttl }, policy == "refresh" || policy == "", valid, fetch, accept, publish, func(p FeedPage) *sharedFeed { return shareFeed(catalogKey(string(m), scope, endpoint), p) })
	if err == nil && q.Cursor == "" {
		page.PositionKey = key
	}
	return page, err
}

// Never persist transport URLs, even inside display strings returned by a
// provider. Structured extras are discarded by previewCards before encoding.
func safeCatalogJSON(data []byte) bool {
	text := strings.ToLower(string(data))
	for _, part := range []string{"://", "127.0.0.1", "localhost", "x-signature", "bearer ", "token=", "cookie="} {
		if strings.Contains(text, part) {
			return false
		}
	}
	return true
}

// Retain only public metadata in its original slot. The new response owns
// all pagination state. Visible missing artwork can refresh via the normal
// media proxy only after the user has entered the online catalog.
func (e *env) resumeRecommendations(m Mode, old, current []MediaCard) []MediaCard {
	fresh := make(map[string]MediaCard, len(current))
	for _, c := range current {
		fresh[c.ID] = c
	}
	seen := make(map[string]bool, len(old))
	out := make([]MediaCard, 0, len(old)+len(current))
	for _, c := range old {
		if c.Source != m || c.ID == "" || seen[c.ID] || c.IsLive {
			continue
		}
		if updated, ok := fresh[c.ID]; ok {
			c = updated
		} else {
			digest, _ := strings.CutPrefix(c.Cover, "cached-cover:")
			c.Cover = e.mediaCoverURL(m, c.ID, "", false)
			if len(digest) == 64 {
				e.bindContentCover(&c, digest)
			}
		}
		seen[c.ID] = true
		out = append(out, c)
	}
	for _, c := range current {
		if !seen[c.ID] {
			out = append(out, c)
			seen[c.ID] = true
		}
	}
	return out
}
