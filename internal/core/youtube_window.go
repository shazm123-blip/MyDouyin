package core

import (
	"context"
	"strings"
	"time"

	"douyin/internal/assetcache"
	"douyin/internal/yt"
)

// Only a foreground visit may open a private list. Keep digests of the
// continuations issued to that account in memory, one per page or shelf.
// Never fetch the history shelf automatically, even after a visit.
type ytWindowCursor struct {
	digest string
	until  time.Time
}

func (m *ytMode) windowScope(channel string) string {
	if strings.HasPrefix(channel, "author:") && !m.svc.HasSession() {
		return "guest-author"
	}
	return previewScope(m, channel)
}

func (m *ytMode) windowPage(ctx context.Context, q FeedQuery, load func() (FeedPage, error)) (FeedPage, error) {
	scope := m.windowScope(q.Channel)
	key := feedIdentity(ModeYouTube, q, scope)
	shelf := ""
	if q.Channel == "library" && q.Cursor != "" {
		bid, cont, ok := strings.Cut(q.Cursor, "|")
		if !ok || cont == "" || (bid != yt.BrowseWatchLater && bid != yt.BrowseLiked && bid != yt.BrowseHistory) {
			return FeedPage{}, errBadRequest("无效的媒体库分页")
		}
		shelf = bid
	}
	if assetcache.IsSpeculative(ctx) {
		if scope == "" || q.Cursor == "" || shelf == yt.BrowseHistory {
			return FeedPage{}, nil
		}
		m.mu.Lock()
		c := m.windows[key+shelf]
		m.mu.Unlock()
		if c.digest != catalogKey(q.Cursor) || time.Now().After(c.until) {
			return FeedPage{}, errBadRequest("请重新打开 YouTube 页面")
		}
	}
	page, err := load()
	if err != nil {
		return FeedPage{}, err
	}
	if ctx.Err() != nil || scope != m.windowScope(q.Channel) {
		return FeedPage{}, context.Canceled
	}
	if scope == "" {
		return page, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.windows == nil {
		m.windows = make(map[string]ytWindowCursor)
	}
	note := func(id, cursor string, more bool) {
		delete(m.windows, key+id)
		if !more || cursor == "" || cursor == q.Cursor || id == yt.BrowseHistory {
			return
		}
		if len(m.windows) >= 64 {
			var oldest string
			for k, v := range m.windows {
				if oldest == "" || v.until.Before(m.windows[oldest].until) {
					oldest = k
				}
			}
			delete(m.windows, oldest)
		}
		m.windows[key+id] = ytWindowCursor{catalogKey(cursor), time.Now().Add(24 * time.Hour)}
	}
	if q.Channel == "library" && q.Cursor == "" {
		delete(m.windows, key+yt.BrowseWatchLater)
		delete(m.windows, key+yt.BrowseLiked)
		for _, sh := range page.Shelves {
			note(sh.ID, sh.Cursor, sh.HasMore)
		}
	} else {
		note(shelf, page.NextCursor, page.HasMore)
	}
	return page, nil
}
