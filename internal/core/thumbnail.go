package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"douyin/internal/assetcache"
	"douyin/internal/bili"
)

const thumbnailStore = "thumb-v1"

func newThumbnailStore(dir string, size int) *assetcache.Store {
	limit, _ := cacheShares(runtime.GOOS, size)
	return newThumbnailStoreWithLimit(dir, limit)
}

func newThumbnailStoreWithLimit(dir string, limit int64) *assetcache.Store {
	return assetcache.New(filepath.Join(dir, thumbnailStore), assetcache.Policy{
		Limit: limit, MaxEntry: 2 << 20, Fresh: 7 * 24 * time.Hour, Retain: 30 * 24 * time.Hour,
	})
}

var publicYT = regexp.MustCompile(`^/(?:vi|vi_webp)/([a-zA-Z0-9_-]{11})/[a-zA-Z0-9_-]+\.(?:jpg|webp)$`)
var publicBili = regexp.MustCompile(`^/bfs/(?:archive|bangumi(?:/image)?)/[a-zA-Z0-9_-]+\.(?:jpg|jpeg|png|webp)(?:@[a-zA-Z0-9_.,-]+)?$`)

// Only known public video artwork can cross accounts. Query parameters that
// identify a non-public resource or unknown transform are rejected; YouTube's
// volatile sqp/rs rotation parameters are stripped from the identity key so
// the same video + variant basename hits one disk entry across refreshes.
func thumbnailKey(m Mode, id, raw string) string {
	if m != ModeBili && m != ModeYouTube {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.RawPath != "" || u.ForceQuery {
		return ""
	}
	host := strings.ToLower(u.Host)
	switch m {
	case ModeBili:
		validID := id != "" && (bili.ExtractBVID(id) == id || isBiliPGCSeasonID(id) || isBiliPGCEpisodeID(id))
		if !validID || u.RawQuery != "" || !publicBili.MatchString(u.Path) {
			return ""
		}
		switch host {
		case "i0.hdslb.com", "i1.hdslb.com", "i2.hdslb.com":
			u.Host = "i0.hdslb.com"
		case "i0.biliimg.com", "i1.biliimg.com", "i2.biliimg.com":
			u.Host = "i0.biliimg.com"
		default:
			return ""
		}
	case ModeYouTube:
		match := publicYT.FindStringSubmatch(u.Path)
		if len(match) != 2 || match[1] != id || strings.Contains(filepath.Base(u.Path), "_live") {
			return ""
		}
		switch host {
		case "i.ytimg.com", "i1.ytimg.com", "i2.ytimg.com", "i3.ytimg.com", "i4.ytimg.com":
			u.Host = "i.ytimg.com"
		default:
			return ""
		}
		q, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return ""
		}
		for name, values := range q {
			if (name != "sqp" && name != "rs") || len(values) != 1 {
				return ""
			}
		}
		u.RawQuery = ""
	}
	sum := sha256.Sum256([]byte(thumbnailStore + "\x00" + string(m) + "\x00" + id + "\x00" + u.String()))
	return hex.EncodeToString(sum[:])
}

func validThumbnail(data []byte) bool {
	return validRaster(data, 2<<20)
}

func validRaster(data []byte, maxPixels int) bool {
	if len(data) < 12 || len(data) > 2<<20 {
		return false
	}
	// Parse dimensions and validate container structure + trailers in a single
	// pass without importing full JPEG/PNG/WebP pixel decoders or allocating
	// RGBA buffers in Go heap.
	var w, h int
	var ok bool
	switch {
	case data[0] == 0xFF && data[1] == 0xD8:
		w, h, ok = parseValidJPEG(data)
	case string(data[:8]) == "\x89PNG\r\n\x1a\n":
		w, h, ok = parseValidPNG(data)
	case string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		w, h, ok = parseValidWebP(data)
	default:
		return false
	}
	return ok && w >= 121 && h >= 68 && w <= 2048 && h <= 2048 && w*h <= maxPixels
}

func isJPEGSOFMarker(marker byte) bool {
	switch marker {
	case 0xC0, 0xC1, 0xC2, 0xC3,
		0xC5, 0xC6, 0xC7,
		0xC9, 0xCA, 0xCB,
		0xCD, 0xCE, 0xCF:
		return true
	default:
		return false
	}
}

