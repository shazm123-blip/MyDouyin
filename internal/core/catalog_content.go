package core

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"douyin/internal/hg"
)

type contentRecord struct {
	Saved time.Time
	Value any
}

// Read a projection, not the playback object. A disk hit retains the original
// expiry and never prolongs the lifetime of an old table of contents.
func catalogContent[T any](ctx context.Context, e *env, a adapter, kind, id string, ttl time.Duration,
	load func() (T, error), usable func(T) bool, redact func(T) T) (T, error) {
	var result T
	op := bindCatalog(&result, load, usable)
	err := loadContent(ctx, e, a, kind, id, ttl, &result, op, func() any { return redact(result) })
	return result, err
}

func loadContent(ctx context.Context, e *env, a adapter, kind, id string, ttl time.Duration, dst any, op catalogOp, redact func() any) error {
	if e == nil || e.catalog == nil || id == "" {
		return op.fetch()
	}
	scope := previewScope(a, "discover")
	if scope == "" {
		return op.fetch()
	}
	s := e.catalog
	key := catalogKey(kind, scope, id)
	valid := func() bool { return previewScope(a, "discover") == scope }
	diskHit := false
	load, usable := op.fetch, op.accept
	op.fetch = func() error {
		if raw, err := s.disk.Get(ctx, key, nil); err == nil {
			r := contentRecord{Value: dst}
			if json.Unmarshal(raw, &r) == nil && usable() {
				age := s.now().Sub(r.Saved)
				if age >= 0 && age < ttl {
					diskHit = true
					ttl -= age
					return nil
				}
			}
		}
		return load()
	}
	op.publish = func(pubCtx context.Context, _ []byte) {
		if diskHit {
			return
		}
		raw, err := json.Marshal(contentRecord{s.now(), redact()})
		if err == nil {
			if safeCatalogJSON(raw) {
				s.disk.PutContext(pubCtx, key, raw)
			} else {
				s.mu.Lock()
				s.stats.Rejected++
				s.mu.Unlock()
			}
		}
	}
	var mode Mode
	switch v := a.(type) {
	case *hongguoMode:
		mode = ModeHongguo
	case interface{ catalogContentMode() Mode }:
		mode = v.catalogContentMode()
	}
	return loadCatalog(ctx, nil, s, mode, key, func() time.Duration { return ttl }, false, valid, dst, op)
}

type dramaContent struct {
	Series   hg.Series
	Episodes []hg.Episode
	CoverKey string
}

func (h *hongguoMode) detailContent(ctx context.Context, id string) (dramaContent, error) {
	return catalogContent(ctx, h.e, h, "hongguo-series", id, 10*time.Minute, func() (dramaContent, error) {
		s, eps, err := h.seriesAndEpisodes(ctx, id)
		return dramaContent{s, eps, coverCacheKey(ModeHongguo, id, s.CoverURL)}, err
	}, func(v dramaContent) bool { return v.Series.ID == id && len(v.Episodes) > 0 }, func(v dramaContent) dramaContent {
		v.Series.CoverURL = ""
		if v.Series.RelatedNovel != nil {
			novel := *v.Series.RelatedNovel
			novel.CoverURL = ""
			v.Series.RelatedNovel = &novel
		}
		v.Episodes = append([]hg.Episode(nil), v.Episodes...)
		for i := range v.Episodes {
			v.Episodes[i].CoverURL = ""
		}
		return v
	})
}

// Rebind a redacted cover to the current proxy. If native image storage
// misses, the existing metadata refresher can still obtain a valid address.
func (e *env) bindContentCover(card *MediaCard, key string) {
	if key == "" || e == nil {
		return
	}
	u, err := url.Parse(card.Cover)
	if err != nil || u.Path != "/api/v1/image" {
		return
	}
	q := u.Query()
	if q.Get("url") != "" {
		return
	}
	if !e.bindPublicPoster(q, card.Source, card.ID, "", key) {
		q.Set("ck", key)
	}
	u.RawQuery = q.Encode()
	card.Cover = u.String()
}

func hasNonEmptyToken(extra map[string]any) bool {
	v, ok := extra["token"]
	if !ok || v == nil {
		return false
	}
	if s, ok := v.(string); ok {
		return s != ""
	}
	return true
}

