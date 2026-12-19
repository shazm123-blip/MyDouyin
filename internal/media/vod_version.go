package media

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
)

// A strong ETag is scoped to the selected resource. Keep the complete final
// upstream URI, including its query. A proxy route token is never a version.
func verifiedVODResource(resp *http.Response, total int64) string {
	if resp.Request == nil || resp.Request.URL == nil || resp.StatusCode != http.StatusPartialContent || resp.Uncompressed || resp.Header.Get("Content-Encoding") != "" ||
		strings.Contains(strings.ToLower(strings.Join(resp.Header.Values("Cache-Control"), ",")), "no-store") {
		return ""
	}
	start, end, size, ok := parseContentRange(resp.Header.Get("Content-Range"))
	if !ok || start != 0 || end >= total || total != size || total <= 0 {
		return ""
	}
	tags := resp.Header.Values("ETag")
	if len(tags) != 1 {
		return ""
	}
	tag := tags[0]
	if len(tag) < 3 || tag[0] != '"' || tag[len(tag)-1] != '"' {
		return ""
	}
	for _, c := range []byte(tag[1 : len(tag)-1]) {
		if c <= ' ' || c == '"' || c == 0x7f {
			return ""
		}
	}
	return resp.Request.URL.String()
}

// ProgressiveCacheVersion only opts unmodified VOD routes into reuse. All
// metadata comes from the existing preflight, without another CDN request.
func ProgressiveCacheVersion(proxyURL string) string {
	r := localProxy.routeOf(proxyURL)
	if r == nil || r.loggedPlayerURL() != proxyURL || r.verifiedResource == "" || r.live ||
		!r.passthrough || r.vodCache == nil || len(r.headData) == 0 {
		return ""
	}
	contentType := strings.ToLower(strings.TrimSpace(strings.SplitN(r.headType, ";", 2)[0]))
	switch contentType {
	case "video/mp4", "audio/mp4", "audio/mpeg", "video/webm", "audio/webm", "video/x-matroska":
	default:
		return ""
	}
	r.versioned.Store(true)
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%d\x00", r.verifiedResource, r.headETag, r.headTotal)
	h.Write(r.headData)
	return hex.EncodeToString(h.Sum(nil))
}
