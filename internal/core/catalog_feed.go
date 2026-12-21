package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"douyin/internal/assetcache"
	"douyin/internal/hg"
)

const (
	fqChShelf    = "shelf"
	fqChRecent   = "recent"
	fqChDiscover = "discover"
	fqChRank     = "rank"
)

type predictedCategoryKey struct{}

type tvboxPreviewKey struct{}
type forceCatalogKey struct{}

func pageTTL(m Mode, q FeedQuery) time.Duration {
	switch {
	case m == ModeFanqie && q.Channel == "category":
		if q.Filter.Get("category") == "" {
			return 24 * time.Hour
		}
		return 30 * time.Minute
	case q.Channel == "rank" || q.Channel == "charts" || q.Channel == "home" || q.Channel == "discover" || q.Channel == "recommend" || q.Channel == "hot":
		return 15 * time.Minute
	default:
		return 5 * time.Minute
	}
}

// The default board depends on the parent. The warm planner can omit
// the child, while older clients may send a child from the previous parent.
// Keep the historical explicit child key for each type and the unfiltered
// key for the root. Unknown/new board IDs retain their own identities.
var rankDefaults = map[string]string{
	"all":               "ranklist_hot_sc",
	"series_album":      "series_album_hot_sc",
	"comic_series_rank": "comic_series_hot_rank",
	"human":             "human_hot_sc",
	"ai_playlet":        "ai_playlet_hot_sc",
}

func canonicalFeed(m Mode, q FeedQuery) FeedQuery {
	if m != ModeHongguo || q.Channel != hgChRank || len(q.Filter) == 0 {
		return q
	}
	content, board := q.Filter.Get("content"), q.Filter.Get("board")
	if content == "" {
		content = "all"
	}
	def, known := rankDefaults[content]
	if !known {
		return q
	}
	for _, other := range rankDefaults {
		if board == other {
			board = ""
			break
		}
	}
	if content == "all" {
		content = ""
	} else if board == "" {
		board = def
	}
	if content == q.Filter.Get("content") && board == q.Filter.Get("board") {
		return q
	}
	filter := make(url.Values, len(q.Filter))
	for k, v := range q.Filter {
		if k != "board" && k != "content" {
			filter[k] = v
		}
	}
	if content != "" {
		filter.Set("content", content)
	}
	if board != "" {
		filter.Set("board", board)
	}
	q.Filter = filter
	return q
}

func feedIdentity(m Mode, q FeedQuery, scope string) string {
	q = canonicalFeed(m, q)
	ch := q.Channel
	if m == ModeHongguo && ch == hgChRecommend {
		ch = hgChDiscover
	}
	filter := q.Filter.Encode()
	// The native Mac directory omits the default gender. iOS asks for
	// gender=-1. Only the unfiltered directory shares this cache entry.
	if m == ModeFanqie && ch == "category" && filter == "" {
		filter = "gender=-1"
	}
	return catalogKey("feed", string(m), scope, ch, filter)
}

func (e *env) cachedFeed(ctx context.Context, m Mode, a adapter, q FeedQuery, preview, policy string) (FeedPage, error) {
	var origin catalogOrigin
	return e.loadFeed(ctx, m, a, q, preview, policy, &origin)
}

// The source belongs to this request only. Never store it in a shared page,
// a flight or an adapter context that could outlive the caller.
func (e *env) loadFeed(ctx context.Context, m Mode, a adapter, q FeedQuery, preview, policy string, origin *catalogOrigin) (FeedPage, error) {
	q = canonicalFeed(m, q)
	if policy == "refresh" {
		ctx = context.WithValue(ctx, forceCatalogKey{}, true)
	}
	windowRequest := policy != "" || preview == "save" || assetcache.IsSpeculative(ctx)
	if y, ok := a.(*ytMode); ok && m == ModeYouTube && windowRequest && preview != "read" && (ytPersonalPage(q.Channel) || q.Channel == "live") {
		return y.windowPage(ctx, q, func() (FeedPage, error) {
			return e.cachedCatalogPage(ctx, m, a, q, preview, policy, origin)
		})
	}
	return e.cachedCatalogPage(ctx, m, a, q, preview, policy, origin)
}

