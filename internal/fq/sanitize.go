// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	stdhtml "html"
	"strings"
	"unicode"
)

var skipSubtreeTags = map[string]bool{
	"script":   true,
	"style":    true,
	"noscript": true,
	"iframe":   true,
	"object":   true,
	"embed":    true,
	"svg":      true,
	"form":     true,
	"input":    true,
	"button":   true,
	"textarea": true,
	"select":   true,
	"template": true,
	"head":     true,
	"meta":     true,
	"link":     true,
	"canvas":   true,
	"audio":    true,
	"video":    true,
}

// rawTextTags have raw-text bodies where inner `<...>` sequences (e.g. HTML
// snippets inside JS strings or CSS rules) are not markup until the matching
// closing tag.
var rawTextTags = map[string]bool{
	"script": true,
	"style":  true,
}

var voidHTMLTags = map[string]bool{
	"area":   true,
	"base":   true,
	"br":     true,
	"col":    true,
	"embed":  true,
	"hr":     true,
	"img":    true,
	"input":  true,
	"link":   true,
	"meta":   true,
	"param":  true,
	"source": true,
	"track":  true,
	"wbr":    true,
}

var blockBreakTags = map[string]bool{
	"p":          true,
	"div":        true,
	"br":         true,
	"li":         true,
	"ul":         true,
	"ol":         true,
	"h1":         true,
	"h2":         true,
	"h3":         true,
	"h4":         true,
	"h5":         true,
	"h6":         true,
	"blockquote": true,
	"section":    true,
	"article":    true,
	"header":     true,
	"footer":     true,
	"hr":         true,
	"tr":         true,
	"pre":        true,
}

var adTokenSet = map[string]bool{
	"ad":            true,
	"ads":           true,
	"advert":        true,
	"advertisement": true,
	"adbox":         true,
	"adslot":        true,
	"adwrap":        true,
	"adwrapper":     true,
	"adbanner":      true,
	"sponsor":       true,
	"sponsored":     true,
	"promo":         true,
}

type htmlTokKind uint8

const (
	htmlTokEOF htmlTokKind = iota
	htmlTokText
	htmlTokStartTag
	htmlTokSelfClosingTag
	htmlTokEndTag
)

type htmlToken struct {
	kind htmlTokKind
	name string // lowercased tag name
	text string // unescaped text for htmlTokText
	isAd bool   // true when start tag has ad-identifying attributes
}

