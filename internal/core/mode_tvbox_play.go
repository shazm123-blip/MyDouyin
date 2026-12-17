//go:build !applecore

package core

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"douyin/internal/media"
	"douyin/internal/tvbox"
)

// --- detail ---

func (t *tvboxMode) Detail(ctx context.Context, q DetailQuery) (Detail, error) {
	siteKey, vodID, err := splitTVBoxID(q.ID, q.SiteKey)
	if err != nil {
		return Detail{}, err
	}
	switch {
	case strings.HasPrefix(siteKey, tvboxLivePrefix):
		return t.liveDetail(ctx, siteKey, vodID)
	case strings.HasPrefix(siteKey, tvboxRemotePrefix):
		return t.diskDetail(strings.TrimPrefix(siteKey, tvboxRemotePrefix), vodID)
	case strings.HasPrefix(siteKey, tvboxSearchPrefix):
		v, err := t.find(ctx, vodID)
		if err != nil {
			return Detail{}, err
		}
		siteKey, vodID = v.SiteKey, v.ID
	}
	site, err := t.site(ctx, siteKey)
	if err != nil {
		return Detail{}, err
	}
	d, err := t.vodDetail(ctx, site, vodID)
	if err != nil {
		return Detail{}, err
	}
	v := d.Vod
	v.SiteKey, v.SiteName = site.Key, tvFirst(v.SiteName, site.Name)
	out := Detail{
		Card: t.vodCard(v), Description: strings.TrimSpace(html.UnescapeString(v.Content)), Tags: tvboxSplit(v.TypeName), Year: v.Year, Area: v.Area,
		Actors: tvboxSplit(v.Actor), Routes: tvboxRoutes(d.Routes), Related: []MediaCard{},
		CanCollect: true, Collected: t.store.IsFavorite(site.Key, vodID),
	}
	ri, ei, pos := tvbox.PickDefaultRoute(d.Routes, ""), 0, 0
	if h, ok := t.store.LookupHistory(site.Key, vodID); ok {
		ri = tvbox.PickDefaultRoute(d.Routes, h.RouteFlag)
		if ri < len(d.Routes) && h.EpisodeIdx >= 0 && h.EpisodeIdx < len(d.Routes[ri].Episodes) {
			ei, pos = h.EpisodeIdx, int(h.Position.Seconds())
		}
	}
	if ri < len(out.Routes) {
		out.ResumeRouteID, out.ResumeEpisodeIndex, out.ResumePositionSec = out.Routes[ri].ID, ei, pos
		out.Card.TotalEpisodes = len(out.Routes[ri].Episodes)
	}
	return out, nil
}

// vodDetail is site's detail of vodID, kept a while: play asks for it again.
func (t *tvboxMode) vodDetail(ctx context.Context, site tvbox.Site, vodID string) (*tvbox.VodDetail, error) {
	key := tvboxID(site.Key, vodID)
	t.mu.Lock()
	c, ok := t.details[key]
	t.mu.Unlock()
	if ok && time.Since(c.at) < tvboxCacheTTL {
		return c.d, nil
	}
	ctx, cancel := context.WithTimeout(ctx, siteTimeout(site))
	defer cancel()
	d, err := t.svc.Detail(ctx, site, vodID)
	if err == nil && d == nil {
		err = tvbox.ErrNoPlayableURL
	}
	if err != nil {
		return nil, t.siteErr(site, err)
	}
	if len(d.Routes) == 0 || len(d.Routes[tvbox.PickDefaultRoute(d.Routes, "")].Episodes) == 0 {
		if site.Type == tvbox.SiteSpider {
			return nil, ErrUnsupported("片源未返回剧集。若是网盘资源，请在配置中心登录对应网盘后重试。")
		}
		return nil, ErrUnsupported("这部影片没有可播放的剧集")
	}
	t.mu.Lock()
	if len(t.details) >= tvboxDetailCache {
		var oldest string
		for k, v := range t.details {
			if oldest == "" || v.at.Before(t.details[oldest].at) {
				oldest = k
			}
		}
		delete(t.details, oldest)
	}
	t.details[key] = tvboxDetail{d: d, at: time.Now()}
	t.mu.Unlock()
	return d, nil
}

