//go:build !tvcore

package core

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"douyin/internal/fq"
	"douyin/internal/hub"
	"douyin/internal/media"
)

func init() { constructors[ModeFanqie] = newFanqieMode }

// newFQService builds MyFanqie's service; tests swap in one on a fake site.
var newFQService = fq.NewService

// fanqieMode is MyFanqie: 番茄小说 through internal/fq, its shelf kept where
// the desktop keeps it (Douyin/fanqie). Books open a detail page whose one
// route is the table of contents; a chapter opens the TV's reader, which reads
// through /api/v1/fanqie/* rather than Play.
type fanqieMode struct {
	base
	e   *env
	svc *fq.Service

	books *adaptCache[fq.BookDetail]
	dirs  *adaptCache[fq.Directory]

	syncMu        sync.Mutex
	lastCloudSync time.Time
}

const (
	fqCloudSyncCooldown = 60 * time.Second
	fqCloudSyncTimeout  = 30 * time.Second
)

func newFanqieMode(e *env) (adapter, error) {
	dir := ""
	if e.profileDir != "" {
		dir = filepath.Join(e.profileDir, "fanqie")
	}
	cfg := fq.DefaultConfig(dir)
	if e.settings != nil {
		cfg.CacheLimitMB = cacheBookLimitMiB(runtime.GOOS, e.settings.Get().CacheMiB)
	}
	if e.cacheDir != "" {
		cfg.CacheDir = filepath.Join(e.cacheDir, "fanqie")
		// Clean up legacy evictable caches previously stored inside profileDir.
		if dir != "" && filepath.Clean(dir) != filepath.Clean(cfg.CacheDir) {
			_ = os.RemoveAll(filepath.Join(dir, "cache"))
			_ = os.Remove(filepath.Join(dir, "fanqie-scores.json"))
		}
	}
	if dir != "" {
		cfg.Secrets = fq.NewFileSecretStore(filepath.Join(dir, "fanqie-session.json"))
	}
	svc, err := newFQService(cfg)
	if err != nil {
		return nil, err
	}
	return &fanqieMode{e: e, svc: svc, books: newAdaptCache[fq.BookDetail](16), dirs: newAdaptCache[fq.Directory](8)}, nil
}

func (f *fanqieMode) clearDiskCache() error {
	f.Trim()
	if f.svc == nil {
		return nil
	}
	return f.svc.ClearCache()
}

func (f *fanqieMode) diskCacheBytes() int64 {
	if f.svc == nil {
		return 0
	}
	return f.svc.CacheStats().Bytes
}

func (f *fanqieMode) setDiskCacheLimitMB(mb int) error {
	if f.svc == nil {
		return nil
	}
	return f.svc.SetCacheLimitMB(mb)
}

func (f *fanqieMode) Info(ctx context.Context) ModeInfo {
	return ModeInfo{Ready: true, SignedIn: f.Auth(ctx).SignedIn}
}

func (f *fanqieMode) Auth(context.Context) AuthState {
	st := f.svc.AuthStatus()
	signedIn := st.Authenticated && !st.Expired
	account := ""
	if signedIn {
		account = firstNonEmptyString(st.Nickname, st.UserID)
	}
	return AuthState{
		SignedIn:  signedIn,
		Account:   account,
		CanQR:     false,
		CanSMS:    true,
		CanImport: true,
	}
}

func (f *fanqieMode) QRStart(context.Context) (QRStart, error) {
	return QRStart{}, ErrUnsupported("番茄小说不支持直接扫码登录，请使用短信验证码登录，或用手机扫码助手导入 Cookie / 在左侧「桌面伴侣」一键同步电脑登录")
}

func (f *fanqieMode) SMSSend(ctx context.Context, mobile string) (SMSSendResponse, error) {
	res := f.svc.SendSMSCode(ctx, mobile)
	return SMSSendResponse{
		Success:         res.Success,
		MaskedMobile:    res.MaskedMobile,
		RetrySeconds:    res.RetrySeconds,
		CaptchaRequired: res.CaptchaRequired,
		ErrorCode:       res.ErrorCode,
		Notice:          res.Notice,
	}, nil
}

func (f *fanqieMode) SMSVerify(ctx context.Context, code string) (SMSVerifyResponse, error) {
	res := f.svc.VerifySMSCode(ctx, code)
	out := SMSVerifyResponse{
		Success:         res.Success,
		CanRetryCode:    res.CanRetryCode,
		CaptchaRequired: res.CaptchaRequired,
		RetrySeconds:    res.RetrySeconds,
		ErrorCode:       res.ErrorCode,
		Notice:          res.Notice,
	}
	if res.Success {
		f.Trim()
		f.syncCloudShelf(ctx, true)
		out.Auth = f.Auth(ctx)
	}
	return out, nil
}

// ImportAuth accepts a JSON cookie array, wrapped {"cookie"/"cookies"} object,
// flat name->value JSON object, Netscape cookies.txt / cURL, or raw Cookie header.
func (f *fanqieMode) ImportAuth(ctx context.Context, raw []byte) (AuthState, error) {
	cookies, err := parseFanqieImportCookies(raw)
	if err != nil {
		return AuthState{}, errBadRequest(err.Error())
	}
	prev := f.svc.SnapshotAuthSession()
	st, err := f.svc.SetAuthCookies(cookies)
	if err != nil {
		return AuthState{}, errBadRequest("Cookie 格式不对或不含番茄小说登录凭证：" + err.Error())
	}
	if !st.Authenticated {
		_ = f.svc.RestoreAuthSession(prev)
		return AuthState{}, errBadRequest("这份 Cookie 里没有有效的番茄小说登录凭证，请确认已登录后再导出")
	}
	if _, verr := f.svc.VerifyWebSession(ctx); errors.Is(verr, fq.ErrSessionExpired) {
		_ = f.svc.RestoreAuthSession(prev)
		return AuthState{}, ErrNeedLogin("这份番茄小说 Cookie 已失效，请重新登录后再导入")
	}
	f.Trim()
	f.syncCloudShelf(ctx, true)
	return f.Auth(ctx), nil
}

