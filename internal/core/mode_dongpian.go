//go:build !applecore

package core

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"douyin/internal/dongpian"
	"douyin/internal/hub"
	"douyin/internal/media"
)

const (
	dongpianPageSize            = 24
	dongpianShortPageSize       = 12
	dongpianAISearchTimeout     = 6 * time.Second
	dongpianLiveOpenTimeout     = 12 * time.Second
	dongpianVodOpenTimeout      = 15 * time.Second
	dongpianFallbackOpenTimeout = 5 * time.Second
)

// newDongpianClient is a test seam allowing mode_dongpian_test.go to point
// newDongpianMode at a local httptest server.
var newDongpianClient = dongpian.NewClient

var (
	dongpianDirectOnce sync.Once
	dongpianDirectInst *http.Client
)

func dongpianCipherSuites() []uint16 {
	base := tls.CipherSuites()
	out := make([]uint16, 0, len(base)+2)
	for _, cs := range base {
		out = append(out, cs.ID)
	}
	out = append(out,
		tls.TLS_RSA_WITH_AES_128_GCM_SHA256,
		tls.TLS_RSA_WITH_AES_256_GCM_SHA384,
	)
	return out
}

func dongpianDirectClient() *http.Client {
	dongpianDirectOnce.Do(func() {
		dongpianDirectInst = &http.Client{
			Transport: &http.Transport{
				Proxy: nil,
				DialContext: (&net.Dialer{
					Timeout:   5 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				TLSClientConfig: &tls.Config{
					CipherSuites: dongpianCipherSuites(),
				},
				ForceAttemptHTTP2:     true,
				TLSHandshakeTimeout:   10 * time.Second,
				ResponseHeaderTimeout: 10 * time.Second,
				MaxIdleConns:          32,
				MaxIdleConnsPerHost:   32,
				MaxConnsPerHost:       32,
				IdleConnTimeout:       60 * time.Second,
			},
		}
	})
	return dongpianDirectInst
}

func isDomesticDongpianMediaHost(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" || host == "localhost" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return false
	}
	if host == "cn" || strings.HasSuffix(host, ".cn") {
		return true
	}
	for _, suf := range []string{
		"alicdn.com",
		"byteimg.com",
		"bytetos.com",
		"bytevcloudapi.com",
		"volccdn.com",
		"toutiaovod.com",
		"snssdk.com",
		"zjcdn.com",
		"qcloudcdn.com",
		"myqcloud.com",
		"hdslb.com",
		"bilivideo.com",
	} {
		if host == suf || strings.HasSuffix(host, "."+suf) {
			return true
		}
	}
	return false
}

func isLoopbackDongpianMediaURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func openDongpianCoreStream(ctx context.Context, scope *PlayScope, rawURL string, headers map[string]string, base *http.Client, seekable bool, timeout time.Duration) (string, error) {
	opts := media.StreamOptions{Headers: headers, Client: base, FilterAds: seekable}
	if isLoopbackDongpianMediaURL(rawURL) {
		return scope.Stream(ctx, rawURL, opts, seekable)
	}
	direct := dongpianDirectClient()
	var clients []*http.Client
	if isDomesticDongpianMediaHost(rawURL) {
		clients = []*http.Client{direct}
		if base != nil && base != direct {
			clients = append(clients, base)
		}
	} else {
		clients = []*http.Client{base}
		if base != direct {
			clients = append(clients, direct)
		}
	}
	var lastErr error
	for i, cl := range clients {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		attemptCtx, cancel := ctx, context.CancelFunc(func() {})
		if timeout > 0 && (i < len(clients)-1 || !seekable || timeout < dongpianVodOpenTimeout) {
			attemptCtx, cancel = context.WithTimeout(ctx, timeout)
		}
		opts.Client = cl
		su, err := scope.Stream(attemptCtx, rawURL, opts, seekable)
		cancel()
		if err == nil {
			return su, nil
		}
		lastErr = err
	}
	return "", lastErr
}

// dongpianModeMeta returns the static ModeInfo matching manifest.json.
func dongpianModeMeta() ModeInfo {
	return ModeInfo{
		ID:           ModeDongpian,
		Name:         "MyDongpian",
		Label:        "懂片帝",
		Group:        coreGroupVODDrama,
		AccentColor:  "#6366F1",
		Capabilities: slices.Clone(dongpian.Capabilities),
		IconURL:      "/api/v1/modes/dongpian/icon",
	}
}

func serveDongpianIcon(w http.ResponseWriter) bool {
	switch {
	case len(dongpian.IconPNG) > 0:
		writeImage(w, "image/png", dongpian.IconPNG)
		return true
	case len(dongpian.IconSVG) > 0:
		writeImage(w, "image/svg+xml", dongpian.IconSVG)
		return true
	default:
		return false
	}
}

func matchDongpianOpen(text string) (openTarget, bool) {
	itemID, rawURL, _, ok := dongpian.MatchOpen(text)
	if !ok || itemID == "" {
		return openTarget{}, false
	}
	return openTarget{Source: ModeDongpian, ID: itemID, URL: rawURL}, true
}

func matchDongpianOpenSearchFallback(text string) (query, mode string) {
	_, _, sq, ok := dongpian.MatchOpen(text)
	if ok && sq != "" {
		return sq, string(ModeDongpian)
	}
	return "", ""
}

type dongpianWorkBundle struct {
	Detail   dongpian.WorkDetail
	Episodes []dongpian.EpisodeItem
}

type dongpianPlayMeta struct {
	title        string
	posterURL    string
	contentKind  string
	remarks      string
	episodeID    string
	episodeToken string
	episodeNum   int
	episodeTitle string
	providerID   string
	isLive       bool
}

type dongpianMode struct {
	base
	e  *env
	cl *dongpian.Client

	bundles *adaptCache[dongpianWorkBundle]
	danmaku *adaptCache[[]dongpian.DanmakuItem]

	mu          sync.Mutex
	activePlays map[string]dongpianPlayMeta
}

func newDongpianMode(e *env) (adapter, error) {
	proxyURL := ""
	if e != nil && e.settings != nil {
		proxyURL = strings.TrimSpace(e.settings.Get().ProxyURL)
	}
	profileDir := ""
	if e != nil {
		profileDir = e.profileDir
	}
	cl, err := newDongpianClient(dongpian.Config{
		BaseURL:    dongpian.DefaultBaseURL,
		ProfileDir: profileDir,
		ProxyURL:   proxyURL,
		Direct:     false, // manifest proxyPolicy == "system"
	})
	if err != nil {
		return nil, err
	}
	return &dongpianMode{
		e:           e,
		cl:          cl,
		bundles:     newAdaptCache[dongpianWorkBundle](24),
		danmaku:     newAdaptCache[[]dongpian.DanmakuItem](8),
		activePlays: map[string]dongpianPlayMeta{},
	}, nil
}

func (d *dongpianMode) hist() *dongpian.HistoryStore {
	if d == nil || d.cl == nil {
		return nil
	}
	return d.cl.History()
}

func (d *dongpianMode) Info(ctx context.Context) ModeInfo {
	return ModeInfo{
		Ready:      true,
		SignedIn:   d.Auth(ctx).SignedIn,
		NeedsLogin: false,
		NeedsProxy: false,
	}
}

func (d *dongpianMode) SetProxy(raw string) error {
	profileDir := ""
	if d.e != nil {
		profileDir = d.e.profileDir
	}
	return d.cl.Reconfigure(dongpian.Config{
		BaseURL:    dongpian.DefaultBaseURL,
		ProfileDir: profileDir,
		ProxyURL:   strings.TrimSpace(raw),
		Direct:     false,
	})
}

func (d *dongpianMode) Trim() {
	d.bundles.clear()
	d.danmaku.clear()
	d.mu.Lock()
	clear(d.activePlays)
	d.mu.Unlock()
}

func (d *dongpianMode) CloseIdleConnections() {
	if dongpianDirectInst != nil {
		dongpianDirectInst.CloseIdleConnections()
	}
	if d != nil && d.cl != nil {
		d.cl.CloseIdleConnections()
	}
}

func (d *dongpianMode) Flush() error {
	if d == nil || d.cl == nil {
		return nil
	}
	return d.cl.Flush()
}

func (d *dongpianMode) Close() {
	d.CloseIdleConnections()
	if d != nil && d.cl != nil {
		_ = d.cl.Close()
	}
}

func (d *dongpianMode) Channels(context.Context) ([]ChannelTab, error) {
	out := make([]ChannelTab, 0, len(dongpian.Channels))
	for _, sp := range dongpian.Channels {
		kind := strings.TrimSpace(sp.Kind)
		if kind == "" {
			kind = "grid"
		}
		out = append(out, ChannelTab{
			ID:    sp.ID,
			Title: adaptFirst(sp.Title, sp.ID),
			Kind:  kind,
		})
	}
	return out, nil
}

func (d *dongpianMode) Feed(ctx context.Context, q FeedQuery) (FeedPage, error) {
	chID := strings.TrimSpace(q.Channel)
	var chosen *dongpian.ChannelSpec
	if chID == "" {
		chosen = &dongpian.Channels[0]
	} else {
		for i := range dongpian.Channels {
			if dongpian.Channels[i].ID == chID {
				chosen = &dongpian.Channels[i]
				break
			}
		}
		if chosen == nil {
			return FeedPage{}, errNotFound("未知频道：" + q.Channel)
		}
	}
	switch chosen.ID {
	case "calendar":
		return d.calendarFeed(ctx, q)
	case "short":
		return d.shortFeed(ctx, q)
	case "home":
		return d.homeFeed(ctx, q.Cursor)
	default:
		return d.catalogFeed(ctx, *chosen, q)
	}
}

func dongpianCardAspect(contentKind string) string {
	if strings.EqualFold(strings.TrimSpace(contentKind), "short_drama") {
		return Aspect9x16
	}
	return Aspect2x3
}

func (d *dongpianMode) homeFeed(ctx context.Context, cursor string) (FeedPage, error) {
	hf, err := d.cl.HomeFeed(ctx, cursor)
	if err != nil {
		return FeedPage{}, err
	}
	var out FeedPage
	for _, sec := range hf.Sections {
		if len(sec.Cards) == 0 {
			continue
		}
		out.Shelves = append(out.Shelves, Shelf{
			ID:     adaptFirst(sec.ID, sec.Title),
			Title:  adaptFirst(sec.Title, sec.ID),
			Aspect: dongpianCardAspect(sec.Cards[0].ContentKind),
			Items:  d.catalogCards(sec.Cards),
		})
	}
	if hf.HasMore && hf.NextCursor != "" {
		out.NextCursor = hf.NextCursor
		out.HasMore = true
	}
	return out, nil
}

func (d *dongpianMode) shortFeed(ctx context.Context, q FeedQuery) (FeedPage, error) {
	sortBy := adaptFirst(q.Filter.Get("sort"), dongpian.ShortSortOptions[0].Value)
	sf, err := d.cl.ShortDramaFeed(ctx, sortBy, q.Cursor, dongpianShortPageSize)
	if err != nil {
		return FeedPage{}, err
	}
	items := make([]MediaCard, 0, len(sf.Items))
	for _, it := range sf.Items {
		id := adaptFirst(it.Card.ID, it.Entry.Token)
		if id == "" {
			continue
		}
		rawCoverURL := adaptFirst(it.Card.PosterURL, it.Card.BackdropURL)
		items = append(items, MediaCard{
			Source:      ModeDongpian,
			ID:          id,
			Title:       adaptFirst(it.Card.Title, it.Entry.DisplayName, id),
			Subtitle:    adaptFirst(it.Card.Remarks, it.Entry.DisplayName, dongpianCardMeta(it.Card)),
			Author:      strings.Join(it.Card.Actors, " / "),
			Cover:       d.e.ImageURL(ModeDongpian, rawCoverURL),
			CoverFormat: "auto",
			Aspect:      Aspect9x16,
			Badge:       adaptFirst(it.Card.Remarks, "短剧"),
			Score:       it.Card.Score,
			IsVertical:  true,
			Extra: map[string]any{
				"contentKind":  "short_drama",
				"token":        it.Entry.Token,
				"episodeId":    it.Entry.EpisodeID,
				"episodeTitle": it.Entry.DisplayName,
				"providerId":   it.Entry.ProviderID,
				"title":        it.Card.Title,
				"cover":        rawCoverURL,
			},
		})
	}
	out := FeedPage{Items: items}
	if sf.HasMore && sf.NextCursor != "" {
		out.NextCursor = sf.NextCursor
		out.HasMore = true
	}
	return out, nil
}

func dongpianFilterVal(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "全部" {
		return ""
	}
	return v
}

func dongpianCatalogFiltersFor(spec dongpian.ChannelSpec) []FilterGroup {
	groups := make([]FilterGroup, 0, len(dongpian.CatalogFilters))
	for _, g := range dongpian.CatalogFilters {
		opts := make([]FilterOption, 0, len(g.Options))
		for _, o := range g.Options {
			opts = append(opts, FilterOption{Value: o.Value, Label: o.Label})
		}
		if spec.ID != "" && spec.ID != "catalog" && g.Key == "kind" && slices.ContainsFunc(opts, func(o FilterOption) bool { return o.Value == spec.ID }) {
			continue
		}
		groups = append(groups, FilterGroup{Key: g.Key, Label: g.Label, Options: opts})
	}
	return groups
}

func (d *dongpianMode) catalogFeed(ctx context.Context, spec dongpian.ChannelSpec, q FeedQuery) (FeedPage, error) {
	page := max(1, adaptAtoi(q.Cursor))
	var filterMap map[string]string
	if len(q.Filter) > 0 {
		filterMap = make(map[string]string, len(q.Filter))
		for k := range q.Filter {
			if v := dongpianFilterVal(q.Filter.Get(k)); v != "" {
				filterMap[k] = v
			}
		}
	}
	browseKind := spec.ID
	if browseKind == "catalog" {
		browseKind = dongpianFilterVal(q.Filter.Get("kind"))
	}
	pg, err := d.cl.BrowseCatalog(ctx, dongpian.BrowseQuery{
		Kind:    browseKind,
		Genre:   dongpianFilterVal(q.Filter.Get("genre")),
		Area:    dongpianFilterVal(q.Filter.Get("area")),
		Year:    dongpianFilterVal(q.Filter.Get("year")),
		Sort:    adaptFirst(q.Filter.Get("sort"), "trending"),
		Page:    page,
		Limit:   dongpianPageSize,
		Filters: filterMap,
	})
	if err != nil {
		return FeedPage{}, err
	}
	out := FeedPage{
		Filters: dongpianCatalogFiltersFor(spec),
		Items:   d.catalogCards(pg.Cards),
	}
	if pg.HasMore {
		out.NextCursor = strconv.Itoa(page + 1)
		out.HasMore = true
	}
	return out, nil
}

func (d *dongpianMode) calendarFeed(ctx context.Context, q FeedQuery) (FeedPage, error) {
	kind := adaptFirst(q.Filter.Get("kind"), "all")
	days, err := d.cl.WatchCalendar(ctx, kind)
	if err != nil {
		return FeedPage{}, err
	}
	var out FeedPage
	for _, day := range days {
		if len(day.Cards) == 0 {
			continue
		}
		out.Shelves = append(out.Shelves, Shelf{
			ID:     adaptFirst(day.Day, day.Label),
			Title:  adaptFirst(day.Label, day.Day),
			Aspect: Aspect2x3,
			Items:  d.catalogCards(day.Cards),
		})
	}
	return out, nil
}

func dongpianCardMeta(c dongpian.CatalogCard) string {
	var parts []string
	if c.Year > 0 {
		parts = append(parts, strconv.Itoa(c.Year))
	}
	if a := strings.TrimSpace(c.Area); a != "" {
		parts = append(parts, a)
	}
	if len(c.Genres) > 0 {
		parts = append(parts, strings.Join(c.Genres[:min(2, len(c.Genres))], "/"))
	}
	return strings.Join(parts, " · ")
}

func (d *dongpianMode) catalogCards(cs []dongpian.CatalogCard) []MediaCard {
	out := make([]MediaCard, 0, len(cs))
	for _, c := range cs {
		if c.ID != "" {
			out = append(out, d.catalogCard(c))
		}
	}
	return out
}

func (d *dongpianMode) catalogCard(c dongpian.CatalogCard) MediaCard {
	isVert := strings.EqualFold(strings.TrimSpace(c.ContentKind), "short_drama")
	kind := strings.ToLower(strings.TrimSpace(c.ContentKind))
	author := strings.Join(c.Directors, " / ")
	if author == "" && len(c.Actors) > 0 {
		author = strings.Join(c.Actors[:min(3, len(c.Actors))], " / ")
	}
	rawCoverURL := adaptFirst(c.PosterURL, c.BackdropURL)
	return MediaCard{
		Source:      ModeDongpian,
		ID:          c.ID,
		Title:       c.Title,
		Subtitle:    adaptFirst(dongpianCardMeta(c), c.Remarks),
		Author:      author,
		Cover:       d.e.catalogPoster(d, ModeDongpian, c.ID, rawCoverURL),
		CoverFormat: "auto",
		Aspect:      dongpianCardAspect(c.ContentKind),
		Badge:       c.Remarks,
		Score:       c.Score,
		IsLive:      kind == "tv_live" || kind == "radio" || dongpian.IsLiveURLKind(kind),
		IsVertical:  isVert,
		Extra: map[string]any{
			"contentKind": c.ContentKind,
			"workId":      c.WorkID,
		},
	}
}

func encodeDongpianEpisodeID(token, epID string) string {
	token = strings.TrimSpace(token)
	epID = strings.TrimSpace(epID)
	switch {
	case token != "" && epID != "":
		return token + "|" + epID
	case token != "":
		return token
	case epID != "":
		return "|" + epID
	default:
		return ""
	}
}

func decodeDongpianEpisodeID(raw string) (token, epID string) {
	s := strings.TrimSpace(raw)
	if tok, eid, ok := strings.Cut(s, "|"); ok {
		return strings.TrimSpace(tok), strings.TrimSpace(eid)
	}
	return s, ""
}

func (d *dongpianMode) loadBundle(ctx context.Context, variantID string) (dongpianWorkBundle, error) {
	variantID = strings.TrimSpace(variantID)
	if variantID == "" {
		return dongpianWorkBundle{}, errBadRequest("缺少 id")
	}
	if cached, ok := d.bundles.get(variantID); ok {
		return cached, nil
	}
	var (
		wg     sync.WaitGroup
		det    dongpian.WorkDetail
		eps    []dongpian.EpisodeItem
		detErr error
		epsErr error
	)
	wg.Add(2)
	go func() { defer wg.Done(); det, detErr = d.cl.Detail(ctx, variantID) }()
	go func() { defer wg.Done(); eps, epsErr = d.cl.AllEpisodes(ctx, variantID) }()
	wg.Wait()
	if detErr != nil && epsErr != nil {
		return dongpianWorkBundle{}, detErr
	}
	if det.Card.ID == "" {
		det.Card.ID = variantID
	}
	bundle := dongpianWorkBundle{Detail: det, Episodes: eps}
	if len(eps) > 0 {
		d.bundles.put(variantID, bundle)
	}
	return bundle, nil
}

func dongpianEpisodes(items []dongpian.EpisodeItem) []Episode {
	out := make([]Episode, 0, len(items))
	for i, ep := range items {
		title := strings.TrimSpace(ep.Title)
		if title == "" {
			title = fmt.Sprintf("第%d集", max(ep.Number, i+1))
		}
		out = append(out, Episode{
			Index: i,
			ID:    encodeDongpianEpisodeID(ep.Token, ep.ID),
			Title: title,
			Extra: map[string]any{
				"token":     ep.Token,
				"episodeId": ep.ID,
			},
		})
	}
	return out
}

func dongpianBuildRoutes(eps []Episode) []Route {
	routes := make([]Route, 0, len(dongpian.Routes))
	for _, sp := range dongpian.Routes {
		routes = append(routes, Route{
			ID:       sp.ID,
			Name:     adaptFirst(sp.Name, sp.ID),
			Episodes: eps,
		})
	}
	return routes
}

func dongpianFindRoute(routeID string) dongpian.RouteSpec {
	routeID = strings.TrimSpace(routeID)
	for _, sp := range dongpian.Routes {
		if sp.ID == routeID {
			return sp
		}
	}
	return dongpian.Routes[0]
}

func dongpianRouteIDForProvider(providerID string) string {
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		return dongpian.Routes[0].ID
	}
	for _, sp := range dongpian.Routes {
		if sp.ProviderID != "" && sp.ProviderID == providerID {
			return sp.ID
		}
	}
	if strings.HasPrefix(providerID, "official-") || strings.HasPrefix(providerID, "byte") {
		return dongpian.Routes[0].ID
	}
	return "direct"
}

