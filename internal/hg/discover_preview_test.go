package hg

import "testing"

func TestDiscoverPreviewOnlyPublishesRecommendationRows(t *testing.T) {
	var pages [][]Series
	ctx := WithDiscoverPreview(t.Context(), "推荐", func(series []Series) { pages = append(pages, series) })
	const endpoint = "https://example.invalid/reading/bookapi/bookmall/tab/v?test=1"
	raw := []byte(`{"code":0,"data":{"tab_item":[
 {"tab_type":2,"cell_data":[{"video_data":[{"title":"other","series_id":2}]}]},
 {"tab_type":16,"cell_data":[{"cell_data":[{"video_data":[
 {"series_id":7100000000000000001,"video_detail":{"series_title":"甲","series_cover":"cover","episode_cnt":9}},
 {"series_id":"7100000000000000001","title":"duplicate"},{"series_id":"7","title":"乙"},{"series_id":"9"}
 ]}]}]}]}}`)
	captureDiscoverPreview(ctx, "https://example.invalid/reading/bookapi/bookmall/cell/change/v", raw)
	captureDiscoverPreview(ctx, endpoint, []byte(`{"code":101116}`))
	captureDiscoverPreview(ctx, endpoint, raw)
	if len(pages) != 1 || len(pages[0]) != 2 || pages[0][0].ID != "7100000000000000001" || pages[0][0].Title != "甲" || pages[0][0].EpisodeCount != 9 || pages[0][1].Title != "乙" {
		t.Fatalf("wrong initial rows: %+v", pages)
	}
}

func TestDiscoverPreviewChannels(t *testing.T) {
	for channel, want := range map[string]string{"漫剧": "36", "真人剧": "39", "其他": ""} {
		got := ""
		ctx := WithDiscoverPreview(t.Context(), channel, func(items []Series) { got = items[0].ID })
		captureDiscoverPreview(ctx, "https://example.invalid/reading/bookapi/bookmall/tab/v", []byte(`{"code":0,"data":{"tab_item":[{"tab_type":39,"cell_data":[{"video_data":[{"series_id":39,"title":"real"}]}]},{"tab_type":36,"cell_data":[{"video_data":[{"series_id":36,"title":"comic"}]}]}]}}`))
		if got != want {
			t.Fatal(channel, got)
		}
	}
}

func TestDiscoverPreviewSkipsFailedDevice(t *testing.T) {
	ctx := WithDiscoverPreview(t.Context(), "推荐", func([]Series) { t.Error("rejected response was visible") })
	captureDiscoverPreview(ctx, "https://example.invalid"+mallTabPath, []byte(`{"code":0,"BaseResp":{"StatusCode":263175},"data":{"tab_item":[{"tab_type":16,"cell_data":[{"video_data":[{"series_id":1,"title":"unusable"}]}]}]}}`))
}