// find is the title on the subscription's sites: the first hit named so,
// else the first hit. Douban's and TMDB's cards open this way.
func (t *tvboxMode) find(ctx context.Context, title string) (tvbox.Vod, error) {
	cfg, err := t.vodConfig(ctx)
	if err != nil {
		return tvbox.Vod{}, err
	}
	if cfg == nil {
		return tvbox.Vod{}, errTVBoxNoSource()
	}
	ctx, cancel := context.WithTimeout(ctx, tvboxSearchTimeout)
	defer cancel()
	want := tvboxNorm(title)
	var best tvbox.Vod
	exact := false
	t.svc.SearchSites(ctx, t.searchSites(cfg), title, func(h tvbox.SearchHit) {
		for _, v := range h.Items {
			if exact || v.ID == "" || v.Action != "" || v.Folder {
				continue
			}
			v.SiteKey = tvFirst(v.SiteKey, h.SiteKey)
			if tvboxNorm(v.Title) == want {
				best, exact = v, true
				cancel() // found: the other sites need not finish
			} else if best.ID == "" {
				best = v
			}
		}
	})
	if best.ID == "" {
		if _, skipped := t.searchDiagnostics(cfg); len(skipped) > 0 && len(t.searchSites(cfg)) == 0 {
			return tvbox.Vod{}, t.engineError(cfg.Sites, cfg.Diag.SkippedDex, true)
		}
		return tvbox.Vod{}, errNotFound("片源里没有找到「" + title + "」")
	}
	return best, nil
}

func tvboxNorm(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), ""))
}

func tvboxSplit(s string) []string {
	out := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == '，' || r == '/' || r == '、' || r == ' ' || r == '|'
	})
	if out == nil {
		return []string{}
	}
	return out
}

func tvboxRoutes(routes []tvbox.PlayRoute) []Route {
	out := make([]Route, 0, len(routes))
	for i, r := range routes {
		rt := Route{ID: "route-" + strconv.Itoa(i), Name: tvFirst(r.Flag, fmt.Sprintf("线路 %d", i+1)), Episodes: make([]Episode, 0, len(r.Episodes))}
		for j, ep := range r.Episodes {
			rt.Episodes = append(rt.Episodes, Episode{Index: j, ID: strconv.Itoa(j), Title: tvFirst(ep.Name, fmt.Sprintf("第%d集", j+1)), Extra: map[string]any{}})
		}
		out = append(out, rt)
	}
	return out
}

func (t *tvboxMode) diskDetail(libID, filePath string) (Detail, error) {
	lib, ok := t.library(libID)
	if !ok {
		return Detail{}, errNotFound("网盘已被移除")
	}
	card := t.diskCard(lib, filePath)
	out := Detail{
		Card: card, Tags: []string{}, Actors: []string{}, Related: []MediaCard{},
		Routes:        []Route{{ID: "route-0", Name: lib.Kind.Label(), Episodes: []Episode{{Index: 0, ID: "0", Title: path.Base(filePath), Extra: map[string]any{}}}}},
		ResumeRouteID: "route-0", CanCollect: true, Collected: t.store.IsFavorite(tvboxRemotePrefix+lib.ID, filePath),
	}
	if h, ok := t.store.LookupHistory(tvboxRemotePrefix+lib.ID, filePath); ok {
		out.ResumePositionSec = int(h.Position.Seconds())
	}
	return out, nil
}

func (t *tvboxMode) diskCard(lib tvbox.RemoteLibrary, filePath string) MediaCard {
	name := path.Base(filePath)
	return MediaCard{
		Source: ModeTVBox, ID: tvboxID(tvboxRemotePrefix+lib.ID, filePath), Title: strings.TrimSuffix(name, path.Ext(name)),
		Subtitle: lib.Name, Author: lib.Name, AuthorID: tvboxRemotePrefix + lib.ID, CoverFormat: "auto", Aspect: Aspect16x9,
		Extra: map[string]any{"sourceId": lib.ID, "path": filePath},
	}
}

func (t *tvboxMode) library(id string) (tvbox.RemoteLibrary, bool) {
	libs := t.store.LoadState().Libraries
	for _, l := range libs {
		if l.ID == id {
			return l, true
		}
	}
	if id == "" && len(libs) > 0 {
		return libs[0], true
	}
	return tvbox.RemoteLibrary{}, false
}

// --- play ---

