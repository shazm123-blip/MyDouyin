// Package subutil holds zero-dependency subtitle and translation-response
// parsers shared across media packages without pulling platform clients.
package subutil

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// SubtitleCue is one timed caption entry parsed from a WebVTT/SRT track.
type SubtitleCue struct {
	Start time.Duration
	End   time.Duration
	Text  string
}

var (
	vttTagRe     = regexp.MustCompile(`<[^>]+>`)
	vttSpaceRe   = regexp.MustCompile(`[ \t]+`)
	vttTimeArrow = "-->"
)

// ParseWebVTT parses a WebVTT (or SRT-like) subtitle document into sorted cues.
func ParseWebVTT(raw string) []SubtitleCue {
	raw = strings.TrimPrefix(raw, "\uFEFF")
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")

	lines := strings.Split(raw, "\n")
	var cues []SubtitleCue
	i := 0
	for i < len(lines) {
		line := strings.TrimSpace(lines[i])
		if line == "" || strings.HasPrefix(line, "WEBVTT") {
			i++
			continue
		}
		if strings.HasPrefix(line, "NOTE") || strings.HasPrefix(line, "STYLE") || strings.HasPrefix(line, "REGION") {
			i++
			for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
				i++
			}
			continue
		}
		if !strings.Contains(line, vttTimeArrow) {
			if i+1 < len(lines) && strings.Contains(lines[i+1], vttTimeArrow) {
				i++
				line = strings.TrimSpace(lines[i])
			} else {
				i++
				continue
			}
		}
		start, end, ok := parseVTTTimeRange(line)
		i++
		if !ok {
			continue
		}
		var textLines []string
		for i < len(lines) {
			tl := strings.TrimSpace(lines[i])
			if tl == "" {
				break
			}
			cleaned := cleanVTTText(tl)
			if cleaned != "" {
				textLines = append(textLines, cleaned)
			}
			i++
		}
		if len(textLines) == 0 || end <= start {
			continue
		}
		cues = append(cues, SubtitleCue{
			Start: start,
			End:   end,
			Text:  strings.Join(textLines, "\n"),
		})
	}
	sort.SliceStable(cues, func(a, b int) bool {
		if cues[a].Start != cues[b].Start {
			return cues[a].Start < cues[b].Start
		}
		return cues[a].End < cues[b].End
	})
	return cues
}

func parseVTTTimeRange(line string) (time.Duration, time.Duration, bool) {
	idx := strings.Index(line, vttTimeArrow)
	if idx < 0 {
		return 0, 0, false
	}
	left := strings.TrimSpace(line[:idx])
	right := strings.TrimSpace(line[idx+len(vttTimeArrow):])
	if sp := strings.IndexAny(right, " \t"); sp > 0 {
		right = right[:sp]
	}
	start, ok1 := parseVTTTimestamp(left)
	end, ok2 := parseVTTTimestamp(right)
	return start, end, ok1 && ok2
}

func parseVTTTimestamp(s string) (time.Duration, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", "."))
	parts := strings.Split(s, ":")
	if len(parts) != 2 && len(parts) != 3 {
		return 0, false
	}
	var hours, mins int
	var secPart string
	var err error
	if len(parts) == 3 {
		if hours, err = strconv.Atoi(parts[0]); err != nil || hours < 0 {
			return 0, false
		}
		if mins, err = strconv.Atoi(parts[1]); err != nil || mins < 0 {
			return 0, false
		}
		secPart = parts[2]
	} else {
		if mins, err = strconv.Atoi(parts[0]); err != nil || mins < 0 {
			return 0, false
		}
		secPart = parts[1]
	}
	secStr, msStr, hasMS := strings.Cut(secPart, ".")
	secs, err := strconv.Atoi(secStr)
	if err != nil || secs < 0 {
		return 0, false
	}
	ms := 0
	if hasMS && msStr != "" {
		if len(msStr) > 3 {
			msStr = msStr[:3]
		}
		for len(msStr) < 3 {
			msStr += "0"
		}
		if ms, err = strconv.Atoi(msStr); err != nil || ms < 0 {
			return 0, false
		}
	}
	return time.Duration(hours)*time.Hour +
		time.Duration(mins)*time.Minute +
		time.Duration(secs)*time.Second +
		time.Duration(ms)*time.Millisecond, true
}