// Protected by the TVBox publication lock. Keep only a digest of the
// redacted projection, never the user's live history or source shelves.
type tvPublication struct {
	key        string
	digest     [32]byte
	at, saved  time.Time
	foreground bool
	fresh      func() bool
}

// Stream compact public rows followed by their header. JSON boundaries keep
// shelf order and grouping significant. packedCard has the same fields as
// MediaCard, with zero values omitted. No signed or private rows enter here.
func tvProjectionDigest(snapshot feedPreview) ([32]byte, error) {
	var digest [32]byte
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	rows := make([]*packedCard, 0, max(len(snapshot.Items), 80))
	writeRows := func(cards []MediaCard) error {
		rows = rows[:0]
		for i := range cards {
			rows = append(rows, (*packedCard)(&cards[i]))
		}
		return encoder.Encode(rows)
	}
	if err := writeRows(snapshot.Items); err != nil {
		return digest, err
	}
	snapshot.Items = nil
	snapshot.Shelves = slices.Clone(snapshot.Shelves)
	for i, sh := range snapshot.Shelves {
		if err := writeRows(sh.Items); err != nil {
			return digest, err
		}
		snapshot.Shelves[i].Items = nil
	}
	snapshot.Saved, snapshot.Validated = time.Time{}, time.Time{}
	if err := encoder.Encode(snapshot); err != nil {
		return digest, err
	}
	hash.Sum(digest[:0])
	return digest, nil
}

func (last tvPublication) matches(key string, digest [32]byte, now time.Time, foreground bool) bool {
	age := now.Sub(last.at)
	return age >= 0 && age < 5*time.Minute && !now.Before(last.saved) && now.Sub(last.saved) < 24*time.Hour &&
		(!foreground || last.foreground) && last.key == key && last.digest == digest &&
		last.fresh != nil && last.fresh()
}

