package tiktok

import (
	"sort"
	"strings"
	"time"

	"douyin/internal/dy"
	"douyin/internal/subutil"
)

// SubtitleCue keeps existing TikTok callers compatible with the shared parser.
type SubtitleCue = subutil.SubtitleCue

func ParseWebVTT(raw string) []SubtitleCue {
	return subutil.ParseWebVTT(raw)
}

// ActiveSubtitle returns the caption text visible at playback position at, or "".
func ActiveSubtitle(cues []SubtitleCue, at time.Duration) string {
	if len(cues) == 0 || at < 0 {
		return ""
	}
	// First cue whose Start > at; active cues must appear before idx.
	idx := sort.Search(len(cues), func(i int) bool { return cues[i].Start > at })
	var active []string
	// Scan backward from idx-1 to collect overlapping active cues.
	for i := idx - 1; i >= 0; i-- {
		if cues[i].End > at && cues[i].Start <= at {
			active = append(active, cues[i].Text)
		}
		if at-cues[i].Start > 15*time.Second {
			break
		}
	}
	if len(active) == 0 {
		return ""
	}
	if len(active) == 1 {
		return active[0]
	}
	// Reverse so earlier cues appear above newer overlapping cues.
	for l, r := 0, len(active)-1; l < r; l, r = l+1, r-1 {
		active[l], active[r] = active[r], active[l]
	}
	return strings.Join(active, "\n")
}

// NormalizeSubtitleLang maps TikTok's 3-letter/regional subtitle codes (e.g.
// "cmn-Hans-CN", "zho-Hant-TW", "eng-US", "jpn-JP") to clean language codes.
func NormalizeSubtitleLang(code string) (norm, label string) {
	low := strings.ToLower(strings.TrimSpace(code))
	switch {
	case strings.Contains(low, "hant") || strings.HasSuffix(low, "-tw") || strings.HasSuffix(low, "-hk"):
		return "zh-Hant", "中文 (繁體)"
	case strings.HasPrefix(low, "cmn") || strings.HasPrefix(low, "zho") || strings.HasPrefix(low, "zh"):
		return "zh-Hans", "中文 (简体)"
	case strings.HasPrefix(low, "eng") || strings.HasPrefix(low, "en"):
		return "en", "English"
	case strings.HasPrefix(low, "jpn") || strings.HasPrefix(low, "ja"):
		return "ja", "日本語"
	case strings.HasPrefix(low, "kor") || strings.HasPrefix(low, "ko"):
		return "ko", "한국어"
	case strings.HasPrefix(low, "spa") || strings.HasPrefix(low, "es"):
		return "es", "Español"
	case strings.HasPrefix(low, "fra") || strings.HasPrefix(low, "fr"):
		return "fr", "Français"
	case strings.HasPrefix(low, "deu") || strings.HasPrefix(low, "de"):
		return "de", "Deutsch"
	case strings.HasPrefix(low, "vie") || strings.HasPrefix(low, "vi"):
		return "vi", "Tiếng Việt"
	case strings.HasPrefix(low, "tha") || strings.HasPrefix(low, "th"):
		return "th", "ไทย"
	case strings.HasPrefix(low, "ind") || strings.HasPrefix(low, "id"):
		return "id", "Bahasa Indonesia"
	case strings.HasPrefix(low, "por") || strings.HasPrefix(low, "pt"):
		return "pt", "Português"
	case strings.HasPrefix(low, "rus") || strings.HasPrefix(low, "ru"):
		return "ru", "Русский"
	case strings.HasPrefix(low, "ara") || strings.HasPrefix(low, "ar"):
		return "ar", "العربية"
	case low == "":
		return "und", "字幕"
	default:
		return strings.TrimSpace(code), strings.ToUpper(strings.TrimSpace(code))
	}
}

// PickSubtitleTrack returns the index of the best matching track for preferredLang,
// falling back to Chinese, English, or the first available track. Returns -1 if empty.
func PickSubtitleTrack(tracks []dy.SubtitleTrack, preferredLang string) int {
	if len(tracks) == 0 {
		return -1
	}
	want, _ := NormalizeSubtitleLang(preferredLang)
	find := func(lang string) int {
		for i, tr := range tracks {
			if strings.EqualFold(tr.Lang, lang) {
				return i
			}
		}
		return -1
	}
	if preferredLang != "" {
		if i := find(want); i >= 0 {
			return i
		}
	}
	for _, fallback := range []string{"zh-Hans", "zh-Hant", "en"} {
		if i := find(fallback); i >= 0 {
			return i
		}
	}
	return 0
}
