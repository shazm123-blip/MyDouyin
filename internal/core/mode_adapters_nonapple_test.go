//go:build !applecore

package core

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"douyin/internal/rr"
)

type fakeRR struct {
	rr.Service
	cdn     string
	retried bool
}

func (f *fakeRR) LoggedIn() bool                                   { return false }
func (f *fakeRR) CurrentAccount() rr.Account                       { return rr.Account{} }
func (f *fakeRR) MediaHeaders() map[string]string                  { return nil }
func (f *fakeRR) MediaClient() *http.Client                        { return nil }
func (f *fakeRR) Categories(context.Context) ([]rr.Channel, error) { return nil, errors.New("offline") }
func (f *fakeRR) HomePage(context.Context, string, int) (rr.HomePage, error) {
	return rr.HomePage{Page: 1, Sections: []rr.Section{{ID: "hot", Name: "热播", Items: []rr.Drama{{ID: "d1", Title: "人人剧", DramaType: "TV"}}}}}, nil
}
func (f *fakeRR) DramaPage(_ context.Context, id, _ string, _ bool) (rr.DramaDetail, error) {
	return rr.DramaDetail{
		Drama:    rr.Drama{ID: id, Title: "人人剧", DramaType: "TV", Actors: "甲/乙"},
		Episodes: []rr.Episode{{SID: "101", EpisodeNo: 1}, {SID: "102", EpisodeNo: 2}},
	}, nil
}
func (f *fakeRR) DramaRecommend(context.Context, string) ([]rr.Drama, error) { return nil, nil }

func (f *fakeRR) ResolvePlay(_ context.Context, _, sid, _ string, retryAli bool) (rr.Playback, error) {
	u := f.cdn + "/dead/" + sid + ".mp4"
	if retryAli {
		f.retried = true
		u = f.cdn + "/ok/rr-" + sid + ".mp4"
	}
	return rr.Playback{EpisodeSID: sid, Quality: "HD", URL: u, Duration: 2400 * time.Second, OpeningLength: 90 * time.Second,
		Qualities: []rr.QualityOption{{Code: "HD", Label: "高清", CanPlay: true}}}, nil
}
func (f *fakeRR) Danmaku(context.Context, string, bool) ([]rr.Danmaku, error) {
	return []rr.Danmaku{{At: 5 * time.Second, Text: " 好看 ", Color: 0x00FF00}, {At: 900 * time.Second, Text: "后面"}}, nil
}
func (f *fakeRR) Search(context.Context, string, string, int) (rr.Page[rr.Drama], error) {
	return rr.Page[rr.Drama]{Items: []rr.Drama{{ID: "d1", Title: "人人剧"}}}, nil
}

func TestRenrenFeedDetailPlayDanmakuSearch(t *testing.T) {
	cdn := fakeCDN(t)
	fake := &fakeRR{cdn: cdn.URL}
	swap(t, &newRRService, func(rr.Config) rr.Service { return fake })
	c := startCore(t, Config{})

	var feed FeedPage
	call(t, c, "GET", "/api/v1/modes/renren/feed?channel=home", nil, &feed)
	if len(feed.Shelves) != 1 || feed.Shelves[0].Items[0].ID != "d1" || feed.Shelves[0].Aspect != Aspect2x3 {
		t.Fatalf("feed = %+v", feed)
	}
	var d Detail
	call(t, c, "GET", "/api/v1/modes/renren/detail?id=d1", nil, &d)
	if len(d.Routes[0].Episodes) != 2 || d.Routes[0].Episodes[1].ID != "102" || len(d.Actors) != 2 {
		t.Fatalf("detail = %+v", d)
	}

	// The preferred definition is Douyin's and TikTok's: 人人's own quality code still decides.
	var st Settings
	call(t, c, "PUT", "/api/v1/settings", map[string]any{"preferredQuality": "720P"}, &st)
	s, body := playAndFetch(t, c, PlayRequest{Source: ModeRenren, ID: "d1", EpisodeIndex: 1})
	if body != "FAKE-VIDEO:/ok/rr-102.mp4" || !fake.retried {
		t.Fatalf("stream body = %q (retried %v)", body, fake.retried)
	}
	if s.SkipIntroSec != 90 || s.CurrentEpisodeIndex != 1 || s.StreamType != "progressive" || len(s.Qualities) != 1 || s.Qualities[0].ID != "HD" || !s.Qualities[0].Active {
		t.Fatalf("session = %+v", s)
	}

	var dm danmakuPage
	call(t, c, "GET", s.Danmaku.Endpoint+"&seg=0", nil, &dm)
	if len(dm.Items) != 1 || dm.Items[0].Text != "好看" || dm.Items[0].Color != "#00FF00" {
		t.Fatalf("danmaku = %+v", dm.Items)
	}
	var sr searchPage
	call(t, c, "GET", "/api/v1/search?mode=renren&q=x", nil, &sr)
	if len(sr.Sections[0].Items) != 1 || sr.Sections[0].Error != "" {
		t.Fatalf("search = %+v", sr.Sections)
	}
}

// --- MyHongguo ---