type htmlScanner struct {
	s      string
	pos    int
	rawTag string // non-empty when inside <script> or <style> raw text
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isTagNameChar(b byte) bool {
	return isASCIIAlpha(b) || (b >= '0' && b <= '9') || b == '-' || b == ':' || b == '_'
}

func isHTMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

func (sc *htmlScanner) next(checkAds bool) htmlToken {
	for sc.pos < len(sc.s) {
		if sc.rawTag != "" {
			// Skip raw text until matching </rawTag...>.
			tag := sc.rawTag
			sc.rawTag = ""
			if end := findRawCloseTag(sc.s, sc.pos, tag); end >= 0 {
				sc.pos = end
				return htmlToken{kind: htmlTokEndTag, name: tag}
			}
			sc.pos = len(sc.s)
			return htmlToken{kind: htmlTokEOF}
		}

		if sc.s[sc.pos] != '<' {
			start := sc.pos
			idx := strings.IndexByte(sc.s[start:], '<')
			if idx < 0 {
				sc.pos = len(sc.s)
			} else {
				sc.pos = start + idx
			}
			return htmlToken{kind: htmlTokText, text: stdhtml.UnescapeString(sc.s[start:sc.pos])}
		}

		rem := sc.s[sc.pos:]
		if len(rem) < 2 {
			sc.pos = len(sc.s)
			return htmlToken{kind: htmlTokText, text: rem}
		}

		// HTML comment <!-- ... -->
		if strings.HasPrefix(rem, "<!--") {
			if end := strings.Index(rem[4:], "-->"); end >= 0 {
				sc.pos += 4 + end + 3
			} else {
				sc.pos = len(sc.s)
			}
			continue
		}
		// CDATA <![CDATA[ ... ]]>
		if len(rem) >= 9 && strings.EqualFold(rem[:9], "<![CDATA[") {
			if end := strings.Index(rem[9:], "]]>"); end >= 0 {
				text := rem[9 : 9+end]
				sc.pos += 9 + end + 3
				return htmlToken{kind: htmlTokText, text: text}
			}
			sc.pos = len(sc.s)
			continue
		}
		// Doctype or processing instruction <!...> / <?...>
		if rem[1] == '!' || rem[1] == '?' {
			if end := strings.IndexByte(rem[2:], '>'); end >= 0 {
				sc.pos += 2 + end + 1
			} else {
				sc.pos = len(sc.s)
			}
			continue
		}

		// End tag </name...>
		if rem[1] == '/' {
			if len(rem) >= 3 && isASCIIAlpha(rem[2]) {
				i := 2
				for i < len(rem) && isTagNameChar(rem[i]) {
					i++
				}
				name := strings.ToLower(rem[2:i])
				end := skipToTagClose(rem, i)
				sc.pos += end
				return htmlToken{kind: htmlTokEndTag, name: name}
			}
			// Bogus comment/closing sequence; skip to '>' like HTML5.
			if end := strings.IndexByte(rem[2:], '>'); end >= 0 {
				sc.pos += 2 + end + 1
			} else {
				sc.pos = len(sc.s)
			}
			continue
		}

		// Start tag <name ...>
		if isASCIIAlpha(rem[1]) {
			i := 1
			for i < len(rem) && isTagNameChar(rem[i]) {
				i++
			}
			name := strings.ToLower(rem[1:i])
			end, selfClosing, isAd := scanTagAttrs(rem, i, checkAds)
			sc.pos += end
			if selfClosing {
				return htmlToken{kind: htmlTokSelfClosingTag, name: name, isAd: isAd}
			}
			if rawTextTags[name] {
				sc.rawTag = name
			}
			return htmlToken{kind: htmlTokStartTag, name: name, isAd: isAd}
		}

		// Stray '<' (e.g. "a < b"); emit literally.
		sc.pos++
		return htmlToken{kind: htmlTokText, text: "<"}
	}
	return htmlToken{kind: htmlTokEOF}
}

func findRawCloseTag(s string, from int, tag string) int {
	i := from
	n := len(tag)
	for i < len(s) {
		rel := strings.Index(s[i:], "</")
		if rel < 0 {
			return -1
		}
		p := i + rel + 2
		if p+n <= len(s) && strings.EqualFold(s[p:p+n], tag) {
			after := p + n
			if after == len(s) || isHTMLSpace(s[after]) || s[after] == '>' || s[after] == '/' {
				return p + skipToTagClose(s[p:], n)
			}
		}
		i = p
	}
	return -1
}

func skipToTagClose(rem string, i int) int {
	var quote byte
	for i < len(rem) {
		ch := rem[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			i++
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
		case '>':
			return i + 1
		}
		i++
	}
	return len(rem)
}

func scanTagAttrs(rem string, i int, checkAds bool) (end int, selfClosing bool, isAd bool) {
	n := len(rem)
	for i < n {
		for i < n && isHTMLSpace(rem[i]) {
			i++
		}
		if i >= n {
			return n, false, isAd
		}
		if rem[i] == '>' {
			return i + 1, false, isAd
		}
		if rem[i] == '/' {
			j := i + 1
			for j < n && isHTMLSpace(rem[j]) {
				j++
			}
			if j < n && rem[j] == '>' {
				return j + 1, true, isAd
			}
			i++
			continue
		}

		// Parse attribute name.
		kStart := i
		for i < n && !isHTMLSpace(rem[i]) && rem[i] != '=' && rem[i] != '>' && rem[i] != '/' {
			i++
		}
		key := strings.ToLower(rem[kStart:i])

		for i < n && isHTMLSpace(rem[i]) {
			i++
		}
		var val string
		if i < n && rem[i] == '=' {
			i++
			for i < n && isHTMLSpace(rem[i]) {
				i++
			}
			if i < n && (rem[i] == '"' || rem[i] == '\'') {
				q := rem[i]
				i++
				vStart := i
				for i < n && rem[i] != q {
					i++
				}
				val = rem[vStart:i]
				if i < n && rem[i] == q {
					i++
				}
			} else {
				vStart := i
				for i < n && !isHTMLSpace(rem[i]) && rem[i] != '>' {
					i++
				}
				val = rem[vStart:i]
			}
		}

		if checkAds && !isAd && key != "" {
			switch key {
			case "data-ad", "data-ad-id", "data-ad-slot", "data-advert":
				isAd = true
			case "class", "id":
				if hasAdToken(strings.ToLower(stdhtml.UnescapeString(val))) {
					isAd = true
				}
			}
		}
	}
	return n, false, isAd
}

func popSkipStack(stack []string, name string) []string {
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i] == name {
			return stack[:i]
		}
	}
	return stack
}