func (f *fanqieMode) Logout(context.Context) error {
	f.syncMu.Lock()
	f.lastCloudSync = time.Time{}
	f.syncMu.Unlock()
	f.Trim()
	return f.svc.ClearAuth()
}

func (f *fanqieMode) syncCloudShelf(ctx context.Context, force bool) {
	st := f.svc.AuthStatus()
	if !st.Authenticated || st.Expired {
		return
	}
	f.syncMu.Lock()
	if !force && !f.lastCloudSync.IsZero() && time.Since(f.lastCloudSync) < fqCloudSyncCooldown {
		f.syncMu.Unlock()
		return
	}
	f.syncMu.Unlock()

	sctx, cancel := context.WithTimeout(ctx, fqCloudSyncTimeout)
	defer cancel()
	if _, err := f.svc.SyncCloudShelf(sctx); err == nil {
		f.syncMu.Lock()
		f.lastCloudSync = time.Now()
		f.syncMu.Unlock()
	}
}

func (f *fanqieMode) videoFavoritesForMerge(ctx context.Context) []fq.CloudVideoFavorite {
	f.syncCloudShelf(ctx, false)
	return f.svc.ListVideoFavorites()
}

func parseFanqieImportCookies(raw []byte) (map[string]string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, errors.New("缺少登录凭证")
	}
	type jsonCookie struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	collectList := func(list []jsonCookie) map[string]string {
		out := make(map[string]string, len(list))
		for _, c := range list {
			k, v := strings.TrimSpace(c.Name), strings.TrimSpace(c.Value)
			if k != "" && v != "" {
				out[k] = v
			}
		}
		return out
	}

	if strings.HasPrefix(trimmed, "[") {
		var list []jsonCookie
		if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
			return nil, fmt.Errorf("Cookie JSON 格式不对：%w", err)
		}
		if out := collectList(list); len(out) > 0 {
			return out, nil
		}
		return nil, errors.New("Cookie JSON 数组为空")
	}
	if strings.HasPrefix(trimmed, "{") {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil && len(obj) > 0 {
			if rawStr, ok := obj["cookie"]; ok {
				var s string
				if json.Unmarshal(rawStr, &s) == nil && strings.TrimSpace(s) != "" {
					return parseFanqieImportCookies([]byte(s))
				}
			}
			if rawCookies, ok := obj["cookies"]; ok {
				if out, err := parseFanqieImportCookies(rawCookies); err == nil {
					return out, nil
				}
			}
			out := make(map[string]string, len(obj))
			for k, v := range obj {
				var s string
				if json.Unmarshal(v, &s) == nil && strings.TrimSpace(s) != "" {
					out[strings.TrimSpace(k)] = strings.TrimSpace(s)
				}
			}
			if len(out) > 0 {
				return out, nil
			}
		}
	}
	if parsed, err := fq.ParseCookieString(trimmed); err == nil && len(parsed) > 0 {
		return parsed, nil
	}
	if out := parseNetscapeCookieLines(trimmed); len(out) > 0 {
		return out, nil
	}
	return nil, errors.New("未识别到有效的番茄小说 Cookie")
}

func parseNetscapeCookieLines(raw string) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) >= 7 {
			k, v := strings.TrimSpace(parts[5]), strings.TrimSpace(parts[6])
			if k != "" && v != "" {
				out[k] = v
			}
		}
	}
	return out
}

func (f *fanqieMode) Flush() error          { return f.svc.Flush() }
func (f *fanqieMode) Close()                { _ = f.svc.Close() }
func (f *fanqieMode) CloseIdleConnections() { f.svc.CloseIdleConnections() }

func (f *fanqieMode) Trim() {
	f.books.clear()
	f.dirs.clear()
	f.svc.Trim()
}

const (
	fqTOCRoute       = "toc"
	fqShelfKindNovel = "novel"
	fqShelfKindComic = "comic"
)

func (f *fanqieMode) Channels(context.Context) ([]ChannelTab, error) {
	// 推荐 first: a new reader's shelf is empty, and the TV remembers the channel last used.
	return []ChannelTab{
		{ID: fqChDiscover, Title: "推荐", Kind: "grid"},
		{ID: "hot", Title: "热门", Kind: "grid"},
		{ID: "publication", Title: "出版", Kind: "grid"},
		{ID: "category", Title: "分类", Kind: "grid"},
		{ID: fqChShelf, Title: "书架", Kind: "grid"},
		{ID: fqChRecent, Title: "最近在读", Kind: "grid"},
		{ID: fqChRank, Title: "排行", Kind: "shelves"},
	}, nil
}

func (f *fanqieMode) Feed(ctx context.Context, q FeedQuery) (FeedPage, error) {
	switch q.Channel {
	case "hot", "publication", "category", "charts":
		return f.bookstore(ctx, q)
	case fqChShelf:
		filters := []FilterGroup{{
			Key:   "kind",
			Label: "分类",
			Options: []FilterOption{
				{Value: fqShelfKindNovel, Label: "小说"},
				{Value: fqShelfKindComic, Label: "漫剧"},
			},
		}}
		if q.Filter.Get("kind") == fqShelfKindComic {
			return FeedPage{Items: f.comicShelfCards(ctx), Filters: filters}, nil
		}
		f.syncCloudShelf(ctx, false)
		f.svc.EnrichShelfScores(ctx)
		return FeedPage{Items: f.shelfCards(f.svc.ListShelf()), Filters: filters}, nil
	case fqChRecent:
		f.svc.EnrichShelfScores(ctx)
		return FeedPage{Items: f.shelfCards(f.svc.ListRecent(60))}, nil
	case fqChDiscover, "":
		res, err := f.svc.Discover(ctx, q.Cursor)
		if err != nil {
			return FeedPage{}, err
		}
		out := FeedPage{Items: f.bookCards(res.Items)}
		if res.HasMore && res.Cursor != "" && res.Cursor != q.Cursor {
			out.NextCursor, out.HasMore = res.Cursor, true
		}
		return out, nil
	case fqChRank:
		res, err := f.svc.Ranks(ctx)
		if err != nil {
			return FeedPage{}, err
		}
		var out FeedPage
		for i, b := range res.Boards {
			// A board whose titles kept the site's private-use glyphs would show boxes.
			if b.FontUnmapped || len(b.Items) == 0 {
				continue
			}
			out.Shelves = append(out.Shelves, Shelf{ID: "rank" + strconv.Itoa(i), Title: b.Name, Aspect: Aspect3x4, Items: f.bookCards(b.Items)})
		}
		return out, nil
	}
	return FeedPage{}, errNotFound("番茄小说没有这个频道：" + q.Channel)
}

