package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"douyin/internal/assetcache"
	"douyin/internal/hg"
	"douyin/internal/hub"
	"douyin/internal/media"
	"douyin/internal/netproxy"
	"douyin/internal/privacy"
)

const version = "tvcore-1"

const maxBody = 4 << 20

type endpoint func(*http.Request) (any, error)

// usingModes keeps the adapters a request uses alive until it finishes.
// The body is read first, so a slow upload does not hold up an import.
func (c *Core) usingModes(fn endpoint) endpoint {
	return func(r *http.Request) (any, error) {
		if r.Body != nil && r.Body != http.NoBody && ((r.Method != http.MethodGet && r.Method != http.MethodHead) || r.ContentLength != 0) {
			body, err := io.ReadAll(io.LimitReader(r.Body, maxBody))
			if err != nil {
				return nil, errBadRequest("请求没有传完：" + err.Error())
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		c.profileMu.RLock()
		defer c.profileMu.RUnlock()
		return fn(r)
	}
}

// routes is the API of contract §6.
func (c *Core) routes() http.Handler {
	mux := http.NewServeMux()
	h := func(pattern string, fn endpoint) {
		mux.HandleFunc(pattern, c.handle(fn))
	}
	mode := func(pattern string, fn endpoint) { h(pattern, c.usingModes(fn)) }
	h("GET /api/v1/health", c.health)
	h("POST /api/v1/diagnostics/snapshot", c.putDiagnosticsSnapshot)
	h("GET /api/v1/update", c.checkUpdate)
	h("GET /api/v1/update/download", c.downloadStatus)
	h("POST /api/v1/update/download", c.startDownload)
	h("DELETE /api/v1/update/download", c.cancelDownload)
	mode("GET /api/v1/modes", c.listModes)
	mode("GET /api/v1/catalog/warmup", c.catalogWarmup)
	mux.HandleFunc("GET /api/v1/modes/{mode}/icon", c.modeIcon)
	mode("POST /api/v1/modes/{mode}/ai_search", c.modeAISearch)
	mode("GET /api/v1/plugins", c.listPlugins)
	h("POST /api/v1/plugins", c.installPlugin)
	h("GET /api/v1/plugins/market", c.listPluginMarket)
	h("POST /api/v1/plugins/market/{id}/install", c.installMarketPlugin)
	h("DELETE /api/v1/plugins/{id}", c.removePlugin)
	mode("POST /api/v1/plugins/{id}/verify", c.verifyPlugin)
	mux.HandleFunc("GET /api/v1/image", c.image)
	mode("GET /api/v1/modes/{mode}/channels", c.channels)
	mode("GET /api/v1/modes/{mode}/feed", c.feed)
	mode("GET /api/v1/modes/{mode}/detail", c.detail)
	mode("GET /api/v1/modes/{mode}/comments", c.comments)
	mode("POST /api/v1/modes/{mode}/comments", c.postComment)
	mode("POST /api/v1/modes/{mode}/comments/like", c.likeComment)
	mode("GET /api/v1/modes/{mode}/emotes", c.emotes)
	mode("GET /api/v1/search", c.search)
	mode("GET /api/v1/search/suggest", c.suggest)
	h("DELETE /api/v1/search/recent", c.forgetSearch)
	mode("POST /api/v1/play", c.play)
	h("DELETE /api/v1/play/{id}", c.closePlay)
	h("POST /api/v1/play/progress", c.progress)
	mode("POST /api/v1/play/interact", c.interact)
	mode("GET /api/v1/danmaku", c.danmaku)
	mode("GET /api/v1/seek-preview", c.seekPreview)
	mux.HandleFunc("GET /api/v1/subtitle", c.subtitle)
	mux.HandleFunc("GET /api/v1/danmaku/ws", c.liveDanmaku)
	h("GET /api/v1/downloads", c.listDownloads)
	h("POST /api/v1/downloads", c.addDownload)
	h("POST /api/v1/downloads/{jobId}/cancel", c.cancelDownloadJob)
	h("POST /api/v1/downloads/{jobId}/retry", c.retryDownload)
	h("DELETE /api/v1/downloads/{jobId}", c.deleteDownload)
	mux.HandleFunc("GET /api/v1/downloads/{jobId}/file", c.downloadFile)
	mux.HandleFunc("GET /api/v1/downloads/{jobId}/hls/{path...}", c.downloadHLS)
	mode("GET /api/v1/hub/history", c.history)
	mode("DELETE /api/v1/hub/history", c.deleteHistory)
	mode("GET /api/v1/tvbox/sources", c.tvSources)
	mode("POST /api/v1/tvbox/sources", c.tvAddSource)
	mode("DELETE /api/v1/tvbox/sources/{id}", c.tvRemoveSource)
	mode("POST /api/v1/tvbox/sources/{id}/activate", c.tvActivate)
	mode("GET /api/v1/tvbox/disk/list", c.tvDiskList)
	mode("GET /api/v1/tvbox/live/groups", c.tvLiveGroups)
	mode("POST /api/v1/fanqie/category/warm", c.warmBookCategory)
	mode("GET /api/v1/fanqie/chapter", c.fqChapter)
	mode("GET /api/v1/fanqie/bookmarks", c.fqBookmarks)
	mode("POST /api/v1/fanqie/bookmarks", c.fqBookmarks)
	mode("DELETE /api/v1/fanqie/bookmarks", c.fqBookmarks)
	mode("GET /api/v1/modes/{mode}/chapter", c.modeChapter)
	mode("POST /api/v1/modes/{mode}/progress", c.modeProgress)
	mode("POST /api/v1/fanqie/progress", c.fqProgress)
	mode("GET /api/v1/fanqie/audio/tones", c.fqAudioTones)
	mode("GET /api/v1/fanqie/audio/play", c.fqAudioPlay)
	mode("POST /api/v1/fanqie/audio/stream", c.fqAudioStream)
	mode("DELETE /api/v1/hongguo/reservations", c.hgDeleteReservation)
	mode("POST /api/v1/hongguo/sync", c.hgSync)
	mode("GET /api/v1/auth/status", c.authStatus)
	mode("POST /api/v1/auth/{mode}/qr/start", c.qrStart)
	mode("GET /api/v1/auth/{mode}/qr/poll", c.qrPoll)
	mode("POST /api/v1/auth/{mode}/sms/send", c.smsSend)
	mode("POST /api/v1/auth/{mode}/sms/verify", c.smsVerify)
	mode("POST /api/v1/auth/{mode}/import", c.authImport)
	mode("POST /api/v1/auth/{mode}/logout", c.logout)
	mode("POST /api/v1/auth/{mode}/verified", c.verified)
	mode("GET /api/v1/auth/{mode}/accounts", c.accounts)
	mode("POST /api/v1/auth/{mode}/accounts/{id}/switch", c.switchAccount)
	mode("DELETE /api/v1/auth/{mode}/accounts/{id}", c.removeAccount)
	h("GET /api/v1/cache/usage", c.cacheUsage)
	mode("DELETE /api/v1/cache", c.clearCache)
	h("GET /api/v1/settings", c.getSettings)
	mode("PUT /api/v1/settings", c.putSettings)
	h("POST /api/v1/native/proxy", c.nativeProxy)
	h("GET /api/v1/companion/discover", c.compDiscover)
	h("POST /api/v1/companion/pair", c.compPair)
	h("DELETE /api/v1/companion/pair", c.compUnpair)
	h("GET /api/v1/companion/status", c.compStatus)
	h("POST /api/v1/companion/sync", c.compSync)
	h("POST /api/v1/companion/activate", c.compActivate)
	h("DELETE /api/v1/companion/saved/{id}", c.compRemoveSaved)
	h("GET /api/v1/webdav", c.getWebDAV)
	h("PUT /api/v1/webdav", c.putWebDAV)
	h("POST /api/v1/webdav/test", c.webdavTest)
	h("POST /api/v1/webdav/upload", c.webdavUpload)
	h("POST /api/v1/webdav/restore", c.webdavRestore)
	mux.HandleFunc("GET /api/v1/events", c.ws(c.env.events.serve))
	mux.HandleFunc("GET /api/v1/native/bridge", c.ws(c.env.bridge.serve))
	return c.auth(mux)
}

func (c *Core) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !c.authorized(r) {
			writeError(w, &Error{Status: http.StatusUnauthorized, Code: "unauthorized", Message: "token 无效", Action: ActionNone})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// handle adapts a handler that returns a value or an error.
func (c *Core) handle(fn endpoint) http.HandlerFunc {
	timing := os.Getenv("MYDOUYIN_PAGE_TIMING") == "1"
	return func(w http.ResponseWriter, r *http.Request) {
		status := http.StatusOK
		if timing {
			started := time.Now()
			defer func() {
				// Only registered templates and known mode names. Never log raw paths,
				// filter values, search terms, account IDs or playback URLs.
				q := r.URL.Query()
				mode := Mode(r.PathValue("mode"))
				if mode == "" {
					mode = Mode(q.Get("mode"))
				}
				if !slices.Contains(AppleProfileModes, mode) && !slices.Contains(TVProfileModes, mode) {
					mode = "-"
				}
				log.Printf("core timing route=%q mode=%s filter=%t cursor=%t preview=%t status=%d elapsed_ms=%.2f", r.Pattern, mode, q.Get("filter") != "", q.Get("cursor") != "", q.Get("preview") == "read", status, time.Since(started).Seconds()*1000)
			}()
		}
		v, err := fn(r)
		if err != nil {
			e := asError(err)
			status = e.Status
			// A refused write or login is what a report needs (#864); polling GETs would bury it.
			// Route templates omit session/account IDs. Upstream errors may contain signed URLs.
			if r.Method != http.MethodGet {
				route := r.Pattern
				if route == "" {
					route = r.Method + " " + r.URL.Path
				}
				log.Printf("core: %s -> %d %s: %s", route, e.Status, e.Code, privacy.Redact(e.Message))
			}
			writeError(w, e)
			return
		}
		if stream, ok := v.(http.HandlerFunc); ok {
			stream(w, r)
			return
		}
		// Cancellation can arrive after play commits, while the response is
		// being encoded. If the bridge drops it, nobody receives the session ID.
		// Test the type without copying a full PlaySession into every handler.
		if _, ok := v.(PlaySession); ok {
			if dst, ok := w.(interface{ OnDiscard(func()) }); ok {
				id := v.(PlaySession).SessionID
				dst.OnDiscard(func() { c.closeSession(id) })
			}
		}
		writeJSON(w, http.StatusOK, v)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, e *Error) {
	writeJSON(w, e.Status, map[string]*Error{"error": e})
}

func (c *Core) ws(serve func(context.Context, *websocket.Conn)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		if c.stopCtx != nil {
			stop := context.AfterFunc(c.stopCtx, cancel)
			defer stop()
		}
		serve(ctx, conn)
	}
}

func decodeBody(r *http.Request, v any) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBody)).Decode(v); err != nil {
		return errBadRequest("请求格式不对：" + err.Error())
	}
	return nil
}