func dongpianRouteRefs(activeRouteID string) []RouteRef {
	out := make([]RouteRef, 0, len(dongpian.Routes))
	for _, sp := range dongpian.Routes {
		out = append(out, RouteRef{
			ID:     sp.ID,
			Name:   adaptFirst(sp.Name, sp.ID),
			Active: sp.ID == activeRouteID,
		})
	}
	return out
}

func (d *dongpianMode) Detail(ctx context.Context, q DetailQuery) (Detail, error) {
	bundle, err := d.loadBundle(ctx, q.ID)
	if err != nil {
		return Detail{}, err
	}
	det := bundle.Detail
	eps := dongpianEpisodes(bundle.Episodes)
	card := d.catalogCard(det.Card)
	card.TotalEpisodes = max(det.TotalEpisodeCount, det.CurrentEpisodeCount, len(eps))
	if det.EpisodeProgressText != "" && card.Badge == "" {
		card.Badge = det.EpisodeProgressText
	}

	tags := slices.Clone(det.Card.Genres)
	if det.EpisodeProgressText != "" && !slices.Contains(tags, det.EpisodeProgressText) {
		tags = append(tags, det.EpisodeProgressText)
	}
	year := ""
	if det.Card.Year > 0 {
		year = strconv.Itoa(det.Card.Year)
	}

	relAspect := dongpianCardAspect(det.Card.ContentKind)
	related := make([]MediaCard, 0, len(det.Variants))
	for _, v := range det.Variants {
		if v.ID == "" || v.ID == det.Card.ID {
			continue
		}
		related = append(related, MediaCard{
			Source:      ModeDongpian,
			ID:          v.ID,
			Title:       adaptFirst(v.Title, det.Card.Title, v.ID),
			Subtitle:    adaptFirst(v.Remarks, v.Season),
			Cover:       d.e.ImageURL(ModeDongpian, adaptFirst(det.Card.PosterURL, det.Card.BackdropURL)),
			CoverFormat: "auto",
			Aspect:      relAspect,
			Badge:       adaptFirst(v.Season, "同系列"),
			Extra:       map[string]any{},
		})
	}

	return Detail{
		Card:               card,
		Description:        adaptFirst(det.Description, det.Card.Description),
		Tags:               tags,
		Year:               year,
		Area:               det.Card.Area,
		Actors:             det.Card.Actors,
		Routes:             dongpianBuildRoutes(eps),
		ResumeRouteID:      dongpian.Routes[0].ID,
		ResumeEpisodeIndex: 0,
		ResumePositionSec:  0,
		Related:            related,
	}, nil
}

