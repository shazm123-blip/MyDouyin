//go:build !applecore && !tvcore

package core

import (
	"testing"

	"douyin/internal/dy"
	"douyin/internal/tiktok"
)

func TestDouyinPostComment(t *testing.T) {
	api := &fakeDYAPI{}
	m := newTestDYMode(t, api, true)
	got, err := m.PostComment(t.Context(), CommentPostRequest{ID: "v1", Text: "好看", ReplyID: "c1", ReplyToReplyID: "r2"})
	if err != nil {
		t.Fatal(err)
	}
	want := dy.PublishCommentReq{VideoID: "v1", Text: "好看", ReplyID: "c1", ReplyToReplyID: "r2"}
	if got.ID != "c-new" || got.Text != "好看" || len(api.published) != 1 || api.published[0].VideoID != want.VideoID ||
		api.published[0].ReplyID != want.ReplyID || api.published[0].ReplyToReplyID != want.ReplyToReplyID {
		t.Fatalf("got %+v, published %+v", got, api.published)
	}
	if _, err := newTestDYMode(t, api, false).PostComment(t.Context(), CommentPostRequest{ID: "v1", Text: "x"}); asError(err).Action != ActionLogin {
		t.Fatalf("signed out: %v", err)
	}
}

type fakeTTAPI struct {
	follows   [][2]string // uid, secUID
	published []dy.PublishCommentReq
}

func (f *fakeTTAPI) Profile(sec string) (dy.User, error) {
	return dy.User{ID: sec, UID: "77", Name: "达人", Handle: "star", Signature: "跳舞", Followers: 5000, Liked: 9000, Works: 2, FollowStatus: 0}, nil
}
func (f *fakeTTAPI) Posts(string) dy.Pager[dy.Video] {
	return slicePager([][]dy.Video{makeDYVideos("t", 1, 2), makeDYVideos("t", 3, 1)}, nil)
}
func (f *fakeTTAPI) SetFollowed(uid, sec string, on bool) (int, error) {
	f.follows = append(f.follows, [2]string{uid, sec})
	return 1, nil
}
func (f *fakeTTAPI) PublishComment(req dy.PublishCommentReq) (dy.Comment, error) {
	f.published = append(f.published, req)
	return dy.Comment{ID: "tc1", Author: "me", Text: req.Text}, nil
}

func newTestTTMode(t *testing.T, api ttAPI) *ttMode {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	c, err := tiktok.New()
	if err != nil {
		t.Fatal(err)
	}
	cs, err := tiktok.ParseImportedCookies("sessionid=s1; tt_csrf_token=x")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SaveCookies(cs); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	return &ttMode{
		e: &env{apiBase: "http://127.0.0.1:43210", token: "tok", settings: openSettings(dir + "/settings.json")}, c: c, testAPI: api,
		pages: newCursorPages[dy.Video](), notes: newCursorPages[dy.Comment](), videos: newVideoCache(),
	}
}

func TestTikTokAuthorFeedFollowAndPost(t *testing.T) {
	api := &fakeTTAPI{}
	m := newTestTTMode(t, api)
	p1, err := m.Feed(t.Context(), FeedQuery{Channel: "author:sec1"})
	if err != nil {
		t.Fatal(err)
	}
	h := p1.Hero
	if h == nil || h.ID != "author:sec1" || h.Title != "达人" || h.Source != ModeTikTok || h.Aspect != Aspect1x1 ||
		h.Extra["signature"] != "跳舞" || h.Extra["followers"] != 5000 || h.Extra["likes"] != int64(9000) || h.Extra["worksCount"] != int64(2) || h.Extra["followed"] != false {
		t.Fatalf("hero = %+v", h)
	}
	if len(p1.Items) != 2 || !p1.HasMore {
		t.Fatalf("page 1 = %+v", p1)
	}
	p2, err := m.Feed(t.Context(), FeedQuery{Channel: "author:sec1", Cursor: p1.NextCursor})
	if err != nil || p2.Hero != nil || len(p2.Items) != 1 {
		t.Fatalf("page 2 = %+v, %v", p2, err)
	}

	if _, err := m.Interact(t.Context(), Interaction{Source: ModeTikTok, AuthorID: "sec1", Action: "follow", On: true}); err != nil {
		t.Fatal(err)
	}
	if len(api.follows) != 1 || api.follows[0] != [2]string{"77", "sec1"} {
		t.Fatalf("follow sent %+v, want the profile's uid", api.follows)
	}

	got, err := m.PostComment(t.Context(), CommentPostRequest{ID: "v9", Text: "nice", ReplyID: "c1"})
	if err != nil || got.ID != "tc1" || len(api.published) != 1 || api.published[0].VideoID != "v9" || api.published[0].ReplyID != "c1" {
		t.Fatalf("post = %+v %v, published %+v", got, err, api.published)
	}
}

func TestDouyinAuthorHeroStats(t *testing.T) {
	api := &fakeDYAPI{
		profiles:  map[string]dy.User{"sec-u1": {ID: "sec-u1", UID: "2001", Name: "猫奴", Followers: 5000, Liked: 800, Works: 12}},
		postPages: map[string][][]dy.Video{"sec-u1": {makeDYVideos("u", 1, 2)}},
	}
	m := newTestDYMode(t, api, true)
	p, err := m.Feed(t.Context(), FeedQuery{Channel: "author:sec-u1"})
	if err != nil {
		t.Fatal(err)
	}
	x := p.Hero.Extra
	if x["likes"] != int64(800) || x["liked"] != int64(800) || x["worksCount"] != int64(12) || x["works"] != int64(12) {
		t.Fatalf("hero extra = %+v", x)
	}
}