func (f *fanqieMode) Search(ctx context.Context, q, cursor string) (SearchSection, error) {
	const pageSize = 20
	offset := adaptAtoi(cursor)
	res, err := f.svc.Search(ctx, q, offset, pageSize)
	if err != nil {
		return SearchSection{}, err
	}
	out := SearchSection{Items: f.bookCards(res.Items)}
	if res.HasMore && len(res.Items) > 0 {
		out.NextCursor = strconv.Itoa(offset + len(res.Items))
	}
	return out, nil
}

func (f *fanqieMode) bookCards(bs []fq.BookSummary) []MediaCard {
	out := make([]MediaCard, 0, len(bs))
	for _, b := range bs {
		if b.BookID == "" || (b.SourceID != "" && b.SourceID != fq.BuiltinSourceID) {
			continue
		}
		out = append(out, MediaCard{
			Source: ModeFanqie, ID: b.BookID, Title: b.Title, Author: b.Author,
			Subtitle: joinNonEmpty(" · ", b.Category, fqStatus(b.CreationStatus, "")), Score: fq.NormalizeBookScore(b.Score),
			Cover: f.e.coverURL(ModeFanqie, b.BookID, b.CoverURL), Aspect: Aspect3x4, TotalEpisodes: b.ChapterCount,
		})
	}
	return out
}

// shelfCards puts where each book was left in Subtitle (读到 …).
func (f *fanqieMode) shelfCards(items []fq.ShelfItem) []MediaCard {
	out := make([]MediaCard, 0, len(items))
	for _, it := range items {
		if !fqBuiltin(it.SourceID) {
			continue
		}
		c := MediaCard{
			Source: ModeFanqie, ID: it.BookID, Title: it.Title, Author: it.Author,
			Score: fq.NormalizeBookScore(it.Score),
			Cover: f.e.coverURL(ModeFanqie, it.BookID, it.CoverURL), Aspect: Aspect3x4,
			Episode: it.LastOrder, TotalEpisodes: it.ChapterTotal, Subtitle: "未开始",
		}
		if it.LastTitle != "" {
			c.Subtitle = "读到 " + it.LastTitle
		} else if it.LastOrder > 0 {
			c.Subtitle = fmt.Sprintf("读到 第%d章", it.LastOrder)
		}
		if !it.LastReadAt.IsZero() {
			t := it.LastReadAt
			c.WatchedAt = &t
		}
		out = append(out, c)
	}
	return out
}

func (f *fanqieMode) comicShelfCards(ctx context.Context) []MediaCard {
	f.syncCloudShelf(ctx, false)
	favs := f.svc.ListVideoFavorites()
	if len(favs) == 0 {
		return []MediaCard{}
	}
	var hm *hongguoMode
	if a, err := f.e.peerMode(ModeHongguo); err == nil {
		hm, _ = a.(*hongguoMode)
	}
	if hm != nil {
		favs = hm.hydrateFanqieVideoFavorites(ctx, f.svc, favs)
	}
	out := make([]MediaCard, 0, len(favs))
	for _, vf := range favs {
		if vf.SeriesID == "" {
			continue
		}
		badge := "番茄"
		if vf.IsComic() {
			badge = "漫剧"
		}
		totalEps := vf.EpisodeCount
		subtitle := "番茄收藏"
		if totalEps > 0 {
			subtitle = "共" + strconv.Itoa(totalEps) + "集"
		}
		var ep, progressSec int
		var watchedAt *time.Time
		if hm != nil && hm.hist != nil {
			if e, ok := hm.hist.Get(vf.SeriesID); ok && e.EpisodeIndex > 0 {
				ep = e.EpisodeIndex
				progressSec = int(e.Position.Seconds())
				subtitle = "看到第" + strconv.Itoa(e.EpisodeIndex) + "集"
				totalEps = cmp.Or(vf.EpisodeCount, e.EpisodeCount)
				if !e.UpdatedAt.IsZero() {
					at := e.UpdatedAt.UTC()
					watchedAt = &at
				}
			}
		}
		if watchedAt == nil {
			ts := vf.UpdatedAt
			if vf.CollectedAt.After(ts) {
				ts = vf.CollectedAt
			}
			if !ts.IsZero() {
				at := ts.UTC()
				watchedAt = &at
			}
		}
		out = append(out, MediaCard{
			Source:        ModeHongguo,
			ID:            vf.SeriesID,
			Title:         firstNonEmptyString(vf.Title, "剧集 "+vf.SeriesID),
			Subtitle:      subtitle,
			Cover:         f.e.coverURL(ModeHongguo, vf.SeriesID, vf.CoverURL),
			CoverFormat:   hgCoverFormat(vf.CoverURL),
			Aspect:        Aspect3x4,
			Badge:         badge,
			Episode:       ep,
			TotalEpisodes: totalEps,
			ProgressSec:   progressSec,
			WatchedAt:     watchedAt,
			IsVertical:    true,
			Extra: map[string]any{
				"contentType": vf.ContentType,
				"favSource":   "fanqie",
				"fanqieOnly":  true,
			},
		})
	}
	return out
}

func fqBuiltin(sourceID string) bool { return sourceID == "" || sourceID == fq.BuiltinSourceID }

func (f *fanqieMode) book(ctx context.Context, id string) (fq.BookDetail, error) {
	if b, ok := f.books.get(id); ok {
		return b, nil
	}
	b, err := f.svc.BookDetail(ctx, fq.BuiltinSourceID, id)
	if err != nil {
		return fq.BookDetail{}, err
	}
	if b.BookID == id && b.CoverURL != "" && !expiredCover(b.CoverURL) {
		if it, ok := f.svc.GetShelfItem(fq.BuiltinSourceID, id); ok && (it.CoverURL == "" || expiredCover(it.CoverURL)) {
			f.svc.RememberBookCover(id, it.CoverURL, b.CoverURL)
		}
	}
	f.books.put(id, *b)
	return *b, nil
}