func (c *Core) pathMode(r *http.Request) (Mode, adapter, error) {
	m, ok := c.parseMode(r.PathValue("mode"))
	if !ok {
		return "", nil, errNotFound("未知模式：" + r.PathValue("mode"))
	}
	a, err := c.modeLocked(m)
	return m, a, err
}

func (c *Core) health(*http.Request) (any, error) {
	return map[string]any{
		"ok": true, "version": version, "remoteWebUrl": c.remoteWebURL(),
		"companionOnline": c.env.companion() != nil,
	}, nil
}

// modeInfo is m's card; its client tells whether it is signed in, so a mode
// neither built nor with a saved login answers from its static card only.
func (c *Core) modeInfo(ctx context.Context, m Mode) ModeInfo {
	info := c.modeMetaOf(m)
	a := c.signInMode(m)
	if a == nil {
		info.Ready = true
		if pm, ok := c.pluginManifest(m); ok {
			info.NeedsProxy = pm.Network.ProxyPolicy == "proxy"
		} else {
			info.NeedsProxy = m == ModeYouTube || m == ModeTikTok
		}
		return info
	}
	live := a.Info(ctx)
	info.Ready, info.SignedIn, info.NeedsLogin, info.NeedsProxy = live.Ready, live.SignedIn, live.NeedsLogin, live.NeedsProxy
	return info
}

func (c *Core) listModes(r *http.Request) (any, error) {
	all := c.allModes()
	out := make([]ModeInfo, len(all))
	var wg sync.WaitGroup
	ctx := r.Context()
	for i, m := range all {
		wg.Add(1)
		go func(idx int, mode Mode) {
			defer wg.Done()
			out[idx] = c.modeInfo(ctx, mode)
		}(i, m)
	}
	wg.Wait()
	return map[string]any{"modes": out}, nil
}

func (c *Core) channels(r *http.Request) (any, error) {
	m, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	chs, err := sessionRead(r.Context(), c.env, m, a, "channels", "", 5*time.Minute, r.URL.Query().Get("cache") == "refresh",
		func() ([]ChannelTab, error) { return a.Channels(r.Context()) }, func(tabs []ChannelTab) bool { return len(tabs) > 0 })
	if err != nil {
		return nil, err
	}
	if m == ModeDouyin {
		// Every tab, hidden ones too, for 设置 to offer (#753).
		return map[string]any{"channels": chs, "all": dyChannels}, nil
	}
	return map[string]any{"channels": chs}, nil
}

func (c *Core) feed(r *http.Request) (any, error) {
	m, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	filter, _ := url.ParseQuery(q.Get("filter"))
	query := FeedQuery{Channel: q.Get("channel"), Cursor: q.Get("cursor"), Filter: filter}
	ctx := r.Context()
	if q.Get("prefetch") == "1" {
		if c.env.settings != nil && slices.Contains(c.env.settings.Get().HiddenModes, m) {
			return FeedPage{}, nil
		}
		ctx = assetcache.Speculative(ctx)
		if q.Get("preview") != "read" {
			release, err := c.env.warmSlot(ctx, m)
			if err != nil {
				return nil, err
			}
			defer release()
		}
	}
	if id := q.Get("batch"); len(id) > 0 && len(id) <= 64 && m == ModeHongguo && query.Cursor == "" && len(filter) == 0 && hgDiscoverChannel[query.Channel] != "" {
		if h, ok := a.(*hongguoMode); ok && q.Get("preview") == "save" {
			scope := previewScope(a, query.Channel)
			cold := q.Get("cache") != "refresh" && q.Get("cache") != "resume"
			ctx = context.WithValue(ctx, hgFirstKey{}, hgFirstRequest{
				supplement:  cold && q.Get("prefetch") != "1",
				preloadHome: cold && q.Get("prefetch") == "1",
				show: func(items []hg.Series, source string) bool {
					if scope == "" || scope != previewScope(a, query.Channel) || r.Context().Err() != nil {
						return false
					}
					c.env.events.Emit(EvHongguoPreview, map[string]any{"requestId": id, "channel": query.Channel, "items": h.cards(items), "stage": source})
					return true
				},
			})
		}
	}
	if id := q.Get("batch"); id != "" && len(id) <= 64 && m == ModeTVBox && query.Channel == "discover" && query.Cursor == "" && len(filter) == 0 && q.Get("preview") == "save" {
		ctx = context.WithValue(ctx, tvboxPreviewKey{}, func(sh Shelf) {
			if r.Context().Err() == nil {
				c.env.events.Emit(EvTVBoxPreview, map[string]any{"requestId": id, "shelf": sh})
			}
		})
	}
	if s := c.env.catalog; s != nil && m == ModeFanqie && query.Channel == "category" && q.Get("prefetch") != "1" && filter.Get("category") != "" {
		s.mu.Lock()
		s.categoryActiveUntil = s.now().Add(2 * time.Second)
		s.mu.Unlock()
	}
	start := time.Now()
	var origin catalogOrigin
	page, err := c.env.loadFeed(ctx, m, a, query, q.Get("preview"), q.Get("cache"), &origin)
	if err == nil && q.Get("preview") != "public" && q.Get("prefetch") != "1" && query.Cursor == "" && page.PositionKey != "" && len(page.Items)+len(page.Shelves)+len(page.Filters) > 0 {
		if s := c.env.catalog; s != nil && q.Get("cache") != "refresh" {
			s.recordResponse(origin)
			c.env.cacheAccess(true, time.Since(start), origin == catalogMemory || origin == catalogFreshDisk)
		}
		if m == ModeFanqie && q.Get("preview") != "read" && q.Get("cache") == "prefer" {
			c.env.catalog.noteCategory(ctx, a, query, page)
		}
	}
	return page, err
}

