package tvbox

import (
	"fmt"
	"net/url"
	"path"
	"strings"
)

// SuggestExternalPlayerHint explains when the built-in player for goos cannot
// handle the stream's container, so the UI can offer external playback.
func SuggestExternalPlayerHint(streamURL, format, goos string) string {
	ext := ""
	if u, err := url.Parse(streamURL); err == nil {
		ext = strings.ToLower(strings.TrimPrefix(path.Ext(u.Path), "."))
	}
	f := strings.ToLower(format)
	if strings.Contains(f, "matroska") {
		f += " mkv"
	}
	has := func(names ...string) string {
		for _, n := range names {
			if ext == n || strings.Contains(f, n) {
				return n
			}
		}
		return ""
	}
	switch goos {
	case "darwin":
		// MKV and FLV play, remuxed by the media proxy; an MKV that cannot
		// says so as it opens (media.ErrNeedsExternalPlayer).
		if n := has("avi", "rmvb", "wmv"); n != "" {
			return fmt.Sprintf("这个视频是 %s 格式，macOS 系统播放器（AVFoundation）无法直接播放，建议用 IINA / mpv / Infuse 等外部播放器打开。", strings.ToUpper(n))
		}
	case "windows":
		if n := has("rmvb"); n != "" {
			return fmt.Sprintf("这个视频是 %s 格式，Windows 系统解码（Media Foundation）不支持，建议用 PotPlayer / mpv 等外部播放器打开。", strings.ToUpper(n))
		}
	}
	return ""
}