func (f *fanqieMode) directory(ctx context.Context, id string) (fq.Directory, error) {
	if d, ok := f.dirs.get(id); ok && d.SourceName != fq.SourceWeb {
		return d, nil
	}
	d, err := f.svc.Directory(ctx, fq.BuiltinSourceID, id, false)
	if err != nil {
		return fq.Directory{}, err
	}
	if len(d.Chapters) == 0 {
		return fq.Directory{}, errNotFound("这本书还没有可读的章节")
	}
	f.dirs.put(id, *d)
	return *d, nil
}

// Detail is the book: its blurb, 加入书架, and its table of contents as the
// one route's episodes. ResumeRouteID is set only when the book has been read,
// and ResumeEpisodeIndex is then the chapter it was left on.
func (f *fanqieMode) Detail(ctx context.Context, q DetailQuery) (Detail, error) {
	// The directory and book metadata use independent endpoints.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var d fq.Directory
	var dirErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		d, dirErr = f.catalogDirectory(ctx, q.ID)
	}()
	content, err := f.detailContent(ctx, q.ID)
	b := content.Book
	if err != nil {
		cancel()
		<-done
		return Detail{}, err
	}
	<-done
	if dirErr != nil {
		return Detail{}, dirErr
	}
	eps := make([]Episode, len(d.Chapters))
	for i, ch := range d.Chapters {
		title := ch.Title
		if ch.Locked {
			title += " 🔒"
		}
		eps[i] = Episode{Index: i, ID: ch.ItemID, Title: title}
	}
	card := f.bookCards([]fq.BookSummary{b.BookSummary})
	if len(card) == 0 {
		return Detail{}, errNotFound("找不到这本书")
	}
	f.e.bindContentCover(&card[0], content.CoverKey)
	card[0].TotalEpisodes = len(eps)
	det := Detail{
		Card: card[0], Description: b.Abstract, Tags: nonEmpty(b.Category, fqStatus(b.CreationStatus, b.Status), fqWords(b.WordCount)),
		Routes:     []Route{{ID: fqTOCRoute, Name: "目录", Episodes: eps}},
		CanCollect: true,
	}
	if it, ok := f.svc.GetShelfItem(fq.BuiltinSourceID, q.ID); ok {
		det.Collected = it.InShelf
		if det.Card.Score == "" && it.Score != "" {
			det.Card.Score = fq.NormalizeBookScore(it.Score)
		}
		if i := chapterIndex(d, it.LastItemID); i >= 0 {
			det.ResumeRouteID, det.ResumeEpisodeIndex = fqTOCRoute, i
		}
	}
	return det, nil
}