// detailResumeOverlay is optionally implemented by adapters (such as plugins)
// that overlay local watch history onto a Detail after catalogCache returns.
type detailResumeOverlay interface {
	applyDetailResume(*Detail)
}

func stripDetailResume(d Detail) Detail {
	d.ResumePositionSec = 0
	if len(d.Routes) > 0 {
		routes := make([]Route, len(d.Routes))
		for i, r := range d.Routes {
			if len(r.Episodes) > 0 {
				eps := make([]Episode, len(r.Episodes))
				copy(eps, r.Episodes)
				for j := range eps {
					eps[j].Watched = false
				}
				r.Episodes = eps
			}
			routes[i] = r
		}
		d.Routes = routes
	}
	return d
}

// Other catalogs keep complete details only for the adapter session. Never
// replay the local resume overlay, a signed stream, live room or private site.
func (e *env) cachedDetail(ctx context.Context, m Mode, a adapter, q DetailQuery, policy string) (Detail, error) {
	fetch := func() (Detail, error) { return a.Detail(ctx, q) }
	if e.catalog == nil || (policy != "prefer" && policy != "refresh") || q.SiteKey != "" || strings.Contains(q.ID, "://") {
		return fetch()
	}
	switch m {
	case ModeBili:
		if strings.HasPrefix(q.ID, "live:") || strings.HasPrefix(q.ID, "dyn:") || strings.Contains(q.ID, "_") {
			return fetch()
		}
	case ModeYouTube, ModeXimalaya, ModeRenren, ModeDongpian:
	default:
		return fetch()
	}
	scope := previewScope(a, "home")
	if scope == "" {
		return fetch()
	}
	endpoint := e.getAPIBase()
	channel, _ := q.Extra["channelId"].(string)
	key := "detail:" + string(m) + ":" + catalogKey(scope, q.ID, channel, endpoint)
	valid := func() bool { return scope == previewScope(a, "home") && endpoint == e.getAPIBase() }
	accept := func(d Detail) bool {
		if d.Card.ID == "" || d.Card.IsLive || hasNonEmptyToken(d.Card.Extra) || d.PostBody != nil || d.ResumePositionSec != 0 {
			return false
		}
		for _, r := range d.Routes {
			for _, ep := range r.Episodes {
				if ep.URL != "" || ep.Watched || hasNonEmptyToken(ep.Extra) {
					return false
				}
			}
		}
		return true
	}
	fetchProjection := func() (Detail, error) {
		d, err := a.Detail(ctx, q)
		if err != nil {
			return d, err
		}
		return stripDetailResume(d), nil
	}
	return catalogLoadMode(ctx, e.catalog, m, key, func() time.Duration { return 5 * time.Minute }, policy == "refresh", valid, fetchProjection, accept, nil, nil)
}

type dramaRelated struct {
	Works hg.RelatedWorks
	Keys  map[string]string
}

func (h *hongguoMode) catalogRelated(ctx context.Context, series hg.Series) (dramaRelated, error) {
	return catalogContent(ctx, h.e, h, "hongguo-related", series.ID, 5*time.Minute, func() (dramaRelated, error) {
		return dramaRelated{Works: h.relatedWorks(ctx, series)}, nil
	}, func(v dramaRelated) bool {
		return len(v.Works.Recommends) > 0 || len(v.Works.Adaptations) > 1 || len(v.Works.Seasons) > 1
	}, redactRelated)
}

func redactRelated(v dramaRelated) dramaRelated {
	w := v.Works.Clone()
	w.Novel = nil
	w.ComicRecs = nil
	keys := map[string]string{}
	clean := func(s *hg.Series) {
		keys[s.ID] = coverCacheKey(ModeHongguo, s.ID, s.CoverURL)
		s.CoverURL = ""
		s.RelatedNovel = nil
	}
	for i := range w.Recommends {
		clean(&w.Recommends[i])
	}
	for i := range w.Adaptations {
		clean(&w.Adaptations[i].Series)
	}
	for i := range w.Seasons {
		sn := &w.Seasons[i]
		if key := coverCacheKey(ModeHongguo, sn.SeriesID, sn.CoverURL); key != "" {
			keys[sn.SeriesID] = key
		}
		sn.CoverURL = ""
	}
	return dramaRelated{Works: w, Keys: keys}
}