func (c *Core) detail(r *http.Request) (any, error) {
	m, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	dq := DetailQuery{ID: q.Get("id"), SiteKey: q.Get("siteKey")}
	if dq.ID == "" {
		return nil, errBadRequest("缺少 id")
	}
	if h, ok := a.(*hongguoMode); ok && q.Get("prefetch") == "1" {
		// Warm only catalog data, never cloud progress or playback. Discard
		// delayed work from a different user or a different feed.
		ch := q.Get("channel")
		scope := previewScope(h, ch)
		if scope == "" || hgDiscoverChannel[ch] == "" || q.Get("positionKey") != feedIdentity(m, FeedQuery{Channel: ch}, scope) {
			return nil, errBadRequest("推荐列表已变更")
		}
		release, err := c.env.warmSlot(r.Context(), m)
		if err != nil {
			return nil, err
		}
		defer release()
		ctx, cancel := context.WithTimeout(assetcache.Speculative(r.Context()), 6*time.Second)
		defer cancel()
		content, err := h.detailContent(ctx, dq.ID)
		if err != nil {
			return nil, err
		}
		if content.Series.ID != dq.ID || len(content.Episodes) == 0 || previewScope(h, ch) != scope {
			return map[string]bool{"ok": false}, nil
		}
		_, err = h.catalogRelated(ctx, content.Series)
		return map[string]bool{"ok": err == nil}, err
	}
	if x := q.Get("extra"); x != "" {
		if err := json.Unmarshal([]byte(x), &dq.Extra); err != nil {
			return nil, errBadRequest("extra 不是 JSON 对象")
		}
	}
	d, err := c.env.cachedDetail(r.Context(), m, a, dq, q.Get("cache"))
	if err != nil {
		return nil, err
	}
	if overlay, ok := a.(detailResumeOverlay); ok {
		overlay.applyDetailResume(&d)
	}
	c.fillResume(m, &d)
	return d, nil
}

// ReadChapter is one chapter as paragraphs, where it sits in the book, and
// (for the chapter the book was left on) the paragraph to resume at.
type ReadChapter struct {
	BookID     string   `json:"bookId"`
	BookTitle  string   `json:"bookTitle"`
	ItemID     string   `json:"itemId"`
	Title      string   `json:"title"`
	Index      int      `json:"index"`
	Total      int      `json:"total"`
	PrevID     string   `json:"prevId"`
	NextID     string   `json:"nextId"`
	Paragraphs []string `json:"paragraphs"`
	Paragraph  int      `json:"paragraph"`
	// Locked chapters carry no text; Notice says why. Notice also warns when
	// the site's private-use font left glyphs undecoded.
	Locked bool   `json:"locked"`
	Notice string `json:"notice"`
}

// ReadProgress persists reading position for a book chapter.
type ReadProgress struct {
	BookID    string `json:"bookId"`
	ItemID    string `json:"itemId"`
	Paragraph int    `json:"paragraph"`
	Offset    int    `json:"offset,omitempty"`
}

// chapterServer is implemented by adapters serving long-form text chapters
// (fanqie built-in and reader-capable plugins).
type chapterServer interface {
	Chapter(ctx context.Context, bookID, itemID string) (ReadChapter, error)
	SaveProgress(ctx context.Context, p ReadProgress) error
}

// modeChapter serves GET /api/v1/modes/{mode}/chapter for any text mode.
func (c *Core) modeChapter(r *http.Request) (any, error) {
	_, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	cs, ok := a.(chapterServer)
	if !ok {
		return nil, ErrUnsupported("该模式不支持章节阅读")
	}
	q := r.URL.Query()
	return cs.Chapter(r.Context(), q.Get("book"), q.Get("item"))
}

// modeProgress serves POST /api/v1/modes/{mode}/progress for text modes.
func (c *Core) modeProgress(r *http.Request) (any, error) {
	_, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	cs, ok := a.(chapterServer)
	if !ok {
		return nil, ErrUnsupported("该模式不支持章节阅读")
	}
	var p ReadProgress
	if err := decodeBody(r, &p); err != nil {
		return nil, err
	}
	if err := cs.SaveProgress(r.Context(), p); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, nil
}

// resumeSec is where a video stopped at pos of dur seconds goes on from when opened again:
// from the start when it barely began (5s) or is played through (its last 5%, at least 5s).
func resumeSec(pos, dur int) int {
	if pos <= 5 || (dur > 0 && dur-pos <= max(5, dur/20)) {
		return 0
	}
	return pos
}

// fillResume puts the hub's record of the item into a detail the site
// gave no resume point for, unless that record starts over (resumeSec).
func (c *Core) fillResume(m Mode, d *Detail) {
	if d.ResumePositionSec > 0 || d.Card.ID == "" || (m == ModeHongguo && d.Card.Episode > 0) {
		return
	}
	it, ok := c.env.hub.Get(hubSource(m), d.Card.ID)
	if !ok {
		return
	}
	pos := resumeSec(int(it.Progress.Seconds()), int(it.Duration.Seconds()))
	if pos == 0 {
		return
	}
	d.ResumePositionSec = pos
	for _, rt := range d.Routes {
		for _, ep := range rt.Episodes {
			if (it.Ref != 0 && ep.Ref == it.Ref) || (it.Ref == 0 && it.Episode > 0 && ep.Index == it.Episode-1) {
				d.ResumeRouteID, d.ResumeEpisodeIndex = rt.ID, ep.Index
			}
		}
	}
}

func (c *Core) comments(r *http.Request) (any, error) {
	m, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	if q.Get("id") == "" {
		return nil, errBadRequest("缺少 id")
	}
	if q.Get("prefetch") == "1" && m == ModeYouTube {
		if q.Get("cursor") == "" || q.Get("replyId") != "" {
			return nil, errBadRequest("仅支持续页")
		}
		ctx := assetcache.Speculative(r.Context())
		release, err := c.env.warmSlot(ctx, m)
		if err != nil {
			return nil, err
		}
		defer release()
		r = r.WithContext(ctx)
	}
	fetch := func() (CommentPage, error) {
		if replyID := strings.TrimSpace(q.Get("replyId")); replyID != "" {
			if replier, ok := a.(commentReplier); ok {
				return replier.CommentReplies(r.Context(), q.Get("id"), replyID, q.Get("cursor"))
			}
			return CommentPage{}, ErrUnsupported("当前模式不支持展开二级回复")
		}
		if f, ok := a.(interface {
			reviews(context.Context, string, string, string, string, int) (CommentPage, error)
		}); ok {
			return f.reviews(r.Context(), q.Get("id"), q.Get("item"), q.Get("paragraph"), q.Get("cursor"), adaptAtoi(q.Get("sort")))
		}
		return a.Comments(r.Context(), q.Get("id"), q.Get("cursor"))
	}
	id := catalogKey(q.Get("id"), strings.TrimSpace(q.Get("replyId")), q.Get("item"), q.Get("paragraph"), q.Get("sort"))
	ctx := r.Context()
	if q.Get("cache") == "refresh" {
		ctx = context.WithValue(ctx, forceCatalogKey{}, true)
	}
	return sessionPage(ctx, c.env, m, a, "comments:"+string(m), id, q.Get("cursor"), 2*time.Minute, fetch, func(p CommentPage) bool { return len(p.Items) > 0 })
}

func (c *Core) postComment(r *http.Request) (any, error) {
	m, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	var req CommentPostRequest
	if err := decodeBody(r, &req); err != nil {
		return nil, err
	}
	req.ID, req.Text = strings.TrimSpace(req.ID), strings.TrimSpace(req.Text)
	if req.ID == "" {
		return nil, errBadRequest("缺少 id")
	}
	if req.Text == "" {
		return nil, errBadRequest("评论内容不能为空")
	}
	posted, err := a.PostComment(r.Context(), req)
	if err == nil {
		c.env.catalog.invalidatePrefix("comments:" + string(m) + ":")
	}
	return posted, err
}