func nonEmpty(ss ...string) []string {
	var out []string
	for _, s := range ss {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// fqStatus is the desktop's fqStatusLabel: the site sends codes or words.
func fqStatus(creation, status string) string {
	switch firstNonEmptyString(creation, status) {
	case "0", "完结", "已完结", "完本":
		return "已完结"
	case "1", "连载", "连载中", "更新中":
		return "连载中"
	}
	return ""
}

func fqWords(n int64) string {
	switch {
	case n >= 10000:
		return fmt.Sprintf("%.1f 万字", float64(n)/10000)
	case n > 0:
		return fmt.Sprintf("%d 字", n)
	}
	return ""
}

func chapterIndex(d fq.Directory, itemID string) int {
	if itemID == "" {
		return -1
	}
	for i, ch := range d.Chapters {
		if ch.ItemID == itemID {
			return i
		}
	}
	return -1
}

// Interact's collect puts the book on the shelf or takes it off.
func (f *fanqieMode) Interact(ctx context.Context, in Interaction) (PlayActions, error) {
	if in.Action != "collect" {
		return PlayActions{}, ErrUnsupported("番茄小说只能加入书架")
	}
	if !in.On {
		if err := f.svc.RemoveFromShelf(fq.BuiltinSourceID, in.ID); err != nil {
			return PlayActions{}, err
		}
		return PlayActions{CanCollect: true}, nil
	}
	b, err := f.book(ctx, in.ID)
	if err != nil {
		return PlayActions{}, err
	}
	if _, err := f.svc.AddToShelf(f.shelfMeta(b)); err != nil {
		return PlayActions{}, err
	}
	return PlayActions{CanCollect: true, Collected: true}, nil
}

func (f *fanqieMode) shelfMeta(b fq.BookDetail) fq.ShelfItem {
	n := b.ChapterCount
	if d, ok := f.dirs.get(b.BookID); ok {
		n = len(d.Chapters)
	}
	return fq.ShelfItem{
		BookID: b.BookID, SourceID: fq.BuiltinSourceID, Title: b.Title, Author: b.Author,
		CoverURL: b.CoverURL, Category: b.Category, Score: fq.NormalizeBookScore(b.Score), ChapterTotal: n,
	}
}

// Chapter reads itemID of bookID; an empty itemID is where the book was
// left, else its first chapter.
func (f *fanqieMode) Chapter(ctx context.Context, bookID, itemID string) (ReadChapter, error) {
	if bookID == "" {
		return ReadChapter{}, errBadRequest("缺少 book")
	}
	d, err := f.directory(ctx, bookID)
	if err != nil {
		return ReadChapter{}, err
	}
	resume := -1
	if it, ok := f.svc.GetShelfItem(fq.BuiltinSourceID, bookID); ok && it.LastItemID != "" && (itemID == "" || itemID == it.LastItemID) {
		itemID, resume = it.LastItemID, it.ParagraphIndex
	}
	i := chapterIndex(d, itemID)
	if itemID == "" {
		i = 0
	}
	if i < 0 {
		return ReadChapter{}, errNotFound("目录里没有这一章")
	}
	meta := d.Chapters[i]
	out := ReadChapter{BookID: bookID, ItemID: meta.ItemID, Title: meta.Title, Index: i, Total: len(d.Chapters), Paragraph: max(resume, 0)}
	if b, ok := f.books.get(bookID); ok {
		out.BookTitle = b.Title
	}
	if i > 0 {
		out.PrevID = d.Chapters[i-1].ItemID
	}
	if i+1 < len(d.Chapters) {
		out.NextID = d.Chapters[i+1].ItemID
	}
	ch, err := f.svc.Chapter(ctx, fq.BuiltinSourceID, bookID, meta.ItemID, false)
	if err != nil {
		return ReadChapter{}, err
	}
	out.Title = firstNonEmptyString(ch.Title, meta.Title)
	switch {
	case ch.Locked || len(ch.Paragraphs) == 0:
		out.Locked = true
		switch ch.LockReason {
		case fq.LockReasonPaid:
			out.Notice = "这一章是付费、短篇或出版章节，需要在番茄小说 App 里购买后阅读"
		case fq.LockReasonAppUnavailable, fq.LockReasonWebSVIP:
			out.Notice = "正文章节拉取失败，请检查网络后重试"
		default:
			out.Notice = "当前章节暂无法读取，请检查网络后重试"
		}
	default:
		out.Paragraphs = ch.Paragraphs
		if ch.FontUnmapped {
			out.Notice = "这一章用了番茄的加密字体，有些字显示不出来"
		}
	}
	if out.Paragraph >= len(out.Paragraphs) {
		out.Paragraph = 0
	}
	return out, nil
}

// SaveProgress records the chapter and paragraph the reader is on, which
// also puts the book in 最近在读.
func (f *fanqieMode) SaveProgress(ctx context.Context, p ReadProgress) error {
	if p.BookID == "" || p.ItemID == "" {
		return errBadRequest("缺少 bookId 或 itemId")
	}
	item := fq.ShelfItem{BookID: p.BookID, SourceID: fq.BuiltinSourceID, ParagraphIndex: max(p.Paragraph, 0), LastItemID: p.ItemID}
	if b, err := f.book(ctx, p.BookID); err == nil {
		meta := f.shelfMeta(b)
		item.Title, item.Author, item.CoverURL, item.Category, item.Score, item.ChapterTotal = meta.Title, meta.Author, meta.CoverURL, meta.Category, meta.Score, meta.ChapterTotal
	}
	if d, ok := f.dirs.get(p.BookID); ok {
		if i := chapterIndex(d, p.ItemID); i >= 0 {
			item.LastTitle, item.LastOrder = d.Chapters[i].Title, i+1
		}
	}
	if _, err := f.svc.SetProgress(item); err != nil {
		return err
	}
	if f.e != nil {
		f.e.catalog.invalidatePersonal(ModeFanqie)
	}
	if st := f.svc.AuthStatus(); st.Authenticated && !st.Expired {
		f.svc.UploadCloudProgressAsync(fq.CloudProgressUpload{
			SourceID:       fq.BuiltinSourceID,
			BookID:         p.BookID,
			BookTitle:      item.Title,
			CoverURL:       item.CoverURL,
			ItemID:         p.ItemID,
			ChapterTitle:   item.LastTitle,
			ChapterOrder:   item.LastOrder,
			ChapterTotal:   item.ChapterTotal,
			ParagraphIndex: item.ParagraphIndex,
			ReadAt:         time.Now().UTC(),
		}, 10*time.Second, nil)
	}
	// As the desktop records it (fqRecordHubProgress), so 继续观看 lists the book on both.
	ref, _ := strconv.ParseInt(p.ItemID, 10, 64)
	f.e.hub.Record(hub.Item{
		Source: hub.Fanqie, ID: p.BookID, Episode: item.LastOrder, Ref: ref,
		Title: item.Title, Author: item.Author, Cover: item.CoverURL, WatchedAt: time.Now(),
	})
	return nil
}

func (c *Core) fanqie() (*fanqieMode, error) {
	a, err := c.modeLocked(ModeFanqie)
	if err != nil {
		return nil, err
	}
	f, ok := a.(*fanqieMode)
	if !ok {
		return nil, ErrUnsupported("番茄小说尚未接入")
	}
	return f, nil
}

func (c *Core) fqChapter(r *http.Request) (any, error) {
	f, err := c.fanqie()
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	return f.Chapter(r.Context(), q.Get("book"), q.Get("item"))
}

func (c *Core) fqProgress(r *http.Request) (any, error) {
	var p ReadProgress
	if err := decodeBody(r, &p); err != nil {
		return nil, err
	}
	f, err := c.fanqie()
	if err != nil {
		return nil, err
	}
	if err := f.SaveProgress(r.Context(), p); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, nil
}

// FanqieAudioTone is one official Fanqie AI reading voice in GET /api/v1/fanqie/audio/tones.
type FanqieAudioTone struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	DisplayName string `json:"displayName"`
	Description string `json:"description,omitempty"`
	Badge       string `json:"badge,omitempty"`
	MultiTone   bool   `json:"multiTone,omitempty"`
	Gender      int    `json:"gender,omitempty"`
}

// FanqieAudioTones is GET /api/v1/fanqie/audio/tones.
type FanqieAudioTones struct {
	BookID        string            `json:"bookId"`
	DefaultToneID int64             `json:"defaultToneId"`
	TTSStatus     string            `json:"ttsStatus,omitempty"`
	Tones         []FanqieAudioTone `json:"tones"`
}

// FanqieAudioPlay is GET /api/v1/fanqie/audio/play.
type FanqieAudioPlay struct {
	SessionID   string        `json:"sessionId"`
	BookID      string        `json:"bookId"`
	ItemID      string        `json:"itemId"`
	ToneID      int64         `json:"toneId"`
	ToneTitle   string        `json:"toneTitle"`
	StreamURL   string        `json:"streamUrl"`
	DurationMS  int64         `json:"durationMs"`
	Codec       string        `json:"codec,omitempty"`
	Bitrate     int           `json:"bitrate,omitempty"`
	Size        int64         `json:"size,omitempty"`
	ExpiresAt   *time.Time    `json:"expiresAt,omitempty"`
	ParaStartMS map[int]int64 `json:"paraStartMs,omitempty"`
}

// FanqieAudioStreamRequest is POST /api/v1/fanqie/audio/stream.
type FanqieAudioStreamRequest struct {
	SessionID               string         `json:"sessionId,omitempty"`
	BookID                  string         `json:"bookId"`
	ItemID                  string         `json:"itemId"`
	ToneID                  int64          `json:"toneId,omitempty"`
	TaskID                  string         `json:"taskId,omitempty"`
	StartPoint              map[string]any `json:"startPoint,omitempty"`
	StartPointV2            map[string]any `json:"startPointV2,omitempty"`
	IsLocalBook             bool           `json:"isLocalBook,omitempty"`
	BlockReaderSentencePart bool           `json:"blockReaderSentencePart,omitempty"`
}

// FanqieAudioStreamSegment is one proxied audio segment inside FanqieAudioStream.
type FanqieAudioStreamSegment struct {
	PartNo            int    `json:"partNo"`
	SentenceIndex     int    `json:"sentenceIndex"`
	DurationMS        int64  `json:"durationMs"`
	PredictDurationMS int64  `json:"predictDurationMs,omitempty"`
	StreamURL         string `json:"streamUrl"`
	ParaIndex         int    `json:"paraIndex,omitempty"`
	HasParaIndex      bool   `json:"hasParaIndex,omitempty"`
	StartOffset       int    `json:"startOffset,omitempty"`
	EndOffset         int    `json:"endOffset,omitempty"`
	Text              string `json:"text,omitempty"`
}

// FanqieAudioStream is the response of POST /api/v1/fanqie/audio/stream.
type FanqieAudioStream struct {
	SessionID           string                     `json:"sessionId"`
	BookID              string                     `json:"bookId"`
	ItemID              string                     `json:"itemId"`
	ToneID              int64                      `json:"toneId"`
	ToneTitle           string                     `json:"toneTitle"`
	OffAudio            *FanqieAudioPlay           `json:"offAudio,omitempty"`
	TaskID              string                     `json:"taskId,omitempty"`
	Segments            []FanqieAudioStreamSegment `json:"segments"`
	IsEnd               bool                       `json:"isEnd"`
	Status              int                        `json:"status,omitempty"`
	ReqGapMS            int                        `json:"reqGapMs,omitempty"`
	PredictDurationMS   int64                      `json:"predictDurationMs,omitempty"`
	StartSentenceIndex  int                        `json:"startSentenceIndex,omitempty"`
	NotSupportAudioSync bool                       `json:"notSupportAudioSync,omitempty"`
}

func fqAudioError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, fq.ErrInvalidID):
		return errBadRequest("book 或 item 参数无效")
	case errors.Is(err, fq.ErrAuthRequired):
		return ErrNeedLogin("请先登录番茄小说账号后再使用逐句流式合成")
	case errors.Is(err, fq.ErrStreamTTSAccountGate):
		return ErrNeedLogin("当前番茄账号暂未开放逐句流式合成，请使用整章官方朗读")
	case errors.Is(err, fq.ErrNoChapterAudio):
		// The client streams such a chapter instead (POST .../audio/stream).
		return &Error{Status: http.StatusNotFound, Code: "no_chapter_audio", Message: "这一章暂无该音色的整章音频", Action: ActionNone}
	case errors.Is(err, fq.ErrNotFound), errors.Is(err, fq.ErrNoAudioProduct), errors.Is(err, fq.ErrToneNotFound):
		return errNotFound(err.Error())
	default:
		return ErrUpstream(err)
	}
}

