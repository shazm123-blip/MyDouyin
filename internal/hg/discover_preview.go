package hg

import (
	"context"
	"encoding/json"
	"strings"
)

type discoverPreviewKey struct{}
type discoverPreview struct {
	tab  int
	show func([]Series)
	skip func() bool
}

// WithDiscoverPreview observes the initial recommendation cards while the
// SDK is fetching its continuation. Only Discover owns the final page/cursor.
func WithDiscoverPreview(ctx context.Context, channel string, show func([]Series)) context.Context {
	tab := map[string]int{"推荐": 16, "真人剧": 39, "漫剧": 36}[channel]
	if tab == 0 {
		return ctx
	}
	return context.WithValue(ctx, discoverPreviewKey{}, discoverPreview{tab: tab, show: show})
}

// SkipDiscoverPreviewWhen avoids a second parse of the large tab response
// on the critical path to cell/change after another source populated the UI.
func SkipDiscoverPreviewWhen(ctx context.Context, skip func() bool) context.Context {
	p, _ := ctx.Value(discoverPreviewKey{}).(discoverPreview)
	p.skip = skip
	return context.WithValue(ctx, discoverPreviewKey{}, p)
}

func captureDiscoverPreview(ctx context.Context, endpoint string, raw []byte) {
	p, _ := ctx.Value(discoverPreviewKey{}).(discoverPreview)
	show := p.show
	if show == nil || ctx.Err() != nil {
		return
	}
	path, _, _ := strings.Cut(endpoint, "?")
	if !strings.HasSuffix(path, "/reading/bookapi/bookmall/tab/v") || (p.skip != nil && p.skip()) {
		return
	}
	// Parse only the initial video rows, keeping large numeric IDs as text.
	type cell struct {
		Children []cell `json:"cell_data"`
		Videos   []struct {
			ID     json.Number `json:"series_id"`
			Title  string      `json:"title"`
			Detail struct {
				Title    string `json:"series_title"`
				Cover    string `json:"series_cover"`
				Episodes int    `json:"episode_cnt"`
			} `json:"video_detail"`
		} `json:"video_data"`
	}
	var page struct {
		Code     json.Number `json:"code"`
		BaseResp struct {
			Status json.Number `json:"StatusCode"`
		} `json:"BaseResp"`
		Data struct {
			Tabs []struct {
				Type  int             `json:"tab_type"`
				Cells json.RawMessage `json:"cell_data"`
			} `json:"tab_item"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &page) != nil || page.Code != "0" || (page.BaseResp.Status != "" && page.BaseResp.Status != "0") {
		return
	}
	var items []Series
	seen := make(map[string]bool)
	var collect func([]cell)
	collect = func(cells []cell) {
		for _, c := range cells {
			for _, v := range c.Videos {
				id, title := v.ID.String(), firstNonEmptyString(v.Detail.Title, v.Title)
				if id == "" || id == "0" || title == "" || seen[id] {
					continue
				}
				seen[id] = true
				items = append(items, Series{ID: id, Title: title, CoverURL: v.Detail.Cover, EpisodeCount: v.Detail.Episodes})
			}
			collect(c.Children)
		}
	}
	for _, tab := range page.Data.Tabs {
		if tab.Type != p.tab {
			continue
		}
		var cells []cell
		if json.Unmarshal(tab.Cells, &cells) == nil {
			collect(cells)
		}
	}
	if len(items) > 0 && ctx.Err() == nil {
		show(items[:min(len(items), 16)])
	}
}
