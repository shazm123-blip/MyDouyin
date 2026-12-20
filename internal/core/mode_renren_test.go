//go:build !applecore

package core

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"douyin/internal/rr"
	"douyin/internal/yt"
)

type fakeRRService struct {
	rr.Service
}

func (fakeRRService) DramaPage(_ context.Context, dramaID, _ string, _ bool) (rr.DramaDetail, error) {
	return rr.DramaDetail{
		Drama: rr.Drama{
			ID: dramaID, Title: "人生切割术 第二季", Director: "本·斯蒂勒",
			Area: "美国", Year: "2026", Score: "9.2", EpisodeTotal: 10,
			Tags: []string{"科幻", "悬疑"}, Actors: "亚当·斯科特 / 布丽特·洛薇尔",
		},
		Intro:           "卢蒙工业记忆分离实验的续篇。",
		DiscussionCount: 4312,
		LikeCount:       18400,
		Episodes:        []rr.Episode{{ID: "e1", SID: "1001", EpisodeNo: 1, Title: "第1集"}},
		Seasons: []rr.Season{
			{DramaID: "100", Label: "第一季", Title: "人生切割术 第一季"},
			{DramaID: dramaID, Label: "第二季", Title: "人生切割术 第二季"},
		},
	}, nil
}

func (fakeRRService) DramaRecommend(context.Context, string) ([]rr.Drama, error) {
	return []rr.Drama{{ID: "200", Title: "流人", Score: "9.1", Area: "英国", Year: "2025"}}, nil
}

func (fakeRRService) Comments(_ context.Context, _ string, _, _ int, _ string) (rr.CommentPage, error) {
	return rr.CommentPage{
		Total:   4312,
		HasMore: true,
		Items: []rr.Comment{{
			ID: "rc-1", Author: "美剧迷", Avatar: "https://img.example.com/a.jpg",
			Content: "第二季开篇节奏拉满。", CreatedAt: time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC),
			Likes: 120, ReplyCount: 3,
			Replies: []rr.Comment{{
				ID: "rr-inline-1", Author: "追剧党", Avatar: "https://img.example.com/b.jpg",
				Content: "太上头了", CreatedAt: time.Date(2026, 12, 13, 19, 0, 0, 0, time.UTC), Likes: 14,
			}},
		}},
	}, nil
}

func (fakeRRService) CommentReplies(_ context.Context, commentID string, _, _ int) (rr.CommentPage, error) {
	return rr.CommentPage{
		Total: 3,
		Items: []rr.Comment{{
			ID: "rr-more-1", Author: "影评人", Avatar: "https://img.example.com/c.jpg",
			Content: "回复 " + commentID, Likes: 22,
		}},
	}, nil
}

func TestRenrenDetailSeasonsAndCommentsReplies(t *testing.T) {
	swap(t, &newRRService, func(rr.Config) rr.Service { return fakeRRService{} })
	c := startCore(t, Config{})

	var d Detail
	if code := call(t, c, "GET", "/api/v1/modes/renren/detail?id=101", nil, &d); code != http.StatusOK {
		t.Fatalf("renren detail HTTP %d", code)
	}
	seasons, ok := d.Card.Extra["seasons"].([]any)
	if !ok || len(seasons) != 2 {
		t.Fatalf("renren detail seasons = %#v, want 2 seasons", d.Card.Extra["seasons"])
	}
	if cnt, _ := d.Card.Extra["commentCount"].(float64); int(cnt) != 4312 {
		t.Fatalf("renren detail commentCount = %#v, want 4312", d.Card.Extra["commentCount"])
	}

	var cp CommentPage
	if code := call(t, c, "GET", "/api/v1/modes/renren/comments?id=101", nil, &cp); code != http.StatusOK {
		t.Fatalf("renren comments HTTP %d", code)
	}
	if cp.Total != 4312 || len(cp.Items) != 1 || len(cp.Items[0].Replies) != 1 {
		t.Fatalf("renren comments = %+v", cp)
	}
	if !strings.Contains(cp.Items[0].Avatar, "/api/v1/image?") {
		t.Fatalf("renren comment avatar not proxied: %q", cp.Items[0].Avatar)
	}

	var rp CommentPage
	if code := call(t, c, "GET", "/api/v1/modes/renren/comments?id=101&replyId=rc-1", nil, &rp); code != http.StatusOK {
		t.Fatalf("renren replies HTTP %d", code)
	}
	if rp.Total != 3 || len(rp.Items) != 1 || rp.Items[0].Text != "回复 rc-1" {
		t.Fatalf("renren replies = %+v", rp)
	}
}