// applyDetailResume overlays fresh local watch history onto a Detail copy so
// cachedDetail can cache a resume-free projection without leaking stale progress.
func (d *dongpianMode) applyDetailResume(det *Detail) {
	if det == nil || det.Card.ID == "" {
		return
	}
	if det.ResumeRouteID == "" {
		det.ResumeRouteID = dongpian.Routes[0].ID
	}
	hStore := d.hist()
	if hStore == nil {
		return
	}
	h, ok := hStore.Get(det.Card.ID)
	if !ok {
		return
	}
	det.ResumePositionSec = resumeSec(int(h.PositionSec), int(h.DurationSec))
	det.ResumeRouteID = dongpianRouteIDForProvider(h.ProviderID)
	if len(det.Routes) > 0 {
		eps := det.Routes[0].Episodes
		if i := slices.IndexFunc(eps, func(e Episode) bool {
			epID := dongpianExtraString(e.Extra, "episodeId")
			epTok := dongpianExtraString(e.Extra, "token")
			return (h.EpisodeID != "" && (e.ID == h.EpisodeID || epID == h.EpisodeID)) ||
				(h.EpisodeToken != "" && epTok == h.EpisodeToken)
		}); i >= 0 {
			det.ResumeEpisodeIndex = i
		} else if h.EpisodeNum > 0 && len(eps) > 0 {
			det.ResumeEpisodeIndex = min(h.EpisodeNum-1, len(eps)-1)
		}
	}
}

