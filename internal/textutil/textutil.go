// Package textutil provides zero-dependency string, URL, HTML, and defensive
// JSON coercion helpers shared across provider adapters.
package textutil

import (
	"math"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// FirstNonEmpty returns the first trimmed non-empty string in vals.
func FirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// TruncateRunes truncates s to at most maxRunes Unicode code points.
func TruncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if len(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

// NormalizeImageURL trims raw and upgrades protocol-relative ("//...") and
// "http://..." URLs to "https://...".
func NormalizeImageURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "//") {
		return "https:" + s
	}
	if strings.HasPrefix(s, "http://") {
		return "https://" + strings.TrimPrefix(s, "http://")
	}
	return s
}

// UpgradeHostHTTPS trims raw, prepends "https:" to protocol-relative URLs, and
// upgrades "http://" to "https://" when the URL hostname matches any host or
// domain suffix in hosts.
func UpgradeHostHTTPS(raw string, hosts ...string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "//") {
		return "https:" + s
	}
	if !strings.HasPrefix(strings.ToLower(s), "http://") {
		return s
	}
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	h := strings.ToLower(u.Hostname())
	for _, suffix := range hosts {
		suf := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(suffix), "."))
		if suf != "" && (h == suf || strings.HasSuffix(h, "."+suf)) {
			u.Scheme = "https"
			return u.String()
		}
	}
	return s
}

// IsLoopbackHost reports whether host names localhost, *.localhost, or any
// IPv4/IPv6 loopback address (including IPv4-mapped IPv6).
func IsLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimPrefix(strings.TrimSuffix(h, "]"), "[")
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	addr, err := netip.ParseAddr(h)
	return err == nil && addr.Unmap().IsLoopback()
}

// IsLoopbackURL reports whether raw parses as a URL pointing at a loopback host.
func IsLoopbackURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return IsLoopbackHost(u.Hostname())
}

// AsMap returns v as a JSON object map, or nil.
func AsMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// AsSlice returns v as a JSON array slice, or nil.
func AsSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

// AsString returns v as a string without trimming whitespace, also formatting
// JSON float64 integers. Use AsTrimmedString when only trimmed strings should match.
func AsString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			return strconv.FormatInt(int64(x), 10)
		}
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	}
	return ""
}

// AsTrimmedString returns strings.TrimSpace(v) when v is a string, or "".
func AsTrimmedString(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

// AsInt converts JSON float64, int, int64, or numeric string values to int.
func AsInt(v any) int {
	switch x := v.(type) {
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			return int(x)
		}
	case int:
		return x
	case int64:
		return int(x)
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		if err == nil {
			return n
		}
	}
	return 0
}

// AsBool returns v as (bool, true) when v has concrete type bool.
func AsBool(v any) (bool, bool) {
	b, ok := v.(bool)
	return b, ok
}

// AsBoolValue returns v as bool, or false for non-boolean values.
func AsBoolValue(v any) bool {
	b, _ := v.(bool)
	return b
}