func (t *tvboxMode) Play(ctx context.Context, scope *PlayScope, req PlayRequest) (PlaySession, error) {
	siteKey, vodID, err := splitTVBoxID(req.ID, "")
	if err != nil {
		return PlaySession{}, err
	}
	switch {
	case strings.HasPrefix(siteKey, tvboxLivePrefix):
		return t.playLive(ctx, scope, req, siteKey, vodID)
	case strings.HasPrefix(siteKey, tvboxRemotePrefix):
		return t.playDisk(ctx, scope, strings.TrimPrefix(siteKey, tvboxRemotePrefix), vodID)
	case strings.HasPrefix(siteKey, tvboxSearchPrefix):
		v, err := t.find(ctx, vodID)
		if err != nil {
			return PlaySession{}, err
		}
		siteKey, vodID = v.SiteKey, v.ID
	}
	site, err := t.site(ctx, siteKey)
	if err != nil {
		return PlaySession{}, err
	}
	d, err := t.vodDetail(ctx, site, vodID)
	if err != nil {
		return PlaySession{}, err
	}
	hist, seen := t.store.LookupHistory(site.Key, vodID)
	ri := tvboxRouteIndex(d.Routes, req.RouteID, hist.RouteFlag)
	ei := req.EpisodeIndex
	if n, err := strconv.Atoi(req.EpisodeID); err == nil {
		ei = n
	}
	if ei < 0 || ei >= len(d.Routes[ri].Episodes) {
		return PlaySession{}, errBadRequest("这条线路没有第 " + strconv.Itoa(ei+1) + " 集")
	}
	filterAds := t.store.LoadState().AdsFiltered()
	var u, src string
	var qualities []Quality
	res, ri, err := t.resolve(ctx, site, d.Routes, ri, ei)
	if err == nil {
		var srcHeaders map[string]string
		src, srcHeaders, qualities = tvboxStream(res, req.Quality)
		opts := media.StreamOptions{Headers: srcHeaders, Client: t.svc.MediaClient(), FilterAds: filterAds}
		u, err = scope.Stream(ctx, src, opts, true)
		if err != nil && len(res.Streams) > 1 {
			// Try alternate quality streams from the same play result before switching routes.
			for i, st := range res.Streams {
				if st.URL == "" || st.URL == src || ctx.Err() != nil {
					continue
				}
				altSrc, altHdrs, altQuals := tvboxStream(res, strconv.Itoa(i))
				altOpts := media.StreamOptions{Headers: altHdrs, Client: t.svc.MediaClient(), FilterAds: filterAds}
				if altU, altErr := scope.Stream(ctx, altSrc, altOpts, true); altErr == nil {
					u, src, qualities, err = altU, altSrc, altQuals, nil
					break
				}
			}
		}
		if err != nil {
			// Try other routes of the same video when the initial stream fails
			// (e.g. a geo-blocked 403, dead 404 CDN, or broken T3/T4 line).
			if altU, altRes, altRI, altQuals, ok := t.tryFallbackStream(ctx, scope, site, d.Routes, ri, ei, src, filterAds); ok {
				u, res, ri, qualities, err = altU, altRes, altRI, altQuals, nil
			}
		}
	}
	if err != nil {
		// When all routes on the current site fail (e.g. CDN HTTP 403 geo-block or 404),
		// transparently failover to another site in the active subscription with the exact same title.
		origSiteName := site.Name
		if altU, altSite, altDetail, altRes, altRI, altEI, altQuals, ok := t.tryFallbackCrossSite(ctx, scope, site, d, ri, ei, filterAds); ok {
			u, site, vodID, d, res, ri, ei, qualities, err = altU, altSite, altDetail.Vod.ID, altDetail, altRes, altRI, altEI, altQuals, nil
			t.e.events.Emit(EvToast, map[string]string{
				"message": fmt.Sprintf("「%s」不可用，已自动切换至「%s」播放", origSiteName, altSite.Name),
				"level":   "info",
			})
		}
	}
	if err != nil {
		if src != "" {
			return PlaySession{}, t.streamErr(src, err)
		}
		return PlaySession{}, err
	}
	if res.Message != "" {
		t.e.events.Emit(EvToast, map[string]string{"message": res.Message, "level": "info"})
	}
	route := d.Routes[ri]
	ep := route.Episodes[min(ei, len(route.Episodes)-1)]
	v := d.Vod
	s := PlaySession{
		ID: tvboxID(site.Key, vodID), Title: v.Title, Subtitle: tvJoin(ep.Name, route.Flag), Author: site.Name,
		Cover: t.e.ImageURL(ModeTVBox, v.CoverURL), AspectRatio: 16.0 / 9, StreamURL: u, StreamType: tvboxStreamType(u, res.Format),
		Headers: map[string]string{}, Qualities: qualities, Episodes: tvboxRoutes([]tvbox.PlayRoute{route})[0].Episodes,
		CurrentEpisodeIndex: ei, Subtitles: t.subtitles(scope, res), Danmaku: DanmakuInfo{Mode: "vod"},
		Actions: PlayActions{CanCollect: true, Collected: t.store.IsFavorite(site.Key, vodID)},
	}
	for i, r := range d.Routes {
		s.Routes = append(s.Routes, RouteRef{ID: "route-" + strconv.Itoa(i), Name: tvFirst(r.Flag, fmt.Sprintf("线路 %d", i+1)), Active: i == ri})
	}
	if seen && hist.EpisodeIdx == ei && (hist.Duration == 0 || hist.Position < hist.Duration-15*time.Second) {
		s.ResumePositionSec = int(hist.Position.Seconds())
	}
	rule := t.store.GetSkipRule(site.Key, vodID)
	s.SkipIntroSec, s.SkipOutroSec = rule.IntroSec, rule.OutroSec
	t.remember(scope, tvboxSession{siteName: site.Name, flag: route.Flag, epName: ep.Name, title: v.Title, cover: v.CoverURL})
	return s, nil
}