func dongpianExtraString(extra map[string]any, key string) string {
	if extra == nil {
		return ""
	}
	s, _ := extra[key].(string)
	return strings.TrimSpace(s)
}

func dongpianURLStreamType(streamURL string) string {
	u, err := url.Parse(strings.TrimSpace(streamURL))
	if err != nil {
		return ""
	}
	lp := strings.ToLower(u.Path)
	switch {
	case strings.HasSuffix(lp, ".m3u8"):
		return "hls"
	case strings.HasSuffix(lp, ".mpd"):
		return "dash"
	case strings.HasSuffix(lp, ".mp3"):
		return "mp3"
	case strings.HasSuffix(lp, ".aac"):
		return "aac"
	case strings.HasSuffix(lp, ".m4a"):
		return "m4a"
	case strings.HasSuffix(lp, ".flv"):
		return "flv"
	default:
		return ""
	}
}

func dongpianStreamType(urlKind, streamURL string) string {
	switch strings.ToLower(strings.TrimSpace(urlKind)) {
	case "m3u8", "hls", "live_hls":
		return "hls"
	case "dash", "mpd":
		return "dash"
	case "mp4":
		if adaptStreamType(streamURL) == "hls" {
			return "hls"
		}
		return "mp4"
	default:
		if t := dongpianURLStreamType(streamURL); t != "" {
			return t
		}
		return adaptStreamType(streamURL)
	}
}

func resolvedDongpianStreamType(urlKind, rawURL, proxiedURL string) string {
	switch dongpianURLStreamType(proxiedURL) {
	case "hls":
		return "hls"
	case "dash":
		return "dash"
	case "mp4":
		k := strings.ToLower(strings.TrimSpace(urlKind))
		if k == "m3u8" || k == "hls" || k == "mp4" || k == "" {
			return "mp4"
		}
	}
	return dongpianStreamType(urlKind, rawURL)
}

func dongpianQualities(res dongpian.ResolvedStream) []Quality {
	seen := map[string]bool{}
	var out []Quality
	for _, l := range res.Lines {
		id := strings.TrimSpace(l.ProviderID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, Quality{
			ID:     id,
			Label:  adaptFirst(l.Label, l.Quality, id),
			Active: id == res.ProviderID,
		})
	}
	if len(out) == 0 && res.ProviderID != "" {
		out = append(out, Quality{
			ID:     res.ProviderID,
			Label:  adaptFirst(res.Label, res.ProviderID),
			Active: true,
		})
	}
	return out
}

