//go:build !applecore

package media

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	m3u8ExtInfDurRe    = regexp.MustCompile(`^#EXTINF:\s*([\d.]+)`)
	m3u8AdHintRe       = regexp.MustCompile(`(?i)SCTE35|X-SCTE|CUE-OUT|CUE-IN|-AD[-="]|CLASS="ad"|ID="?ad`)
	m3u8DiscontTagRe   = regexp.MustCompile(`(?i)^#EXT-X-DISCONTINUITY\b`)
	m3u8DiscontSeqRe   = regexp.MustCompile(`(?i)^#EXT-X-DISCONTINUITY(-SEQUENCE)?\b`)
	m3u8CueOutStartRe  = regexp.MustCompile(`(?i)^#EXT-X-CUE-OUT\b`)
	m3u8CueOutResumeRe = regexp.MustCompile(`(?i)^#EXT-X-CUE-IN\b`)
)

type m3u8Segment struct {
	tags     []string
	uri      string
	duration float64
}

// filterM3U8Ads removes short inserted ad bursts from a VOD HLS media playlist
// (SCTE-35/CUE-OUT spans and short #EXT-X-DISCONTINUITY groups). Master
// playlists, AES-128 streams using implicit media-sequence IVs, and playlists
// where filtering would drop too much content are returned untouched so
// playback never breaks.
func filterM3U8Ads(body string) (string, int) {
	if !strings.Contains(body, "#EXTINF:") || strings.Contains(body, "#EXT-X-STREAM-INF") {
		return body, 0
	}
	norm := strings.ReplaceAll(body, "\r\n", "\n")
	lines := strings.Split(norm, "\n")

	// RFC 8216 §5.2: an #EXT-X-KEY without an explicit IV= derives the AES IV
	// from the segment's media sequence number. Dropping any segment shifts all
	// subsequent sequence numbers and corrupts decryption of the rest of the video.
	if hasImplicitIVKey(lines) {
		return body, 0
	}

	var head, tail, pending []string
	var segments []m3u8Segment
	mode := "head"
	inCueOut := false
	cueDropped := 0

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if m3u8CueOutStartRe.MatchString(trimmed) {
			inCueOut = true
			continue
		}
		if m3u8CueOutResumeRe.MatchString(trimmed) {
			inCueOut = false
			continue
		}
		if mode != "tail" && trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			mode = "body"
			if inCueOut {
				cueDropped++
				pending = keepStateTags(pending)
				continue
			}
			segments = append(segments, m3u8Segment{
				tags:     pending,
				uri:      line,
				duration: parseExtInfDuration(pending),
			})
			pending = nil
			continue
		}
		if strings.HasPrefix(trimmed, "#EXT-X-ENDLIST") {
			mode = "tail"
			tail = append(tail, line)
			continue
		}
		if mode == "head" && isSegmentStartTag(trimmed) {
			mode = "body"
		}
		if mode == "head" {
			head = append(head, line)
		} else if mode == "tail" {
			tail = append(tail, line)
		} else if !inCueOut {
			pending = append(pending, line)
		} else if isStickyMediaTag(trimmed) {
			pending = append(pending, line)
		}
	}

	if len(segments) < 2 {
		return body, 0
	}

	origTotalDur := 0.0
	for _, s := range segments {
		origTotalDur += s.duration
	}

	// Tier 1: drop segments carrying explicit SCTE-35 / ad marker tags while
	// preserving any #EXT-X-KEY / #EXT-X-MAP state tags they carried.
	var afterHint []m3u8Segment
	var carry []string
	hintDropped := 0
	for _, s := range segments {
		if hasAdHintTag(s.tags) {
			hintDropped++
			carry = append(carry, keepStateTags(s.tags)...)
			continue
		}
		if len(carry) > 0 {
			tags := make([]string, 0, len(carry)+len(s.tags))
			tags = append(tags, carry...)
			tags = append(tags, s.tags...)
			s.tags = tags
			carry = nil
		}
		afterHint = append(afterHint, s)
	}
	if len(afterHint) >= 2 {
		segments = afterHint
	} else {
		hintDropped = 0
	}

	// Tier 2: drop short #EXT-X-DISCONTINUITY ad bursts relative to the main group.
	type segGroup struct {
		segs []m3u8Segment
		dur  float64
	}
	var groups []segGroup
	for _, s := range segments {
		if len(groups) == 0 || hasDiscontinuityTag(s.tags) {
			groups = append(groups, segGroup{})
		}
		g := &groups[len(groups)-1]
		g.segs = append(g.segs, s)
		g.dur += s.duration
	}

	discontDropped := 0
	if len(groups) >= 2 {
		mainIdx := 0
		for i := range groups {
			if groups[i].dur > groups[mainIdx].dur {
				mainIdx = i
			}
		}
		mainDur := groups[mainIdx].dur
		// Only strip short discontinuity bursts when the playlist is not a
		// multi-chapter stream made of many small equal-sized discontinuity
		// blocks (e.g. rym3u8's 70+ regular 30s blocks).
		isMultiChapter := len(groups) >= 8 && origTotalDur > 0 && mainDur < origTotalDur*0.3
		if mainDur > 0 && !isMultiChapter {
			var kept []m3u8Segment
			var grpCarry []string
			for i, g := range groups {
				isAdBurst := i != mainIdx &&
					g.dur > 0 && g.dur <= 120 &&
					g.dur*3 <= mainDur &&
					len(g.segs) <= 12
				if isAdBurst {
					discontDropped += len(g.segs)
					for _, seg := range g.segs {
						grpCarry = append(grpCarry, keepStateTags(seg.tags)...)
					}
					continue
				}
				segs := g.segs
				if len(segs) > 0 && len(grpCarry) > 0 {
					first := segs[0]
					tags := make([]string, 0, len(grpCarry)+len(first.tags))
					tags = append(tags, grpCarry...)
					tags = append(tags, first.tags...)
					first.tags = tags
					segs = append([]m3u8Segment{first}, segs[1:]...)
					grpCarry = nil
				}
				kept = append(kept, segs...)
			}
			if len(kept) >= 2 {
				segments = kept
			} else {
				discontDropped = 0
			}
		}
	}

	totalDropped := cueDropped + hintDropped + discontDropped
	if totalDropped == 0 {
		return body, 0
	}

	keptDur := 0.0
	for _, s := range segments {
		keptDur += s.duration
	}
	// Safety invariant: never strip more than half the playlist duration.
	if origTotalDur > 0 && keptDur < origTotalDur*0.5 {
		return body, 0
	}

	var out strings.Builder
	out.Grow(len(body))
	for _, line := range head {
		if m3u8DiscontSeqRe.MatchString(strings.TrimSpace(line)) {
			continue
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}
	for _, s := range segments {
		for _, tag := range s.tags {
			if m3u8DiscontTagRe.MatchString(strings.TrimSpace(tag)) {
				continue
			}
			out.WriteString(tag)
			out.WriteByte('\n')
		}
		out.WriteString(s.uri)
		out.WriteByte('\n')
	}
	for _, tag := range pending {
		if m3u8DiscontTagRe.MatchString(strings.TrimSpace(tag)) {
			continue
		}
		out.WriteString(tag)
		out.WriteByte('\n')
	}
	for _, line := range tail {
		out.WriteString(line)
		out.WriteByte('\n')
	}
	return out.String(), totalDropped
}