func cleanVTTText(s string) string {
	s = vttTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00A0", " ")
	s = vttSpaceRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// IsMostlyChinese reports whether s already contains predominantly Chinese characters.
func IsMostlyChinese(s string) bool {
	var han, letters int
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			han++
			letters++
		} else if unicode.IsLetter(r) {
			letters++
		}
	}
	if letters == 0 {
		return true
	}
	return han >= 2 && han*100 >= letters*35
}

// ParseGoogleTranslateReply decodes the nested JSON array returned by
// translate.googleapis.com/translate_a/single?client=gtx&dt=t.
func ParseGoogleTranslateReply(body []byte) (string, error) {
	var top []any
	if err := json.Unmarshal(body, &top); err != nil {
		return "", err
	}
	if len(top) == 0 {
		return "", fmt.Errorf("subutil: empty translate response")
	}
	sentences, ok := top[0].([]any)
	if !ok {
		return "", fmt.Errorf("subutil: unexpected translate payload")
	}
	var b strings.Builder
	for _, item := range sentences {
		seg, ok := item.([]any)
		if !ok || len(seg) == 0 {
			continue
		}
		if part, ok := seg[0].(string); ok {
			b.WriteString(part)
		}
	}
	return strings.TrimSpace(b.String()), nil
}

// ParseClients5TranslateReply decodes the JSON array returned by
// clients5.google.com/translate_a/t?client=dict-chrome-ex.
func ParseClients5TranslateReply(body []byte, expected int) ([]string, error) {
	var raw []any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("subutil: empty clients5 translate response")
	}
	if expected == 1 {
		if first, ok := raw[0].(string); ok {
			return []string{strings.TrimSpace(first)}, nil
		}
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		switch v := item.(type) {
		case []any:
			if len(v) > 0 {
				if s, ok := v[0].(string); ok {
					out = append(out, strings.TrimSpace(s))
				}
			}
		case string:
			out = append(out, strings.TrimSpace(v))
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("subutil: unexpected clients5 translate payload")
	}
	return out, nil
}

// ParseMyMemoryTranslateReply decodes api.mymemory.translated.net/get JSON.
func ParseMyMemoryTranslateReply(body []byte) (string, error) {
	var payload struct {
		ResponseData struct {
			TranslatedText string `json:"translatedText"`
		} `json:"responseData"`
		QuotaFinished   bool   `json:"quotaFinished"`
		ResponseStatus  any    `json:"responseStatus"`
		ResponseDetails string `json:"responseDetails"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", err
	}
	if payload.QuotaFinished {
		return "", fmt.Errorf("subutil: mymemory quota exceeded (%d)", http.StatusTooManyRequests)
	}
	switch st := payload.ResponseStatus.(type) {
	case float64:
		if int(st) != http.StatusOK && int(st) != 0 {
			return "", fmt.Errorf("subutil: mymemory status %d: %s", int(st), payload.ResponseDetails)
		}
	case string:
		if st != "" && st != "200" {
			return "", fmt.Errorf("subutil: mymemory status %s: %s", st, payload.ResponseDetails)
		}
	}
	text := strings.TrimSpace(payload.ResponseData.TranslatedText)
	if strings.Contains(strings.ToUpper(text), "MYMEMORY WARNING") {
		return "", fmt.Errorf("subutil: mymemory quota warning")
	}
	if text == "" {
		return "", fmt.Errorf("subutil: empty mymemory translate response")
	}
	return text, nil
}
