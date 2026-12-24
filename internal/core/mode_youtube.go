package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"douyin/internal/hub"
	"douyin/internal/media"
	"douyin/internal/netproxy"
	"douyin/internal/ttlcache"
	"douyin/internal/yt"
)

func init() { constructors[ModeYouTube] = newYTMode }

// newYTService builds the YouTube client; tests swap in a fake.
var newYTService = func(cfg yt.Config) yt.Service { return yt.New(cfg) }

// ytAccounts and ytWatchLater are what MyYouTube uses of *yt.Client beyond
// yt.Service, whose other implementations (the desktop's fakes) lack them.
type ytAccounts interface {
	Accounts() []yt.SavedAccount
	SwitchAccount(id string) error
	RemoveAccount(id string) error
}

type ytWatchLater interface {
	RemoveFromWatchLater(ctx context.Context, videoID string) error
}

const ytTimeout = 25 * time.Second

// ytMode is MyYouTube: yt's InnerTube client, signing through ytSigner.
type ytMode struct {
	base
	e      *env
	svc    yt.Service
	sign   *ytSigner
	stream func(*PlayScope, context.Context, string, media.StreamOptions, bool) (string, error)

	allowAV1, preferH264 bool
	indexedWebMAudio     bool

	mu       sync.Mutex
	windows  map[string]ytWindowCursor
	devCodes map[string]string               // QR session → device code
	comments *ttlcache.Cache[string, string] // video → its comments' first token
	replies  *ttlcache.Cache[string, string] // comment ID → its replies' first token
}

func newYTMode(e *env) (adapter, error) {
	av1 := media.SupportsAV1Hardware() || (e.applePlayback && e.appleAV1)
	cfg := yt.Config{
		ProfileDir:        e.profileDir, // where a companion's youtube-session.json lands
		ProxyURL:          strings.TrimSpace(e.settings.Get().ProxyURL),
		AllowAV1:          av1,
		PreferH264:        !av1,
		DirectAudioCodecs: e.androidAudioCodecs,
	}
	for _, limit := range e.androidVideoLimits {
		if limit.Height > 1080 {
			cfg.DirectHeight = func(formats []yt.Format) int {
				var audio *yt.Format
				if len(e.androidAudioCodecs) > 0 {
					audio, _ = yt.PickAudioWithQuality(formats, "", "", e.androidAudioCodecs)
				}
				if audio == nil {
					_, audio = yt.PickFormatsWithAudio(formats, 0, "", false, false)
				}
				video, _ := directVideo(formats, 0, 0, false, audio != nil, e.androidVideoLimits)
				if video == nil {
					return 0
				}
				return video.Res()
			}
			break
		}
	}
	svc := newYTService(cfg)
	return &ytMode{
		e: e, svc: svc, sign: newYTSigner(e, svc), stream: (*PlayScope).Stream,
		allowAV1: av1, preferH264: !av1,
		indexedWebMAudio: e.applePlayback && runtime.GOOS == "ios",
		devCodes:         map[string]string{},
	}, nil
}

func (m *ytMode) Info(context.Context) ModeInfo {
	return ModeInfo{Ready: true, SignedIn: m.svc.HasSession(), NeedsProxy: noOverseasProxy(m.e)}
}

// noOverseasProxy tells whether neither the settings nor the system give a
// proxy, which YouTube and TikTok need from China.
func noOverseasProxy(e *env) bool {
	return strings.TrimSpace(e.settings.Get().ProxyURL) == "" && netproxy.System("https") == nil
}

// overseasErr is err as the TV should hear it: a site out of reach with no
// proxy set asks for one.
func overseasErr(e *env, site string, err error) error {
	if err == nil {
		return nil
	}
	var ce *Error
	if errors.As(err, &ce) {
		return err
	}
	if isNetFailure(err) && noOverseasProxy(e) {
		return ErrNeedProxy(site + " 连不上：请在设置里填写海外代理，或在电视系统里打开代理")
	}
	return err
}

// isNetFailure tells a connection that failed (refused, reset, DNS, timed
// out) from a site that answered.
func isNetFailure(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	var op *net.OpError
	var dns *net.DNSError
	var ne net.Error
	return errors.As(err, &op) || errors.As(err, &dns) || errors.Is(err, io.ErrUnexpectedEOF) ||
		(errors.As(err, &ne) && ne.Timeout())
}

func (m *ytMode) err(err error) error {
	if errors.Is(err, yt.ErrNeedLogin) {
		return ErrNeedLogin("请先登录 YouTube 账号")
	}
	return overseasErr(m.e, "YouTube", err)
}

var ytChannels = []ChannelTab{
	{ID: "home", Title: "首页", Kind: "grid"},
	{ID: "subs", Title: "订阅", Kind: "grid"},
	{ID: "music", Title: "音乐", Kind: "grid"},
	{ID: "news", Title: "新闻", Kind: "grid"},
	{ID: "courses", Title: "课程", Kind: "grid"},
	{ID: "sports", Title: "体育", Kind: "grid"},
	{ID: "live", Title: "直播", Kind: "live"},
	{ID: "library", Title: "媒体库", Kind: "mine"},
}

// ytTopics maps a topic channel to its YouTube channel (yt.ExploreChannels).
var ytTopics = map[string]string{
	"music": yt.ExploreChannels[0].ID, "news": yt.ExploreChannels[1].ID,
	"courses": yt.ExploreChannels[2].ID, "sports": yt.ExploreChannels[3].ID,
	"live": yt.LiveChannelID,
}

// ytLibrary is 媒体库's shelves, each a library feed.
var ytLibrary = []struct{ id, title string }{
	{yt.BrowseHistory, "观看记录"}, {yt.BrowseWatchLater, "稍后观看"}, {yt.BrowseLiked, "赞过的视频"},
}

func (m *ytMode) Channels(context.Context) ([]ChannelTab, error) { return ytChannels, nil }

func (m *ytMode) Feed(ctx context.Context, q FeedQuery) (FeedPage, error) {
	ctx, cancel := context.WithTimeout(ctx, ytTimeout)
	defer cancel()
	var fetch func(context.Context, string) (yt.FeedPage, error)
	switch ch := q.Channel; ch {
	case "", "home":
		fetch = m.svc.Home
	case "subs":
		if !m.svc.HasSession() {
			return FeedPage{}, ErrNeedLogin("登录 YouTube 后查看订阅")
		}
		if subCh := strings.TrimSpace(q.Filter.Get("channel")); subCh != "" {
			return m.authorFeed(ctx, subCh, q.Cursor)
		}
		return m.subscriptionsFeed(ctx, q.Cursor)
	case "library":
		return m.library(ctx, q.Cursor)
	default:
		if id, ok := strings.CutPrefix(ch, "author:"); ok {
			return m.authorFeed(ctx, strings.TrimSpace(id), q.Cursor)
		}
		id, ok := ytTopics[ch]
		if !ok {
			return FeedPage{}, errNotFound("YouTube 没有这个频道：" + ch)
		}
		fetch = func(ctx context.Context, cont string) (yt.FeedPage, error) { return m.svc.TopicFeed(ctx, id, cont) }
	}
	p, err := fetch(ctx, q.Cursor)
	if err != nil {
		return FeedPage{}, m.err(err)
	}
	// Topic shelves may repeat a video within the same response. Both
	// clients use the video ID to measure the visible range and anchor.
	items := appendUniqueCards(nil, m.cards(p.Items))
	nextCont := p.Continuation
	// On the first page, top up once if a single InnerTube slice is sparse so
	// wide TV and desktop grids open with enough cards while keeping paging intact.
	if q.Cursor == "" && len(items) < 16 && nextCont != "" {
		if p2, err2 := fetch(ctx, nextCont); err2 == nil {
			items = appendUniqueCards(items, m.cards(p2.Items))
			nextCont = p2.Continuation
		}
	}
	return FeedPage{Items: items, NextCursor: nextCont, HasMore: nextCont != ""}, nil
}

