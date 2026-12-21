package core

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/url"
	"strings"
	"time"

	"douyin/internal/assetcache"
)

func publicPosterMode(m Mode) bool {
	return m == ModeHongguo || m == ModeFanqie || m == ModeXimalaya
}

func (e *env) snapshotPoster(m Mode, id, cover string, local bool) string {
	if !publicPosterMode(m) || e.posterURLs == nil {
		return ""
	}
	legacy, ok := strings.CutPrefix(cover, "cached-cover:")
	if !ok || len(legacy) != 64 {
		legacy = ""
	}
	if m != ModeHongguo && legacy == "" {
		return ""
	}
	q := url.Values{"token": {e.token}}
	if local {
		q.Set("preview", "1")
	}
	if !e.bindPublicPoster(q, m, id, "", legacy) {
		return ""
	}
	return e.getAPIBase() + "/api/v1/image?" + q.Encode()
}

// Public posters are shared by every presentation of the same item, even
// when discover and rank return different CDN paths. Never persist those paths.
// Keep the old native digest as a read-only fallback for installed clients.
func publicPosterKey(m Mode, id string) string {
	if !publicPosterMode(m) || !decimalCoverID(id) {
		return ""
	}
	return catalogKey(thumbnailStore, string(m), "poster", id)
}

func (e *env) bindPublicPoster(q url.Values, m Mode, id, raw, legacy string) bool {
	if e.thumbnails == nil || e.posterURLs == nil {
		return false
	}
	key := publicPosterKey(m, id)
	if key == "" || (raw != "" && legacy == "") {
		return false
	}
	if raw != "" {
		e.posterURLs.put(key, raw)
	}
	q.Set("ck", key)
	q.Set("cache", thumbnailStore)
	q.Set("source", string(m))
	q.Set("cover", id)
	if legacy != "" && legacy != key {
		q.Set("legacy", legacy)
	}
	return true
}

// Do not accept a caller-supplied CDN URL for an ID-addressed write.
// Only the adapter's original URL or a freshly resolved public cover is used.
func (c *Core) publicPoster(w http.ResponseWriter, r *http.Request, m Mode, id string) {
	w.Header().Set("Cache-Control", "no-store")
	key := publicPosterKey(m, id)
	if key == "" || r.URL.Query().Get("ck") != key || c.env.thumbnails == nil || c.env.posterURLs == nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// The background filler needs a receipt, not 300 decoded bitmaps.
	warm := assetcache.IsSpeculative(r.Context()) && r.URL.Query().Get("warm") == "1"
	if warm && c.env.thumbnails.FreshFile(key) {
		_, _ = w.Write([]byte("ok"))
		return
	}
	var fetch assetcache.Fetch
	if r.URL.Query().Get("preview") != "1" {
		if warm && !c.env.thumbnails.CanPrefetch(key, 0) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("quota"))
			return
		}
		fetch = func(ctx context.Context) ([]byte, bool, error) {
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			c.profileMu.RLock()
			defer c.profileMu.RUnlock()
			a, err := c.modeLocked(m)
			if err != nil {
				return nil, false, err
			}
			if assetcache.IsSpeculative(ctx) {
				release, err := c.env.warmSlot(ctx, m)
				if err != nil {
					return nil, false, err
				}
				defer release()
			}
			raw, _ := c.env.posterURLs.get(key)
			data, _, used, err := c.fetchMediaCover(ctx, a, m, id, raw)
			if err != nil {
				return nil, false, err
			}
			if coverCacheKey(m, id, used) == "" {
				return data, false, nil
			}
			if used != raw {
				c.env.posterURLs.put(key, used)
			}
			return data, validPublicPoster(data), nil
		}
	}
	start := time.Now()
	if !warm && !acceptsHEIF(r) {
		jpgKey := heicJPEGKey(key)
		if c.env.thumbnails.Fresh(jpgKey) {
			if jpg, hit, err := c.env.thumbnails.GetHit(r.Context(), jpgKey, nil); err == nil && len(jpg) > 0 {
				if !assetcache.IsSpeculative(r.Context()) {
					c.env.cacheAccess(false, time.Since(start), hit)
				}
				writeImage(w, "image/jpeg", jpg)
				return
			}
		}
	}
	data, hit, err := c.env.thumbnails.GetHit(r.Context(), key, fetch)
	if err != nil {
		if err == assetcache.ErrMiss {
			w.WriteHeader(http.StatusNotFound)
		} else {
			writeError(w, asError(err))
		}
		return
	}
	if warm {
		c.writeWarmReceipt(w, key, len(data), hit, fetch != nil)
		return
	}
	if !assetcache.IsSpeculative(r.Context()) {
		c.env.cacheAccess(false, time.Since(start), hit)
	}
	data, ct := c.maybeTranscodeCachedHEIC(r, key, hgImageType(data), data)
	writeImage(w, ct, data)
}

// Apple decodes HEIF in hardware. Validate the container boundaries before
// committing the original without transcoding it or storing a second JPEG.
func validPublicPoster(data []byte) bool {
	if len(data) > 2<<20 {
		return false
	}
	if kind := hgImageType(data); kind != "image/heic" && kind != "image/avif" {
		// Album art can be square at 1500 or 2048 pixels per side.
		return validRaster(data, 2048*2048)
	}
	var meta, media bool
	for len(data) > 0 {
		if len(data) < 8 {
			return false
		}
		size32 := binary.BigEndian.Uint32(data)
		boxType := string(data[4:8])
		header := int64(8)
		var n int64
		switch size32 {
		case 0:
			// ISO BMFF size 0 means the box extends to the end of the file.
			n = int64(len(data))
		case 1:
			// ISO BMFF 64-bit extended box size.
			if len(data) < 16 {
				return false
			}
			u64 := binary.BigEndian.Uint64(data[8:16])
			if u64 < 16 || u64 > uint64(len(data)) {
				return false
			}
			n = int64(u64)
			header = 16
		default:
			n = int64(size32)
			if n < 8 || n > int64(len(data)) {
				return false
			}
		}
		switch boxType {
		case "meta":
			meta = n > header+4
		case "mdat":
			media = n > header
		}
		data = data[n:]
	}
	return meta && media
}

// Shared by public poster and video thumbnail warmups. Never send the
// caller an image payload that will be decoded and immediately discarded.
func (c *Core) writeWarmReceipt(w http.ResponseWriter, key string, size int, hit, canRefresh bool) {
	// An interactive fetch may return valid bytes without persisting
	// them. A warm receipt must describe what the next reader can use.
	switch {
	case c.env.thumbnails.FreshFile(key):
		_, _ = w.Write([]byte("ok"))
	case hit && canRefresh:
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("refreshing"))
	case !c.env.thumbnails.CanPrefetch(key, size):
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte("quota"))
	default:
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte("not-stored"))
	}
}