// streamErr is why src, the stream a site handed out, did not open. A
// loopback address names a service on the machine whose Android source engine
// ran the site, such as a netdisk spider's proxy on 6677 (#312): with no
// engine here nothing serves it, and with a paired desktop's engine the
// desktop relays it, so its failure is the desktop's.
func (t *tvboxMode) streamErr(src string, err error) error {
	port, loopback := tvbox.LoopbackPort(src)
	engine := t.svc.CompanionStatus().BaseURL
	_, localEngine := tvbox.LoopbackPort(engine)
	var dial *net.OpError
	switch {
	case !loopback || localEngine:
		msg := err.Error()
		switch {
		case strings.Contains(msg, "HTTP 403"):
			return &Error{Status: http.StatusBadGateway, Code: "upstream", Action: ActionRetry,
				Message: "当前片源视频流拒绝访问（HTTP 403，可能受地区或防盗链限制），请在顶部切换其他站点（如 360资源、爱奇艺资源、猫眼资源）重试"}
		case strings.Contains(msg, "HTTP 404"):
			return &Error{Status: http.StatusBadGateway, Code: "upstream", Action: ActionRetry,
				Message: "当前线路视频流已失效（HTTP 404），请切换其他线路或在顶部更换站点重试"}
		default:
			return ErrUpstream(fmt.Errorf("视频流打不开：%w", err))
		}
	case engine == "":
		return ErrNeedCompanion("这条线路的视频要由安卓源引擎在本机 127.0.0.1:" + port + " 提供，这台设备上没有安卓源引擎：" +
			"请在电脑上打开 MyDouyin 的客厅伴侣服务、开启安卓源引擎并与电视配对后再播，或到电脑端观看")
	case errors.As(err, &dial):
		return &Error{Status: http.StatusBadGateway, Code: "upstream", Action: ActionRetry,
			Message: "连不上已配对的电脑：这条线路的视频要经电脑上的安卓源引擎转来，请确认电脑端 MyDouyin 正在运行、和电视在同一局域网后重试"}
	}
	return &Error{Status: http.StatusBadGateway, Code: "upstream", Action: ActionRetry,
		Message: "电脑上的安卓源引擎没有送来这条线路的视频（电脑本机端口 " + port + "）：" +
			"需要网盘扫码的片源，请先在电脑端 MyDouyin 的 MyTV 里播一次、扫码授权后再回电视重试；电脑端也要升级到 0.2.92 或更新版本"}
}

// tvboxRouteIndex is the route asked for (route-N, or its flag), else the
// one last watched, else the best direct one.
func tvboxRouteIndex(routes []tvbox.PlayRoute, id, lastFlag string) int {
	if n, ok := strings.CutPrefix(id, "route-"); ok {
		if i, err := strconv.Atoi(n); err == nil && i >= 0 && i < len(routes) && len(routes[i].Episodes) > 0 {
			return i
		}
	}
	if id != "" {
		lastFlag = id
	}
	return tvbox.PickDefaultRoute(routes, lastFlag)
}