func appendUniqueCards(base, extra []MediaCard) []MediaCard {
	seen := make(map[string]bool, len(base)+len(extra))
	for _, c := range base {
		seen[c.ID] = true
	}
	out := append(make([]MediaCard, 0, len(base)+len(extra)), base...)
	for _, c := range extra {
		if c.ID != "" && !seen[c.ID] {
			seen[c.ID] = true
			out = append(out, c)
		}
	}
	return out
}

func (m *ytMode) subscriptionsFeed(ctx context.Context, cursor string) (FeedPage, error) {
	if cursor != "" {
		p, err := m.svc.Subscriptions(ctx, cursor)
		if err != nil {
			return FeedPage{}, m.err(err)
		}
		return FeedPage{Items: m.cards(p.Items), NextCursor: p.Continuation, HasMore: p.Continuation != ""}, nil
	}
	var (
		page     yt.FeedPage
		pageErr  error
		channels []yt.SubscribedChannel
		wg       sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		page, pageErr = m.svc.Subscriptions(ctx, "")
	}()
	if lister, ok := m.svc.(yt.SubscriptionChannelLister); ok {
		wg.Add(1)
		go func() {
			defer wg.Done()
			channels, _ = lister.SubscribedChannels(ctx)
		}()
	}
	wg.Wait()
	if pageErr != nil {
		return FeedPage{}, m.err(pageErr)
	}
	items := m.cards(page.Items)
	nextCont := page.Continuation
	if len(items) < 16 && nextCont != "" {
		if p2, err2 := m.svc.Subscriptions(ctx, nextCont); err2 == nil {
			items = appendUniqueCards(items, m.cards(p2.Items))
			nextCont = p2.Continuation
		}
	}
	channelCards := m.subscribedChannelCards(channels, page.Items)
	out := FeedPage{Items: items, NextCursor: nextCont, HasMore: nextCont != ""}
	if len(channelCards) > 0 {
		out.Shelves = []Shelf{{
			ID:     "yt_channels",
			Title:  "订阅频道",
			Aspect: Aspect1x1,
			Items:  channelCards,
		}}
	}
	return out, nil
}

func (m *ytMode) subscribedChannelCards(channels []yt.SubscribedChannel, fallbackVideos []yt.Video) []MediaCard {
	seen := make(map[string]bool, len(channels)+len(fallbackVideos))
	out := make([]MediaCard, 0, len(channels))
	for _, ch := range channels {
		if ch.ID == "" || ch.Title == "" || seen[ch.ID] {
			continue
		}
		seen[ch.ID] = true
		extra := map[string]any{
			"kind":   "user",
			"hasNew": ch.HasNew,
			"isLive": ch.IsLive,
		}
		if ch.SubCountText != "" {
			extra["subCount"] = ch.SubCountText
		}
		out = append(out, MediaCard{
			Source:      ModeYouTube,
			ID:          "user:" + ch.ID,
			Title:       ch.Title,
			Author:      ch.Title,
			AuthorID:    ch.ID,
			Subtitle:    ch.SubCountText,
			Cover:       m.imageURL(ch.Avatar),
			CoverFormat: "auto",
			Aspect:      Aspect1x1,
			IsLive:      ch.IsLive,
			Extra:       extra,
		})
	}
	// If InnerTube guide/FEchannels returned nothing (e.g. restricted client),
	// derive channels from the subscription video stream so the rail is still useful.
	if len(out) == 0 {
		for _, v := range fallbackVideos {
			if v.ChannelID == "" || v.Author == "" || seen[v.ChannelID] {
				continue
			}
			seen[v.ChannelID] = true
			out = append(out, MediaCard{
				Source:      ModeYouTube,
				ID:          "user:" + v.ChannelID,
				Title:       v.Author,
				Author:      v.Author,
				AuthorID:    v.ChannelID,
				Cover:       m.imageURL(v.AuthorAvatar),
				CoverFormat: "auto",
				Aspect:      Aspect1x1,
				Extra: map[string]any{
					"kind":   "user",
					"hasNew": true,
				},
			})
		}
	}
	return out
}

// authorFeed is a channel's videos, with the channel as the first page's hero.
func (m *ytMode) authorFeed(ctx context.Context, channelID, cursor string) (FeedPage, error) {
	if channelID == "" {
		return FeedPage{}, errBadRequest("缺少作者 ID")
	}
	ch, err := m.svc.Channel(ctx, channelID, cursor)
	if err != nil {
		return FeedPage{}, m.err(err)
	}
	out := FeedPage{Items: m.cards(ch.Videos), NextCursor: ch.Continuation, HasMore: ch.Continuation != ""}
	if cursor == "" {
		id := firstNonEmptyString(ch.ID, channelID)
		extra := creatorExtra(ch.Subscribed, m.svc.HasSession(), ch.Description, ch.SubCountText, 0, 0)
		extra["handle"] = ch.Handle
		out.Hero = authorHero(m.e, ModeYouTube, id, ch.Name, ch.Avatar, joinNonEmpty(" · ", ch.Handle, ch.SubCountText), extra)
	}
	return out, nil
}

// library is 媒体库: its three shelves, or with a shelf's cursor
// ("<browseID>|<continuation>") the next page of that shelf.
func (m *ytMode) library(ctx context.Context, cursor string) (FeedPage, error) {
	if !m.svc.HasSession() {
		return FeedPage{}, ErrNeedLogin("登录 YouTube 后查看媒体库")
	}
	if bid, cont, ok := strings.Cut(cursor, "|"); ok {
		p, err := m.svc.LibraryFeed(ctx, bid, cont)
		if err != nil {
			return FeedPage{}, m.err(err)
		}
		next := ""
		if p.Continuation != "" {
			next = bid + "|" + p.Continuation
		}
		return FeedPage{Items: m.cards(p.Items), NextCursor: next, HasMore: next != ""}, nil
	}
	shelves := make([]Shelf, len(ytLibrary))
	errs := make([]error, len(ytLibrary))
	var wg sync.WaitGroup
	for i, l := range ytLibrary {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := m.svc.LibraryFeed(ctx, l.id, "")
			errs[i] = err
			sh := Shelf{ID: l.id, Title: l.title, Aspect: Aspect16x9, Items: m.cards(p.Items)}
			if p.Continuation != "" {
				sh.HasMore, sh.Cursor = true, l.id+"|"+p.Continuation
			}
			shelves[i] = sh
		}()
	}
	wg.Wait()
	out := FeedPage{Items: []MediaCard{}}
	for i, sh := range shelves {
		if errs[i] == nil {
			out.Shelves = append(out.Shelves, sh)
		}
	}
	if len(out.Shelves) == 0 {
		return FeedPage{}, m.err(errs[0])
	}
	return out, nil
}

func (m *ytMode) cards(vs []yt.Video) []MediaCard {
	out := make([]MediaCard, 0, len(vs))
	for _, v := range vs {
		if v.ID != "" {
			out = append(out, m.card(v))
		}
	}
	return out
}

func (m *ytMode) imageURL(raw string) string {
	if raw == "" || m.e == nil {
		return raw
	}
	return m.e.ImageURL(ModeYouTube, raw)
}

func (m *ytMode) card(v yt.Video) MediaCard {
	extra := map[string]any{}
	if v.AuthorAvatar != "" {
		extra["authorAvatar"] = m.imageURL(v.AuthorAvatar)
	}
	if v.ViewText != "" {
		extra["viewCount"] = v.ViewText
	}
	if v.PublishText != "" {
		extra["pubTime"] = v.PublishText
	}
	c := MediaCard{
		Source: ModeYouTube, ID: v.ID, Title: v.Title, Author: v.Author, AuthorID: v.ChannelID,
		Subtitle: joinNonEmpty(" · ", v.ViewText, v.PublishText),
		Cover:    m.e.mediaCoverURL(ModeYouTube, v.ID, v.Cover, v.IsLive), CoverFormat: "auto", Aspect: Aspect16x9,
		Badge: v.DurationText, DurationSec: v.DurationSec, IsLive: v.IsLive, IsVertical: v.IsShort,
		Extra: extra,
	}
	if v.IsLive {
		c.Badge = "直播"
	}
	if v.IsShort {
		c.Aspect = Aspect9x16
	}
	return c
}