func dongpianDanmakuEndpoint(variantID, realEpID string, epIdx int) string {
	targetID := variantID
	if realEpID != "" {
		targetID = variantID + "|" + realEpID
	}
	return "/api/v1/danmaku?" + url.Values{
		"source": {string(ModeDongpian)},
		"id":     {targetID},
		"ep":     {strconv.Itoa(epIdx)},
	}.Encode()
}

func isDongpianDirectLine(providerID string, lines []dongpian.LineOption) bool {
	if providerID == "direct" {
		return true
	}
	for _, l := range lines {
		if l.ProviderID == providerID && !l.ResolveRequired && l.URL != "" {
			return true
		}
	}
	return false
}

func pickDongpianDirectLine(lines []dongpian.LineOption) (dongpian.LineOption, bool) {
	for _, l := range lines {
		if !l.ResolveRequired && strings.TrimSpace(l.URL) != "" {
			return l, true
		}
	}
	return dongpian.LineOption{}, false
}

func (d *dongpianMode) resolveStream(ctx context.Context, token, preferredProvider string) (dongpian.ResolvedStream, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return dongpian.ResolvedStream{}, errBadRequest("缺少剧集播放凭证")
	}
	if preferredProvider == "direct" {
		res, err := d.cl.ResolvePlayable(ctx, token, "direct")
		if err == nil {
			if isDongpianDirectLine(res.ProviderID, res.Lines) && res.StreamURL != "" {
				return res, nil
			}
			if dl, ok := pickDongpianDirectLine(res.Lines); ok {
				res.StreamURL = dl.URL
				res.URLKind = adaptFirst(dl.URLKind, "m3u8")
				res.ProviderID = dl.ProviderID
				res.Label = dl.Label
				return res, nil
			}
			if res.StreamURL != "" {
				return res, nil
			}
		}
		if epRes, eerr := d.cl.ResolveEpisode(ctx, token); eerr == nil {
			if dl, ok := pickDongpianDirectLine(epRes.Lines); ok {
				return dongpian.ResolvedStream{
					StreamURL:        dl.URL,
					URLKind:          adaptFirst(dl.URLKind, "m3u8"),
					ProviderID:       dl.ProviderID,
					Label:            dl.Label,
					EpisodeID:        epRes.EpisodeID,
					EpisodeToken:     adaptFirst(epRes.EpisodeToken, token),
					DisplayName:      epRes.DisplayName,
					NextEpisodeToken: epRes.NextEpisodeToken,
					Lines:            epRes.Lines,
				}, nil
			}
		}
		if err != nil {
			return dongpian.ResolvedStream{}, err
		}
	}
	res, err := d.cl.ResolvePlayable(ctx, token, preferredProvider)
	if err != nil {
		return dongpian.ResolvedStream{}, err
	}
	if strings.TrimSpace(res.StreamURL) == "" {
		return dongpian.ResolvedStream{}, ErrUpstream(errors.New("未返回可播放的视频地址"))
	}
	return res, nil
}

func (d *dongpianMode) resolveAndOpenStream(ctx context.Context, scope *PlayScope, token, preferredProvider string) (dongpian.ResolvedStream, string, error) {
	res, err := d.resolveStream(ctx, token, preferredProvider)
	if err != nil {
		return dongpian.ResolvedStream{}, "", err
	}
	mc := d.cl.MediaClient()
	seekable := !res.IsLiveStream()
	timeout := dongpianLiveOpenTimeout
	if seekable {
		timeout = dongpianVodOpenTimeout
	}
	streamURL, err := openDongpianCoreStream(ctx, scope, res.StreamURL, res.Headers, mc, seekable, timeout)
	if err == nil || ctx.Err() != nil {
		return res, streamURL, err
	}

	triedURL := strings.TrimSpace(res.StreamURL)
	triedProvider := strings.TrimSpace(res.ProviderID)
	triedLabel := strings.TrimSpace(res.Label)
	triedDirect := isDongpianDirectLine(triedProvider, res.Lines)

	var directCands, officialCands []dongpian.LineOption
	for _, ln := range res.Lines {
		if ln.ResolveRequired {
			officialCands = append(officialCands, ln)
		} else {
			directCands = append(directCands, ln)
		}
	}
	var ordered []dongpian.LineOption
	if triedDirect || strings.EqualFold(strings.TrimSpace(preferredProvider), "direct") {
		ordered = append(ordered, directCands...)
		if !strings.EqualFold(strings.TrimSpace(preferredProvider), "direct") {
			ordered = append(ordered, officialCands...)
		}
	} else {
		ordered = append(ordered, officialCands...)
		ordered = append(ordered, directCands...)
	}

	maxAttempts := 8
	if !seekable {
		maxAttempts = 5
	}
	attempts := 0
	for _, ln := range ordered {
		if ctx.Err() != nil || attempts >= maxAttempts {
			break
		}
		if triedProvider != "" && strings.EqualFold(strings.TrimSpace(ln.ProviderID), triedProvider) && ln.ResolveRequired {
			if triedLabel == "" || strings.TrimSpace(ln.Label) == "" || strings.EqualFold(strings.TrimSpace(ln.Label), triedLabel) {
				continue
			}
		}
		cand := ln
		if ln.ResolveRequired {
			ticket := strings.TrimPrefix(strings.TrimSpace(ln.URL), "resolve://")
			if ticket == "" {
				continue
			}
			attempts++
			resolved, rerr := d.cl.ResolveLine(ctx, ticket)
			if rerr != nil || strings.TrimSpace(resolved.URL) == "" {
				continue
			}
			if resolved.ProviderID == "" {
				resolved.ProviderID = ln.ProviderID
			}
			if resolved.Label == "" {
				resolved.Label = ln.Label
			}
			cand = resolved
		} else {
			if strings.TrimSpace(cand.URL) == "" || strings.TrimSpace(cand.URL) == triedURL {
				continue
			}
			attempts++
		}
		candSeekable := seekable && !cand.IsLiveStream()
		su, serr := openDongpianCoreStream(ctx, scope, cand.URL, res.Headers, mc, candSeekable, dongpianFallbackOpenTimeout)
		if serr == nil {
			res.StreamURL = cand.URL
			if cand.URLKind != "" {
				res.URLKind = cand.URLKind
			}
			if cand.IsLiveStream() {
				res.IsLive = true
			}
			if cand.ProviderID != "" {
				res.ProviderID = cand.ProviderID
			}
			if cand.Label != "" {
				res.Label = cand.Label
			}
			return res, su, nil
		}
	}
	return res, "", err
}

func (d *dongpianMode) rememberPlay(variantID string, meta dongpianPlayMeta) {
	if variantID == "" {
		return
	}
	d.mu.Lock()
	if len(d.activePlays) >= 256 {
		clear(d.activePlays)
	}
	d.activePlays[variantID] = meta
	d.mu.Unlock()
}

