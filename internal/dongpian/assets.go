package dongpian

import (
	_ "embed"
	"net/url"
	"regexp"
	"strings"
)

//go:embed icon.png
var IconPNG []byte

//go:embed icon.svg
var IconSVG []byte

// Static metadata ported faithfully from internal/plugin/builtin/dongpian/manifest.json.
var (
	Capabilities = []string{
		"home",
		"catalog",
		"short_drama",
		"calendar",
		"detail",
		"search",
		"suggest",
		"danmaku",
		"ai_search",
		"cookie_auth",
	}

	Channels = []ChannelSpec{
		{ID: "home", Title: "推荐", Kind: "shelves"},
		{ID: "short", Title: "短剧", Kind: "short_feed"},
		{ID: "movie", Title: "电影", Kind: "grid"},
		{ID: "series", Title: "剧集", Kind: "grid"},
		{ID: "anime", Title: "动漫", Kind: "grid"},
		{ID: "variety", Title: "综艺", Kind: "grid"},
		{ID: "calendar", Title: "追剧表", Kind: "shelves"},
	}

	Routes = []RouteSpec{
		{ID: "auto", Name: "智能优选", ProviderID: ""},
		{ID: "official-v", Name: "1080P-官方V", ProviderID: "official-v"},
		{ID: "bytevod-lv3", Name: "1080P-官方S", ProviderID: "bytevod-lv3"},
		{ID: "bytevod-lv5", Name: "专享4K-Y", ProviderID: "bytevod-lv5"},
		{ID: "bytevod-cloudflare", Name: "海外-官方C", ProviderID: "bytevod-cloudflare"},
		{ID: "direct", Name: "备用直连", ProviderID: "direct"},
	}

	CatalogFilters = []FilterGroup{
		{
			Key:   "kind",
			Label: "分类",
			Options: []FilterOption{
				{Value: "", Label: "全部"},
				{Value: "movie", Label: "电影"},
				{Value: "series", Label: "剧集"},
				{Value: "anime", Label: "动漫"},
				{Value: "variety", Label: "综艺"},
				{Value: "short_drama", Label: "短剧"},
			},
		},
		{
			Key:   "area",
			Label: "地区",
			Options: []FilterOption{
				{Value: "", Label: "全部地区"},
				{Value: "中国大陆", Label: "中国大陆"},
				{Value: "中国香港", Label: "中国香港"},
				{Value: "中国台湾", Label: "中国台湾"},
				{Value: "美国", Label: "美国"},
				{Value: "韩国", Label: "韩国"},
				{Value: "日本", Label: "日本"},
				{Value: "英国", Label: "英国"},
				{Value: "泰国", Label: "泰国"},
			},
		},
		{
			Key:   "year",
			Label: "年份",
			Options: []FilterOption{
				{Value: "", Label: "全部年份"},
				{Value: "2026", Label: "2026"},
				{Value: "2025", Label: "2025"},
				{Value: "2024", Label: "2024"},
				{Value: "2023", Label: "2023"},
				{Value: "2022", Label: "2022"},
				{Value: "2021", Label: "2021"},
				{Value: "2020", Label: "2020"},
			},
		},
		{
			Key:   "sort",
			Label: "排序",
			Options: []FilterOption{
				{Value: "trending", Label: "热播"},
				{Value: "heat_desc", Label: "最热"},
				{Value: "updated_desc", Label: "最新更新"},
				{Value: "year_desc", Label: "年份"},
			},
		},
	}

	ShortSortOptions = []FilterOption{
		{Value: "latest", Label: "最新短剧"},
		{Value: "trending", Label: "热播短剧"},
	}

	CalendarKinds = []FilterOption{
		{Value: "", Label: "全部"},
		{Value: "series", Label: "剧集"},
		{Value: "anime", Label: "动漫"},
		{Value: "variety", Label: "综艺"},
		{Value: "movie", Label: "电影"},
	}

	AIExamplePrompts = []string{
		"找一部高智商悬疑反转电影",
		"主角穿越或重生逆袭的爽感短剧",
		"适合周末放松的治愈系高分动漫",
		"节奏紧凑的韩国犯罪刑侦剧",
	}
)

var (
	reOpenURL       = regexp.MustCompile(`https?://[^\s<>"']+`)
	reOpenVariantID = regexp.MustCompile(`\b(av_[A-Za-z0-9_-]{8,})\b`)
)

// MatchesHost reports whether rawHost belongs to dongpian.ai.
func MatchesHost(rawHost string) bool {
	host := strings.ToLower(strings.TrimSpace(rawHost))
	host = strings.TrimPrefix(host, "www.")
	host = strings.TrimPrefix(host, "m.")
	return host == "dongpian.ai" || strings.HasSuffix(host, ".dongpian.ai")
}

// MatchOpen matches pasted text (a dongpian.ai share link or bare av_* variant ID).
// When ok is true and itemID != "", the caller can open that variant directly;
// when ok is true and searchQuery != "", the link belongs to dongpian.ai without
// a direct variant ID so the caller can search within Dongpian.
func MatchOpen(text string) (itemID, rawURL, searchQuery string, ok bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", "", "", false
	}
	foundURL := reOpenURL.FindString(trimmed)
	if foundURL == "" {
		if sub := reOpenVariantID.FindStringSubmatch(trimmed); len(sub) > 1 {
			return sub[1], "", "", true
		}
		return "", "", "", false
	}
	u, err := url.Parse(foundURL)
	if err != nil || !MatchesHost(u.Hostname()) {
		return "", "", "", false
	}
	for _, seg := range strings.Split(u.Path, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if sub := reOpenVariantID.FindStringSubmatch(seg); len(sub) > 1 {
			return sub[1], foundURL, "", true
		}
	}
	q := u.Query()
	for _, key := range []string{"id", "variant_id", "variantId"} {
		if v := strings.TrimSpace(q.Get(key)); v != "" && reOpenVariantID.MatchString(v) {
			return v, foundURL, "", true
		}
	}
	for _, key := range []string{"q", "query", "prompt"} {
		if v := strings.TrimSpace(q.Get(key)); v != "" {
			return "", foundURL, v, true
		}
	}
	if around := strings.TrimSpace(strings.Replace(trimmed, foundURL, "", 1)); around != "" {
		return "", foundURL, around, true
	}
	return "", foundURL, "", false
}