func joinNonEmpty(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

func (m *ytMode) Detail(ctx context.Context, q DetailQuery) (Detail, error) {
	ctx, cancel := context.WithTimeout(ctx, ytTimeout)
	defer cancel()
	chID, _ := q.Extra["channelId"].(string)
	d, err := m.svc.WatchDetail(ctx, q.ID, chID, true)
	if err != nil {
		return Detail{}, m.err(err)
	}
	if d.ID == "" {
		d.ID = q.ID
	}
	m.noteComments(d.ID, d.CommentsToken)
	card := m.card(d.Video)
	if d.SubCountText != "" {
		card.Extra["authorFans"] = d.SubCountText
	}
	if likes := parseCountText(d.LikesText); likes > 0 {
		card.Extra["likeCount"] = likes
	}
	signed := m.svc.HasSession()
	var tags []string
	for _, ch := range d.Chapters {
		tags = append(tags, ch.Title)
	}
	routes := []Route{{ID: "route-0", Name: "YouTube", Episodes: []Episode{{
		ID: d.ID, Title: d.Title, DurationSec: d.DurationSec, Extra: map[string]any{},
	}}}}
	if len(d.Playlist.Items) > 1 {
		plEps := make([]Episode, 0, len(d.Playlist.Items))
		for i, item := range d.Playlist.Items {
			plEps = append(plEps, Episode{
				Index: i, ID: item.ID, Title: adaptFirst(item.Title, fmt.Sprintf("第%d集", i+1)),
				DurationSec: item.DurationSec, Extra: map[string]any{},
			})
		}
		plTitle := adaptFirst(d.Playlist.Title, "播放列表")
		card.Extra["seasonTitle"] = plTitle
		routes = append(routes, Route{ID: "season", Name: "合集·" + plTitle, Episodes: plEps})
	}
	return Detail{
		Card: card, Description: d.FullDescription, Tags: tags, Year: d.PublishText,
		Routes:     routes,
		Related:    m.cards(d.Related),
		CanCollect: signed, CanFollow: signed && d.ChannelID != "", Followed: d.Subscribed,
	}, nil
}

func (m *ytMode) noteComments(id, token string) {
	if token == "" {
		return
	}
	m.mu.Lock()
	if m.comments == nil {
		m.comments = ttlcache.New[string, string](200, 0)
	}
	m.comments.Set(id, token)
	m.mu.Unlock()
}

func (m *ytMode) noteReplyToken(commentID, token string) {
	if commentID == "" || token == "" {
		return
	}
	m.mu.Lock()
	if m.replies == nil {
		m.replies = ttlcache.New[string, string](500, 0)
	}
	m.replies.Set(commentID, token)
	m.mu.Unlock()
}

func (m *ytMode) Comments(ctx context.Context, id, cursor string) (CommentPage, error) {
	ctx, cancel := context.WithTimeout(ctx, ytTimeout)
	defer cancel()
	token := cursor
	if token == "" {
		m.mu.Lock()
		token, _ = m.comments.Get(id)
		m.mu.Unlock()
		if token == "" {
			d, err := m.svc.WatchDetail(ctx, id, "", true)
			if err != nil {
				return CommentPage{}, m.err(err)
			}
			token = d.CommentsToken
			m.noteComments(id, token)
		}
		if token == "" {
			return CommentPage{Items: []Comment{}}, nil
		}
	}
	p, err := m.svc.Comments(ctx, token)
	if err != nil {
		return CommentPage{}, m.err(err)
	}
	out := CommentPage{
		Items:      make([]Comment, 0, len(p.Items)),
		Total:      parseCountText(p.TotalText),
		NextCursor: p.Continuation,
		HasMore:    p.Continuation != "",
	}
	for _, c := range p.Items {
		m.noteReplyToken(c.ID, c.ReplyToken)
		out.Items = append(out.Items, Comment{
			ID: c.ID, Author: c.Author, Avatar: m.imageURL(c.Avatar), Text: c.Text,
			TimeText: c.TimeText, LikeCount: parseCountText(c.Likes), ReplyCount: int64(c.ReplyCount),
			Pinned: c.Pinned,
		})
	}
	return out, nil
}

func (m *ytMode) CommentReplies(ctx context.Context, _, replyID, cursor string) (CommentPage, error) {
	replyID = strings.TrimSpace(replyID)
	if replyID == "" {
		return CommentPage{}, errBadRequest("缺少 replyId")
	}
	token := strings.TrimSpace(cursor)
	if token == "" {
		m.mu.Lock()
		token, _ = m.replies.Get(replyID)
		m.mu.Unlock()
		if token == "" {
			return CommentPage{Items: []Comment{}}, nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, ytTimeout)
	defer cancel()
	p, err := m.svc.Comments(ctx, token)
	if err != nil {
		return CommentPage{}, m.err(err)
	}
	out := CommentPage{
		Items:      make([]Comment, 0, len(p.Items)),
		NextCursor: p.Continuation,
		HasMore:    p.Continuation != "",
	}
	for _, c := range p.Items {
		out.Items = append(out.Items, Comment{
			ID: c.ID, Author: c.Author, Avatar: m.imageURL(c.Avatar), Text: c.Text,
			TimeText: c.TimeText, LikeCount: parseCountText(c.Likes), ReplyCount: int64(c.ReplyCount),
		})
	}
	return out, nil
}

// parseCountText reads a count as sites print it: 1234, 1.2K, 3.4M, 1.2万.
func parseCountText(s string) int64 {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	mult := 1.0
	for suf, f := range map[string]float64{"K": 1e3, "k": 1e3, "M": 1e6, "B": 1e9, "万": 1e4, "亿": 1e8} {
		if strings.HasSuffix(s, suf) {
			s, mult = strings.TrimSuffix(s, suf), f
			break
		}
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return int64(f * mult)
}

func (m *ytMode) Search(ctx context.Context, q, cursor string) (SearchSection, error) {
	ctx, cancel := context.WithTimeout(ctx, ytTimeout)
	defer cancel()
	var lead []MediaCard
	// A pasted link opens its video first.
	if id := yt.ExtractVideoID(q); id != "" && cursor == "" && strings.Contains(q, "youtu") {
		if d, err := m.svc.WatchDetail(ctx, id, "", true); err == nil {
			if d.ID == "" {
				d.ID = id
			}
			lead = append(lead, m.card(d.Video))
		}
	}
	p, err := m.svc.Search(ctx, q, cursor)
	if err != nil {
		if len(lead) > 0 {
			return SearchSection{Items: lead}, nil
		}
		return SearchSection{}, m.err(err)
	}
	return SearchSection{Items: append(lead, m.cards(p.Items)...), NextCursor: p.Continuation}, nil
}

func (m *ytMode) Suggest(ctx context.Context, q string) ([]string, error) {
	return m.svc.Suggest(ctx, q)
}

func (m *ytMode) Image(ctx context.Context, raw string) ([]byte, string, bool, error) {
	if _, real := m.svc.(*yt.Client); real {
		u := strings.TrimSpace(raw)
		if strings.HasPrefix(u, "//") {
			u = "https:" + u
		}
		var proxyURL string
		if m.e != nil && m.e.settings != nil {
			proxyURL = m.e.settings.Get().ProxyURL
		}
		b, ct, err := fetchCheckedImage(ctx, u, map[string]string{
			"User-Agent": yt.DefaultUA,
		}, false, true, proxyURL)
		if err != nil {
			return nil, "", false, err
		}
		return b, ct, true, nil
	}
	b, err := m.svc.Image(ctx, raw)
	if err != nil {
		return nil, "", false, m.err(err)
	}
	return b, "", true, nil
}

func (m *ytMode) Play(ctx context.Context, scope *PlayScope, req PlayRequest) (PlaySession, error) {
	id := yt.ExtractVideoID(req.ID)
	if id == "" {
		id = req.ID
	}
	wctx, cancel := context.WithTimeout(ctx, ytTimeout)
	ws, err := m.svc.Watch(wctx, id)
	cancel()
	if err != nil {
		// Try WatchDirect if WEB watch failed and no companion can sign.
		if !m.sign.canSign() {
			if dw, ok := m.svc.(yt.DirectWatcher); ok {
				dctx, dcancel := context.WithTimeout(ctx, ytTimeout)
				dws, dHdrs, derr := dw.WatchDirect(dctx, id)
				dcancel()
				if derr == nil && dws != nil && dws.PlayabilityErr == "" {
					return m.playDirectSession(ctx, scope, req, id, dws, dws, dHdrs)
				}
			}
		}
		return PlaySession{}, m.err(err)
	}
	if ws.VideoID == "" {
		ws.VideoID = id
	}
	if ws.PlayabilityErr != "" {
		// WEB /watch may hit a bot check while mobile InnerTube succeeds.
		if !m.sign.canSign() {
			if dw, ok := m.svc.(yt.DirectWatcher); ok {
				dctx, dcancel := context.WithTimeout(ctx, ytTimeout)
				dws, dHdrs, derr := dw.WatchDirect(dctx, id)
				dcancel()
				if derr == nil && dws != nil && dws.PlayabilityErr == "" {
					return m.playDirectSession(ctx, scope, req, id, ws, dws, dHdrs)
				}
			}
		}
		if ws.NeedSignIn {
			if yt.IsBotCheckReason(ws.PlayabilityErr) {
				return PlaySession{}, &Error{Status: http.StatusForbidden, Code: "youtube_verification", Action: ActionProxy,
					Message: "YouTube 要求验证当前网络。请换一个代理节点后重试，重复扫码登录无法完成此验证。"}
			}
			if m.svc.HasSession() {
				return PlaySession{}, ErrUnsupported("YouTube 网页播放器限制了此视频：" + ws.PlayabilityErr)
			}
			return PlaySession{}, ErrNeedLogin("YouTube 提示：" + ws.PlayabilityErr)
		}
		return PlaySession{}, ErrUnsupported("YouTube 提示：" + ws.PlayabilityErr)
	}
	if !ws.IsLive && !m.sign.canSign() {
		if dw, ok := m.svc.(yt.DirectWatcher); ok {
			dctx, dcancel := context.WithTimeout(ctx, ytTimeout)
			dws, dHdrs, derr := dw.WatchDirect(dctx, id)
			dcancel()
			if derr == nil && dws != nil && dws.PlayabilityErr == "" {
				return m.playDirectSession(ctx, scope, req, id, ws, dws, dHdrs)
			}
		}
	}
	if req.VideoCodec != "" && len(m.e.androidVideoLimits) > 0 {
		// A companion or manifest cannot guarantee the requested replacement.
		return PlaySession{}, ErrUnsupported("无法获取备用编码的直连视频")
	}
	d := ws.Detail
	m.noteComments(id, d.CommentsToken)
	signed := m.svc.HasSession()
	s := PlaySession{
		ID: id, Title: d.Title, Author: d.Author, AuthorID: d.ChannelID,
		AuthorAvatar: m.imageURL(d.AuthorAvatar), Cover: m.e.mediaCoverURL(ModeYouTube, d.ID, d.Cover, ws.IsLive),
		IsLive: ws.IsLive, IsVertical: d.IsShort, AspectRatio: 16.0 / 9, DurationSec: d.DurationSec,
		Subtitle: joinNonEmpty(" · ", d.ViewText, d.PublishText),
		Actions: PlayActions{
			CanLike: signed, Liked: d.Liked, CanCollect: signed, CanFollow: signed && d.ChannelID != "",
			Followed: d.Subscribed, LikeCount: parseCountText(d.LikesText),
		},
		Qualities: []Quality{}, Routes: []RouteRef{}, Episodes: []Episode{}, Subtitles: []Subtitle{},
	}
	if !ws.IsLive {
		for i, ch := range d.Chapters {
			end := d.DurationSec
			if i+1 < len(d.Chapters) {
				end = d.Chapters[i+1].StartSec
			}
			s.Chapters = append(s.Chapters, Chapter{Title: ch.Title, StartSec: ch.StartSec, EndSec: end})
		}
	}
	s.setVolumeGain(ws.Loudness)
	opts := media.StreamOptions{Headers: m.svc.MediaHeaders(), Client: m.svc.MediaClient(), Loudness: ws.Loudness}
	if ws.PlaysHLS() {
		u, err := m.stream(scope, ctx, ws.HLSManifestURL, opts, false)
		if err != nil {
			return PlaySession{}, m.err(err)
		}
		s.StreamURL, s.StreamType = u, "hls"
		return s, nil
	}
	if ws.ServerABRURL == "" || len(ws.UstreamerConfig) == 0 {
		return PlaySession{}, ErrUnsupported("没拿到 YouTube 的播放流（可能是受 DRM 保护或受限的视频）")
	}
	wantH := ytWantHeight(req.Quality, m.e.settings.Get().YouTubeQuality)
	if req.Quality == "" && req.MaxHeight > 0 && (wantH <= 0 || wantH > req.MaxHeight) {
		wantH = req.MaxHeight
	}
	vf, af := yt.PickFormatsWithAudio(ws.Formats, wantH, req.AudioTrack, m.preferH264, m.allowAV1 && (wantH > 1080 || m.e.applePlayback))
	if vf == nil {
		return PlaySession{}, ErrUnsupported("这个视频没有当前设备支持的画质")
	}
	solved, po, err := m.sign.prepare(ctx, ws)
	if err != nil {
		return PlaySession{}, m.err(err)
	}
	opts.SABR = m.sabrSource(ws, vf, af, solved, po)
	u, err := m.stream(scope, ctx, "", opts, !ws.IsLive)
	if err != nil {
		return PlaySession{}, m.err(err)
	}
	s.StreamURL, s.StreamType = u, "hls"
	if vf.Width > 0 && vf.Height > 0 {
		s.AspectRatio = float64(vf.Width) / float64(vf.Height)
		s.IsVertical = vf.Height > vf.Width
	}
	for _, h := range yt.AvailableHeights(ws.Formats, m.allowAV1) {
		s.Qualities = append(s.Qualities, Quality{ID: strconv.Itoa(h), Label: yt.QualityLabel(h, 0), Active: h == vf.Res()})
	}
	s.AudioTracks = ytAudioTracks(ws.Formats, af)
	s.Subtitles = m.subtitles(scope, ws.Subtitles)
	return s, nil
}

// playDirectSession serves a zero-WebView YouTube VOD/live stream from mobile
// InnerTube adaptive MP4 formats (via local fMP4 DASH-to-HLS muxer) or HLS.
func (m *ytMode) playDirectSession(
	ctx context.Context,
	scope *PlayScope,
	req PlayRequest,
	id string,
	meta *yt.WatchSession,
	dws *yt.WatchSession,
	headers map[string]string,
) (PlaySession, error) {
	d := meta.Detail
	if d.Title == "" {
		d = dws.Detail
	} else {
		if d.DurationSec <= 0 {
			d.DurationSec = dws.Detail.DurationSec
		}
		if d.Author == "" {
			d.Author = dws.Detail.Author
		}
		if d.ChannelID == "" {
			d.ChannelID = dws.Detail.ChannelID
		}
		if d.Cover == "" {
			d.Cover = dws.Detail.Cover
		}
		if len(d.Chapters) == 0 {
			d.Chapters = dws.Detail.Chapters
		}
	}
	m.noteComments(id, d.CommentsToken)
	signed := m.svc.HasSession()
	isLive := meta.IsLive || dws.IsLive
	androidVOD := !isLive && len(m.e.androidVideoLimits) > 0 && !scope.muxed
	if req.VideoCodec != "" && !androidVOD {
		return PlaySession{}, ErrUnsupported("当前播放方式不支持切换视频编码")
	}
	s := PlaySession{
		ID: id, Title: d.Title, Author: d.Author, AuthorID: d.ChannelID,
		AuthorAvatar: m.imageURL(d.AuthorAvatar), Cover: m.e.mediaCoverURL(ModeYouTube, d.ID, d.Cover, isLive),
		IsLive: isLive, IsVertical: d.IsShort, AspectRatio: 16.0 / 9, DurationSec: d.DurationSec,
		Subtitle: joinNonEmpty(" · ", d.ViewText, d.PublishText),
		Actions: PlayActions{
			CanLike: signed, Liked: d.Liked, CanCollect: signed, CanFollow: signed && d.ChannelID != "",
			Followed: d.Subscribed, LikeCount: parseCountText(d.LikesText),
		},
		Qualities: []Quality{}, Routes: []RouteRef{}, Episodes: []Episode{}, Subtitles: []Subtitle{},
	}
	if !isLive {
		for i, ch := range d.Chapters {
			end := d.DurationSec
			if i+1 < len(d.Chapters) {
				end = d.Chapters[i+1].StartSec
			}
			s.Chapters = append(s.Chapters, Chapter{Title: ch.Title, StartSec: ch.StartSec, EndSec: end})
		}
	}
	loudness := meta.Loudness
	if !loudness.Valid {
		loudness = dws.Loudness
	}
	s.setVolumeGain(loudness)

	opts := media.StreamOptions{Headers: headers, Client: m.svc.MediaClient(), Loudness: loudness}
	if isLive && dws.HLSManifestURL != "" {
		u, err := scope.Stream(ctx, dws.HLSManifestURL, opts, false)
		if err != nil {
			return PlaySession{}, m.err(err)
		}
		s.StreamURL, s.StreamType = u, "hls"
		return s, nil
	}

	var directFormats []yt.Format
	for _, f := range dws.Formats {
		if f.URL != "" {
			directFormats = append(directFormats, f)
		}
	}
	wantH, hdrPref := ytWantQuality(req.Quality, m.e.settings.Get().YouTubeQuality)
	if req.Quality == "" && req.MaxHeight > 0 && (wantH <= 0 || wantH > req.MaxHeight) {
		wantH = req.MaxHeight
	}
	vf, af := yt.PickFormatsWithAudio(directFormats, wantH, req.AudioTrack, m.preferH264, m.allowAV1 && (wantH > 1080 || m.e.applePlayback))
	var audioQualities []Quality
	if !isLive && len(m.e.androidAudioCodecs) > 0 {
		if picked, tiers := yt.PickAudioWithQuality(directFormats, req.AudioTrack, req.AudioQuality, m.e.androidAudioCodecs); picked != nil {
			af = picked
			for _, t := range tiers {
				audioQualities = append(audioQualities, Quality{ID: t.ID, Label: t.Label, Active: t.Active})
			}
		}
	}
	var choices []Quality
	var switchedCodec bool
	if !isLive && (m.e.applePlayback || len(m.e.androidVideoLimits) > 0) {
		separateAudio := af != nil && (m.e.applePlayback || !scope.muxed)
		vf, choices = directVideo(directFormats, wantH, hdrPref, m.allowAV1, separateAudio, m.e.androidVideoLimits)
		if androidVOD {
			var err error
			preferred := vf
			vf, s.AlternateVideoCodec, err = m.androidYouTubeCodec(ctx, headers["User-Agent"], directFormats,
				vf, choices, req, separateAudio)
			if err != nil {
				return PlaySession{}, err
			}
			switchedCodec = vf != preferred || req.VideoCodec != ""
		}
	}
	// Both Apple and Android TV use the direct VOD path without a signer.
	if watcher, ok := m.svc.(yt.DirectWatcher); ok && vf != nil && !isLive {
		opts.Client = yt.DirectMediaClient(opts.Client, watcher, id, vf, af)
	}
	// Both formats from one player response can be denied. If we switched
	// codecs, probe with the actual client so it can keep a renewed address.
	// Only reject a pinned recovery here; a first play can still try the head.
	if switchedCodec && vf != nil {
		if yt.DirectVideoDenied(ctx, opts.Client, vf.URL, headers["User-Agent"]) && req.VideoCodec != "" {
			return PlaySession{}, ErrUnsupported("备用编码的视频分段不可读")
		}
	}
	if !isLive && vf != nil && isWebMVideo(*vf) && af != nil {
		opts.RangeChunk = 2 << 20
		opts.MediaDuration = time.Duration(d.DurationSec) * time.Second
		video, err := scope.Stream(ctx, vf.URL, opts, true)
		if err != nil {
			return PlaySession{}, m.err(err)
		}
		if m.indexedWebMAudio {
			// AVPlayer drives the WebM clock. Give it a seekable audio
			// playlist instead of making it probe the whole fragmented MP4.
			opts.RangeChunk = 0
			opts.DASH = &media.DASHSource{AudioOnly: true, Audio: ytDASHTrackPtr(af), Duration: opts.MediaDuration}
		} else {
			opts.RangeChunk = 256 << 10
		}
		audio, err := scope.Stream(ctx, af.URL, opts, true)
		if err != nil && opts.DASH != nil && ctx.Err() == nil {
			// A missing/invalid sidx should not cost the original video quality.
			opts.DASH = nil
			opts.RangeChunk = 256 << 10
			audio, err = scope.Stream(ctx, af.URL, opts, true)
		}
		if err != nil {
			return PlaySession{}, m.err(err)
		}
		s.StreamURL, s.AudioURL, s.StreamType, s.VideoCodec = video, audio, "webm-vp9", vf.Codecs
		s.AspectRatio = float64(vf.Width) / float64(vf.Height)
		s.IsVertical = vf.Height > vf.Width
		s.Qualities = choices
		s.AudioQualities = audioQualities
		s.AudioTracks = ytAudioTracks(directFormats, af)
		subs := meta.Subtitles
		if len(subs) == 0 {
			subs = dws.Subtitles
		}
		s.Subtitles = m.subtitles(scope, subs)
		return s, nil
	}
	var dashErr error
	if vf != nil {
		dashOpts := opts
		dashOpts.DASH = &media.DASHSource{
			Video:    ytDASHTrack(*vf),
			Audio:    ytDASHTrackPtr(af),
			Duration: time.Duration(d.DurationSec) * time.Second,
		}
		u, err := scope.Stream(ctx, vf.URL, dashOpts, !isLive)
		if err == nil {
			s.StreamURL, s.StreamType = u, "hls"
			if androidVOD {
				s.VideoCodec = vf.Codecs
			}
			if vf.Width > 0 && vf.Height > 0 {
				s.AspectRatio = float64(vf.Width) / float64(vf.Height)
				s.IsVertical = vf.Height > vf.Width
			}
			for _, h := range yt.AvailableHeights(directFormats, m.allowAV1) {
				s.Qualities = append(s.Qualities, Quality{ID: strconv.Itoa(h), Label: yt.QualityLabel(h, 0), Active: h == vf.Res()})
			}
			if len(choices) > 0 {
				s.Qualities = choices
			}
			s.AudioQualities = audioQualities
			s.AudioTracks = ytAudioTracks(directFormats, af)
		} else {
			dashErr = err
		}
	}
	if s.StreamURL == "" && dws.HLSManifestURL != "" && req.VideoCodec == "" {
		s.AlternateVideoCodec = ""
		u, err := scope.Stream(ctx, dws.HLSManifestURL, opts, !isLive)
		if err != nil {
			return PlaySession{}, m.err(err)
		}
		s.StreamURL, s.StreamType = u, "hls"
	}
	if s.StreamURL == "" {
		if dashErr != nil {
			return PlaySession{}, m.err(dashErr)
		}
		return PlaySession{}, ErrUnsupported("没拿到 YouTube 的直连播放流（可能是受 DRM 保护或受限的视频）")
	}

	subs := meta.Subtitles
	if len(subs) == 0 {
		subs = dws.Subtitles
	}
	s.Subtitles = m.subtitles(scope, subs)
	return s, nil
}

func ytDASHTrack(f yt.Format) media.DASHTrack {
	tr := media.DASHTrack{
		URLs:       []string{f.URL},
		InitRange:  f.InitRange,
		IndexRange: f.IndexRange,
		Bandwidth:  f.Bitrate,
		Codecs:     f.Codecs,
		Width:      f.Width,
		Height:     f.Height,
	}
	if f.FPS > 0 {
		tr.FrameRate = strconv.Itoa(f.FPS)
	}
	return tr
}

func ytDASHTrackPtr(f *yt.Format) *media.DASHTrack {
	if f == nil || f.URL == "" {
		return nil
	}
	tr := ytDASHTrack(*f)
	return &tr
}

// ytWantHeight is the height to play: the one picked in the player, else
// the default from the settings (0, 自动, for neither).
func ytWantHeight(picked string, preferred int) int {
	h, _ := ytWantQuality(picked, preferred)
	return h
}

// ytWantQuality parses a player quality ID ("2160hdr", "2160", "1080p", "") into
// target height and HDR preference: +1 explicit HDR, -1 explicit SDR, 0 auto.
func ytWantQuality(picked string, preferred int) (int, int) {
	raw := strings.ToLower(strings.TrimSpace(picked))
	if raw == "" {
		return preferred, 0
	}
	explicitHDR := strings.HasSuffix(raw, "hdr")
	num := strings.TrimSuffix(strings.TrimSuffix(raw, "hdr"), "p")
	if h, err := strconv.Atoi(num); err == nil && h > 0 {
		if explicitHDR {
			return h, 1
		}
		return h, -1
	}
	return preferred, 0
}

// ytAudioTracks are a dubbed video's languages, the original first and
// named so, with playing the one picked; nil for a video with one.
func ytAudioTracks(formats []yt.Format, playing *yt.Format) []Quality {
	tracks := yt.AvailableAudioTracks(formats)
	if len(tracks) < 2 {
		return nil
	}
	out := make([]Quality, len(tracks))
	for i, tr := range tracks {
		label := tr.Name
		if low := strings.ToLower(label); tr.IsOriginal && !strings.Contains(low, "original") && !strings.Contains(label, "原声") {
			label += "（原声）"
		}
		out[i] = Quality{ID: tr.ID, Label: label, Active: playing != nil && playing.AudioTrackID == tr.ID}
	}
	return out
}

// sabrSource is ws's SABR stream in the formats picked, signed as prepare
// signed it, its later signing (a fresh poToken, a redirect's n, a reload)
// through the same chooser.
func (m *ytMode) sabrSource(ws *yt.WatchSession, vf, af *yt.Format, solved string, po []byte) *media.SABRSource {
	var mu sync.Mutex
	jsURL := ws.PlayerJSURL
	src := &media.SABRSource{
		VideoID: ws.VideoID, StreamingURL: solved, UstreamerConfig: ws.UstreamerConfig, PoToken: po,
		ClientNameID: 1, ClientVersion: ws.ClientVersion, Video: ytSABRTrack(*vf),
		Duration: time.Duration(ws.Detail.DurationSec) * time.Second, Live: ws.IsLive,
		OnMintPo: func(ctx context.Context) ([]byte, error) { return m.sign.mintPo(ctx, ws.VideoID) },
		OnSolveN: func(ctx context.Context, origN string) (string, error) {
			mu.Lock()
			js := jsURL
			mu.Unlock()
			return m.sign.solveN(ctx, js, origN)
		},
		OnReload: func(ctx context.Context, _ string) (media.SABRReloadResult, error) {
			nws, err := m.svc.Watch(ctx, ws.VideoID)
			if err != nil {
				return media.SABRReloadResult{}, err
			}
			if nws.VideoID == "" {
				nws.VideoID = ws.VideoID
			}
			nu, np, err := m.sign.prepare(ctx, nws)
			if err != nil {
				return media.SABRReloadResult{}, err
			}
			if nws.PlayerJSURL != "" {
				mu.Lock()
				jsURL = nws.PlayerJSURL
				mu.Unlock()
			}
			return media.SABRReloadResult{StreamingURL: nu, UstreamerConfig: nws.UstreamerConfig, PoToken: np}, nil
		},
	}
	if af != nil {
		at := ytSABRTrack(*af)
		src.Audio = &at
	}
	return src
}

func ytSABRTrack(f yt.Format) media.SABRTrack {
	return media.SABRTrack{
		Itag: f.Itag, LastModified: f.LastModified, Xtags: f.Xtags, MimeType: f.MimeType, Codecs: f.Codecs,
		Width: f.Width, Height: f.Height, FPS: f.FPS, Bitrate: f.Bitrate, AudioChannels: f.AudioChannels,
		AudioTrackID: f.AudioTrackID, IsHDR: f.IsHDR, IsDRC: f.IsDRC,
	}
}

func isChineseLang(lang string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh")
}

// subtitles registers every caption track, and before them 中英双语: the
// best track (a human Chinese one, else English, else any) with its
// Chinese translation over it, unless it is Chinese already.
func (m *ytMode) subtitles(scope *PlayScope, tracks []yt.SubtitleTrack) []Subtitle {
	out := []Subtitle{}
	if len(tracks) == 0 {
		return out
	}
	cues := make([]func(context.Context) ([]yt.SubtitleCue, error), len(tracks))
	for i, tr := range tracks {
		var mu sync.Mutex
		var got []yt.SubtitleCue // kept once fetched: the plain and the bilingual track share it
		cues[i] = func(ctx context.Context) ([]yt.SubtitleCue, error) {
			mu.Lock()
			defer mu.Unlock()
			if got != nil {
				return got, nil
			}
			cs, err := m.svc.FetchSubtitles(ctx, tr)
			if err == nil {
				got = cs
			}
			return cs, err
		}
	}
	best := ytPickTrack(tracks)
	if tr := tracks[best]; !isChineseLang(tr.Lang) {
		fetch := cues[best]
		bi := Subtitle{ID: "zh-bilingual", Label: "中英双语", Lang: "zh-Hans", Format: "vtt", Bilingual: true}
		bi.URL = scope.Subtitle("vtt", func(ctx context.Context) (string, error) {
			cs, err := fetch(ctx)
			if err != nil {
				return "", m.err(err)
			}
			tcs, err := m.svc.TranslateSubtitles(ctx, cs, "zh-CN")
			if err != nil || len(tcs) != len(cs) {
				return ytVTT(cs, nil), nil // the original rather than nothing
			}
			return ytVTT(cs, tcs), nil
		})
		out = append(out, bi)
	}
	for i, tr := range tracks {
		label := tr.Name
		if label == "" {
			label = tr.Lang
		}
		if tr.Auto && !strings.Contains(label, "自动") {
			label += "（自动生成）"
		}
		fetch := cues[i]
		out = append(out, Subtitle{
			ID: "yt-" + strconv.Itoa(i), Label: label, Lang: tr.Lang, Format: "vtt",
			URL: scope.Subtitle("vtt", func(ctx context.Context) (string, error) {
				cs, err := fetch(ctx)
				if err != nil {
					return "", m.err(err)
				}
				return ytVTT(cs, nil), nil
			}),
		})
	}
	return out
}

// ytPickTrack is the track to translate, as the desktop picks it.
func ytPickTrack(tracks []yt.SubtitleTrack) int {
	for _, want := range []func(yt.SubtitleTrack) bool{
		func(t yt.SubtitleTrack) bool { return !t.Auto && isChineseLang(t.Lang) },
		func(t yt.SubtitleTrack) bool { return !t.Auto && strings.HasPrefix(strings.ToLower(t.Lang), "en") },
		func(t yt.SubtitleTrack) bool { return !t.Auto },
	} {
		for i, t := range tracks {
			if want(t) {
				return i
			}
		}
	}
	return 0
}

// ytVTT writes cues as WebVTT; with translated (aligned with cues) each cue
// shows its translation over the original.
func ytVTT(cues, translated []yt.SubtitleCue) string {
	var b strings.Builder
	b.WriteString("WEBVTT\n\n")
	for i, c := range cues {
		text := strings.TrimSpace(c.Text)
		if translated != nil {
			if t := strings.TrimSpace(translated[i].Translated); t != "" && t != text {
				text = t + "\n" + text
			}
		}
		if text == "" {
			continue
		}
		fmt.Fprintf(&b, "%s --> %s\n%s\n\n", vttStamp(c.Start), vttStamp(c.End), text)
	}
	return b.String()
}

func vttStamp(d time.Duration) string {
	ms := d.Milliseconds()
	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

func (m *ytMode) Interact(ctx context.Context, in Interaction) (PlayActions, error) {
	if !m.svc.HasSession() {
		return PlayActions{}, ErrNeedLogin("登录 YouTube 后才能点赞、订阅")
	}
	ctx, cancel := context.WithTimeout(ctx, ytTimeout)
	defer cancel()
	act := PlayActions{CanLike: true, CanCollect: true, CanFollow: true}
	var err error
	switch in.Action {
	case "like":
		err = m.svc.SetLiked(ctx, in.ID, in.On)
		act.Liked = in.On
	case "follow":
		ch := in.AuthorID
		if ch == "" {
			d, derr := m.svc.WatchDetail(ctx, in.ID, "", false)
			if derr != nil {
				return PlayActions{}, m.err(derr)
			}
			ch = d.ChannelID
		}
		if ch == "" {
			return PlayActions{}, errBadRequest("缺少频道")
		}
		err = m.svc.SetSubscribed(ctx, ch, in.On)
		act.Followed = in.On
	case "collect": // 稍后观看
		if in.On {
			err = m.svc.AddToWatchLater(ctx, in.ID)
		} else if wl, ok := m.svc.(ytWatchLater); ok {
			err = wl.RemoveFromWatchLater(ctx, in.ID)
		} else {
			return PlayActions{}, ErrUnsupported("YouTube 的稍后观看暂不能移除")
		}
		act.Collected = in.On
	default:
		return PlayActions{}, ErrUnsupported("YouTube 没有这个操作：" + in.Action)
	}
	if err != nil {
		return PlayActions{}, m.err(err)
	}
	return act, nil
}

func (m *ytMode) Auth(context.Context) AuthState {
	_, multi := m.svc.(ytAccounts)
	return AuthState{SignedIn: m.svc.HasSession(), Account: m.svc.CurrentAccount().Name, CanQR: true, MultiAccount: multi}
}

func (m *ytMode) Accounts(context.Context) []SavedAccount {
	acc, ok := m.svc.(ytAccounts)
	if !ok {
		return []SavedAccount{}
	}
	saved := acc.Accounts()
	out := make([]SavedAccount, len(saved))
	for i, a := range saved {
		out[i] = SavedAccount{
			ID: a.ID, Name: adaptFirst(a.Account.Name, a.Account.Handle, "YouTube 账号"), Handle: a.Account.Handle,
			Avatar: m.imageURL(a.Account.Avatar), Active: a.Active,
		}
	}
	return out
}

func (m *ytMode) SwitchAccount(_ context.Context, id string) error {
	return m.changeAccount(id, ytAccounts.SwitchAccount)
}

func (m *ytMode) RemoveAccount(_ context.Context, id string) error {
	return m.changeAccount(id, ytAccounts.RemoveAccount)
}

func (m *ytMode) changeAccount(id string, change func(ytAccounts, string) error) error {
	acc, ok := m.svc.(ytAccounts)
	if !ok {
		return ErrUnsupported("YouTube 暂不支持多账号")
	}
	if !slices.ContainsFunc(acc.Accounts(), func(a yt.SavedAccount) bool { return a.ID == id }) {
		return errNotFound("没有这个已保存的 YouTube 账号")
	}
	err := change(acc, id)
	if err == nil {
		m.clearWindowCursors()
	}
	return err
}

func (m *ytMode) QRStart(ctx context.Context) (QRStart, error) {
	ctx, cancel := context.WithTimeout(ctx, ytTimeout)
	defer cancel()
	code, err := m.svc.StartDeviceLogin(ctx)
	if err != nil {
		return QRStart{}, m.err(err)
	}
	sid := "yt-" + randHex(8)
	m.mu.Lock()
	m.devCodes = map[string]string{sid: code.DeviceCode} // one login at a time
	m.mu.Unlock()
	return QRStart{
		SessionID: sid, QRURL: code.ActivateURL, UserCode: code.UserCode, VerificationURL: code.VerificationURL,
		ExpiresInSec: code.ExpiresIn, PollIntervalSec: code.Interval,
		Hint: "用手机扫码，或在手机/电脑上打开 " + code.VerificationURL + " 输入代码 " + code.UserCode,
	}, nil
}

func (m *ytMode) QRPoll(ctx context.Context, sid string) (QRPoll, error) {
	m.mu.Lock()
	dc := m.devCodes[sid]
	m.mu.Unlock()
	if dc == "" {
		return QRPoll{Status: QRExpired, Message: "登录已失效，请重新开始"}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, ytTimeout)
	defer cancel()
	r, err := m.svc.PollDeviceLogin(ctx, dc)
	if err != nil {
		return QRPoll{}, m.err(err)
	}
	switch r.Status {
	case yt.DeviceAuthSuccess:
		m.mu.Lock()
		delete(m.devCodes, sid)
		clear(m.windows)
		m.comments.Clear()
		m.replies.Clear()
		m.mu.Unlock()
		return QRPoll{Status: QRConfirmed, Account: r.Account.Name, Message: r.Message}, nil
	case yt.DeviceAuthSlowDown:
		return QRPoll{Status: QRWaiting, Message: r.Message, SlowDown: true}, nil
	case yt.DeviceAuthExpired:
		return QRPoll{Status: QRExpired, Message: r.Message}, nil
	case yt.DeviceAuthDenied:
		return QRPoll{Status: QRFailed, Message: r.Message}, nil
	}
	return QRPoll{Status: QRWaiting, Message: r.Message}, nil
}

func (m *ytMode) clearWindowCursors() {
	m.mu.Lock()
	clear(m.windows)
	m.comments.Clear()
	m.replies.Clear()
	m.mu.Unlock()
}

func (m *ytMode) Logout(context.Context) error {
	m.clearWindowCursors()
	return m.svc.Logout()
}

func (m *ytMode) Recent(ctx context.Context) ([]hub.Item, error) {
	if !m.svc.HasSession() {
		return nil, nil
	}
	p, err := m.svc.LibraryFeed(ctx, yt.BrowseHistory, "")
	if err != nil {
		return nil, err
	}
	out := make([]hub.Item, 0, len(p.Items))
	for _, v := range p.Items {
		if v.ID != "" {
			out = append(out, hub.Item{
				Source: hubSource(ModeYouTube), ID: v.ID, Title: v.Title, Author: v.Author, Cover: v.Cover,
				Live: v.IsLive, Duration: time.Duration(v.DurationSec) * time.Second,
			})
		}
	}
	return out, nil
}

func (m *ytMode) SetProxy(raw string) error { return m.svc.SetProxy(strings.TrimSpace(raw)) }

func (m *ytMode) Trim() {
	m.mu.Lock()
	m.comments.Clear()
	m.replies.Clear()
	clear(m.devCodes)
	clear(m.windows)
	m.mu.Unlock()
	trimService(m.svc)
	if m.sign != nil {
		m.sign.local.trim()
	}
}

func (m *ytMode) CloseIdleConnections() { closeIdle(m.svc) }
func (m *ytMode) Flush() error          { return flushState(m.svc) }
func (m *ytMode) Close()                { closeCachedMode(m) }

// androidYouTubeCodec keeps one menu item per quality. A recovery must match
// the original slot exactly, even if the refreshed player response has changed.
func (m *ytMode) androidYouTubeCodec(ctx context.Context, ua string, formats []yt.Format, video *yt.Format,
	choices []Quality, req PlayRequest, audio bool) (*yt.Format, string, error) {
	active := activeQuality(choices)
	pin := req.VideoCodec
	if pin != "" && (active != req.Quality || video == nil || video.Res() != 1440) {
		return nil, "", ErrUnsupported("备用编码缺少原画质")
	}
	if video == nil || video.Res() != 1440 {
		return video, "", nil
	}

	// AV1 already outranks VP9 in directVideo. If VP9 won, the current
	// response has no compatible AV1 at this tier.
	var alternate *yt.Format
	var altQuality Quality
	if strings.HasPrefix(video.Codecs, "av01") && audio {
		var webm []yt.Format
		for _, f := range formats {
			if f.Res() == 1440 && isWebMVideo(f) {
				webm = append(webm, f)
			}
		}
		height, hdr := ytWantQuality(active, 0)
		vp9, options := directVideo(webm, height, hdr, false, audio, m.e.androidVideoLimits)
		for _, q := range options {
			if q.Active && q.ID == active {
				alternate, altQuality = vp9, q
			}
		}
	}
	other := ""
	if alternate != nil {
		other = "vp9"
		if pin == "vp9" || (pin == "" && yt.DirectVideoDenied(ctx, m.svc.MediaClient(), video.URL, ua)) {
			video, other = alternate, "av1"
			for i := range choices {
				if choices[i].Active {
					choices[i] = altQuality
				}
			}
		}
	}
	if pin != "" {
		if !(pin == "vp9" && isWebMVideo(*video) || pin == "av1" && strings.HasPrefix(video.Codecs, "av01")) {
			return nil, "", ErrUnsupported("当前设备或视频不支持备用编码")
		}
		other = "" // Do not cycle back to the failing codec.
	}
	return video, other, nil
}

// WebM has a cue index, not an MP4 sidx. Never feed it to the DASH remuxer.
func isWebMVideo(f yt.Format) bool {
	return f.IsVideo && f.Itag > 0 && f.Width > 0 && f.Height > 0 && strings.HasPrefix(f.MimeType, "video/webm") &&
		(strings.HasPrefix(f.Codecs, "vp09") || strings.HasPrefix(f.Codecs, "vp9"))
}

func androidSupportsHDR(limits []VideoDecodeLimit) bool {
	for _, l := range limits {
		if l.HDR {
			return true
		}
	}
	return false
}

// Android reports verified hardware size/rate pairs, not independent maxima.
// Allow 10-bit/HDR streams only when the device advertised HDR decode capability.
func androidCanDecode(f yt.Format, codec string, limits []VideoDecodeLimit) bool {
	if f.Width <= 0 || f.Height <= 0 {
		return false
	}
	needsHDR := f.IsHDR
	if codec == "vp9" {
		switch {
		case f.Codecs == "vp9" || strings.HasPrefix(f.Codecs, "vp09.00"):
		case f.Codecs == "vp9.2" || strings.HasPrefix(f.Codecs, "vp09.02"):
			needsHDR = true
		default:
			return false
		}
	}
	if codec == "av1" {
		fields := strings.Split(f.Codecs, ".")
		if len(fields) < 4 || fields[1] != "0" {
			return false
		}
		switch fields[3] {
		case "08":
		case "10":
			needsHDR = true
		default:
			return false
		}
	}
	for _, l := range limits {
		if l.Codec == codec && (!needsHDR || l.HDR) && max(f.Width, f.Height) <= l.Width && f.Res() <= l.Height && max(1, f.FPS) <= l.FPS {
			return true
		}
	}
	return false
}

// Select the best rendition at each real resolution (and separate HDR/SDR tiers
// on HDR-capable Android TVs). Favor native playback when possible and profile 0
// over HDR VP9 on SDR-only / older devices.
func directVideo(formats []yt.Format, wantH int, hdrPref int, av1, audio bool, android []VideoDecodeLimit) (*yt.Format, []Quality) {
	splitHDR := androidSupportsHDR(android)
	type slotKey struct {
		height int
		hdr    bool
	}
	bySlot := map[slotKey]yt.Format{}
	scores := map[slotKey]int{}
	var slots []slotKey
	for _, f := range formats {
		h := f.Res()
		if h <= 0 || f.URL == "" || !f.IsVideo || f.Itag <= 0 {
			continue
		}
		isHDR := f.IsHDR || f.Codecs == "vp9.2" || strings.HasPrefix(f.Codecs, "vp09.02")
		rank := 0
		switch {
		case strings.HasPrefix(f.Codecs, "avc1"), strings.HasPrefix(f.Codecs, "avc3"):
			rank = 5
		case strings.HasPrefix(f.Codecs, "av01") && strings.HasPrefix(f.MimeType, "video/mp4") &&
			(av1 && len(android) == 0 || androidCanDecode(f, "av1", android)):
			rank = 4
		case audio && isWebMVideo(f) && (len(android) == 0 || androidCanDecode(f, "vp9", android)):
			rank = 3
			if !splitHDR && isHDR {
				rank = 2
			}
		default:
			continue
		}
		key := slotKey{height: h, hdr: splitHDR && isHDR}
		old, ok := bySlot[key]
		if !ok {
			slots = append(slots, key)
		}
		if !ok || rank > scores[key] || (rank == scores[key] && (f.FPS > old.FPS || f.FPS == old.FPS && f.Bitrate > old.Bitrate)) {
			bySlot[key], scores[key] = f, rank
		}
	}
	if len(slots) == 0 {
		return nil, nil
	}
	slices.SortFunc(slots, func(a, b slotKey) int {
		if a.height != b.height {
			return b.height - a.height
		}
		if a.hdr != b.hdr {
			if a.hdr {
				return -1
			}
			return 1
		}
		return 0
	})
	selected := slots[len(slots)-1]
	matched := false
	if wantH > 0 && hdrPref != 0 {
		wantSlot := slotKey{height: wantH, hdr: splitHDR && hdrPref > 0}
		if _, ok := bySlot[wantSlot]; ok {
			selected = wantSlot
			matched = true
		}
	}
	if !matched {
		for _, sk := range slots {
			if wantH <= 0 || sk.height <= wantH {
				if hdrPref < 0 && sk.hdr && sk.height == wantH {
					continue
				}
				selected = sk
				break
			}
		}
	}
	var choices []Quality
	for _, sk := range slots {
		f := bySlot[sk]
		id := strconv.Itoa(sk.height)
		if sk.hdr {
			id += "hdr"
		}
		label := strconv.Itoa(sk.height) + "p"
		if sk.height == 2160 {
			label += " · 4K"
		} else if sk.height == 4320 {
			label += " · 8K"
		}
		if f.FPS > 30 {
			label += fmt.Sprintf(" · %d fps", f.FPS)
		}
		if sk.hdr || f.IsHDR {
			label += " · HDR"
		}
		choices = append(choices, Quality{ID: id, Label: label, Active: sk == selected})
	}
	result := bySlot[selected]
	return &result, choices
}