func hasImplicitIVKey(lines []string) bool {
	for _, line := range lines {
		upper := strings.ToUpper(strings.TrimSpace(line))
		if !strings.HasPrefix(upper, "#EXT-X-KEY:") {
			continue
		}
		if strings.Contains(upper, "METHOD=NONE") {
			continue
		}
		if !strings.Contains(upper, "IV=") {
			return true
		}
	}
	return false
}

func isStickyMediaTag(trimmed string) bool {
	upper := strings.ToUpper(trimmed)
	return strings.HasPrefix(upper, "#EXT-X-KEY:") || strings.HasPrefix(upper, "#EXT-X-MAP:")
}

func keepStateTags(tags []string) []string {
	var out []string
	for _, tag := range tags {
		if isStickyMediaTag(strings.TrimSpace(tag)) {
			out = append(out, tag)
		}
	}
	return out
}

func isSegmentStartTag(trimmed string) bool {
	if strings.HasPrefix(trimmed, "#EXTINF:") ||
		strings.HasPrefix(trimmed, "#EXT-X-BYTERANGE:") ||
		strings.HasPrefix(trimmed, "#EXT-X-PROGRAM-DATE-TIME:") ||
		strings.HasPrefix(trimmed, "#EXT-X-DATERANGE:") {
		return true
	}
	return m3u8DiscontTagRe.MatchString(trimmed) && !strings.HasPrefix(strings.ToUpper(trimmed), "#EXT-X-DISCONTINUITY-SEQUENCE")
}

func parseExtInfDuration(tags []string) float64 {
	for _, tag := range tags {
		if m := m3u8ExtInfDurRe.FindStringSubmatch(strings.TrimSpace(tag)); m != nil {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				return v
			}
		}
	}
	return 0
}

func hasDiscontinuityTag(tags []string) bool {
	for _, tag := range tags {
		if m3u8DiscontTagRe.MatchString(strings.TrimSpace(tag)) {
			return true
		}
	}
	return false
}

func hasAdHintTag(tags []string) bool {
	for _, tag := range tags {
		if m3u8AdHintRe.MatchString(tag) {
			return true
		}
	}
	return false
}