func (c *Core) likeComment(r *http.Request) (any, error) {
	m, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	liker, ok := a.(commentLiker)
	if !ok {
		return nil, ErrUnsupported("当前模式不支持给评论点赞")
	}
	var req CommentLikeRequest
	if err := decodeBody(r, &req); err != nil {
		return nil, err
	}
	req.ID, req.CommentID = strings.TrimSpace(req.ID), strings.TrimSpace(req.CommentID)
	if req.ID == "" || req.CommentID == "" {
		return nil, errBadRequest("缺少 id 或 commentId")
	}
	if err := liker.LikeComment(r.Context(), req); err != nil {
		return nil, err
	}
	c.env.catalog.invalidatePrefix("comments:" + string(m) + ":")
	return map[string]bool{"liked": req.Like}, nil
}

func (c *Core) emotes(r *http.Request) (any, error) {
	_, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	p, ok := a.(emoteProvider)
	if !ok {
		return nil, ErrUnsupported("当前模式没有表情面板")
	}
	pkgs, err := p.Emotes(r.Context())
	if err != nil {
		return nil, err
	}
	return map[string]any{"packages": pkgs}, nil
}

const searchTimeout = 12 * time.Second

func (c *Core) search(r *http.Request) (any, error) {
	q := r.URL.Query()
	text := strings.TrimSpace(q.Get("q"))
	if text == "" {
		return nil, errBadRequest("缺少搜索词")
	}
	mode := q.Get("mode")
	targets := c.allModes()
	singleMode := false
	if mode != "" && mode != "all" {
		m, ok := c.parseMode(mode)
		if !ok {
			return nil, errNotFound("未知模式：" + mode)
		}
		targets = []Mode{m}
		singleMode = true
	}
	cursor := q.Get("cursor")
	if q.Get("prefetch") == "1" {
		if !singleMode || targets[0] != ModeYouTube || cursor == "" {
			return nil, errBadRequest("仅支持 YouTube 搜索续页")
		}
		ctx := assetcache.Speculative(r.Context())
		release, err := c.env.warmSlot(ctx, ModeYouTube)
		if err != nil {
			return nil, err
		}
		defer release()
		r = r.WithContext(ctx)
	}
	// A native global search can render one provider at a time. Match the
	// aggregate endpoint's single section per provider and record only once.
	part := q.Get("aggregate")
	partial := singleMode && (part == "first" || part == "part")
	if partial && part == "first" && cursor == "" {
		c.env.hub.RecordSearch(text, c.searchSource("all"))
	} else if !partial && cursor == "" {
		c.env.hub.RecordSearch(text, c.searchSource(mode))
	}
	if singleMode && targets[0] == ModeTVBox && cursor == "" && q.Get("stream") == "1" {
		if adapter, err := c.modeLocked(targets[0]); err == nil {
			if progressive, ok := adapter.(progressiveSearcher); ok {
				return streamSearch(progressive, targets[0], c.modeMetaOf(targets[0]).Label, text), nil
			}
		}
	}
	if q.Get("cache") == "refresh" {
		r = r.WithContext(context.WithValue(r.Context(), forceCatalogKey{}, true))
	}
	ctx, cancel := context.WithTimeout(r.Context(), searchTimeout)
	defer cancel()
	if partial {
		return map[string]any{"sections": []SearchSection{c.searchMode(ctx, targets[0], text, cursor)}}, nil
	}
	if singleMode {
		return map[string]any{"sections": c.searchModeMulti(ctx, targets[0], text, cursor)}, nil
	}
	out := make([]SearchSection, len(targets))
	var wg sync.WaitGroup
	for i, m := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = c.searchMode(ctx, m, text, cursor)
		}()
	}
	wg.Wait()
	return map[string]any{"sections": out}, nil
}

// searchSource is the hub's source for a search's mode; "all" keeps no
// mode, which the hub files under its first.
func (c *Core) searchSource(mode string) hub.Source {
	if m, ok := c.parseMode(mode); ok {
		return hubSource(m)
	}
	return ""
}

func (c *Core) searchModeMulti(ctx context.Context, m Mode, q, cursor string) []SearchSection {
	label := c.modeMetaOf(m).Label
	a, err := c.modeLocked(m)
	if err != nil {
		return []SearchSection{{Source: m, Label: label, Items: []MediaCard{}, Error: err.Error()}}
	}
	ms, ok := a.(multiSearcher)
	if !ok {
		return []SearchSection{c.searchMode(ctx, m, q, cursor)}
	}
	type answer struct {
		sections []SearchSection
		err      error
	}
	got := make(chan answer, 1)
	go func() {
		fetch := func() ([]SearchSection, error) { return ms.SearchMulti(ctx, q, cursor) }
		secs, err := sessionPage(ctx, c.env, m, a, "multi-search", q, cursor, 10*time.Minute, fetch, func(ss []SearchSection) bool {
			count := 0
			for _, s := range ss {
				if s.Error != "" {
					return false
				}
				count += len(s.Items)
			}
			return count > 0
		})
		got <- answer{secs, err}
	}()
	select {
	case ans := <-got:
		if ans.err != nil {
			return []SearchSection{{Source: m, Label: label, Items: []MediaCard{}, Error: ans.err.Error(), ErrorCode: asError(ans.err).Code}}
		}
		if len(ans.sections) == 0 {
			return []SearchSection{{Source: m, Label: label, Items: []MediaCard{}}}
		}
		for i := range ans.sections {
			ans.sections[i].Source = m
			if ans.sections[i].Label == "" {
				ans.sections[i].Label = label
			}
			if ans.sections[i].Items == nil {
				ans.sections[i].Items = []MediaCard{}
			}
		}
		return ans.sections
	case <-ctx.Done(): // Douyin's searches take no context
		return []SearchSection{{Source: m, Label: label, Items: []MediaCard{}, Error: hub.ErrTimeout}}
	}
}

func (c *Core) searchMode(ctx context.Context, m Mode, q, cursor string) SearchSection {
	sec := SearchSection{Source: m, Label: c.modeMetaOf(m).Label}
	a, err := c.modeLocked(m)
	if err != nil {
		sec.Error = err.Error()
		return sec
	}
	type answer struct {
		s   SearchSection
		err error
	}
	got := make(chan answer, 1)
	go func() {
		fetch := func() (SearchSection, error) { return a.Search(ctx, q, cursor) }
		s, err := sessionPage(ctx, c.env, m, a, "search", q, cursor, 10*time.Minute, fetch, func(s SearchSection) bool {
			return s.Error == "" && len(s.Items) > 0
		})
		got <- answer{s, err}
	}()
	select {
	case ans := <-got:
		if ans.err != nil {
			sec.Error = ans.err.Error()
			sec.ErrorCode = asError(ans.err).Code
			return sec
		}
		sec.Items, sec.NextCursor = ans.s.Items, ans.s.NextCursor
		sec.LocalType3, sec.SkippedType3 = ans.s.LocalType3, ans.s.SkippedType3
	case <-ctx.Done(): // Douyin's and TikTok's searches take no context
		sec.Error = hub.ErrTimeout
	}
	if sec.Items == nil {
		sec.Items = []MediaCard{}
	}
	return sec
}