func (d *dongpianMode) resumePosition(variantID, episodeID, token string, epIdx int) int {
	var pos, dur int
	var at time.Time
	wantNum := epIdx + 1

	if hStore := d.hist(); hStore != nil {
		if h, ok := hStore.Get(variantID); ok {
			sameEp := (episodeID != "" && h.EpisodeID == episodeID) ||
				(token != "" && h.EpisodeToken == token) ||
				(h.EpisodeNum == wantNum)
			if sameEp {
				pos, dur, at = int(h.PositionSec), int(h.DurationSec), h.UpdatedAt
			}
		}
	}
	if d.e != nil && d.e.hub != nil {
		if it, ok := d.e.hub.Get(hub.Source(ModeDongpian), variantID); ok && !it.Live {
			sameEp := it.Episode == 0 || it.Episode == wantNum
			if sameEp && (at.IsZero() || it.WatchedAt.After(at)) {
				pos, dur = int(it.Progress.Seconds()), int(it.Duration.Seconds())
			}
		}
	}
	return resumeSec(pos, dur)
}

func (d *dongpianMode) Play(ctx context.Context, scope *PlayScope, req PlayRequest) (PlaySession, error) {
	routeSpec := dongpianFindRoute(req.RouteID)
	preferredProvider := adaptFirst(strings.TrimSpace(req.Quality), routeSpec.ProviderID)

	tokFromEp, epIDFromEp := decodeDongpianEpisodeID(req.EpisodeID)
	tokFromExtra := dongpianExtraString(req.Extra, "token")
	epIDFromExtra := dongpianExtraString(req.Extra, "episodeId")

	if tokFromEp == "" && req.EpisodeIndex == 0 && tokFromExtra != "" {
		if preferredProvider == "" {
			preferredProvider = dongpianExtraString(req.Extra, "providerId")
		}
		res, streamURL, err := d.resolveAndOpenStream(ctx, scope, tokFromExtra, preferredProvider)
		if err != nil {
			return PlaySession{}, err
		}
		variantID := adaptFirst(req.ID, tokFromExtra)
		realEpID := adaptFirst(res.EpisodeID, epIDFromExtra)
		title := adaptFirst(dongpianExtraString(req.Extra, "title"), res.DisplayName, variantID)
		epTitle := adaptFirst(res.DisplayName, dongpianExtraString(req.Extra, "episodeTitle"), "第1集")
		rawCoverURL := dongpianExtraString(req.Extra, "cover")

		isLive := res.IsLiveStream()
		d.rememberPlay(variantID, dongpianPlayMeta{
			title:        title,
			posterURL:    rawCoverURL,
			contentKind:  "short_drama",
			episodeID:    realEpID,
			episodeToken: tokFromExtra,
			episodeNum:   1,
			episodeTitle: epTitle,
			providerID:   res.ProviderID,
			isLive:       isLive,
		})

		resumePos := 0
		if !isLive {
			resumePos = d.resumePosition(variantID, realEpID, tokFromExtra, 0)
		}
		sess := PlaySession{
			ID:                variantID,
			Title:             title,
			Subtitle:          epTitle,
			Cover:             d.e.ImageURL(ModeDongpian, rawCoverURL),
			IsLive:            isLive,
			IsVertical:        true,
			AspectRatio:       9.0 / 16.0,
			StreamURL:         streamURL,
			StreamType:        resolvedDongpianStreamType(res.URLKind, res.StreamURL, streamURL),
			ResumePositionSec: resumePos,
			Qualities:         dongpianQualities(res),
			Routes:            dongpianRouteRefs(routeSpec.ID),
			Episodes:          []Episode{},
		}
		if realEpID != "" {
			sess.Danmaku = DanmakuInfo{
				Supported: true,
				Mode:      "vod",
				Endpoint:  dongpianDanmakuEndpoint(variantID, realEpID, 0),
			}
		}
		return sess, nil
	}

	variantID := strings.TrimSpace(req.ID)
	if tokFromEp == "" && strings.Contains(variantID, "|") {
		tokFromEp, epIDFromEp = decodeDongpianEpisodeID(variantID)
	}

	bundle, bundleErr := d.loadBundle(ctx, variantID)
	if bundleErr != nil && tokFromEp == "" {
		return PlaySession{}, bundleErr
	}

	var (
		idx     = max(req.EpisodeIndex, 0)
		token   = tokFromEp
		epID    = epIDFromEp
		epTitle string
		eps     []Episode
	)
	if len(bundle.Episodes) > 0 {
		eps = dongpianEpisodes(bundle.Episodes)
		if token != "" || epID != "" {
			if i := slices.IndexFunc(bundle.Episodes, func(e dongpian.EpisodeItem) bool {
				return (token != "" && e.Token == token) || (epID != "" && e.ID == epID)
			}); i >= 0 {
				idx = i
			}
		}
		idx = min(max(idx, 0), len(bundle.Episodes)-1)
		chosen := bundle.Episodes[idx]
		token = adaptFirst(token, chosen.Token)
		epID = adaptFirst(epID, chosen.ID)
		epTitle = eps[idx].Title
	}
	if token == "" {
		return PlaySession{}, ErrUpstream(errors.New("未获取到剧集播放凭证"))
	}

	res, streamURL, err := d.resolveAndOpenStream(ctx, scope, token, preferredProvider)
	if err != nil {
		return PlaySession{}, err
	}

	card := bundle.Detail.Card
	realEpID := adaptFirst(res.EpisodeID, epID)
	title := adaptFirst(card.Title, res.DisplayName, variantID)
	subtitle := adaptFirst(epTitle, res.DisplayName)
	rawCoverURL := adaptFirst(card.PosterURL, card.BackdropURL)
	isVert := strings.EqualFold(strings.TrimSpace(card.ContentKind), "short_drama")
	aspectRatio := 16.0 / 9.0
	if isVert {
		aspectRatio = 9.0 / 16.0
	}
	author := strings.Join(card.Directors, " / ")
	if author == "" && len(card.Actors) > 0 {
		author = strings.Join(card.Actors[:min(3, len(card.Actors))], " / ")
	}

	isLive := res.IsLiveStream()
	d.rememberPlay(variantID, dongpianPlayMeta{
		title:        title,
		posterURL:    rawCoverURL,
		contentKind:  card.ContentKind,
		remarks:      card.Remarks,
		episodeID:    realEpID,
		episodeToken: token,
		episodeNum:   idx + 1,
		episodeTitle: subtitle,
		providerID:   res.ProviderID,
		isLive:       isLive,
	})

	resumePos := 0
	if !isLive {
		resumePos = d.resumePosition(variantID, realEpID, token, idx)
	}
	sess := PlaySession{
		ID:                  variantID,
		Title:               title,
		Subtitle:            subtitle,
		Author:              author,
		Cover:               d.e.ImageURL(ModeDongpian, rawCoverURL),
		IsLive:              isLive,
		IsVertical:          isVert,
		AspectRatio:         aspectRatio,
		StreamURL:           streamURL,
		StreamType:          resolvedDongpianStreamType(res.URLKind, res.StreamURL, streamURL),
		ResumePositionSec:   resumePos,
		Qualities:           dongpianQualities(res),
		Routes:              dongpianRouteRefs(routeSpec.ID),
		Episodes:            eps,
		CurrentEpisodeIndex: idx,
	}
	if isLive {
		sess.Description = adaptFirst(bundle.Detail.Description, card.Description)
		sess.Subtitle = adaptFirst(card.Remarks, subtitle)
	}
	if realEpID != "" {
		sess.Danmaku = DanmakuInfo{
			Supported: true,
			Mode:      "vod",
			Endpoint:  dongpianDanmakuEndpoint(variantID, realEpID, idx),
		}
	}
	if idx+1 < len(eps) {
		next := d.catalogCard(card)
		next.Episode = idx + 2
		next.Subtitle = eps[idx+1].Title
		sess.NextCard = &next
	}
	return sess, nil
}

