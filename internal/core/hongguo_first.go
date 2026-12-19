package core

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"douyin/internal/hg"
)

type hgFirstKey struct{}
type hgFirstRequest struct {
	show        func([]hg.Series, string) bool
	supplement  bool
	preloadHome bool
}

// Guest categories can load a whole page in one request. Keep the cursor
// attached to its source even when the landing page was unavailable.
func (h *hongguoMode) channelPage(ctx context.Context, name string, q FeedQuery) (hg.Page[hg.Series], error) {
	genre := map[string]string{hgChLive: "short_play", hgChComic: "comic_series"}[q.Channel]
	const prefix = "category."
	cursor, category := strings.CutPrefix(q.Cursor, prefix)
	eligible := genre != "" && len(q.Filter) == 0 && !h.signedIn()
	request := ctx
	if category {
		var matched bool
		cursor, matched = strings.CutPrefix(cursor, genre+".")
		if !eligible || !matched || cursor == "" {
			return hg.Page[hg.Series]{}, errBadRequest("分类已变更，请刷新")
		}
	} else if !eligible || q.Cursor != "" {
		return h.discover(ctx, name, q.Cursor)
	} else {
		var stop, cancel context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, 9*time.Second)
		defer stop()
		request, cancel = context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
	}
	page, err := h.svc.ShortFilter(request, genre, nil, cursor)
	if ctx.Err() != nil {
		return hg.Page[hg.Series]{}, ctx.Err()
	}
	if !category && (err != nil || len(page.Items) == 0) {
		return h.discover(ctx, name, "")
	}
	if page.Cursor != "" {
		page.Cursor = prefix + genre + "." + page.Cursor
	}
	return page, err
}

// Only a real first-page cache miss reaches this function. Never use a
// public list for a signed-in viewer or for a specific filter or cursor.
func (h *hongguoMode) discover(ctx context.Context, channel, cursor string) (hg.Page[hg.Series], error) {
	req, ok := ctx.Value(hgFirstKey{}).(hgFirstRequest)
	if !ok || cursor != "" {
		return h.svc.Discover(ctx, channel, cursor)
	}
	ctx, stop := context.WithTimeout(ctx, 9*time.Second)
	defer stop()
	genre := "short_play"
	// An unmetered cold prefetch can become the visible page while still
	// running. Give it the same fast batch, without a second fallback request.
	preload := req.preloadHome && channel == "推荐"
	if (!req.supplement && !preload) || channel != "推荐" || h.signedIn() {
		return h.svc.Discover(hg.WithDiscoverPreview(ctx, channel, func(rows []hg.Series) { req.show(rows, "tab") }), channel, "")
	}
	if preload {
		genre = ""
	}
	return firstHongguo(ctx, h.svc, channel, genre, req.show, 0)
}

func firstHongguo(ctx context.Context, svc hg.Service, channel, genre string, show func([]hg.Series, string) bool, delay time.Duration) (hg.Page[hg.Series], error) {
	// The public website has no registration dependency. If unavailable, the
	// filter fallback shares the primary SDK's guest and remaining time budget.
	side, cancel := context.WithTimeout(ctx, 2200*time.Millisecond)
	defer cancel()
	var mu sync.Mutex
	var pinned, visible []hg.Series
	closed, expanded := false, false
	publish := func(rows []hg.Series, source string) {
		mu.Lock()
		defer mu.Unlock()
		if ctx.Err() != nil || len(rows) == 0 || (source != "tab" && side.Err() != nil) {
			return
		}
		if closed {
			// Append the real tab while the continuation is outstanding. The
			// completed SDK page alone determines the final rows and next cursor.
			if source == "tab" && channel == "推荐" && len(pinned) > 0 && !expanded {
				batch := mergeHongguoRows(slices.Clone(pinned), rows)
				if len(batch) > len(pinned) {
					if show(batch, "tab") {
						expanded = true
						visible = batch
					}
				}
			}
			return
		}
		if show(rows, source) {
			closed = true
			if source == "catalog" || source == "home" {
				pinned = slices.Clone(rows)
			}
			cancel()
		}
	}
	preview := func() {
		if side.Err() != nil {
			return
		}
		if home, ok := svc.(interface {
			HomePreview(context.Context) ([]hg.Series, error)
		}); ok && channel == "推荐" {
			web, stop := context.WithTimeout(side, 900*time.Millisecond)
			rows, err := home.HomePreview(web)
			stop()
			if err == nil && len(rows) > 0 {
				publish(rows, "home")
				return
			}
			if side.Err() != nil {
				return
			}
		}
		if genre == "" {
			return
		}
		page, err := svc.ShortFilter(side, genre, nil, "")
		if err != nil || side.Err() != nil {
			return
		}
		var rows []hg.Series
		seen := map[string]bool{}
		for _, item := range page.Items {
			if item.ID == "" || seen[item.ID] || strings.TrimSpace(item.Title) == "" || item.CoverURL == "" || item.IsUpcoming() {
				continue
			}
			seen[item.ID] = true
			rows = append(rows, item)
			if len(rows) == 3 {
				break
			}
		}
		publish(rows, "catalog")
	}
	// A launch preview (no fallback genre) must finish before the SDK
	// starts. A user-initiated request retains its bounded fast preview.
	if genre == "" {
		preview()
	} else {
		timer := time.AfterFunc(delay, preview)
		defer timer.Stop()
	}
	main := hg.WithDiscoverPreview(ctx, channel, func(rows []hg.Series) { publish(rows, "tab") })
	main = hg.SkipDiscoverPreviewWhen(main, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return closed && (channel != "推荐" || len(pinned) == 0 || expanded)
	})
	page, err := svc.Discover(main, channel, "")
	mu.Lock()
	closed, expanded = true, true
	mu.Unlock()
	if ctx.Err() != nil {
		return hg.Page[hg.Series]{}, ctx.Err()
	}
	if err != nil || len(pinned) == 0 || len(page.Items) == 0 {
		return page, err
	}
	page.Items = mergeHongguoRows(pinned, page.Items)
	// A tab may omit a non-video cell. Preserve what was visible without
	// resurrecting an item dropped by a new session after an SDK retry.
	if len(visible) > 0 {
		page.Items = orderHongguoRows(visible, page.Items)
	}
	return page, nil
}

// Keep the displayed prefix and take metadata from the official response.
func mergeHongguoRows(pinned, rows []hg.Series) []hg.Series {
	index := make(map[string]int, len(pinned))
	for i, row := range pinned {
		index[row.ID] = i
	}
	for _, row := range rows {
		if i, ok := index[row.ID]; ok {
			pinned[i] = row
			continue
		}
		index[row.ID] = len(pinned)
		pinned = append(pinned, row)
	}
	return pinned
}

// Only reorder rows that survived in the completed response.
func orderHongguoRows(visible, rows []hg.Series) []hg.Series {
	byID := make(map[string]hg.Series, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	out := make([]hg.Series, 0, len(rows))
	for _, group := range [][]hg.Series{visible, rows} {
		for _, v := range group {
			if row, ok := byID[v.ID]; ok {
				out = append(out, row)
				delete(byID, v.ID)
			}
		}
	}
	return out
}