func (c *Core) suggest(r *http.Request) (any, error) {
	q := r.URL.Query()
	text := strings.TrimSpace(q.Get("q"))
	m, ok := c.parseMode(q.Get("mode"))
	if !ok {
		m = c.env.settings.Get().DefaultMode
	}
	out := map[string][]string{"suggestions": {}, "hot": {}, "recent": {}}
	for _, s := range c.env.hub.Searches(20) {
		out["recent"] = append(out["recent"], s.Text)
	}
	a, err := c.modeLocked(m)
	if err != nil {
		return out, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if text != "" {
		if s, err := sessionRead(ctx, c.env, m, a, "suggest", text, time.Minute, false, func() ([]string, error) { return a.Suggest(ctx, text) }, func(s []string) bool { return len(s) > 0 }); err == nil && s != nil {
			out["suggestions"] = s
		}
	} else if h, err := sessionRead(ctx, c.env, m, a, "hot", "", 5*time.Minute, false, func() ([]string, error) { return a.Hot(ctx) }, func(s []string) bool { return len(s) > 0 }); err == nil && h != nil {
		out["hot"] = h
	}
	return out, nil
}

func (c *Core) forgetSearch(r *http.Request) (any, error) {
	c.env.hub.ForgetSearch(r.URL.Query().Get("q"))
	for _, prefix := range []string{"search:", "multi-search:", "suggest:"} {
		c.env.catalog.invalidatePrefix(prefix)
	}
	return map[string]bool{"ok": true}, nil
}

func (c *Core) play(r *http.Request) (any, error) {
	ctx := r.Context()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var req PlayRequest
	if err := decodeBody(r, &req); err != nil {
		return nil, err
	}
	a, err := c.modeLocked(req.Source)
	if err != nil {
		return nil, err
	}
	account := c.diskCacheAccount(a)
	scope := newScope(c.env)
	s, err := a.Play(ctx, scope, req)
	if err != nil {
		scope.release()
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		scope.release()
		return nil, err
	}
	// Over the cap, ask again for the finest quality within it, before a byte
	// of the stream is read (#875). Should that fail, the first answer plays.
	if q := cappedQuality(s.Qualities, req.MaxHeight); q != "" && req.Quality == "" && !s.IsLive {
		capped := req
		capped.Quality = q
		next := newScope(c.env)
		if cs, err := a.Play(ctx, next, capped); err == nil {
			scope.release()
			scope, s = next, cs
		} else {
			next.release()
		}
		// A failed quality change may fall back to the original stream, but
		// cancellation ends both attempts.
		if err := ctx.Err(); err != nil {
			scope.release()
			return nil, err
		}
	}
	if s.IsLive {
		scope.markLive()
	}
	s.SessionID, s.Source = scope.id, req.Source
	if s.ID == "" {
		s.ID = req.ID
	}
	c.fillPlaybackResume(&s)
	if s.Headers == nil {
		s.Headers = map[string]string{}
	}
	if account != "" && account != c.diskCacheAccount(a) {
		account = ""
	}
	s.setDiskCacheKeys(c.env.profileDir, account, req)
	if err := ctx.Err(); err != nil {
		scope.release()
		return nil, err
	}
	c.addSession(scope, req.KeepLive)
	return s, nil
}

// YouTube has no local resume lookup of its own. Bili may omit the
// server position, especially for signed-out viewers. Other adapters
// resolve their own episode, track or reading history.
func (c *Core) fillPlaybackResume(s *PlaySession) {
	if s.IsLive || s.ResumePositionSec > 0 || (s.Source != ModeYouTube && s.Source != ModeBili) {
		return
	}
	it, ok := c.env.hub.Get(hubSource(s.Source), s.ID)
	if !ok {
		return
	}
	if s.Source == ModeBili {
		if it.Ref != 0 {
			if !slices.ContainsFunc(s.Episodes, func(ep Episode) bool {
				return ep.Index == s.CurrentEpisodeIndex && ep.Ref == it.Ref
			}) {
				return
			}
		} else if max(0, it.Episode-1) != s.CurrentEpisodeIndex {
			return
		}
	}
	if s.DurationSec > 0 && (it.Duration == 0 || time.Duration(s.DurationSec)*time.Second < it.Duration) {
		it.Duration = time.Duration(s.DurationSec) * time.Second
	}
	s.ResumePositionSec = int(it.ResumeAt().Seconds())
}

func (c *Core) closePlay(r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, errBadRequest("缺少 session id")
	}
	c.closeSession(id)
	return map[string]bool{"ok": true}, nil
}

func (c *Core) sessionScope(id string) *PlayScope {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	c.mu.Lock()
	var found *PlayScope
	for _, s := range c.sessions {
		if s.id == id {
			found = s
			break
		}
	}
	c.mu.Unlock()
	if found == nil {
		return nil
	}
	found.mu.Lock()
	released := found.released
	found.mu.Unlock()
	if released {
		return nil
	}
	return found
}

func (c *Core) progress(r *http.Request) (any, error) {
	var p ProgressReport
	if err := decodeBody(r, &p); err != nil {
		return nil, err
	}
	if p.ID == "" {
		p.ID = p.Card.ID
	}
	if p.Source == "" {
		p.Source = p.Card.Source
	}
	if _, ok := c.parseMode(string(p.Source)); !ok || p.ID == "" {
		return nil, errBadRequest("缺少 source 或 id")
	}
	it := hub.Item{
		Source: hubSource(p.Source), ID: p.ID, Episode: p.EpisodeIndex + 1, Ref: p.Ref,
		Title: p.Card.Title, Author: p.Card.Author, UID: p.Card.AuthorID, Cover: c.env.rawCover(p.Card.Cover),
		Live: p.Card.IsLive, Duration: time.Duration(p.DurationSec) * time.Second,
		Progress: time.Duration(p.PositionSec) * time.Second, WatchedAt: time.Now(),
	}
	c.profileMu.RLock()
	var loadedAdapter adapter
	if l := c.lazyModeOf(p.Source); !p.LocalOnly && l != nil {
		loadedAdapter = l.loaded()
	}
	// A companion can record hub history without ever opening a player.
	// Don't fetch a catalog for those sessionless, episode-less entries.
	if !p.LocalOnly && p.Source == ModeHongguo && (p.SessionID != "" || p.EpisodeID != "" || loadedAdapter != nil) {
		h, err := c.hongguo()
		if err == nil {
			err = h.report(r.Context(), p, true)
		}
		if err != nil {
			c.profileMu.RUnlock()
			return nil, err
		}
		it.TotalEpisodes = p.Card.TotalEpisodes
		loadedAdapter = nil // Already recorded locally and queued for upload.
	}
	c.env.hub.Record(it)
	c.env.catalog.invalidatePersonal(p.Source)
	if loadedAdapter != nil {
		// Transfers the caller's profileMu.RLock() to the single bounded
		// progress worker when starting it (so companion/WebDAV profile imports
		// wait for pending local history writes), or releases it immediately if
		// the worker already holds the lock. Core.Stop() cancels c.stopCtx first,
		// so slow network reports abort immediately instead of stalling shutdown.
		c.enqueueProgressReportHoldingRLock(loadedAdapter, p)
	} else {
		c.profileMu.RUnlock()
	}
	c.comp.historyChanged()
	return map[string]bool{"ok": true}, nil
}

const maxPendingProgressReports = 64

// enqueueProgressReportHoldingRLock coalesces upstream progress reports per
// (source, id, episodeId) onto a single bounded background worker tied to
// c.stopCtx. The caller must hold c.profileMu.RLock(), which is either handed
// to the newly launched worker or released immediately if a worker is already
// active and holding its own read lock.
func (c *Core) enqueueProgressReportHoldingRLock(a adapter, p ProgressReport) {
	key := progressReportKey{source: p.Source, id: p.ID, episodeID: p.EpisodeID}
	c.reportMu.Lock()
	if c.reportPending == nil {
		c.reportPending = make(map[progressReportKey]progressReportJob, 4)
	}
	if _, exists := c.reportPending[key]; !exists && len(c.reportPending) >= maxPendingProgressReports {
		for k := range c.reportPending {
			delete(c.reportPending, k)
			break
		}
	}
	c.reportPending[key] = progressReportJob{adapter: a, progress: p}
	if c.reportRunning {
		c.reportMu.Unlock()
		c.profileMu.RUnlock()
		return
	}
	c.reportRunning = true
	c.reportMu.Unlock()

	go c.runProgressReporter()
}