func (e *env) cachedCatalogPage(ctx context.Context, m Mode, a adapter, q FeedQuery, preview, policy string, origin *catalogOrigin) (FeedPage, error) {
	s := e.catalog
	personal := m == ModeYouTube && ytPersonalPage(q.Channel)
	if personal {
		// Only a foreground visit may populate the first page. The window
		// check above validates each speculative continuation.
		if assetcache.IsSpeculative(ctx) && preview != "read" && q.Cursor == "" {
			return FeedPage{}, nil
		}
		if s == nil {
			if preview == "read" {
				return FeedPage{}, nil
			}
			return a.Feed(ctx, q)
		}
	}
	if s == nil || preview == "public" || (preview != "read" && policy != "prefer" && policy != "resume" && policy != "refresh" && preview != "save") {
		return e.recommendationFeed(ctx, m, a, q, preview)
	}
	scope := previewScope(a, q.Channel)
	expected, predicting := ctx.Value(predictedCategoryKey{}).(string)
	if predicting && (scope == "" || scope != expected) {
		return FeedPage{}, context.Canceled
	}
	if scope == "" || q.Channel == "live" {
		if assetcache.IsSpeculative(ctx) && !(m == ModeYouTube && q.Cursor != "" && (personal || q.Channel == "live")) {
			return FeedPage{}, nil
		}
		if preview == "read" {
			return FeedPage{}, nil
		}
		return e.sessionFeed(ctx, m, a, q, policy)
	}
	key := feedIdentity(m, q, scope)
	queue := m == ModeHongguo && (q.Channel == hgChRecommend || q.Channel == hgChDiscover) && len(q.Filter) == 0
	window := !personal && m != ModeTVBox
	endpoint := e.getAPIBase()
	memKey := catalogKey(key, endpoint)
	if personal {
		// Prefix signed-in YouTube personal/author feeds so invalidatePersonal
		// and invalidateDetails can evict them on subscribe/like/history edits.
		prefix := "personal:" + string(m) + ":"
		if strings.HasPrefix(q.Channel, "author:") {
			prefix = "browse:" + string(m) + ":"
		}
		memKey = prefix + memKey
	}
	valid := func() bool { return scope == previewScope(a, q.Channel) && endpoint == e.getAPIBase() }
	// Warmups may arrive through the startup planner, a category prediction
	// or a visible window. A new cursor is never a reason to reload a fresh
	// public first page in the background.
	if preview != "read" && q.Cursor == "" && policy == "prefer" && assetcache.IsSpeculative(ctx) && !personal && m != ModeTVBox {
		var probe catalogOrigin
		if local, err := e.cachedCatalogPage(ctx, m, a, q, "read", "", &probe); err == nil && local.WarmFresh && len(local.Items)+len(local.Shelves)+len(local.Filters) > 0 {
			*origin = probe
			return local, nil
		}
	}
	if preview == "read" {
		if q.Cursor != "" {
			return FeedPage{}, nil
		}
		display := policy == "display" && !assetcache.IsSpeculative(ctx)
		if p, err := s.readSnapshotPacks(ctx, m, key, scope, nil, display || (queue && !assetcache.IsSpeculative(ctx))); err == nil {
			if valid() {
				age := s.now().Sub(p.Saved)
				if age >= 0 && age < 24*time.Hour {
					if queue {
						p.Items = s.pendingDramas(ctx, scope, p.Items)
					}
					fresh := p.warmAt(s.now(), pageTTL(m, q))
					hasRows := !queue || len(p.Items) > 0
					cachedAt := p.Saved
					if p.Validated.After(cachedAt) {
						cachedAt = p.Validated
					}
					complete := hasRows && fresh && !p.Partial
					show := display && complete && !personal && m != ModeTVBox && canDisplaySnapshot(m, p)
					page := FeedPage{
						WarmFresh:   show || (complete && (queue || assetcache.IsSpeculative(ctx))),
						PositionKey: key, CachedAt: cachedAt.Unix(), Items: p.Items, Shelves: p.Shelves, Filters: p.Filters,
					}
					switch {
					case !fresh:
						*origin = catalogStale
					case page.WarmFresh:
						*origin = catalogFreshDisk
					default:
						*origin = catalogPartial
					}
					if page.WarmFresh && !assetcache.IsSpeculative(ctx) {
						page.NeedsCursor = !p.Complete && len(page.Items) > 0
					}
					if show {
						page.Hero = p.Hero
						return e.displaySnapshot(page), nil
					}
					// Even a stale or partial directory must keep working poster
					// bindings if the foreground list refresh fails offline.
					if display && publicPosterMode(m) {
						return e.displaySnapshot(page), nil
					}
					return e.bindPreview(page), nil
				}
			}
			return FeedPage{}, nil
		}
		return FeedPage{}, nil
	}
	// A ranked catalog has a public, absolute position. Rebuild it on
	// demand so crossing the restored boundary does not fetch ranks 1..N.
	if m == ModeHongguo && q.Channel == hgChRank && q.Cursor == "" && (policy == "prefer" || policy == "resume") && !assetcache.IsSpeculative(ctx) {
		if p, ok := e.resumeRank(ctx, q, key, scope, valid); ok {
			*origin = catalogFreshDisk
			return p, nil
		}
	}
	if m == ModeFanqie && q.Channel == "charts" && q.Filter.Get("board") != "" && assetcache.IsSpeculative(ctx) {
		promote := make(chan struct{})
		ctx = context.WithValue(ctx, promoteCatalogKey{}, promote)
		ctx = withFanqieBackground(ctx, promote)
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
		p, err := a.Feed(ctx, q)
		if window && err == nil && valid() {
			s.advanceWindow(ctx, m, key, q.Cursor, p)
		}
		if err == nil {
			p.CachedAt = s.now().Unix()
		}
		return p, err
	}
	ttl := pageTTL(m, q)
	if q.Cursor != "" {
		// Fanqie category offsets are repeatable. Bind each page to the full
		// filter plus the actual app:offset or web page number.
		s.mu.Lock()
		parent, ok := s.entries[memKey]
		s.mu.Unlock()
		if !ok || !s.now().Before(parent.until) {
			page, err := a.Feed(ctx, q)
			if err == nil && valid() {
				s.advanceWindow(ctx, m, key, q.Cursor, page)
			}
			return page, err
		}
		memKey = catalogKey(memKey, strconv.FormatUint(parent.revision, 10), q.Cursor)
		ttl = 3 * time.Minute
	}
	// A live home also carries private source and history shelves.
	if m == ModeTVBox {
		ttl = 0
	}
	var restored time.Time
	diskDirHit := false
	// Drama categories use the same stable ordering as the visible grid.
	// Rankings retain their independent slot-based merge.
	dramaCategory := m == ModeHongguo && (q.Channel == hgChComic || q.Channel == hgChLive) && q.Cursor == ""
	resume := policy == "resume" && q.Cursor == "" && len(q.Filter) == 0 &&
		(queue || (m == ModeFanqie && q.Channel == fqChDiscover))
	staticCategoryDir := category && q.Filter.Get("category") == "" && q.Cursor == "" && policy == "prefer"
	fetch := func() (FeedPage, error) {
		if staticCategoryDir {
			if snap, readErr := s.readSnapshot(ctx, m, key, scope); readErr == nil && len(snap.Filters) > 0 && valid() {
				if age := s.now().Sub(snap.Saved); age >= 0 && age < ttl {
					diskDirHit = true
					*origin = catalogFreshDisk
					ttl -= age
					return FeedPage{Filters: snap.Filters, CachedAt: snap.Saved.Unix()}, nil
				}
			}
		}
		p, err := a.Feed(ctx, q)
		selection := (category && q.Filter.Get("category") != "") || (m == ModeFanqie && q.Channel == "charts" && q.Filter.Get("board") != "")
		if err == nil && selection && q.Cursor == "" && len(p.Items)+len(p.Shelves) == 0 && ctx.Err() == nil {
			if _, readErr := s.readSnapshot(ctx, m, key, scope); readErr == nil {
				return FeedPage{}, errBadRequest("本次未收到书目，保留上次结果，请稍后重试")
			}
		}
		if (resume || (dramaCategory && p.HasMore) || (queue && q.Cursor == "" && (policy == "refresh" || (policy == "prefer" && preview == "save")))) && err == nil && len(p.Items) > 0 && valid() {
			if old, readErr := s.readSnapshot(ctx, m, key, scope); readErr == nil {
				if queue {
					old.Items = s.pendingDramas(ctx, scope, old.Items)
				}
				if len(old.Items) > 0 {
					age := s.now().Sub(old.Saved)
					if age >= 0 && age < 24*time.Hour {
						if queue {
							p.Items = s.pendingDramas(ctx, scope, p.Items)
						}
						p.Items = e.resumeRecommendations(m, old.Items, p.Items, (queue || dramaCategory) && policy == "refresh")
						if (queue || dramaCategory || resume) && len(p.Items) > catalogWindowLimit {
							p.Items = p.Items[:catalogWindowLimit]
						}
						restored = old.Saved
						ttl = min(ttl, 24*time.Hour-age)
					}
				}
			}
		}
		if err == nil {
			if !restored.IsZero() {
				p.CachedAt = restored.Unix()
			} else {
				p.CachedAt = s.now().Unix()
			}
		}
		return p, err
	}
	emptySelection := false
	accept := func(p FeedPage) bool {
		if len(p.Items)+len(p.Shelves) == 0 {
			// A successful empty filter is useful briefly, never as a
			// replacement for a previously populated disk snapshot.
			board := m == ModeFanqie && q.Channel == "charts" && q.Filter.Get("board") != ""
			filtered := len(p.Filters) > 0 && (m == ModeBili || m == ModeXimalaya || m == ModeRenren || m == ModeDongpian || m == ModeHongguo)
			if (board || filtered) && q.Cursor == "" && len(q.Filter) > 0 && p.Hero == nil &&
				!p.HasMore && p.NextCursor == "" && !assetcache.IsSpeculative(ctx) && !s.disk.Contains(key) {
				emptySelection = true
				ttl = min(ttl, 30*time.Second)
				return true
			}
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
	publish := func(pubCtx context.Context, p FeedPage, _ []byte) {
		if q.Cursor != "" || diskDirHit || emptySelection {
			return
		}
		now := s.now()
		snapshot := feedPreview{Scope: scope, Saved: now, Items: publicCards(m, p.Items, 300)}
		// A resumed list may contain earlier recommendations. Never renew
		// their 24-hour retention merely because a later page was appended.
		if !restored.IsZero() {
			snapshot.Saved = restored
			if dramaCategory {
				snapshot.Validated = now
				snapshot.Extended = true
			}
		}
		snapshot.Complete = !p.HasMore && p.NextCursor == ""
		snapshot.Partial = len(snapshot.Items) != len(p.Items)
		if p.Hero != nil && m != ModeTVBox && !personal {
			if cards := previewCards(m, []MediaCard{*p.Hero}, 1); len(cards) == 1 {
				snapshot.Hero = &cards[0]
			} else {
				snapshot.Partial = true
			}
		}
		for _, sh := range p.Shelves {
			if m == ModeTVBox && !strings.HasPrefix(sh.ID, "disc-") {
				continue
			}
			if sh.HasMore || sh.Cursor != "" {
				snapshot.Partial = true
			}
			if items := publicCards(m, sh.Items, 80); len(items) > 0 {
				if len(items) != len(sh.Items) {
					snapshot.Partial = true
				}
				snapshot.Shelves = append(snapshot.Shelves, Shelf{ID: sh.ID, Title: sh.Title, Aspect: sh.Aspect, Items: items})
			}
			if len(snapshot.Shelves) == 24 {
				break
			}
		}
		if len(snapshot.Shelves) != len(p.Shelves) {
			snapshot.Partial = true
		}
		if m != ModeTVBox {
			snapshot.Filters = p.Filters
		}
		if len(snapshot.Items)+len(snapshot.Shelves)+len(snapshot.Filters) == 0 {
			return
		}
		if queue {
			rows := s.pendingDramas(pubCtx, scope, snapshot.Items)
			if !restored.IsZero() {
				// Reacquiring a live cursor must not shrink a restored grid.
				snapshot.Validated = now
			}
			snapshot.Items = rows[:min(catalogWindowLimit, len(rows))]
		}
		verifyTTL := time.Duration(0)
		if (restored.IsZero() && !queue && m != ModeTVBox) || !snapshot.Validated.IsZero() {
			verifyTTL = pageTTL(m, q)
		}
		foreground := !assetcache.IsSpeculative(pubCtx)
		var tv tvPublication
		var receipt *snapshotReceipt
		if m == ModeTVBox {
			digest, err := tvProjectionDigest(snapshot)
			if err != nil {
				return
			}
			tv = tvPublication{key: memKey, at: now, foreground: foreground, digest: digest}
			if policy == "prefer" && s.tvPublished.matches(memKey, tv.digest, now, foreground) {
				return
			}
			s.tvPublished = tvPublication{}
			addTVQueries(snapshot.Items)
			for _, shelf := range snapshot.Shelves {
				addTVQueries(shelf.Items)
			}
			receipt = &snapshotReceipt{}
		}
		if s.commitSnapshot(pubCtx, m, key, snapshot, verifyTTL, nil, nil, receipt) {
			if window {
				s.beginWindow(m, key, scope, p.NextCursor, queue)
			}
			if !personal && foreground {
				pointer := catalogKey("last-page", string(m))
				if old, err := s.disk.Get(pubCtx, pointer, nil); err != nil || string(old) != key || !s.disk.Fresh(pointer) {
					if !s.disk.PutContext(pubCtx, pointer, []byte(key)) {
						return
					}
				}
				if receipt != nil {
					receipt.batches = append(receipt.batches, pointer)
				}
			}
			if receipt != nil {
				tv.saved = receipt.saved
				tv.fresh = s.disk.FreshnessCheck(append(receipt.batches, key))
				s.tvPublished = tv
			}
		}
	}
	page, err := catalogLoadWithOrigin(ctx, origin, s, m, memKey, func() time.Duration { return ttl }, policy == "refresh" || policy == "", valid, fetch, accept, publish, func(p FeedPage) *sharedFeed { return shareFeed(catalogKey(string(m), scope, endpoint), p) })
	if err == nil && q.Cursor == "" {
		page.PositionKey = key
	} else if window && category && err == nil && q.Cursor != "" && valid() {
		s.advanceWindow(ctx, m, key, q.Cursor, page)
	}
	return page, err
}

// containsASCIICaseInsensitive reports whether data contains lowerNeedle (all lowercase ASCII)
// without allocating a lowercased string copy of data.
func containsASCIICaseInsensitive(data []byte, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 {
		return true
	}
	if len(data) < n {
		return false
	}
	first := lowerNeedle[0]
	limit := len(data) - n
	for i := 0; i <= limit; i++ {
		c := data[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			b := data[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// Never persist transport URLs, even inside display strings returned by a
// provider. Structured extras are discarded by previewCards before encoding.
func safeCatalogJSON(data []byte) bool {
	for _, part := range []string{"://", "127.0.0.1", "localhost", "x-signature", "bearer ", "token=", "cookie="} {
		if containsASCIICaseInsensitive(data, part) {
			return false
		}
	}
	return true
}

// Retain only public metadata in its original slot. The new response owns
// all pagination state. Visible missing artwork can refresh via the normal
// media proxy only after the user has entered the online catalog.
func (e *env) resumeRecommendations(m Mode, old, current []MediaCard, newestFirst bool) []MediaCard {
	fresh := make(map[string]MediaCard, len(current))
	for _, c := range current {
		fresh[c.ID] = c
	}
	seen := make(map[string]bool, len(old))
	out := make([]MediaCard, 0, len(old)+len(current))
	// An explicit update may change ranks. Preserve the returned order
	// and append cached IDs missing from this (typically short) response.
	if newestFirst {
		for _, c := range current {
			if !seen[c.ID] {
				out = append(out, c)
				seen[c.ID] = true
			}
		}
	}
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

// Old TV snapshots have no reusable poster identity. Continue showing those
// as a preview while obtaining a complete page, without extending their age.
func canDisplaySnapshot(m Mode, p feedPreview) bool {
	if m != ModeRenren && m != ModeDongpian {
		return true
	}
	if !p.Complete && len(p.Shelves) > 0 {
		return false
	}
	for _, c := range p.Items {
		if c.Cover != "" {
			return true
		}
	}
	for _, shelf := range p.Shelves {
		for _, c := range shelf.Items {
			if c.Cover != "" {
				return true
			}
		}
	}
	return false
}

func (e *env) resumeRank(ctx context.Context, q FeedQuery, key, scope string, valid func() bool) (FeedPage, bool) {
	s := e.catalog
	defer s.beginPublication(ModeHongguo)()
	h, err := s.readSnapshot(ctx, ModeHongguo, key, scope)
	if err != nil || h.Partial || len(h.Items) == 0 || !h.warmAt(s.now(), pageTTL(ModeHongguo, q)) || !valid() {
		return FeedPage{}, false
	}
	p := FeedPage{PositionKey: key, Items: h.Items, Filters: h.Filters}
	if !h.Complete {
		ids := make([]string, len(h.Items))
		for i, c := range h.Items {
			if c.Badge != "TOP "+strconv.Itoa(i+1) {
				return FeedPage{}, false
			}
			ids[i] = c.ID
		}
		p.NextCursor = hg.RankAfter(q.Filter.Get("content"), q.Filter.Get("board"), ids)
		if p.NextCursor == "" {
			return FeedPage{}, false
		}
		p.HasMore = true
	}
	s.beginWindow(ModeHongguo, key, scope, p.NextCursor, false)
	return e.displaySnapshot(p), true
}
