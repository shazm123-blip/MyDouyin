package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strconv"
	"strings"
	"time"

	"douyin/internal/bili"
	"douyin/internal/yt"
)

// Only media covers, never avatars, comments or arbitrary image URLs, may
// refresh their metadata. The proxy remains responsible for every fetch.
type coverRefresher interface {
	freshCover(context.Context, string, string) string
}

func (e *env) coverURL(m Mode, id, raw string) string {
	return e.mediaCoverURL(m, id, raw, false)
}

// Live artwork can change under a stable video ID. Keep its existing short-lived path.
func (e *env) mediaCoverURL(m Mode, id, raw string, live bool) string {
	if e == nil {
		return raw
	}
	switch m {
	case ModeBili, ModeYouTube, ModeHongguo, ModeFanqie, ModeXimalaya:
	default:
		return e.ImageURL(m, raw)
	}
	if id == "" {
		return e.ImageURL(m, raw)
	}
	raw = normalizeArtwork(m, id, raw)
	q := url.Values{"url": {raw}, "source": {string(m)}, "token": {e.token}, "cover": {id}}
	if !live && publicPosterMode(m) && e.bindPublicPoster(q, m, id, raw, coverCacheKey(m, id, raw)) {
		return e.getAPIBase() + "/api/v1/image?" + q.Encode()
	}
	if key := thumbnailKey(m, id, raw); key != "" && e.thumbnails != nil && !live {
		q.Set("cache", thumbnailStore)
		q.Set("ck", key)
		if m == ModeYouTube && e.posterURLs != nil && raw != "" {
			e.posterURLs.put(key, raw)
		}
	} else if key := coverCacheKey(m, id, raw); key != "" {
		q.Set("ck", key)
	}
	return e.getAPIBase() + "/api/v1/image?" + q.Encode()
}

func isBiliPGCSeasonID(id string) bool {
	if !strings.HasPrefix(id, "ss") {
		return false
	}
	n, err := strconv.ParseInt(id[2:], 10, 64)
	return err == nil && n > 0 && strconv.FormatInt(n, 10) == id[2:]
}

func isBiliPGCEpisodeID(id string) bool {
	if !strings.HasPrefix(id, "ep") {
		return false
	}
	n, err := strconv.ParseInt(id[2:], 10, 64)
	return err == nil && n > 0 && strconv.FormatInt(n, 10) == id[2:]
}

// Use the same CDN variant for page loads, history and missing-cover repair.
func normalizeArtwork(m Mode, id, raw string) string {
	if m == ModeBili {
		switch {
		case bili.ExtractBVID(id) == id, isBiliPGCEpisodeID(id):
			raw = bili.ResizeImageURL(bili.NormalizeImageURL(raw), 640, 360)
		case isBiliPGCSeasonID(id):
			raw = bili.ResizeImageURL(bili.NormalizeImageURL(raw), 480, 640)
		}
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	raw = upgradePublicCoverScheme(raw)
	if raw == "" && m == ModeYouTube {
		raw = ytFallback(id, "")
	}
	return raw
}

func upgradePublicCoverScheme(raw string) string {
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "HTTP://") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "http") || u.User != nil || u.Port() != "" {
		return raw
	}
	host := strings.ToLower(u.Hostname())
	if strings.HasSuffix(host, ".hdslb.com") ||
		strings.HasSuffix(host, ".biliimg.com") ||
		strings.HasSuffix(host, ".ytimg.com") ||
		strings.HasSuffix(host, ".byteimg.com") ||
		strings.HasSuffix(host, ".fqnovelpic.com") ||
		strings.HasSuffix(host, ".xmcdn.com") {
		u.Scheme = "https"
		u.Host = host
		return u.String()
	}
	return raw
}

// A short-lived local port/token is transport state, not artwork identity.
// Share only public CDN thumbnails. Keep transforms, content paths and IDs.
func coverCacheKey(m Mode, id, raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Path == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	u.Host = host
	switch m {
	case ModeFanqie, ModeHongguo:
		if !strings.HasSuffix(host, ".byteimg.com") && !strings.HasSuffix(host, ".fqnovelpic.com") {
			return ""
		}
		q, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return ""
		}
		q.Del("x-signature")
		q.Del("x-expires")
		u.RawQuery = q.Encode()
	case ModeBili:
		if !strings.HasSuffix(host, ".hdslb.com") && !strings.HasSuffix(host, ".biliimg.com") {
			return ""
		}
	case ModeYouTube:
		if !strings.HasSuffix(host, ".ytimg.com") {
			return ""
		}
	case ModeXimalaya:
		if !strings.HasSuffix(host, ".xmcdn.com") {
			return ""
		}
	default:
		return ""
	}
	sum := sha256.Sum256([]byte(string(m) + "\x00" + id + "\x00" + u.String()))
	return hex.EncodeToString(sum[:])
}

func expiredCover(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	q := u.Query()
	expires, err := strconv.ParseInt(q.Get("x-expires"), 10, 64)
	return err == nil && q.Has("x-signature") && expires <= time.Now().Unix()
}

func (h *hongguoMode) freshCover(ctx context.Context, id, old string) string {
	if !decimalCoverID(id) {
		return ""
	}
	s, err := h.svc.GetSeries(ctx, id)
	if err != nil || (s.ID != "" && s.ID != id) {
		return ""
	}
	return s.CoverURL
}

func decimalCoverID(id string) bool {
	_, err := strconv.ParseUint(id, 10, 64)
	return err == nil
}

func (b *biliMode) freshCover(ctx context.Context, id, old string) string {
	t, err := parseBiliID(id)
	if err != nil {
		return ""
	}
	if t.bvid != "" {
		d, err := b.service().VideoDetail(ctx, t.bvid)
		if err == nil && (d.BVID == "" || d.BVID == t.bvid) {
			return bili.NormalizeImageURL(d.Cover)
		}
	} else if t.season != 0 || t.ep != 0 {
		s, err := b.service().PGCSeasonDetail(ctx, t.season, t.ep)
		if err == nil {
			return bili.NormalizeImageURL(s.Cover)
		}
	}
	return ""
}

func ytFallback(id, old string) string {
	if id == "" || yt.ExtractVideoID(id) != id {
		return ""
	}
	base := "https://i.ytimg.com/vi/" + id + "/"
	if old == base+"hqdefault.jpg" {
		return base + "mqdefault.jpg"
	}
	return base + "hqdefault.jpg"
}

func (*ytMode) freshCover(_ context.Context, id, old string) string { return ytFallback(id, old) }

// Scope third-party artwork to the account and exact URL (including all
// version parameters). Never save the URL or credentials in the disk manifest.
func (e *env) catalogPoster(a adapter, m Mode, id, raw string) string {
	if raw == "" || id == "" || (m != ModeRenren && m != ModeDongpian) {
		return e.ImageURL(m, raw)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return e.ImageURL(m, raw)
	}
	scope := previewScope(a, "home")
	if scope == "" {
		return e.ImageURL(m, raw)
	}
	q := url.Values{"url": {raw}, "source": {string(m)}, "token": {e.token}, "cover": {id},
		"ck": {catalogKey("poster", string(m), scope, id, raw)}}
	return e.getAPIBase() + "/api/v1/image?" + q.Encode()
}