// AudioTones returns the book-level official AI reading tone catalog.
func (f *fanqieMode) AudioTones(ctx context.Context, bookID string) (FanqieAudioTones, error) {
	bookID = strings.TrimSpace(bookID)
	if bookID == "" {
		return FanqieAudioTones{}, errBadRequest("缺少 book")
	}
	info, err := f.svc.AudioToneInfo(ctx, bookID)
	if err != nil {
		return FanqieAudioTones{}, fqAudioError(err)
	}
	defaultToneID := fq.DefaultAudioToneID
	if t, ok := fq.ResolveAudioTone(info.TTSTones, fq.DefaultAudioToneID); ok {
		defaultToneID = t.ID
	}
	tones := make([]FanqieAudioTone, 0, len(info.TTSTones))
	for _, t := range info.TTSTones {
		tones = append(tones, FanqieAudioTone{
			ID:          t.ID,
			Title:       t.Title,
			DisplayName: t.DisplayName(),
			Description: t.Description,
			Badge:       t.Badge,
			MultiTone:   t.IsMultiTone,
			Gender:      t.Gender,
		})
	}
	return FanqieAudioTones{
		BookID:        firstNonEmptyString(info.BookID, bookID),
		DefaultToneID: defaultToneID,
		TTSStatus:     info.TTSStatus,
		Tones:         tones,
	}, nil
}

func (f *fanqieMode) exposeAudioPlay(ctx context.Context, scope *PlayScope, bookID, itemID string, info *fq.AudioPlayInfo) (FanqieAudioPlay, error) {
	opts := media.StreamOptions{
		Client:     f.svc.MediaClient(),
		DecryptKey: info.DecryptKey,
	}
	if info.BackupURL != "" && info.BackupURL != info.MainURL {
		opts.FallbackSources = []string{info.BackupURL}
	}
	if info.Loudness != 0 || info.Peak != 0 {
		opts.Loudness = media.NewLoudnessMeta(info.Loudness, info.Peak)
	}
	streamURL, err := scope.Stream(ctx, info.MainURL, opts, true)
	if err != nil {
		return FanqieAudioPlay{}, err
	}
	out := FanqieAudioPlay{
		SessionID:  scope.id,
		BookID:     firstNonEmptyString(info.BookID, bookID),
		ItemID:     firstNonEmptyString(info.ItemID, itemID),
		ToneID:     info.ToneID,
		ToneTitle:  info.ToneTitle,
		StreamURL:  streamURL,
		DurationMS: info.Duration.Milliseconds(),
		Codec:      info.Codec,
		Bitrate:    info.Bitrate,
		Size:       info.Size,
	}
	if !info.ExpiresAt.IsZero() {
		exp := info.ExpiresAt.UTC()
		out.ExpiresAt = &exp
	}
	return out, nil
}