// SanitizeChapterHTML strips scripts, styles, dangerous embeds, anchor hrefs,
// and clearly marked ad blocks, returning trimmed non-empty plain-text paragraphs.
func SanitizeChapterHTML(raw string) []string {
	if raw == "" {
		return nil
	}
	if !strings.ContainsRune(raw, '<') {
		return splitPlainParagraphs(stdhtml.UnescapeString(raw))
	}

	sc := htmlScanner{s: raw}
	var (
		out       []string
		cur       strings.Builder
		skipStack []string
		inPara    int
	)
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		if s := cleanParagraph(cur.String()); s != "" {
			out = append(out, s)
		}
		cur.Reset()
	}

	for {
		tok := sc.next(len(skipStack) == 0)
		switch tok.kind {
		case htmlTokEOF:
			flush()
			return out

		case htmlTokStartTag:
			name := tok.name
			isVoid := voidHTMLTags[name]

			if len(skipStack) > 0 {
				if !isVoid {
					skipStack = append(skipStack, name)
				}
				continue
			}

			if skipSubtreeTags[name] || tok.isAd {
				if !isVoid {
					skipStack = append(skipStack, name)
				}
				if blockBreakTags[name] {
					flush()
				}
				continue
			}

			if blockBreakTags[name] {
				flush()
				if name == "p" {
					inPara++
				}
			}

		case htmlTokSelfClosingTag:
			if len(skipStack) == 0 && blockBreakTags[tok.name] {
				flush()
			}

		case htmlTokEndTag:
			name := tok.name
			if len(skipStack) > 0 {
				if !voidHTMLTags[name] {
					skipStack = popSkipStack(skipStack, name)
				}
				continue
			}
			if blockBreakTags[name] {
				flush()
				if name == "p" && inPara > 0 {
					inPara--
				}
			}

		case htmlTokText:
			if len(skipStack) > 0 {
				continue
			}
			if inPara == 0 && strings.ContainsRune(tok.text, '\n') {
				lines := strings.Split(tok.text, "\n")
				for i, line := range lines {
					cur.WriteString(line)
					if i < len(lines)-1 {
						flush()
					}
				}
				continue
			}
			cur.WriteString(tok.text)
		}
	}
}

// StripHTMLText removes all HTML tags (including script/style contents),
// decodes HTML entities, and collapses whitespace into a single trimmed line.
func StripHTMLText(raw string) string {
	if raw == "" {
		return ""
	}
	if !strings.ContainsRune(raw, '<') {
		return cleanInlineText(stdhtml.UnescapeString(raw))
	}
	sc := htmlScanner{s: raw}
	var (
		b         strings.Builder
		skipStack []string
	)
	for {
		tok := sc.next(false)
		switch tok.kind {
		case htmlTokEOF:
			return cleanInlineText(b.String())
		case htmlTokStartTag:
			name := tok.name
			if len(skipStack) > 0 {
				if !voidHTMLTags[name] {
					skipStack = append(skipStack, name)
				}
				continue
			}
			if skipSubtreeTags[name] {
				if !voidHTMLTags[name] {
					skipStack = append(skipStack, name)
				}
				continue
			}
			if blockBreakTags[name] && b.Len() > 0 {
				b.WriteByte(' ')
			}
		case htmlTokSelfClosingTag:
			if len(skipStack) == 0 && blockBreakTags[tok.name] && b.Len() > 0 {
				b.WriteByte(' ')
			}
		case htmlTokEndTag:
			name := tok.name
			if len(skipStack) > 0 {
				if !voidHTMLTags[name] {
					skipStack = popSkipStack(skipStack, name)
				}
				continue
			}
			if blockBreakTags[name] && b.Len() > 0 {
				b.WriteByte(' ')
			}
		case htmlTokText:
			if len(skipStack) == 0 {
				b.WriteString(tok.text)
			}
		}
	}
}

func hasAdToken(attr string) bool {
	if attr == "" {
		return false
	}
	if strings.Contains(attr, "download-app") || strings.Contains(attr, "app-guide") || strings.Contains(attr, "fanqie-ad") || strings.Contains(attr, "reader-ad") || strings.Contains(attr, "byte-ad") {
		return true
	}
	fields := strings.FieldsFunc(attr, func(r rune) bool {
		return unicode.IsSpace(r) || r == '-' || r == '_' || r == ':'
	})
	for _, f := range fields {
		if adTokenSet[f] {
			return true
		}
	}
	return false
}

func splitPlainParagraphs(s string) []string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if p := cleanParagraph(line); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func cleanParagraph(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if !strings.ContainsAny(s, "\r\n\t\u00a0\u200b\ufeff") && !strings.Contains(s, "  ") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	pendingSpace := false
	for _, r := range s {
		switch r {
		case '\r', '\n', '\t', '\u00a0':
			if b.Len() > 0 {
				pendingSpace = true
			}
		case '\u200b', '\ufeff':
			continue
		default:
			if r == ' ' {
				if b.Len() > 0 {
					pendingSpace = true
				}
				continue
			}
			if pendingSpace {
				b.WriteByte(' ')
				pendingSpace = false
			}
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func cleanInlineText(s string) string {
	return cleanParagraph(s)
}
