package textutil

import (
	"html"
	"regexp"
	"strings"
)

var (
	reNonEmptyTag = regexp.MustCompile(`<[^>]+>`)
	reAnyTag      = regexp.MustCompile(`<[^>]*>`)
	reHTMLBreak   = regexp.MustCompile(`(?i)<br\s*/?>|</p>`)
	reBlankRun    = regexp.MustCompile(`\n{3,}`)
)

var htmlBlockBreakReplacer = strings.NewReplacer(
	"<br>", "\n", "<br/>", "\n", "<br />", "\n",
	"<BR>", "\n", "<BR/>", "\n", "<BR />", "\n",
	"</p>", "\n", "</P>", "\n",
	"</div>", "\n", "</DIV>", "\n",
	"</li>", "\n", "</LI>", "\n",
)

// StripHTML removes HTML tags, unescapes HTML entities, and trims surrounding whitespace.
func StripHTML(s string) string {
	if s == "" {
		return ""
	}
	return strings.TrimSpace(html.UnescapeString(reNonEmptyTag.ReplaceAllString(s, "")))
}

// CleanHTMLText converts common block/line-break HTML tags to newlines, strips
// tags, unescapes entities, trims each line, and joins non-empty lines with "\n".
func CleanHTMLText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = htmlBlockBreakReplacer.Replace(s)
	s = reNonEmptyTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// CleanHTMLParagraphs converts <br>/<br/>/</p> breaks to newlines, strips tags,
// unescapes entities, converts NBSP to spaces, collapses 3+ newlines to "\n\n",
// and trims surrounding whitespace.
func CleanHTMLParagraphs(s string) string {
	s = reHTMLBreak.ReplaceAllString(s, "\n")
	s = reAnyTag.ReplaceAllString(s, "")
	s = strings.ReplaceAll(html.UnescapeString(s), "\u00a0", " ")
	return strings.TrimSpace(reBlankRun.ReplaceAllString(s, "\n\n"))
}
