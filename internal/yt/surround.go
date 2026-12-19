package yt

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// VISIONOS offers HDR and reliable seeking, but often only stereo. ANDROID
// can supply separate DD+ / DD tracks for the same video. Never replace the
// primary video, subtitles, request headers or fallback audio with its response.
func (c *Client) addSurroundAudio(ctx context.Context, s *WatchSession, ua string) {
	const version = "20.10.38"
	const androidUA = "com.google.android.youtube/" + version + " (Linux; U; Android 14) gzip"
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	// A primary response can itself contain DD+ (including on URL renewal).
	// Validate it before it can win selection or hide a working alternate.
	tracks := map[string]bool{}
	hasDDPlus := false
	s.Formats = slices.DeleteFunc(s.Formats, func(f Format) bool {
		if f.URL == "" || !f.IsAudio {
			return false
		}
		tracks[f.AudioTrackID] = true
		if !IsDolbyAudio(f) || !slices.Contains(c.cfg.DirectAudioCodecs, audioCodecTier(f)) {
			return false
		}
		if !isTrustedGoogleVideoURL(f.URL) || !c.readableAudio(ctx, f.URL, ua) {
			return true
		}
		if f.AudioChannels >= 6 && audioCodecTier(f) == "ec-3" {
			hasDDPlus = true
		}
		return false
	})
	if len(tracks) == 0 || hasDDPlus || ctx.Err() != nil {
		return
	}
	doc, err := c.directPlayer(ctx, s.VideoID, generateCPN(), s.VisitorData, directClient{
		name: "ANDROID", id: "3", version: version, ua: androidUA,
		client: map[string]any{"clientName": "ANDROID", "clientVersion": version, "androidSdkVersion": 34, "osName": "Android", "osVersion": "14", "hl": "zh-CN", "gl": "US"},
	})
	if err != nil || playability(doc) != "OK" || asString(getPath(doc, "videoDetails", "videoId")) != s.VideoID || getPath(doc, "videoDetails", "isLive") == true {
		return
	}
	if d := asInt(getPath(doc, "videoDetails", "lengthSeconds")); d > 0 && s.Detail.DurationSec > 0 && d != s.Detail.DurationSec {
		return
	}
	for _, f := range parseFormats(asMap(doc["streamingData"])) {
		if !IsDolbyAudio(f) || f.AudioChannels < 6 || !slices.Contains(c.cfg.DirectAudioCodecs, audioCodecTier(f)) || !tracks[f.AudioTrackID] || !isTrustedGoogleVideoURL(f.URL) {
			continue
		}
		if slices.ContainsFunc(s.Formats, func(old Format) bool {
			return old.URL != "" && old.Itag == f.Itag && old.AudioTrackID == f.AudioTrackID
		}) {
			continue
		}
		if c.readableAudio(ctx, f.URL, ua) {
			s.Formats = append(s.Formats, f)
		}
	}
}

// Some Android audio URLs serve the opening minutes but reject later ranges
// with 403. Check a distant seek and a backward seek before offering the track.
// All requests share the same short deadline and user agent as the probe.
func (c *Client) readableAudio(ctx context.Context, raw, ua string) bool {
	header, size, ok := c.audioRange(ctx, raw, ua, 0)
	if !ok || string(header[4:8]) != "ftyp" || size < 64 {
		return false
	}
	for _, offset := range []int64{size - 16, size / 2} {
		if _, total, ok := c.audioRange(ctx, raw, ua, offset); !ok || total != size {
			return false
		}
	}
	return true
}

func (c *Client) audioRange(ctx context.Context, raw, ua string, offset int64) (data [16]byte, size int64, ok bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return
	}
	req.Header.Set("User-Agent", ua)
	span := fmt.Sprintf("%d-%d", offset, offset+int64(len(data))-1)
	req.Header.Set("Range", "bytes="+span)
	res, err := c.mediaHTTP.Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	total, matched := strings.CutPrefix(res.Header.Get("Content-Range"), "bytes "+span+"/")
	if res.StatusCode != http.StatusPartialContent || !matched {
		return
	}
	size, err = strconv.ParseInt(total, 10, 64)
	if err != nil || size-offset < int64(len(data)) {
		return
	}
	_, err = io.ReadFull(res.Body, data[:])
	return data, size, err == nil
}