func parseValidJPEG(data []byte) (int, int, bool) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 0, 0, false
	}
	// Walk markers until Start of Scan (0xFF 0xDA) to extract SOF dimensions
	// and confirm header segments are intact, then verify an EOI (0xFF 0xD9).
	i := 2
	var w, h int
	foundSOS := false
	for i+1 < len(data) {
		if data[i] != 0xFF {
			return 0, 0, false
		}
		for i < len(data) && data[i] == 0xFF {
			i++
		}
		if i >= len(data) {
			return 0, 0, false
		}
		marker := data[i]
		i++
		if marker == 0xD9 {
			return 0, 0, false // EOI before SOS
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD8) {
			continue
		}
		if i+2 > len(data) {
			return 0, 0, false
		}
		segLen := int(binary.BigEndian.Uint16(data[i : i+2]))
		if segLen < 2 || i+segLen > len(data) {
			return 0, 0, false
		}
		if isJPEGSOFMarker(marker) {
			if segLen < 7 {
				return 0, 0, false
			}
			h = int(binary.BigEndian.Uint16(data[i+3 : i+5]))
			w = int(binary.BigEndian.Uint16(data[i+5 : i+7]))
		}
		i += segLen
		if marker == 0xDA {
			foundSOS = true
			break
		}
	}
	if !foundSOS || w <= 0 || h <= 0 || i+2 > len(data) {
		return 0, 0, false
	}
	tailStart := max(i, len(data)-64)
	if bytes.LastIndex(data[tailStart:], []byte{0xFF, 0xD9}) < 0 {
		return 0, 0, false
	}
	return w, h, true
}

func parseValidPNG(data []byte) (int, int, bool) {
	const pngSig = "\x89PNG\r\n\x1a\n"
	if len(data) < len(pngSig)+12+13 || string(data[:len(pngSig)]) != pngSig {
		return 0, 0, false
	}
	pos := len(pngSig)
	var w, h int
	firstChunk := true
	for pos+12 <= len(data) {
		chunkLen := uint64(binary.BigEndian.Uint32(data[pos : pos+4]))
		if chunkLen > uint64(len(data)-pos-12) {
			return 0, 0, false
		}
		chunkType := string(data[pos+4 : pos+8])
		if firstChunk {
			firstChunk = false
			if chunkType != "IHDR" || chunkLen != 13 {
				return 0, 0, false
			}
			w = int(binary.BigEndian.Uint32(data[pos+8 : pos+12]))
			h = int(binary.BigEndian.Uint32(data[pos+12 : pos+16]))
			if w <= 0 || h <= 0 {
				return 0, 0, false
			}
		}
		pos += 12 + int(chunkLen)
		if chunkType == "IEND" {
			return w, h, chunkLen == 0
		}
	}
	return 0, 0, false
}

func validWebPStructure(data []byte) bool {
	if len(data) < 20 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return false
	}
	riffSize := binary.LittleEndian.Uint32(data[4:8])
	return riffSize >= 12 && uint64(len(data)) >= 8+uint64(riffSize)
}

func parseValidWebP(data []byte) (int, int, bool) {
	if !validWebPStructure(data) || len(data) < 25 {
		return 0, 0, false
	}
	chunkType := string(data[12:16])
	chunkSize := binary.LittleEndian.Uint32(data[16:20])
	switch chunkType {
	case "VP8 ":
		if len(data) < 30 || chunkSize < 10 {
			return 0, 0, false
		}
		// Keyframe bit (bit 0 of byte 20) must be 0 and sync code must be 9d 01 2a.
		if data[20]&1 != 0 || data[23] != 0x9D || data[24] != 0x01 || data[25] != 0x2A {
			return 0, 0, false
		}
		w := int(binary.LittleEndian.Uint16(data[26:28]) & 0x3FFF)
		h := int(binary.LittleEndian.Uint16(data[28:30]) & 0x3FFF)
		return w, h, w > 0 && h > 0
	case "VP8L":
		if len(data) < 25 || chunkSize < 5 || data[20] != 0x2F {
			return 0, 0, false
		}
		bits := binary.LittleEndian.Uint32(data[21:25])
		w := int(bits&0x3FFF) + 1
		h := int((bits>>14)&0x3FFF) + 1
		return w, h, w > 0 && h > 0
	case "VP8X":
		if len(data) < 30 || chunkSize < 10 {
			return 0, 0, false
		}
		w := int(uint32(data[24])|uint32(data[25])<<8|uint32(data[26])<<16) + 1
		h := int(uint32(data[27])|uint32(data[28])<<8|uint32(data[29])<<16) + 1
		return w, h, w > 0 && h > 0
	default:
		return 0, 0, false
	}
}

