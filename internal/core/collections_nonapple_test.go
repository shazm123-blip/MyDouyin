//go:build !applecore && !tvcore

package core

import (
	"fmt"
	"net/url"
	"slices"
	"testing"

	"douyin/internal/dy"
)

type mixAPI struct {
	fakeDYAPI
	cdn string
}

func (a *mixAPI) CollectedMixes() dy.Pager[dy.CollectedMix] {
	page := 0
	return func() ([]dy.CollectedMix, error) {
		page++
		if page > 2 {
			return nil, nil
		}
		return []dy.CollectedMix{{Mix: dy.Mix{ID: fmt.Sprint(page), Name: "短剧", Updated: 3}, Author: "演员", Cover: "https://example.org/poster"}}, nil
	}
}

func (a *mixAPI) MixVideos(id string) dy.Pager[dy.Video] {
	var vs []dy.Video
	for i := 1; i <= 3; i++ {
		vs = append(vs, dy.Video{ID: id + fmt.Sprint(i), Desc: fmt.Sprintf("片段%d", i), Mix: dy.Mix{ID: id, Name: "短剧", Episode: i, Updated: 3}, PlayURL: fmt.Sprintf("%s/ok/%d.mp4", a.cdn, i)})
	}
	return slicePager([][]dy.Video{{vs[2], vs[1]}, {vs[1], vs[0]}}, nil)
}

func TestDouyinMineCollectionPlayback(t *testing.T) {
	c := startCore(t, Config{})
	m := newTestDYMode(t, &mixAPI{cdn: fakeCDN(t).URL}, true)
	c.modes[ModeDouyin].a = m
	const path = "/api/v1/modes/douyin/feed?channel=mine&filter=tab%3Dmix"
	var p FeedPage
	call(t, c, "GET", path, nil, &p)
	if len(p.Filters) != 1 || !slices.ContainsFunc(p.Filters[0].Options, func(o FilterOption) bool { return o.Value == "mix" && o.Label == "合集" }) {
		t.Fatalf("mix filter: %+v", p.Filters)
	}
	if len(p.Items) != 1 || p.Items[0].ID != "mix:1" || p.Items[0].Badge != "合集 · 更新至3集" || p.Items[0].Author != "演员" || p.Items[0].Cover == "" || !p.HasMore {
		t.Fatalf("mix page: %+v", p)
	}
	var second FeedPage
	call(t, c, "GET", path+"&cursor="+url.QueryEscape(p.NextCursor), nil, &second)
	if len(second.Items) != 1 || second.Items[0].ID != "mix:2" {
		t.Fatalf("second: %+v", second)
	}
	checkCollectionPlayback(t, c, second.Items[0], []string{"21", "22", "23"})
	var d Detail
	call(t, c, "GET", "/api/v1/modes/douyin/detail?id=23", nil, &d)
	if d.Card.ID != "mix:2" || len(d.Routes) != 1 || len(d.Routes[0].Episodes) != 3 {
		t.Fatalf("single video detail: %+v", d)
	}
	s, _ := playAndFetch(t, c, PlayRequest{Source: ModeDouyin, ID: "23"})
	if len(s.Routes) != 1 || s.Routes[0].ID != "mix:2" {
		t.Fatalf("single video: %+v", s.Routes)
	}
	s, body := playAndFetch(t, c, PlayRequest{Source: ModeDouyin, ID: "23", RouteID: s.Routes[0].ID})
	if s.CurrentEpisodeIndex != 2 || len(s.Episodes) != 3 || body != "FAKE-VIDEO:/ok/3.mp4" {
		t.Fatalf("play from current: %+v %q", s.Episodes, body)
	}
}
