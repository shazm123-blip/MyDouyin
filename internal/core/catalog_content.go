package core

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"douyin/internal/fq"
	"douyin/internal/hg"
)

type contentRecord[T any] struct {
	Saved time.Time
	Value T
}

// Read a projection, not the playback object. A disk hit retains the original
// expiry and never prolongs the lifetime of an old table of contents.
func catalogContent[T any](ctx context.Context, e *env, a adapter, kind, id string, ttl time.Duration,
	load func() (T, error), usable func(T) bool, redact func(T) T) (T, error) {
	if e == nil || e.catalog == nil || id == "" {
		return load()
	}
	scope := previewScope(a, "discover")
	if scope == "" {
		return load()
	}
	s := e.catalog
	key := catalogKey(kind, scope, id)
	valid := func() bool { return previewScope(a, "discover") == scope }
	diskHit := false
	fetch := func() (T, error) {
		if raw, err := s.disk.Get(ctx, key, nil); err == nil {
			var r contentRecord[T]
			if json.Unmarshal(raw, &r) == nil && usable(r.Value) {
				age := s.now().Sub(r.Saved)
				if age >= 0 && age < ttl {
					diskHit = true
					ttl -= age
					return r.Value, nil
				}
			}
		}
		return load()
	}
	publish := func(pubCtx context.Context, v T, _ []byte) {
		if diskHit {
			return
		}
		raw, err := json.Marshal(contentRecord[T]{s.now(), redact(v)})
		if err == nil && safeCatalogJSON(raw) {
			s.disk.PutContext(pubCtx, key, raw)
		}
	}
	var mode Mode
	switch a.(type) {
	case *hongguoMode:
		mode = ModeHongguo
	case *fanqieMode:
		mode = ModeFanqie
	}
	return catalogLoadModeCtx(ctx, s, mode, key, func() time.Duration { return ttl }, false, valid, fetch, usable, publish, nil)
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
		func(v fq.Directory) bool { return (v.BookID == "" || v.BookID == id) && len(v.Chapters) > 0 },
		func(v fq.Directory) fq.Directory {
			d := fq.Directory{BookID: id, Chapters: make([]fq.ChapterMeta, len(v.Chapters))}
			for i, ch := range v.Chapters {
				d.Chapters[i] = fq.ChapterMeta{ItemID: ch.ItemID, Title: ch.Title, Locked: ch.Locked}
			}
			return d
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
	return catalogLoadMode(ctx, e.catalog, m, key, func() time.Duration { return 5 * time.Minute }, policy == "refresh", valid, fetch, accept, nil, nil)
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