// AudioPlay resolves one chapter's official AI reading audio stream and
// exposes it through scope's loopback proxy (handling CENC-AES-CTR decryption).
func (f *fanqieMode) AudioPlay(ctx context.Context, scope *PlayScope, bookID, itemID string, toneID int64) (FanqieAudioPlay, error) {
	bookID = strings.TrimSpace(bookID)
	itemID = strings.TrimSpace(itemID)
	if bookID == "" || itemID == "" {
		return FanqieAudioPlay{}, errBadRequest("缺少 book 或 item")
	}
	reqToneID := toneID
	if reqToneID <= 0 {
		reqToneID = fq.DefaultAudioToneID
	}
	tpCh := make(chan *fq.AudioTimePointSet, 1)
	tpCtx, tpCancel := context.WithTimeout(ctx, 2*time.Second)
	defer tpCancel()
	go func() {
		set, err := f.svc.AudioTimePoints(tpCtx, bookID, itemID, reqToneID)
		if err != nil {
			tpCh <- nil
			return
		}
		tpCh <- set
	}()

	info, err := f.svc.AudioPlayInfo(ctx, bookID, itemID, toneID)
	if err != nil {
		return FanqieAudioPlay{}, fqAudioError(err)
	}
	out, err := f.exposeAudioPlay(ctx, scope, bookID, itemID, info)
	if err != nil {
		return FanqieAudioPlay{}, err
	}

	resolvedBook := firstNonEmptyString(info.BookID, bookID)
	if info.ToneID == reqToneID {
		select {
		case set := <-tpCh:
			out.ParaStartMS = extractFanqieParaStartMS(resolvedBook, set)
		case <-time.After(300 * time.Millisecond):
		case <-ctx.Done():
		}
	} else if info.ToneID > 0 {
		fbCtx, fbCancel := context.WithTimeout(ctx, 300*time.Millisecond)
		set, err := f.svc.AudioTimePoints(fbCtx, bookID, itemID, info.ToneID)
		fbCancel()
		if err == nil {
			out.ParaStartMS = extractFanqieParaStartMS(resolvedBook, set)
		}
	}
	return out, nil
}