func TestYouTubeDetailMetaAndCommentReplies(t *testing.T) {
	swap(t, &newYTService, func(yt.Config) yt.Service { return &fakeYT{} })
	c := startCore(t, Config{})

	var d Detail
	if code := call(t, c, "GET", "/api/v1/modes/youtube/detail?id=dQw4w9WgXcQ", nil, &d); code != http.StatusOK {
		t.Fatalf("youtube detail HTTP %d", code)
	}
	if d.Card.Extra["authorFans"] != "42万位订阅者" || d.Card.Extra["viewCount"] != "94万次观看" {
		t.Fatalf("youtube detail extra = %+v", d.Card.Extra)
	}
	if likes, _ := d.Card.Extra["likeCount"].(float64); int64(likes) != 6800 {
		t.Fatalf("youtube likeCount = %#v, want 6800", d.Card.Extra["likeCount"])
	}

	var cp CommentPage
	if code := call(t, c, "GET", "/api/v1/modes/youtube/comments?id=dQw4w9WgXcQ", nil, &cp); code != http.StatusOK {
		t.Fatalf("youtube comments HTTP %d", code)
	}
	if cp.Total != 2410 || len(cp.Items) != 1 || !cp.Items[0].Pinned || cp.Items[0].LikeCount != 1200 {
		t.Fatalf("youtube comments = %+v", cp)
	}

	var rp CommentPage
	if code := call(t, c, "GET", "/api/v1/modes/youtube/comments?id=dQw4w9WgXcQ&replyId=yt-c1", nil, &rp); code != http.StatusOK {
		t.Fatalf("youtube replies HTTP %d", code)
	}
	if len(rp.Items) != 1 || rp.Items[0].Author != "Bob" || rp.Items[0].Text != "Agreed!" {
		t.Fatalf("youtube replies = %+v", rp)
	}
}

type rrFlowFixture struct {
	fakeRRService
	positions []int
}

func (f *rrFlowFixture) HomePage(_ context.Context, channel string, _ int) (rr.HomePage, error) {
	p := rr.HomePage{Flow: &rr.InfoFlow{ComponentID: "6972", Playlet: true}}
	if channel == "CHANNEL_MOVIE" {
		p.Sections = []rr.Section{{ID: "1", Items: []rr.Drama{{ID: "42", Title: "电影"}}}}
	}
	return p, nil
}

func (f *rrFlowFixture) RecommendFlow(_ context.Context, flow rr.InfoFlow, pos int) (rr.FlowPage, error) {
	f.positions = append(f.positions, pos)
	if flow.ComponentID != "6972" || !flow.Playlet {
		return rr.FlowPage{}, context.Canceled
	}
	return rr.FlowPage{Items: []rr.Drama{{ID: "61481", Title: "短剧"}}, Next: pos + 20, HasMore: pos == 0}, nil
}

func TestRenrenFlowOnlyChannel(t *testing.T) {
	svc := &rrFlowFixture{}
	r := &renrenMode{e: &env{}, svc: svc}
	ctx := t.Context()
	p, err := r.home(ctx, "CHANNEL_MOVIE", "")
	if err != nil || len(p.Shelves) != 1 || len(svc.positions) != 0 || p.NextCursor != "f:0:6972:1" {
		t.Fatalf("shelves: %+v %v", p, err)
	}
	p, err = r.home(ctx, "CHANNEL_PLAYLET", "")
	if err != nil || len(p.Items) != 1 || p.NextCursor != "f:20:6972:1" || !p.HasMore {
		t.Fatalf("first page: %+v %v", p, err)
	}
	next, err := r.home(ctx, "CHANNEL_PLAYLET", p.NextCursor)
	if err != nil || next.HasMore || len(next.Items) != 1 || len(svc.positions) != 2 || svc.positions[0] != 0 || svc.positions[1] != 20 {
		t.Fatalf("continuation: %+v %v %v", next, err, svc.positions)
	}
}

// The read cache checks the adapter's active account before reusing a page.
func (fakeRRService) LoggedIn() bool { return false }