// resolve asks site for episode ei of route ri. A route that fails or needs
// a web parse gives way, as on the desktop, to another playable route.
func (t *tvboxMode) resolve(ctx context.Context, site tvbox.Site, routes []tvbox.PlayRoute, ri, ei int) (*tvbox.PlayResult, int, error) {
	res, err := t.play(ctx, site, routes[ri], ei)
	if err == nil && res.URL != "" && (!res.Parse || tvbox.IsDirectMediaURL(res.URL)) {
		return res, ri, nil
	}
	// Try direct-media routes first, then remaining T3/T4/CMS routes (capped so we stay responsive).
	var order []int
	for i, r := range routes {
		if i != ri && len(r.Episodes) > 0 && tvbox.IsDirectMediaURL(r.Episodes[0].URL) {
			order = append(order, i)
		}
	}
	for i, r := range routes {
		if i != ri && len(r.Episodes) > 0 && !tvbox.IsDirectMediaURL(r.Episodes[0].URL) {
			order = append(order, i)
		}
	}
	const maxRouteTries = 4
	for tries, i := range order {
		if tries >= maxRouteTries || ctx.Err() != nil {
			break
		}
		r := routes[i]
		if alt, aerr := t.play(ctx, site, r, min(ei, len(r.Episodes)-1)); aerr == nil && alt.URL != "" && (!alt.Parse || tvbox.IsDirectMediaURL(alt.URL)) {
			return alt, i, nil
		}
	}
	if err != nil {
		return nil, ri, err
	}
	if res.URL == "" {
		return nil, ri, tvboxErr(tvbox.ErrNoPlayableURL)
	}
	return nil, ri, tvboxErr(tvbox.ErrNeedWebSniff)
}

// tryFallbackStream attempts remaining routes on the same item when the chosen
// route's stream fails to open (such as a 403/404 CDN or broken T3/T4 line).
func (t *tvboxMode) tryFallbackStream(
	ctx context.Context,
	scope *PlayScope,
	site tvbox.Site,
	routes []tvbox.PlayRoute,
	failedRI, ei int,
	failedSrc string,
	filterAds bool,
) (string, *tvbox.PlayResult, int, []Quality, bool) {
	tried := map[string]bool{failedSrc: true}
	var order []int
	for i, r := range routes {
		if i == failedRI || len(r.Episodes) == 0 {
			continue
		}
		epIdx := min(ei, len(r.Episodes)-1)
		if tvbox.IsDirectMediaURL(r.Episodes[epIdx].URL) {
			order = append(order, i)
		}
	}
	for i, r := range routes {
		if i == failedRI || len(r.Episodes) == 0 {
			continue
		}
		epIdx := min(ei, len(r.Episodes)-1)
		if !tvbox.IsDirectMediaURL(r.Episodes[epIdx].URL) {
			order = append(order, i)
		}
	}
	const maxFallbackRoutes = 4
	attempts := 0
	for _, i := range order {
		if attempts >= maxFallbackRoutes || ctx.Err() != nil {
			break
		}
		r := routes[i]
		epIdx := min(ei, len(r.Episodes)-1)
		attempts++
		alt, err := t.play(ctx, site, r, epIdx)
		if err != nil || alt.URL == "" || (alt.Parse && !tvbox.IsDirectMediaURL(alt.URL)) {
			continue
		}
		altSrc, altHdrs, altQuals := tvboxStream(alt, "")
		if tried[altSrc] {
			continue
		}
		tried[altSrc] = true
		opts := media.StreamOptions{Headers: altHdrs, Client: t.svc.MediaClient(), FilterAds: filterAds}
		if u, err := scope.Stream(ctx, altSrc, opts, true); err == nil {
			return u, alt, i, altQuals, true
		}
	}
	return "", nil, failedRI, nil, false
}