func (c *Core) runProgressReporter() {
	defer c.profileMu.RUnlock()
	for {
		c.reportMu.Lock()
		var (
			job progressReportJob
			ok  bool
		)
		for k, v := range c.reportPending {
			job, ok = v, true
			delete(c.reportPending, k)
			break
		}
		if !ok {
			c.reportRunning = false
			c.reportMu.Unlock()
			return
		}
		c.reportMu.Unlock()

		parent := c.stopCtx
		if parent == nil {
			parent = context.Background()
		}
		if parent.Err() != nil {
			c.reportMu.Lock()
			clear(c.reportPending)
			c.reportRunning = false
			c.reportMu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(parent, 15*time.Second)
		_ = job.adapter.Report(ctx, job.progress)
		cancel()
		if c.env != nil && c.env.catalog != nil {
			c.env.catalog.invalidatePersonal(job.progress.Source)
		}
	}
}

// rawCover undoes ImageURL, so the hub keeps the site's own address.
func rawCover(u string) string {
	if !strings.Contains(u, "/api/v1/image?") {
		return u
	}
	pu, err := url.Parse(u)
	if err != nil {
		return u
	}
	return pu.Query().Get("url")
}

// rawCover recovers the upstream URL for ID-bound public posters that omit ?url=.
func (e *env) rawCover(u string) string {
	if raw := rawCover(u); raw != "" {
		return raw
	}
	if !strings.Contains(u, "/api/v1/image?") || e == nil || e.posterURLs == nil {
		return ""
	}
	pu, err := url.Parse(u)
	if err != nil {
		return ""
	}
	if ck := pu.Query().Get("ck"); ck != "" {
		if raw, ok := e.posterURLs.get(ck); ok {
			return raw
		}
	}
	return ""
}

func (c *Core) interact(r *http.Request) (any, error) {
	var in Interaction
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	a, err := c.modeLocked(in.Source)
	if err != nil {
		return nil, err
	}
	result, err := a.Interact(r.Context(), in)
	if err == nil {
		c.env.catalog.invalidateDetails(in.Source)
	}
	return result, err
}

func (c *Core) danmaku(r *http.Request) (any, error) {
	q := r.URL.Query()
	m, ok := c.parseMode(q.Get("source"))
	if !ok {
		return nil, errBadRequest("缺少 source")
	}
	a, err := c.modeLocked(m)
	if err != nil {
		return nil, err
	}
	ep, _ := strconv.Atoi(q.Get("ep"))
	seg, _ := strconv.Atoi(q.Get("seg"))
	items, err := a.Danmaku(r.Context(), q.Get("id"), ep, seg)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []DanmakuItem{}
	}
	return map[string]any{"items": items}, nil
}

// seekPreview answers a PlaySession's SeekPreviewEndpoint; Count 0 when the
// video has no frames.
func (c *Core) seekPreview(r *http.Request) (any, error) {
	q := r.URL.Query()
	m, ok := c.parseMode(q.Get("source"))
	if !ok {
		return nil, errBadRequest("缺少 source")
	}
	a, err := c.modeLocked(m)
	if err != nil {
		return nil, err
	}
	sp, ok := a.(seekPreviewer)
	if !ok {
		return nil, ErrUnsupported("这个平台没有进度预览")
	}
	ep, _ := strconv.Atoi(q.Get("ep"))
	p, err := sp.SeekPreview(r.Context(), q.Get("id"), ep)
	if err != nil {
		return nil, err
	}
	if p == nil {
		p = &SeekPreview{Sheets: []string{}}
	}
	return p, nil
}

