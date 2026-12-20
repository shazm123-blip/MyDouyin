package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"douyin/internal/assetcache"
	"douyin/internal/fq"
)

// Keep only validated numeric first-page filters in the account's evictable
// catalog pool. No titles, queries, cursor, account ID or second copy of books.
type categoryVisit struct {
	Filter string
	At     time.Time
}

type categoryHistory struct {
	Visits []categoryVisit
	Issued bool
}

func bookFilter(v url.Values) bool {
	if v.Get("category") == "" {
		return false
	}
	for key, values := range v {
		if len(values) != 1 {
			return false
		}
		n, err := strconv.Atoi(values[0])
		if err != nil || strconv.Itoa(n) != values[0] {
			return false
		}
		switch key {
		case "category":
			if (n <= 0 && n != -1) || n > 1<<31-1 {
				return false
			}
		case "gender", "status":
			if n < -1 || n > 1 {
				return false
			}
		case "words":
			if n < -1 || n > 3 {
				return false
			}
		case "sort":
			if n < 0 || n > 2 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// Called with s.mu held. Expire individual visits even if another category
// recently renewed the file.
func (s *catalogCache) categoryHistory(ctx context.Context, key string) categoryHistory {
	var h categoryHistory
	data, err := s.disk.Get(ctx, key, nil)
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &h) != nil || len(h.Visits) > 4 {
		return categoryHistory{}
	}
	now := s.now()
	active := h.Visits[:0]
	for _, v := range h.Visits {
		if age := now.Sub(v.At); age >= 0 && age < 7*24*time.Hour {
			active = append(active, v)
		}
	}
	h.Visits = active
	return h
}

// Require two consecutive early visits or three of the last four. A split
// history is a reason to abstain, not to fetch every candidate.
func (h categoryHistory) predict() string {
	if h.Issued || len(h.Visits) < 2 {
		return ""
	}
	counts := map[string]int{}
	for _, v := range h.Visits {
		counts[v.Filter]++
		if counts[v.Filter]*4 >= len(h.Visits)*3 {
			return v.Filter
		}
	}
	return ""
}

func (s *catalogCache) noteCategory(ctx context.Context, a adapter, q FeedQuery, page FeedPage) {
	if s == nil || q.Channel != "category" || q.Cursor != "" || len(page.Items) == 0 || !bookFilter(q.Filter) {
		return
	}
	scope := previewScope(a, q.Channel)
	if scope == "" || feedIdentity(ModeFanqie, q, scope) != page.PositionKey {
		return
	}
	key := catalogKey("fq-visits-v1", scope)
	defer s.beginPublication(ModeFanqie)()
	h := s.categoryHistory(ctx, key)
	now, filter := s.now(), q.Filter.Encode()
	for _, v := range h.Visits {
		if v.Filter == filter && !v.At.Before(s.started) && now.Sub(v.At) < 30*time.Minute {
			return
		}
	}
	h.Visits = append(h.Visits, categoryVisit{filter, now})
	h.Visits = h.Visits[max(0, len(h.Visits)-4):]
	h.Issued = false
	if raw, err := json.Marshal(h); err == nil && ctx.Err() == nil && scope == previewScope(a, q.Channel) {
		s.disk.PutContext(ctx, key, raw)
	}
}

// Leave space for foreground data below the 90% disk
// eviction threshold and avoid issuing requests under memory pressure.
func (s *catalogCache) canWarmCategory() bool {
	stats := s.disk.Stats()
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.now().Before(s.categoryActiveUntil) && stats.Used*5 < stats.Limit*4 && s.stats.Bytes*5 < s.limit*4
}

func (s *catalogCache) claimCategory(ctx context.Context, scope string) url.Values {
	if s == nil || scope == "" || ctx.Err() != nil {
		return nil
	}
	key := catalogKey("fq-visits-v1", scope)
	defer s.beginPublication(ModeFanqie)()
	h := s.categoryHistory(ctx, key)
	filter := h.predict()
	if filter == "" || !h.Visits[len(h.Visits)-1].At.Before(s.started) {
		return nil
	}
	v, err := url.ParseQuery(filter)
	if err != nil || !bookFilter(v) || v.Encode() != filter {
		return nil
	}
	if !s.canWarmCategory() {
		return nil
	}
	// An unused prediction cannot trigger a download on every subsequent boot.
	h.Issued = true
	raw, err := json.Marshal(h)
	if err != nil || ctx.Err() != nil || !s.disk.PutContext(ctx, key, raw) {
		return nil
	}
	return v
}

type predictedCategoryKey struct{}

type bookWarmResult struct {
	Warmed bool        `json:"warmed"`
	Items  []MediaCard `json:"items,omitempty"`
	Paused bool        `json:"paused,omitempty"`
}

func (e *env) prepareCategory(ctx context.Context, a adapter, directory string, filter url.Values, covers bool) bookWarmResult {
	ctx = assetcache.Speculative(ctx)
	scope := previewScope(a, "category")
	s := e.catalog
	if s == nil || scope == "" || ctx.Err() != nil {
		return bookWarmResult{}
	}
	if directory == "" {
		filter = s.claimCategory(ctx, scope)
		if filter == nil {
			return bookWarmResult{}
		}
	} else {
		// The directory's identity binds a background sweep to its account
		// and reader group, even if the client switches accounts mid-loop.
		if !bookFilter(filter) {
			return bookWarmResult{}
		}
		group := url.Values{"gender": {filter.Get("gender")}}
		if group.Get("gender") == "" {
			group.Set("gender", "-1")
		}
		if directory != feedIdentity(ModeFanqie, FeedQuery{Channel: "category", Filter: group}, scope) {
			return bookWarmResult{}
		}
		allowed := s.canWarmCategory()
		s.mu.Lock()
		paused := s.now().Before(s.categoryActiveUntil)
		s.mu.Unlock()
		if !allowed {
			return bookWarmResult{Paused: paused}
		}
		key := feedIdentity(ModeFanqie, FeedQuery{Channel: "category", Filter: filter}, scope)
		if p, err := s.readSnapshot(ctx, ModeFanqie, key, scope); !covers && err == nil && len(p.Items) > 0 && s.now().Sub(p.Saved) < 24*time.Hour {
			return bookWarmResult{Warmed: true}
		}
	}
	budget := 2 * time.Second
	if directory != "" && !covers {
		// Only the bulk sweep yields. A predicted or visible category
		// should never wait behind unused books in the host limiter.
		promote := make(chan struct{})
		ctx = context.WithValue(ctx, promoteCatalogKey{}, promote)
		ctx = fq.WithBackground(ctx, promote)
		budget = 4 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	ctx = context.WithValue(ctx, predictedCategoryKey{}, scope)
	page, err := e.cachedFeed(ctx, ModeFanqie, a, FeedQuery{Channel: "category", Filter: filter}, "save", "prefer")
	result := bookWarmResult{Warmed: err == nil && len(page.Items) > 0}
	if result.Warmed && covers && scope == previewScope(a, "category") {
		result.Items = page.Items
	}
	return result
}

func (c *Core) warmBookCategory(r *http.Request) (any, error) {
	if c.env.settings != nil && slices.Contains(c.env.settings.Get().HiddenModes, ModeFanqie) {
		return map[string]bool{"warmed": false}, nil
	}
	f, err := c.fanqie()
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	filter, err := url.ParseQuery(q.Get("filter"))
	if err != nil || (q.Get("directory") == "") != (len(filter) == 0) {
		return nil, errBadRequest("无效的分类预加载参数")
	}
	release, err := c.env.warmSlot(r.Context(), ModeFanqie)
	if err != nil {
		return nil, err
	}
	defer release()
	return c.env.prepareCategory(r.Context(), f, q.Get("directory"), filter, q.Get("covers") == "1"), nil
}