// tryFallbackCrossSite searches other CMS sites in the active subscription for
// the exact same title when all routes on failedSite fail to open (e.g. 403
// geo-blocked CDN or 404 dead stream) and returns the first playable stream.
func (t *tvboxMode) tryFallbackCrossSite(
	ctx context.Context,
	scope *PlayScope,
	failedSite tvbox.Site,
	orig *tvbox.VodDetail,
	origRI, origEI int,
	filterAds bool,
) (string, tvbox.Site, *tvbox.VodDetail, *tvbox.PlayResult, int, int, []Quality, bool) {
	if orig == nil || strings.TrimSpace(orig.Vod.Title) == "" || ctx.Err() != nil {
		return "", tvbox.Site{}, nil, nil, 0, 0, nil, false
	}
	cfg, err := t.vodConfig(ctx)
	if err != nil || cfg == nil {
		return "", tvbox.Site{}, nil, nil, 0, 0, nil, false
	}
	var candSites []tvbox.Site
	siteByKey := make(map[string]tvbox.Site, len(cfg.Sites))
	for _, s := range t.searchSites(cfg) {
		if s.Key == failedSite.Key {
			continue
		}
		if s.Type != tvbox.SiteCMSJSON && s.Type != tvbox.SiteCMSXML {
			continue
		}
		candSites = append(candSites, s)
		siteByKey[s.Key] = s
		if len(candSites) >= 8 {
			break
		}
	}
	if len(candSites) == 0 {
		return "", tvbox.Site{}, nil, nil, 0, 0, nil, false
	}

	wantTitle := tvboxMatchNorm(orig.Vod.Title)
	if wantTitle == "" {
		return "", tvbox.Site{}, nil, nil, 0, 0, nil, false
	}
	wantYear := tvboxMatchYear(orig.Vod.Year)
	origTotal := 0
	origEpName := ""
	if origRI >= 0 && origRI < len(orig.Routes) {
		origTotal = len(orig.Routes[origRI].Episodes)
		if origEI >= 0 && origEI < origTotal {
			origEpName = orig.Routes[origRI].Episodes[origEI].Name
		}
	}

	failoverCtx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()

	var (
		won      bool
		winU     string
		winSite  tvbox.Site
		winDet   *tvbox.VodDetail
		winRes   *tvbox.PlayResult
		winRI    int
		winEI    int
		winQuals []Quality
	)

	t.svc.SearchSites(failoverCtx, candSites, orig.Vod.Title, func(h tvbox.SearchHit) {
		if won || failoverCtx.Err() != nil {
			return
		}
		candSite, ok := siteByKey[h.SiteKey]
		if !ok {
			return
		}
		for _, v := range h.Items {
			if won || failoverCtx.Err() != nil {
				return
			}
			if v.ID == "" || v.Action != "" || v.Folder {
				continue
			}
			if tvboxMatchNorm(v.Title) != wantTitle {
				continue
			}
			if y := tvboxMatchYear(v.Year); wantYear != "" && y != "" && y != wantYear {
				continue
			}
			probeCtx, probeCancel := context.WithTimeout(failoverCtx, 4*time.Second)
			altDet, derr := t.vodDetail(probeCtx, candSite, v.ID)
			if derr != nil || altDet == nil || len(altDet.Routes) == 0 {
				probeCancel()
				continue
			}
			if y := tvboxMatchYear(altDet.Vod.Year); wantYear != "" && y != "" && y != wantYear {
				probeCancel()
				continue
			}
			altRI := tvbox.PickDefaultRoute(altDet.Routes, "")
			if altRI < 0 || altRI >= len(altDet.Routes) {
				probeCancel()
				continue
			}
			altEI := tvboxMatchEpisodeIndex(altDet.Routes[altRI].Episodes, origEpName, origEI, origTotal)
			if altEI < 0 {
				probeCancel()
				continue
			}
			altRes, pickedRI, rerr := t.resolve(probeCtx, candSite, altDet.Routes, altRI, altEI)
			if rerr != nil {
				probeCancel()
				continue
			}
			// Re-verify episode index if resolve picked another route.
			if pickedRI != altRI {
				altEI = tvboxMatchEpisodeIndex(altDet.Routes[pickedRI].Episodes, origEpName, origEI, origTotal)
				if altEI < 0 {
					probeCancel()
					continue
				}
			}
			altSrc, altHdrs, altQuals := tvboxStream(altRes, "")
			altOpts := media.StreamOptions{Headers: altHdrs, Client: t.svc.MediaClient(), FilterAds: filterAds}
			if altU, serr := scope.Stream(probeCtx, altSrc, altOpts, true); serr == nil {
				probeCancel()
				won = true
				winU, winSite, winDet, winRes, winRI, winEI, winQuals = altU, candSite, altDet, altRes, pickedRI, altEI, altQuals
				cancel()
				return
			}
			probeCancel()
			break // one matching vod per site is enough
		}
	})
	if !won {
		return "", tvbox.Site{}, nil, nil, 0, 0, nil, false
	}
	return winU, winSite, winDet, winRes, winRI, winEI, winQuals, true
}