func (d *dongpianMode) Danmaku(ctx context.Context, id string, ep, seg int) ([]DanmakuItem, error) {
	if seg < 0 || seg > int((1<<63-1)/adaptDanmakuSeg)-1 {
		return []DanmakuItem{}, nil
	}
	var realEpID string
	if _, eid, ok := strings.Cut(strings.TrimSpace(id), "|"); ok && strings.TrimSpace(eid) != "" {
		realEpID = strings.TrimSpace(eid)
	} else if eid, ok := strings.CutPrefix(strings.TrimSpace(id), "ep:"); ok && strings.TrimSpace(eid) != "" {
		realEpID = strings.TrimSpace(eid)
	} else {
		bundle, err := d.loadBundle(ctx, id)
		if err != nil {
			return nil, err
		}
		if ep < 0 || ep >= len(bundle.Episodes) {
			return nil, errBadRequest("没有这一集")
		}
		realEpID = bundle.Episodes[ep].ID
	}
	if realEpID == "" {
		return []DanmakuItem{}, nil
	}
	all, ok := d.danmaku.get(realEpID)
	if !ok {
		var err error
		if all, err = d.cl.Danmaku(ctx, realEpID); err != nil {
			return nil, err
		}
		d.danmaku.put(realEpID, all)
	}
	fromSec := (time.Duration(seg) * adaptDanmakuSeg).Seconds()
	toSec := (time.Duration(seg+1) * adaptDanmakuSeg).Seconds()
	out := []DanmakuItem{}
	for _, it := range all {
		text := strings.TrimSpace(it.Text)
		sec := it.TimeMs / 1000.0
		if text == "" || sec < fromSec || sec >= toSec {
			continue
		}
		mode := it.Mode
		if mode != 4 && mode != 5 {
			mode = 1
		}
		out = append(out, DanmakuItem{
			TimeSec: sec,
			Text:    text,
			Color:   adaptColor(it.Color),
			Mode:    mode,
			Size:    25,
		})
	}
	slices.SortStableFunc(out, func(a, b DanmakuItem) int {
		switch {
		case a.TimeSec < b.TimeSec:
			return -1
		case a.TimeSec > b.TimeSec:
			return 1
		default:
			return 0
		}
	})
	return out, nil
}

func dongpianAnswerSnippet(answer string, maxRunes int) string {
	flat := strings.Join(strings.Fields(strings.TrimSpace(answer)), " ")
	if flat == "" || maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(flat) <= maxRunes {
		return flat
	}
	runes := []rune(flat)
	return string(runes[:maxRunes]) + "…"
}

func (d *dongpianMode) Search(ctx context.Context, q, cursor string) (SearchSection, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return SearchSection{Items: []MediaCard{}}, nil
	}
	page := max(1, adaptAtoi(cursor))
	pg, err := d.cl.BrowseCatalog(ctx, dongpian.BrowseQuery{
		Query: q,
		Page:  page,
		Limit: dongpianPageSize,
	})
	cards := d.catalogCards(pg.Cards)
	seen := make(map[string]bool, len(cards))
	for _, c := range cards {
		seen[c.ID] = true
	}

	if page == 1 && (len(cards) < 3 || utf8.RuneCountInString(q) >= 10) {
		aiCtx, cancel := context.WithTimeout(ctx, dongpianAISearchTimeout)
		aiRes, aiErr := d.cl.AISearch(aiCtx, q, nil)
		cancel()
		if aiErr == nil {
			snippet := dongpianAnswerSnippet(aiRes.Answer, 48)
			for _, ac := range aiRes.Cards {
				if ac.ID == "" || seen[ac.ID] {
					continue
				}
				seen[ac.ID] = true
				mc := d.catalogCard(ac)
				mc.Badge = "AI找片"
				if snippet != "" {
					if mc.Subtitle == "" {
						mc.Subtitle = snippet
					} else {
						mc.Subtitle = mc.Subtitle + " · " + snippet
					}
				}
				cards = append(cards, mc)
			}
		}
	}

	if err != nil && len(cards) == 0 {
		return SearchSection{}, err
	}
	var nextCursor string
	if pg.HasMore {
		nextCursor = strconv.Itoa(page + 1)
	}
	return SearchSection{
		Items:      adaptCards(cards),
		NextCursor: nextCursor,
	}, nil
}

func (d *dongpianMode) aiSearch(ctx context.Context, prompt string) (string, []MediaCard, error) {
	res, err := d.cl.AISearch(ctx, prompt, nil)
	if err != nil {
		return "", nil, err
	}
	return res.Answer, adaptCards(d.catalogCards(res.Cards)), nil
}

func (d *dongpianMode) Suggest(ctx context.Context, q string) ([]string, error) {
	items, err := d.cl.Suggest(ctx, strings.TrimSpace(q))
	if err != nil {
		return nil, err
	}
	return dongpianSuggestionLabels(items), nil
}

func (d *dongpianMode) Hot(ctx context.Context) ([]string, error) {
	items, err := d.cl.Suggest(ctx, "")
	if err != nil {
		return nil, err
	}
	return dongpianSuggestionLabels(items), nil
}

func dongpianSuggestionLabels(items []dongpian.Suggestion) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		label := strings.TrimSpace(it.Label)
		if label != "" && !slices.Contains(out, label) {
			out = append(out, label)
		}
	}
	return out
}