func extractFanqieParaStartMS(bookID string, tp *fq.AudioTimePointSet) map[int]int64 {
	if tp == nil || len(tp.Points) == 0 {
		return nil
	}
	if tp.AudioBookID != "" && tp.AudioBookID != strings.TrimSpace(bookID) {
		return nil
	}
	out := make(map[int]int64, len(tp.Points))
	for _, pt := range tp.Points {
		if pt.Para < 0 || pt.StartTimeMS < 0 {
			continue
		}
		if _, exists := out[pt.Para]; !exists {
			out[pt.Para] = pt.StartTimeMS
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// AudioStream drives one paginated poll of Fanqie's logged-in streaming TTS
// endpoint and proxies each returned segment (or off-audio fallback) through
// scope's loopback media server.
func (f *fanqieMode) AudioStream(ctx context.Context, scope *PlayScope, req FanqieAudioStreamRequest) (FanqieAudioStream, error) {
	bookID := strings.TrimSpace(req.BookID)
	itemID := strings.TrimSpace(req.ItemID)
	if bookID == "" || itemID == "" {
		return FanqieAudioStream{}, errBadRequest("缺少 bookId 或 itemId")
	}
	if req.ToneID < 0 {
		return FanqieAudioStream{}, errBadRequest("toneId 参数无效")
	}
	res, err := f.svc.StreamTTSItem(ctx, fq.StreamTTSRequest{
		BookID:                  bookID,
		ItemID:                  itemID,
		ToneID:                  req.ToneID,
		TaskID:                  strings.TrimSpace(req.TaskID),
		StartPoint:              req.StartPoint,
		StartPointV2:            req.StartPointV2,
		IsLocalBook:             req.IsLocalBook,
		BlockReaderSentencePart: req.BlockReaderSentencePart,
	})
	if err != nil {
		return FanqieAudioStream{}, fqAudioError(err)
	}
	out := FanqieAudioStream{
		SessionID:           scope.id,
		BookID:              firstNonEmptyString(res.BookID, bookID),
		ItemID:              firstNonEmptyString(res.ItemID, itemID),
		ToneID:              res.ToneID,
		ToneTitle:           res.ToneTitle,
		Segments:            []FanqieAudioStreamSegment{},
		NotSupportAudioSync: res.NotSupportAudioSync,
	}
	if res.OffAudio != nil {
		off, err := f.exposeAudioPlay(ctx, scope, out.BookID, out.ItemID, res.OffAudio)
		if err != nil {
			return FanqieAudioStream{}, err
		}
		out.OffAudio = &off
	}
	if sa := res.StreamAudio; sa != nil {
		out.TaskID = sa.TaskID
		out.IsEnd = sa.IsEnd
		out.Status = sa.Status
		out.ReqGapMS = sa.ReqGapMS
		out.PredictDurationMS = sa.PredictAudioDurationMS
		if len(sa.Segments) > 0 {
			out.Segments = make([]FanqieAudioStreamSegment, 0, len(sa.Segments))
		}
		segOpts := media.StreamOptions{
			Client:     f.svc.MediaClient(),
			DecryptKey: sa.DecryptKey,
		}
		for _, seg := range sa.Segments {
			segURL := strings.TrimSpace(seg.URL)
			if segURL == "" {
				continue
			}
			proxied, err := scope.CachedStream(ctx, segURL, segURL, segOpts, true)
			if err != nil {
				return FanqieAudioStream{}, err
			}
			item := FanqieAudioStreamSegment{
				PartNo:            seg.PartNo,
				SentenceIndex:     seg.SentenceIndex,
				DurationMS:        seg.DurationMS,
				PredictDurationMS: seg.PredictDurationMS,
				StreamURL:         proxied,
			}
			if sp := seg.SentencePart; sp != nil {
				item.ParaIndex = sp.ParaIndex
				item.HasParaIndex = sp.HasParaIndex
				item.StartOffset = sp.StartOffset
				item.EndOffset = sp.EndOffset
				item.Text = sp.Text
			}
			out.Segments = append(out.Segments, item)
		}
	}
	if res.UserSelectPoint != nil {
		out.StartSentenceIndex = res.UserSelectPoint.TTSSentenceIndex
	}
	return out, nil
}

func (c *Core) fqAudioTones(r *http.Request) (any, error) {
	f, err := c.fanqie()
	if err != nil {
		return nil, err
	}
	return f.AudioTones(r.Context(), r.URL.Query().Get("book"))
}

func (c *Core) fqAudioPlay(r *http.Request) (any, error) {
	f, err := c.fanqie()
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	var toneID int64
	if rawTone := strings.TrimSpace(q.Get("tone")); rawTone != "" {
		v, perr := strconv.ParseInt(rawTone, 10, 64)
		if perr != nil || v < 0 {
			return nil, errBadRequest("tone 参数无效")
		}
		toneID = v
	}
	scope := newScope(c.env)
	res, err := f.AudioPlay(r.Context(), scope, q.Get("book"), q.Get("item"), toneID)
	if err != nil {
		scope.release()
		return nil, err
	}
	if r.Context().Err() != nil {
		scope.release()
		return nil, r.Context().Err()
	}
	c.addSession(scope, false)
	return res, nil
}

func (c *Core) fqAudioStream(r *http.Request) (any, error) {
	var req FanqieAudioStreamRequest
	if err := decodeBody(r, &req); err != nil {
		return nil, err
	}
	f, err := c.fanqie()
	if err != nil {
		return nil, err
	}
	scope := c.sessionScope(req.SessionID)
	created := false
	if scope == nil {
		scope = newScope(c.env)
		created = true
	}
	res, err := f.AudioStream(r.Context(), scope, req)
	if err != nil {
		if created {
			scope.release()
		}
		return nil, err
	}
	if r.Context().Err() != nil {
		if created {
			scope.release()
		}
		return nil, r.Context().Err()
	}
	if created {
		c.addSession(scope, false)
	} else if scope.isReleased() {
		return nil, errScopeReleased
	}
	return res, nil
}

// chapterServer conformance (server.go generic chapter endpoints).
var _ chapterServer = (*fanqieMode)(nil)

func withFanqieBackground(ctx context.Context, promote <-chan struct{}) context.Context {
	return fq.WithBackground(ctx, promote)
}

func (f *fanqieMode) catalogContentMode() Mode { return ModeFanqie }

func (f *fanqieMode) previewAccount(channel string) (string, bool) {
	switch channel {
	case fqChDiscover, "hot", "publication", "category", "charts", fqChRank:
	default:
		return "", false
	}
	st := f.svc.AuthStatus()
	if st.Expired {
		return "", false
	}
	if st.Authenticated {
		if st.UserID == "" {
			return "", false
		}
		return st.UserID, true
	}
	return "", true
}

func (f *fanqieMode) publicRecommendationFeed(ctx context.Context, q FeedQuery) (FeedPage, error) {
	if q.Channel != fqChDiscover || q.Cursor != "" || len(q.Filter) != 0 {
		return FeedPage{}, errBadRequest("该频道不支持公开推荐")
	}
	ctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	rows, err := f.svc.RecommendationPreview(ctx)
	if err != nil {
		return FeedPage{}, err
	}
	return FeedPage{Items: f.bookCards(rows)}, nil
}

func (f *fanqieMode) freshCover(ctx context.Context, id, old string) string {
	if fq.ValidateStrictID(id) != nil {
		return ""
	}
	if it, ok := f.svc.GetShelfItem(fq.BuiltinSourceID, id); ok && it.CoverURL != "" && it.CoverURL != old && !expiredCover(it.CoverURL) {
		return it.CoverURL
	}
	return f.svc.BatchBookCover(ctx, id)
}

func (f *fanqieMode) detailCover(ctx context.Context, id, raw string) string {
	return f.svc.BookDetailCover(ctx, id, raw)
}

func (f *fanqieMode) rememberBookCover(id, old, fresh string) {
	f.svc.RememberBookCover(id, old, fresh)
}

type bookContent struct {
	Book     fq.BookDetail
	CoverKey string
}

func (f *fanqieMode) detailContent(ctx context.Context, id string) (bookContent, error) {
	return catalogContent(ctx, f.e, f, "fanqie-book", id, 30*time.Minute, func() (bookContent, error) {
		b, err := f.book(ctx, id)
		return bookContent{b, coverCacheKey(ModeFanqie, id, b.CoverURL)}, err
	}, func(v bookContent) bool { return v.Book.BookID == id && v.Book.Title != "" }, func(v bookContent) bookContent {
		b := v.Book
		// Directory, reading state and signed image/font URLs have separate lifetimes.
		v.Book = fq.BookDetail{BookSummary: fq.BookSummary{BookID: b.BookID, Title: b.Title, Author: b.Author,
			Abstract: b.Abstract, Category: b.Category, CreationStatus: b.CreationStatus, Score: b.Score,
			WordCount: b.WordCount, ChapterCount: b.ChapterCount}, Status: b.Status}
		return v
	})
}

func (f *fanqieMode) catalogDirectory(ctx context.Context, id string) (fq.Directory, error) {
	return catalogContent(ctx, f.e, f, "fanqie-directory", id, 10*time.Minute,
		func() (fq.Directory, error) { return f.directory(ctx, id) },
		func(v fq.Directory) bool {
			return (v.BookID == "" || v.BookID == id) && len(v.Chapters) > 0 && v.SourceName != fq.SourceWeb
		},
		func(v fq.Directory) fq.Directory {
			d := fq.Directory{BookID: id, SourceName: v.SourceName, Chapters: make([]fq.ChapterMeta, len(v.Chapters))}
			for i, ch := range v.Chapters {
				d.Chapters[i] = fq.ChapterMeta{ItemID: ch.ItemID, Title: ch.Title, Locked: ch.Locked}
			}
			return d
		})
}