func tvboxMatchNorm(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func tvboxMatchYear(s string) string {
	s = strings.TrimSpace(s)
	if len(s) < 4 {
		return ""
	}
	for i := 0; i+4 <= len(s); i++ {
		sub := s[i : i+4]
		if (sub[0] == '1' || sub[0] == '2') &&
			sub[1] >= '0' && sub[1] <= '9' &&
			sub[2] >= '0' && sub[2] <= '9' &&
			sub[3] >= '0' && sub[3] <= '9' {
			return sub
		}
	}
	return ""
}

func tvboxMatchEpisodeIndex(eps []tvbox.Episode, origName string, origIdx, origTotal int) int {
	if len(eps) == 0 {
		return -1
	}
	if origTotal <= 1 {
		return 0
	}
	if want := tvboxMatchNorm(origName); want != "" {
		for i, ep := range eps {
			if tvboxMatchNorm(ep.Name) == want {
				return i
			}
		}
	}
	if origIdx >= 0 && origIdx < len(eps) {
		return origIdx
	}
	return -1
}

func (t *tvboxMode) play(ctx context.Context, site tvbox.Site, route tvbox.PlayRoute, ei int) (*tvbox.PlayResult, error) {
	ctx, cancel := context.WithTimeout(ctx, siteTimeout(site))
	defer cancel()
	res, err := t.svc.Play(ctx, site, route.Flag, route.Episodes[ei].URL)
	if err == nil && res == nil {
		err = tvbox.ErrNoPlayableURL
	}
	if err != nil {
		return nil, t.siteErr(site, err)
	}
	return res, nil
}

// tvboxStream is the address to open, the merged request headers for that
// quality, and the qualities to pick from.
func tvboxStream(res *tvbox.PlayResult, quality string) (string, map[string]string, []Quality) {
	pick := 0
	if n, err := strconv.Atoi(quality); err == nil && n >= 0 && n < len(res.Streams) && res.Streams[n].URL != "" {
		pick = n
	}
	qs := make([]Quality, 0, len(res.Streams))
	for i, st := range res.Streams {
		qs = append(qs, Quality{ID: strconv.Itoa(i), Label: tvFirst(st.Label, fmt.Sprintf("画质 %d", i+1)), Active: i == pick})
	}
	hdrs := res.Headers
	if pick < len(res.Streams) && res.Streams[pick].URL != "" {
		if extra := res.StreamHeaders[res.Streams[pick].URL]; len(extra) > 0 {
			merged := make(map[string]string, len(res.Headers)+len(extra))
			for k, v := range res.Headers {
				merged[k] = v
			}
			for k, v := range extra {
				merged[k] = v
			}
			hdrs = merged
		}
		return res.Streams[pick].URL, hdrs, qs
	}
	return res.URL, hdrs, qs
}

// tvboxStreamType is what the proxy serves, which its address's extension
// tells (falling back to TVBox's declared MIME format hint when extensionless).
func tvboxStreamType(proxied string, formatHint ...string) string {
	p := proxied
	if u, err := url.Parse(proxied); err == nil {
		p = u.Path
	}
	switch strings.ToLower(path.Ext(p)) {
	case ".m3u8":
		return "hls"
	case ".mpd":
		return "dash"
	}
	if len(formatHint) > 0 {
		f := strings.ToLower(strings.TrimSpace(formatHint[0]))
		switch {
		case strings.Contains(f, "mpegurl") || strings.Contains(f, "m3u8") || f == "hls":
			return "hls"
		case strings.Contains(f, "dash") || strings.Contains(f, "mpd"):
			return "dash"
		}
	}
	return "progressive"
}

// subtitles registers res's external tracks as WebVTT, whatever their
// format (the client parses SRT, VTT and ASS into cues).
func (t *tvboxMode) subtitles(scope *PlayScope, res *tvbox.PlayResult) []Subtitle {
	out := make([]Subtitle, 0, len(res.Subs))
	for i, track := range res.Subs {
		headers := res.Headers
		fetch := func(ctx context.Context) (string, error) {
			cues, err := t.svc.FetchSubtitle(ctx, track, headers)
			if err != nil {
				return "", ErrUpstream(err)
			}
			return tvboxVTT(cues), nil
		}
		out = append(out, Subtitle{
			ID: strconv.Itoa(i), Label: tvFirst(track.Name, track.Lang, fmt.Sprintf("字幕 %d", i+1)), Lang: track.Lang,
			URL: scope.Subtitle("vtt", fetch), Format: "vtt",
		})
	}
	return out
}

func tvboxVTT(cues []tvbox.SubtitleCue) string {
	var b strings.Builder
	b.WriteString("WEBVTT\n\n")
	for _, c := range cues {
		fmt.Fprintf(&b, "%s --> %s\n%s\n\n", tvboxVTTTime(c.Start), tvboxVTTTime(c.End), c.Text)
	}
	return b.String()
}

func tvboxVTTTime(d time.Duration) string {
	ms := d.Milliseconds()
	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

func (t *tvboxMode) playDisk(ctx context.Context, scope *PlayScope, libID, filePath string) (PlaySession, error) {
	lib, ok := t.library(libID)
	if !ok {
		return PlaySession{}, errNotFound("网盘已被移除")
	}
	rctx, cancel := context.WithTimeout(ctx, tvboxRequestTimeout)
	r, err := t.svc.PlayRemote(rctx, lib, filePath)
	cancel()
	if err != nil {
		return PlaySession{}, tvboxErr(err)
	}
	res := &tvbox.PlayResult{URL: r.URL, Headers: r.Headers, Subs: r.Subs}
	opts := media.StreamOptions{Headers: r.Headers, Client: t.svc.MediaClient(), FilterAds: t.store.LoadState().AdsFiltered()}
	u, err := scope.Stream(ctx, r.URL, opts, true)
	if err != nil {
		return PlaySession{}, ErrUpstream(fmt.Errorf("视频流打不开：%w", err))
	}
	card := t.diskCard(lib, filePath)
	key := tvboxRemotePrefix + lib.ID
	s := PlaySession{
		ID: card.ID, Title: card.Title, Subtitle: lib.Name, Author: lib.Name, AspectRatio: 16.0 / 9,
		StreamURL: u, StreamType: tvboxStreamType(u), Headers: map[string]string{}, Qualities: []Quality{},
		Routes: []RouteRef{{ID: "route-0", Name: lib.Kind.Label(), Active: true}}, Episodes: []Episode{},
		Subtitles: t.subtitles(scope, res), Danmaku: DanmakuInfo{Mode: "vod"},
		Actions: PlayActions{CanCollect: true, Collected: t.store.IsFavorite(key, filePath)},
	}
	if h, ok := t.store.LookupHistory(key, filePath); ok {
		s.ResumePositionSec = int(h.Position.Seconds())
	}
	t.remember(scope, tvboxSession{siteName: lib.Name, flag: lib.Kind.Label(), epName: path.Base(filePath), title: card.Title})
	return s, nil
}

func (t *tvboxMode) remember(scope *PlayScope, s tvboxSession) {
	t.mu.Lock()
	t.sessions[scope.id] = s
	t.mu.Unlock()
	scope.OnRelease(func() {
		t.mu.Lock()
		delete(t.sessions, scope.id)
		t.mu.Unlock()
	})
}

// Report keeps the TV's progress in MyTV's own history, which the desktop
// resumes from too.
func (t *tvboxMode) Report(_ context.Context, r ProgressReport) error {
	siteKey, vodID, err := splitTVBoxID(r.ID, "")
	if err != nil || strings.HasPrefix(siteKey, tvboxLivePrefix) || strings.HasPrefix(siteKey, tvboxSearchPrefix) {
		return nil
	}
	t.mu.Lock()
	s := t.sessions[r.SessionID]
	t.mu.Unlock()
	return t.store.SaveHistory(tvbox.HistoryEntry{
		SiteKey: siteKey, SiteName: tvFirst(s.siteName, r.Card.Author), VodID: vodID,
		Title: tvFirst(s.title, r.Card.Title), CoverURL: tvFirst(s.cover, rawCover(r.Card.Cover)),
		RouteFlag: s.flag, EpisodeIdx: r.EpisodeIndex, EpisodeName: s.epName,
		Position: time.Duration(r.PositionSec) * time.Second, Duration: time.Duration(r.DurationSec) * time.Second,
		UpdatedAt: time.Now(),
	})
}

// Interact keeps favorites (collect) in MyTV's store.
func (t *tvboxMode) Interact(ctx context.Context, in Interaction) (PlayActions, error) {
	if in.Action != "collect" {
		return PlayActions{}, ErrUnsupported("MyTV 只能收藏")
	}
	siteKey, vodID, err := splitTVBoxID(in.ID, "")
	if err != nil {
		return PlayActions{}, err
	}
	if t.store.IsFavorite(siteKey, vodID) != in.On {
		e := tvbox.FavoriteEntry{SiteKey: siteKey, VodID: vodID, Title: vodID}
		t.mu.Lock()
		if c, ok := t.details[tvboxID(siteKey, vodID)]; ok {
			e.Title, e.CoverURL, e.Remarks, e.SiteName = c.d.Vod.Title, c.d.Vod.CoverURL, c.d.Vod.Remarks, c.d.Vod.SiteName
		}
		t.mu.Unlock()
		if _, err := t.store.ToggleFavorite(e); err != nil {
			return PlayActions{}, err
		}
	}
	return PlayActions{CanCollect: true, Collected: in.On}, nil
}