func (d *dongpianMode) Report(_ context.Context, r ProgressReport) error {
	hStore := d.hist()
	if hStore == nil {
		return nil
	}
	variantID := adaptFirst(r.ID, r.Card.ID)
	if variantID == "" || r.PositionSec < 0 {
		return nil
	}
	epNum := max(r.EpisodeIndex+1, 1)

	d.mu.Lock()
	meta := d.activePlays[variantID]
	d.mu.Unlock()

	prev, _ := hStore.Get(variantID)
	var epID, epToken, epTitle, providerID string
	if meta.episodeNum == epNum {
		epID = meta.episodeID
		epToken = meta.episodeToken
		epTitle = meta.episodeTitle
		providerID = meta.providerID
	}
	if (epID == "" || epToken == "") && d.bundles != nil {
		if b, ok := d.bundles.get(variantID); ok && r.EpisodeIndex >= 0 && r.EpisodeIndex < len(b.Episodes) {
			ep := b.Episodes[r.EpisodeIndex]
			epID = adaptFirst(epID, ep.ID)
			epToken = adaptFirst(epToken, ep.Token)
			epTitle = adaptFirst(epTitle, ep.Title)
		}
	}
	if prev.EpisodeNum == epNum {
		epID = adaptFirst(epID, prev.EpisodeID)
		epToken = adaptFirst(epToken, prev.EpisodeToken)
		epTitle = adaptFirst(epTitle, prev.EpisodeTitle)
	}
	providerID = adaptFirst(providerID, meta.providerID, prev.ProviderID)

	posSec := float64(r.PositionSec)
	durSec := float64(r.DurationSec)
	if meta.isLive {
		posSec = 0
		durSec = 0
	}
	hStore.Put(dongpian.HistoryEntry{
		VariantID:    variantID,
		Title:        adaptFirst(r.Card.Title, meta.title, prev.Title, variantID),
		PosterURL:    adaptFirst(rawCover(r.Card.Cover), meta.posterURL, prev.PosterURL),
		ContentKind:  adaptFirst(meta.contentKind, prev.ContentKind),
		Remarks:      adaptFirst(r.Card.Badge, meta.remarks, prev.Remarks),
		EpisodeID:    epID,
		EpisodeToken: epToken,
		EpisodeNum:   epNum,
		EpisodeTitle: epTitle,
		ProviderID:   providerID,
		PositionSec:  posSec,
		DurationSec:  durSec,
		UpdatedAt:    time.Now().UTC(),
	})
	if r.Finished || r.Flush {
		return hStore.Flush()
	}
	return nil
}

func (d *dongpianMode) RemoveHistory(id string) error {
	if hStore := d.hist(); hStore != nil {
		hStore.Remove(id)
	}
	return nil
}

func (d *dongpianMode) Recent(context.Context) ([]hub.Item, error) {
	hStore := d.hist()
	if hStore == nil {
		return nil, nil
	}
	entries := hStore.List()
	out := make([]hub.Item, 0, len(entries))
	for _, e := range entries {
		if e.VariantID == "" {
			continue
		}
		out = append(out, hub.Item{
			Source:    hub.Source(ModeDongpian),
			ID:        e.VariantID,
			Episode:   max(e.EpisodeNum, 1),
			Title:     e.Title,
			Cover:     e.PosterURL,
			Duration:  time.Duration(e.DurationSec * float64(time.Second)),
			Progress:  time.Duration(e.PositionSec * float64(time.Second)),
			WatchedAt: e.UpdatedAt,
		})
	}
	return out, nil
}

func (d *dongpianMode) Auth(ctx context.Context) AuthState {
	actx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	st, err := d.cl.AuthStatus(actx)
	signedIn := err == nil && st.SignedIn
	account := ""
	if signedIn {
		account = adaptFirst(st.Nickname, st.UserID)
	}
	return AuthState{
		SignedIn:  signedIn,
		Account:   account,
		CanQR:     false,
		CanImport: true,
	}
}

func (d *dongpianMode) QRStart(context.Context) (QRStart, error) {
	return QRStart{}, ErrUnsupported("懂片帝不支持直接扫码登录，请用手机扫码助手导入 Cookie，或在左侧「桌面伴侣」一键同步电脑登录")
}

func (d *dongpianMode) QRPoll(context.Context, string) (QRPoll, error) {
	return QRPoll{}, ErrUnsupported("懂片帝不支持扫码登录")
}

func extractDongpianCookie(raw []byte) (string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "", errors.New("缺少 Cookie 内容")
	}
	var asStr string
	if json.Unmarshal([]byte(trimmed), &asStr) == nil {
		trimmed = strings.TrimSpace(asStr)
	}
	type cookieKV struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	if strings.HasPrefix(trimmed, "[") {
		var arr []cookieKV
		if err := json.Unmarshal([]byte(trimmed), &arr); err != nil {
			return "", errors.New("Cookie JSON 数组格式无效")
		}
		var pairs []string
		for _, c := range arr {
			k, v := strings.TrimSpace(c.Name), strings.TrimSpace(c.Value)
			if k != "" && v != "" {
				pairs = append(pairs, k+"="+v)
			}
		}
		if len(pairs) == 0 {
			return "", errors.New("Cookie 数组里没有有效的键值")
		}
		return strings.Join(pairs, "; "), nil
	}
	if strings.HasPrefix(trimmed, "{") {
		var obj struct {
			Cookie  string     `json:"cookie"`
			Cookies []cookieKV `json:"cookies"`
		}
		if json.Unmarshal([]byte(trimmed), &obj) == nil {
			if c := strings.TrimSpace(obj.Cookie); c != "" {
				return c, nil
			}
			if len(obj.Cookies) > 0 {
				var pairs []string
				for _, c := range obj.Cookies {
					k, v := strings.TrimSpace(c.Name), strings.TrimSpace(c.Value)
					if k != "" && v != "" {
						pairs = append(pairs, k+"="+v)
					}
				}
				if len(pairs) > 0 {
					return strings.Join(pairs, "; "), nil
				}
			}
		}
		var flat map[string]string
		if json.Unmarshal([]byte(trimmed), &flat) == nil && len(flat) > 0 {
			var pairs []string
			for k, v := range flat {
				k, v = strings.TrimSpace(k), strings.TrimSpace(v)
				if k != "" && v != "" {
					pairs = append(pairs, k+"="+v)
				}
			}
			if len(pairs) > 0 {
				return strings.Join(pairs, "; "), nil
			}
		}
		return "", errors.New("Cookie JSON 对象里缺少 cookie 字段")
	}
	return trimmed, nil
}

func (d *dongpianMode) ImportAuth(ctx context.Context, raw []byte) (AuthState, error) {
	cookieStr, err := extractDongpianCookie(raw)
	if err != nil {
		return AuthState{}, errBadRequest(err.Error())
	}
	if err := d.cl.ImportCookie(cookieStr); err != nil {
		return AuthState{}, errBadRequest("导入懂片帝 Cookie 失败：" + err.Error())
	}
	d.Trim()
	return d.Auth(ctx), nil
}

func (d *dongpianMode) Logout(ctx context.Context) error {
	d.Trim()
	return d.cl.Logout(ctx)
}

func (*dongpianMode) previewAccount(channel string) (string, bool) {
	switch channel {
	case "home", "movie", "series", "anime", "variety", "calendar":
		return "", true
	default:
		return "", false
	}
}

func (*dongpianMode) diskCacheAccount() string { return "guest" }

func (d *dongpianMode) freshCover(ctx context.Context, id, _ string) string {
	if strings.Contains(id, "://") {
		return ""
	}
	det, err := d.cl.Detail(ctx, id)
	if err != nil || (det.Card.ID != "" && det.Card.ID != id) {
		return ""
	}
	return adaptFirst(det.Card.PosterURL, det.Card.BackdropURL)
}
