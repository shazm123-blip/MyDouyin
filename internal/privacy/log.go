// Package privacy strips credentials and viewing identifiers from diagnostics.
package privacy

import (
	"io"
	"regexp"
)

var (
	link   = regexp.MustCompile(`(?i)\b(?:https?|wss?)://[^\s"'<>]+`)
	header = regexp.MustCompile(`(?i)\b(?:(?:proxy-)?authorization|(?:set-)?cookie|bearer)\b[^\r\n]*`)
	field  = regexp.MustCompile(`(?i)\b((?:[\w-]*(?:token|signature|password|secret)|api[-_]?key|sign|sig|auth_key|w_rid|[ax][-_]bogus|k|id|(?:session|video|item|media|aweme|episode|watch|play|book|room)[_-]?id|bvid|aid|cid|ep)["']?[ \t]*[:=][ \t]*)(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s&;,)"']+)`)
	// Old log files used "mode: play <id or title>: <message>".
	legacyPlay = regexp.MustCompile(`(: play )[^\r\n]+?: `)
)

// Redact keeps line breaks and status codes. URLs can contain userinfo,
// signed query parameters and media IDs in the path, so omit them entirely.
func Redact(s string) string {
	s = link.ReplaceAllString(s, "[链接已隐藏]")
	s = header.ReplaceAllString(s, "[已隐藏]")
	s = field.ReplaceAllString(s, "${1}***")
	return legacyPlay.ReplaceAllString(s, "${1}***: ")
}

// LogWriter receives complete log records from log.Logger.
type LogWriter struct{ Out io.Writer }

func (w LogWriter) Write(p []byte) (int, error) {
	_, err := io.WriteString(w.Out, Redact(string(p)))
	if err != nil {
		return 0, err
	}
	return len(p), nil
}