func (c *Core) fetchThumbnail(ctx context.Context, m Mode, id, raw string) ([]byte, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if assetcache.IsSpeculative(ctx) {
		release, err := c.env.warmSlot(ctx, m)
		if err != nil {
			return nil, false, err
		}
		defer release()
	}
	a, err := c.mode(m)
	if err != nil {
		return nil, false, err
	}
	first, stop := context.WithTimeout(ctx, 5*time.Second)
	b, _, err := c.fetchImage(first, a, m, raw)
	stop()
	if err == nil {
		return b, validThumbnail(b), nil
	}
	// For YouTube, sqp/rs tokens on an older feed card can rotate; try the
	// latest observed upstream URL for the same thumbnail key before fallback.
	if m == ModeYouTube && c.env != nil && c.env.posterURLs != nil && ctx.Err() == nil && asError(err).Status >= 500 {
		if key := thumbnailKey(m, id, raw); key != "" {
			if latest, ok := c.env.posterURLs.get(key); ok && latest != "" && latest != raw && thumbnailKey(m, id, latest) == key {
				b2, _, err2 := c.fetchImage(ctx, a, m, latest)
				if err2 == nil {
					return b2, validThumbnail(b2), nil
				}
				err = err2
			}
		}
	}
	// Renew once per flight. A different image must not poison the old version.
	if refresh, ok := a.(coverRefresher); ok && ctx.Err() == nil && asError(err).Status >= 500 {
		fresh := normalizeArtwork(m, id, refresh.freshCover(ctx, id, raw))
		if fresh != "" && fresh != raw && !expiredCover(fresh) && ctx.Err() == nil {
			b, _, err = c.fetchImage(ctx, a, m, fresh)
		}
	}
	return b, false, err
}

// A saved preview carries only the digest. Rebind it to the current process
// when reading, without storing the proxy URL, credentials or a fallback URL.
func (e *env) bindPreview(page FeedPage) FeedPage {
	bind := func(cards []MediaCard) []MediaCard {
		out := append([]MediaCard(nil), cards...)
		for i, c := range out {
			if poster := e.snapshotPoster(c.Source, c.ID, c.Cover, true); poster != "" {
				out[i].Cover = poster
				continue
			}
			if key, ok := strings.CutPrefix(c.Cover, thumbnailStore+":"); ok {
				q := url.Values{"cache": {thumbnailStore}, "ck": {key}, "token": {e.token}, "preview": {"1"}}
				out[i].Cover = e.getAPIBase() + "/api/v1/image?" + q.Encode()
			}
		}
		return out
	}
	page.Items = bind(page.Items)
	page.Shelves = append([]Shelf(nil), page.Shelves...)
	for i := range page.Shelves {
		page.Shelves[i].Items = bind(page.Shelves[i].Items)
	}
	return page
}

func (c *Core) thumbnailPreview(w http.ResponseWriter, r *http.Request, key string) bool {
	if c.env.thumbnails != nil {
		if b, err := c.env.thumbnails.Get(r.Context(), key, nil); err == nil {
			if !assetcache.IsSpeculative(r.Context()) {
				c.env.cacheAccess(false, 0, true)
			}
			writeImage(w, "", b)
			return true
		}
	}
	return false
}

// Foreground cells may repair a missing image by ID. Ordinary preview readers
// and speculative requests remain local-only. No URL is stored in the manifest.
func (e *env) displaySnapshot(page FeedPage) FeedPage {
	bind := func(cards []MediaCard) {
		for i := range cards {
			c := &cards[i]
			if poster := e.snapshotPoster(c.Source, c.ID, c.Cover, false); poster != "" {
				c.Cover = poster
				continue
			}
			if digest, ok := strings.CutPrefix(c.Cover, thumbnailStore+":"); ok {
				q := url.Values{"cache": {thumbnailStore}, "preview": {"1"}, "ck": {digest}, "token": {e.token},
					"source": {string(c.Source)}, "cover": {c.ID}, "repair": {"1"}}
				c.Cover = e.getAPIBase() + "/api/v1/image?" + q.Encode()
			} else if digest, ok := strings.CutPrefix(c.Cover, "cached-cover:"); ok {
				q := url.Values{"ck": {digest}, "token": {e.token}, "source": {string(c.Source)}, "cover": {c.ID}, "repair": {"1"}}
				c.Cover = e.getAPIBase() + "/api/v1/image?" + q.Encode()
			}
		}
	}
	if page.Hero != nil {
		hero := []MediaCard{*page.Hero}
		bind(hero)
		page.Hero = &hero[0]
	}
	bind(page.Items)
	for _, sh := range page.Shelves {
		bind(sh.Items)
	}
	return page
}