func (c *Core) subtitle(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	c.env.mu.Lock()
	e, ok := c.env.subtitles[id]
	c.env.mu.Unlock()
	if !ok {
		writeError(w, errNotFound("字幕已失效"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	text, err := e.fetch(ctx)
	if err != nil {
		writeError(w, asError(err))
		return
	}
	ct := "text/vtt; charset=utf-8"
	if e.format == "srt" {
		ct = "application/x-subrip; charset=utf-8"
	}
	w.Header().Set("Content-Type", ct)
	_, _ = io.WriteString(w, text)
}

func (c *Core) liveDanmaku(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	m, ok := c.parseMode(q.Get("source"))
	if !ok {
		writeError(w, errBadRequest("缺少 source"))
		return
	}
	// Connecting may persist device credentials. Release the profile once
	// connected so an open live stream does not hold up companion sync.
	c.profileMu.RLock()
	connected := sync.OnceFunc(c.profileMu.RUnlock)
	defer connected()
	a, err := c.modeLocked(m)
	if err != nil {
		writeError(w, asError(err))
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	baseCtx, stopCancel := context.WithCancel(r.Context())
	defer stopCancel()
	if c.stopCtx != nil {
		stop := context.AfterFunc(c.stopCtx, stopCancel)
		defer stop()
	}
	ctx := conn.CloseRead(baseCtx)
	err = a.LiveDanmaku(ctx, q.Get("roomId"), connected, func(it DanmakuItem) {
		wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = wsjson.Write(wctx, conn, it)
		cancel()
	})
	if err != nil && ctx.Err() == nil {
		conn.Close(websocket.StatusInternalError, truncate(err.Error(), 120))
		return
	}
	conn.Close(websocket.StatusNormalClosure, "")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 0 {
		return ""
	}
	for n > 0 && (s[n]&0xc0) == 0x80 {
		n--
	}
	return s[:n]
}

func (c *Core) history(r *http.Request) (any, error) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 60
	}
	items := c.mergedHistory(r.Context())
	if len(items) > limit {
		items = items[:limit]
	}
	cards := make([]MediaCard, 0, len(items))
	for _, it := range items {
		cards = append(cards, c.itemCard(it))
	}
	return map[string]any{"items": cards}, nil
}

// mergedHistory is the hub's log with the sites' histories of the modes
// already built, as the desktop's hub page shows it, less what the TV
// deleted and desktop-only sources outside the TV's Mode set.
func (c *Core) mergedHistory(ctx context.Context) []hub.Item {
	all := c.allModes()
	var ps []hub.Provider
	for _, m := range all {
		if l := c.lazyModeOf(m); l != nil {
			if a := l.loaded(); a != nil {
				ps = append(ps, recentProvider{m: m, a: a})
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	server, _ := hub.RecentAll(ctx, ps)
	items := c.hidden.filter(c.env.hub.Visible(hub.Merge(c.env.hub.Recent(0), server)))
	return slices.DeleteFunc(items, func(it hub.Item) bool {
		m, ok := parseModeIn(string(it.Source), all)
		// The desktop's custom book sources (src:<source>:<book>) have no TV reader.
		return !ok || m == ModeFanqie && strings.HasPrefix(it.ID, "src:")
	})
}

type recentProvider struct {
	m Mode
	a adapter
}

func (p recentProvider) Source() hub.Source                             { return hubSource(p.m) }
func (p recentProvider) Recent(ctx context.Context) ([]hub.Item, error) { return p.a.Recent(ctx) }
func (p recentProvider) Search(context.Context, string) ([]hub.Item, error) {
	return nil, nil
}

// itemCard is a hub item as a card.
func (c *Core) itemCard(it hub.Item) MediaCard {
	m := Mode(it.Source)
	meta := c.modeMetaOf(m)
	card := MediaCard{
		Source: m, ID: it.ID, Title: it.Title, Author: it.Author, AuthorID: it.UID,
		Cover: c.env.mediaCoverURL(m, it.ID, it.Cover, it.Live), CoverFormat: "auto", Aspect: Aspect16x9,
		DurationSec: int(it.Duration.Seconds()), ProgressSec: int(it.Progress.Seconds()),
		Episode: it.Episode, TotalEpisodes: it.TotalEpisodes, Ref: it.Ref, IsLive: it.Live, IsVertical: meta.IsVertical,
		Subtitle: meta.Label, Extra: map[string]any{},
	}
	if meta.IsVertical {
		card.Aspect = Aspect9x16
	}
	switch m {
	case ModeHongguo:
		card.CoverFormat, card.Aspect = "heic", Aspect3x4
	case ModeFanqie:
		card.Aspect = Aspect3x4
		if it.Episode > 0 {
			card.Subtitle = "读到第 " + strconv.Itoa(it.Episode) + " 章"
		}
	case ModeXimalaya:
		card.Aspect = Aspect3x4
		if it.Episode > 0 {
			card.Subtitle = "听到第 " + strconv.Itoa(it.Episode) + " 集"
		}
	case ModeDongpian:
		card.Aspect = Aspect2x3
		if it.Episode > 0 {
			card.Subtitle = "看到第 " + strconv.Itoa(it.Episode) + " 集"
		}
	default:
		if pm, ok := c.pluginManifest(m); ok {
			if pm.IsVertical {
				card.Aspect = Aspect9x16
			} else {
				card.Aspect = Aspect2x3
			}
			if it.Episode > 0 {
				card.Subtitle = "看到第 " + strconv.Itoa(it.Episode) + " 集"
			}
		}
	}
	if !it.WatchedAt.IsZero() {
		at := it.WatchedAt.UTC()
		card.WatchedAt = &at
	}
	return card
}

func (c *Core) deleteHistory(r *http.Request) (any, error) {
	q := r.URL.Query()
	src, id := q.Get("source"), q.Get("id")
	defer c.env.catalog.invalidatePersonal(Mode(src))
	switch {
	case src == "" && id == "":
		c.env.hub.Clear("")
	case id == "":
		m, ok := c.parseMode(src)
		if !ok {
			return nil, errNotFound("未知模式：" + src)
		}
		c.env.hub.Clear(hubSource(m))
	default:
		c.hidden.hide(hub.Item{Source: hub.Source(src), ID: id}.Key())
		if m, ok := c.parseMode(src); ok {
			var a adapter
			if l := c.lazyModeOf(m); l != nil {
				a = l.loaded()
			}
			if a == nil && m == ModeHongguo {
				a, _ = c.modeLocked(m)
			}
			if hr, ok := a.(historyRemover); ok {
				_ = hr.RemoveHistory(id)
			}
		}
	}
	return map[string]bool{"ok": true}, nil
}

func (c *Core) authStatus(r *http.Request) (any, error) {
	all := c.allModes()
	states := make([]AuthState, len(all))
	var wg sync.WaitGroup
	ctx := r.Context()
	for i, m := range all {
		wg.Add(1)
		go func(idx int, mode Mode) {
			defer wg.Done()
			if a := c.signInMode(mode); a != nil {
				states[idx] = a.Auth(ctx)
			} else if mode == ModeFanqie {
				states[idx] = AuthState{CanSMS: true, CanImport: true}
			} else if mode == ModeHongguo {
				hasProfile := c.env.profileDir != ""
				states[idx] = AuthState{CanQR: hasProfile, CanSMS: hasProfile}
			}
		}(i, m)
	}
	wg.Wait()
	out := make(map[Mode]AuthState, len(all))
	for i, m := range all {
		out[m] = states[i]
	}
	return map[string]any{"modes": out}, nil
}

func (c *Core) qrStart(r *http.Request) (any, error) {
	_, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	return a.QRStart(r.Context())
}

func (c *Core) qrPoll(r *http.Request) (any, error) {
	m, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	p, err := a.QRPoll(r.Context(), r.URL.Query().Get("sessionId"))
	if err == nil && p.Status == QRConfirmed {
		c.env.events.Emit(EvAuthUpdated, map[string]any{"mode": m, "signedIn": true, "account": p.Account})
	}
	return p, err
}

func (c *Core) smsSend(r *http.Request) (any, error) {
	_, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	sa, ok := a.(smsAuther)
	if !ok {
		return nil, ErrUnsupported("该模式不支持短信验证码登录")
	}
	var req SMSSendRequest
	if err := decodeBody(r, &req); err != nil {
		return nil, err
	}
	return sa.SMSSend(r.Context(), req.Mobile)
}

func (c *Core) smsVerify(r *http.Request) (any, error) {
	m, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	sa, ok := a.(smsAuther)
	if !ok {
		return nil, ErrUnsupported("该模式不支持短信验证码登录")
	}
	var req SMSVerifyRequest
	if err := decodeBody(r, &req); err != nil {
		return nil, err
	}
	res, err := sa.SMSVerify(r.Context(), req.Code)
	if err == nil && res.Success {
		c.env.events.Emit(EvAuthUpdated, map[string]any{"mode": m, "signedIn": res.Auth.SignedIn, "account": res.Auth.Account})
	}
	return res, err
}

func (c *Core) authImport(r *http.Request) (any, error) {
	m, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	return c.importAuth(r.Context(), m, a, raw)
}

func (c *Core) importAuth(ctx context.Context, m Mode, a adapter, raw []byte) (AuthState, error) {
	st, err := a.ImportAuth(ctx, raw)
	if err != nil {
		return st, err
	}
	c.env.events.Emit(EvAuthUpdated, map[string]any{"mode": m, "signedIn": st.SignedIn, "account": st.Account})
	return st, nil
}

func (c *Core) logout(r *http.Request) (any, error) {
	m, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	if err := a.Logout(r.Context()); err != nil {
		return nil, err
	}
	if _, ok := a.(accountSwitcher); ok { // another saved account may have taken over
		c.emitAuth(r.Context(), m, a)
	} else {
		c.env.events.Emit(EvAuthUpdated, map[string]any{"mode": m, "signedIn": false, "account": ""})
	}
	return map[string]bool{"ok": true}, nil
}

// verifier is a mode whose reads can be held back for a verification the
// app shows (Error.Verify); POST /auth/{mode}/verified says it passed.
type verifier interface {
	Verified(ctx context.Context) error
}

func (c *Core) verified(r *http.Request) (any, error) {
	_, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	v, ok := a.(verifier)
	if !ok {
		return nil, ErrUnsupported("该平台没有可在本机完成的验证")
	}
	if err := v.Verified(r.Context()); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, nil
}

func (c *Core) emitAuth(ctx context.Context, m Mode, a adapter) {
	st := a.Auth(ctx)
	c.env.events.Emit(EvAuthUpdated, map[string]any{"mode": m, "signedIn": st.SignedIn, "account": st.Account})
}

func (c *Core) accountMode(r *http.Request) (Mode, adapter, accountSwitcher, error) {
	m, a, err := c.pathMode(r)
	if err != nil {
		return "", nil, nil, err
	}
	as, ok := a.(accountSwitcher)
	if !ok {
		return "", nil, nil, ErrUnsupported("该平台不支持多账号")
	}
	return m, a, as, nil
}

// accountsResponse is GET /auth/{mode}/accounts, and what switching or
// removing one leaves.
type accountsResponse struct {
	Accounts []SavedAccount `json:"accounts"`
}

func (c *Core) accounts(r *http.Request) (any, error) {
	_, _, as, err := c.accountMode(r)
	if err != nil {
		return nil, err
	}
	return accountsResponse{Accounts: as.Accounts(r.Context())}, nil
}

func (c *Core) switchAccount(r *http.Request) (any, error) {
	return c.changeAccount(r, accountSwitcher.SwitchAccount)
}

func (c *Core) removeAccount(r *http.Request) (any, error) {
	return c.changeAccount(r, accountSwitcher.RemoveAccount)
}

func activeSavedAccountID(accounts []SavedAccount) string {
	for _, a := range accounts {
		if a.Active {
			return a.ID
		}
	}
	return ""
}

func (c *Core) changeAccount(r *http.Request, change func(accountSwitcher, context.Context, string) error) (any, error) {
	m, a, as, err := c.accountMode(r)
	if err != nil {
		return nil, err
	}
	beforeAuth := a.Auth(r.Context())
	beforeID := activeSavedAccountID(as.Accounts(r.Context()))
	if err := change(as, r.Context(), r.PathValue("id")); err != nil {
		return nil, err
	}
	afterAccounts := as.Accounts(r.Context())
	afterID := activeSavedAccountID(afterAccounts)
	if afterID != beforeID || a.Auth(r.Context()) != beforeAuth { // removing a saved account that is not in use changes nothing
		c.emitAuth(r.Context(), m, a)
	}
	return accountsResponse{Accounts: afterAccounts}, nil
}

func dirBytes(root string) int64 {
	if root == "" {
		return 0
	}
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func fileBytes(path string) int64 {
	if path == "" {
		return 0
	}
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return info.Size()
	}
	return 0
}

func (c *Core) bookCacheBytes() int64 {
	if c.env == nil {
		return 0
	}
	var total int64
	fromLoaded := false
	if l := c.lazyModeOf(ModeFanqie); l != nil {
		if f, ok := l.loaded().(interface{ diskCacheBytes() int64 }); ok {
			total = f.diskCacheBytes()
			fromLoaded = true
		}
	}
	if !fromLoaded && c.env.cacheDir != "" {
		total = dirBytes(filepath.Join(c.env.cacheDir, "fanqie", "cache"))
	}
	if c.env.cacheDir != "" {
		total += fileBytes(filepath.Join(c.env.cacheDir, "fanqie", "fanqie-scores.json"))
	}
	return total
}

func (c *Core) auxCacheBytes() int64 {
	if c.env == nil || c.env.cacheDir == "" {
		return 0
	}
	return dirBytes(filepath.Join(c.env.cacheDir, "yt-js")) +
		dirBytes(filepath.Join(c.env.cacheDir, "recommendations"))
}

func (c *Core) cacheUsageSnapshot() map[string]int64 {
	var images, pages assetcache.Stats
	if c.env != nil && c.env.thumbnails != nil {
		images = c.env.thumbnails.Stats()
	}
	if c.env != nil && c.env.catalog != nil && c.env.catalog.disk != nil {
		pages = c.env.catalog.disk.Stats()
	}
	thumbBytes := images.Used + images.UnlinkFailedBytes
	pageBytes := pages.Used + pages.UnlinkFailedBytes
	books := c.bookCacheBytes()
	aux := c.auxCacheBytes()
	return map[string]int64{
		"usedBytes":                   thumbBytes + pageBytes + books + aux,
		"pageBytes":                   pageBytes,
		"thumbnailBytes":              thumbBytes,
		"bookCacheBytes":              books,
		"auxCacheBytes":               aux,
		"unusedPrefetchBytes":         images.Unused + pages.Unused,
		"thumbnailPrefetchWrites":     images.PrefetchWrites,
		"thumbnailPrefetchConsumed":   images.PrefetchConsumed,
		"thumbnailPrefetchQuotaSkips": images.AdmissionSkips + images.Skipped,
	}
}

// Report only disk space charged to the shared budget. Each client adds
// its actual native image usage, which may be below the reserved capacity.
func (c *Core) cacheUsage(*http.Request) (any, error) {
	return c.cacheUsageSnapshot(), nil
}

// clearCache handles DELETE /api/v1/cache?scope=all|covers|pages|books.
// It removes rebuildable disk and in-memory caches without touching accounts,
// history, settings, bookmarks, or user-initiated downloads.
func (c *Core) clearCache(r *http.Request) (any, error) {
	scope := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("scope")))
	if scope == "" {
		scope = "all"
	}
	switch scope {
	case "all", "covers", "pages", "books":
	default:
		return nil, errBadRequest("未知清理范围：" + scope)
	}
	if err := c.clearCacheLocked(scope); err != nil {
		return nil, err
	}
	return c.cacheUsageSnapshot(), nil
}

func (c *Core) clearCacheLocked(scope string) error {
	if c.env == nil {
		return nil
	}
	var firstErr error
	record := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if scope == "all" || scope == "covers" {
		if c.env.thumbnails != nil {
			if err := c.env.thumbnails.Clear(); err != nil && err != assetcache.ErrMiss {
				record(err)
			}
		}
		// Only wipe in-memory posterURLs on a full cache clear; a scoped covers
		// clear keeps existing page cards mounted, and dropping posterURLs would
		// force per-card detail API repair storms for Hongguo/Fanqie/Ximalaya.
		if scope == "all" && c.env.posterURLs != nil {
			c.env.posterURLs.clear()
		}
	}
	if scope == "all" || scope == "pages" {
		if c.env.catalog != nil {
			if err := c.env.catalog.clearDisk(); err != nil && err != assetcache.ErrMiss {
				record(err)
			}
		}
		if c.env.cacheDir != "" {
			_ = os.RemoveAll(filepath.Join(c.env.cacheDir, "recommendations"))
		}
		for _, l := range c.snapshotLazyModes() {
			if a := l.loaded(); a != nil {
				a.Trim()
			}
		}
	}
	if scope == "all" || scope == "books" {
		clearedViaMode := false
		if l := c.lazyModeOf(ModeFanqie); l != nil {
			if f, ok := l.loaded().(interface{ clearDiskCache() error }); ok {
				record(f.clearDiskCache())
				clearedViaMode = true
			}
		}
		if !clearedViaMode && c.env.cacheDir != "" {
			_ = os.RemoveAll(filepath.Join(c.env.cacheDir, "fanqie"))
		}
		if c.env.profileDir != "" {
			_ = os.RemoveAll(filepath.Join(c.env.profileDir, "fanqie", "cache"))
			_ = os.Remove(filepath.Join(c.env.profileDir, "fanqie", "fanqie-scores.json"))
		}
	}
	if scope == "all" {
		if c.env.cacheDir != "" {
			_ = os.RemoveAll(filepath.Join(c.env.cacheDir, "yt-js"))
		}
		media.TrimCaches()
	}
	return firstErr
}

// The category catalog includes hidden tabs so the client can show them again.
// Keep it out of Settings so a PUT cannot replace or persist the catalog.
type settingsResponse struct {
	Settings
	DouyinPickTabs []FilterOption `json:"douyinPickTabs"`
}

func (c *Core) getSettings(*http.Request) (any, error) {
	return settingsResponse{c.env.settings.Get(), douyinPickTabOptions()}, nil
}

func (c *Core) putSettings(r *http.Request) (any, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	s, err := c.applySettings(raw)
	return settingsResponse{s, douyinPickTabOptions()}, err
}

// applySettings patches the settings and hands a changed proxy to the
// modes already built.
func (c *Core) applySettings(patch []byte) (Settings, error) {
	var probe struct {
		ProxyURL *string `json:"proxyUrl"`
	}
	_ = json.Unmarshal(patch, &probe)
	if probe.ProxyURL != nil {
		if _, err := netproxy.Parse(*probe.ProxyURL); err != nil {
			return Settings{}, errBadRequest(err.Error())
		}
	}
	old, cur, err := c.env.settings.Patch(patch)
	if err != nil {
		return cur, err
	}
	if old.CacheMiB != cur.CacheMiB || old.AdaptiveCache != cur.AdaptiveCache {
		c.env.resizeCache()
		if old.CacheMiB != cur.CacheMiB {
			if l := c.lazyModeOf(ModeFanqie); l != nil {
				if f, ok := l.loaded().(interface{ setDiskCacheLimitMB(int) error }); ok {
					_ = f.setDiskCacheLimitMB(cacheBookLimitMiB(runtime.GOOS, cur.CacheMiB))
				}
			}
		}
	}
	if old.ProxyURL != cur.ProxyURL {
		for _, l := range c.snapshotLazyModes() {
			if a := l.loaded(); a != nil {
				_ = a.SetProxy(cur.ProxyURL)
			}
		}
	}
	type tvboxSettingsTarget interface {
		applyLocalT3()
		applyProxySettings(Settings) error
		Trim()
	}
	if old.TVBoxLocalT3 != cur.TVBoxLocalT3 {
		if l := c.lazyModeOf(ModeTVBox); l != nil {
			if tv, ok := l.loaded().(tvboxSettingsTarget); ok {
				tv.applyLocalT3()
			}
		}
	}
	if old.ProxyURL != cur.ProxyURL || old.TVBoxUseProxy != cur.TVBoxUseProxy {
		if l := c.lazyModeOf(ModeTVBox); l != nil {
			if tv, ok := l.loaded().(tvboxSettingsTarget); ok {
				_ = tv.applyProxySettings(cur)
				if old.TVBoxUseProxy != cur.TVBoxUseProxy {
					tv.Trim()
				}
			}
		}
	}
	return cur, nil
}

func (c *Core) nativeProxy(r *http.Request) (any, error) {
	var body struct {
		ProxyURL string `json:"proxyUrl"`
	}
	if err := decodeBody(r, &body); err != nil {
		return nil, err
	}
	if err := netproxy.SetRuntimeSystemProxy(body.ProxyURL); err != nil {
		return nil, errBadRequest(err.Error())
	}
	return map[string]bool{"ok": true}, nil
}
