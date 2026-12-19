package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"douyin/internal/hg"
)

type previewService struct {
	hg.Service
	calls int
}

func (s *previewService) Discover(context.Context, string, string) (hg.Page[hg.Series], error) {
	s.calls++
	item := hg.Series{ID: "s1", Title: "剧", CoverURL: "https://p.byteimg.com/image.jpg?x-signature=secret"}
	return hg.Page[hg.Series]{Items: []hg.Series{item}, Cursor: "private-cursor", HasMore: true}, nil
}

func TestRecommendationPreview(t *testing.T) {
	e := &env{cacheDir: t.TempDir(), token: "private-token", apiBase: "http://127.0.0.1:1234"}
	svc := &previewService{}
	acct := &fakeHGSyncAccount{}
	h := &hongguoMode{svc: svc, e: e, acct: acct}
	read := func(q FeedQuery) FeedPage {
		t.Helper()
		page, err := e.recommendationFeed(t.Context(), ModeHongguo, h, q, "read")
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	q := FeedQuery{Channel: hgChDiscover}
	if len(read(q).Items) != 0 || svc.calls != 0 {
		t.Fatal("preview miss contacted upstream")
	}
	live, err := e.recommendationFeed(t.Context(), ModeHongguo, h, FeedQuery{Channel: hgChRecommend}, "save")
	if err != nil || !live.HasMore || !strings.Contains(live.Items[0].Cover, "private-token") {
		t.Fatalf("invalid live response: %+v %v", live, err)
	}
	got := read(q)
	if len(got.Items) != 1 || got.Items[0].ID != "s1" || !strings.HasPrefix(got.Items[0].Cover, "cached-cover:") || got.HasMore || got.NextCursor != "" {
		t.Fatalf("preview = %+v", got)
	}
	path := filepath.Join(e.cacheDir, "recommendations", "hongguo.json")
	b, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(b), "private-") || strings.Contains(string(b), "secret") {
		t.Fatalf("unsafe snapshot or missing file: %v", err)
	}
	for _, other := range []FeedQuery{{Channel: hgChTrack}, {Channel: hgChDiscover, Cursor: "next"}, {Channel: hgChDiscover, Filter: map[string][]string{"genre": {"x"}}}} {
		if len(read(other).Items) != 0 {
			t.Fatal("unrelated request got preview")
		}
	}
	acct.signedIn.Store(true)
	if len(read(q).Items) != 0 {
		t.Fatal("guest preview visible to signed-in account")
	}
	acct.signedIn.Store(false)
	var expired feedPreview
	if err := json.Unmarshal(b, &expired); err != nil {
		t.Fatal(err)
	}
	expired.Saved = time.Now().Add(-25 * time.Hour)
	b, _ = json.Marshal(expired)
	for _, data := range [][]byte{b, []byte("broken")} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if len(read(q).Items) != 0 || svc.calls != 1 {
			t.Fatal("invalid preview displayed or fetched")
		}
	}
}

func TestFilteredPreviewIsolation(t *testing.T) {
	e := &env{cacheDir: t.TempDir(), filteredPreviews: newAdaptCache[FeedPage](2)}
	svc := &previewService{}
	h := &hongguoMode{svc: svc, e: e, acct: &fakeHGSyncAccount{}}
	load := func(action, key string) FeedPage {
		t.Helper()
		p, err := e.recommendationFeed(t.Context(), ModeHongguo, h, FeedQuery{Channel: hgChDiscover, Filter: map[string][]string{"board": {key}}}, action)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	load("save", "1")
	if p := load("read", "1"); len(p.Items) != 1 || p.HasMore || p.NextCursor != "" {
		t.Fatal("filtered preview lost or has a cursor")
	}
	if len(load("read", "2").Items) > 0 || svc.calls != 1 {
		t.Fatal("wrong filter or unexpected fetch")
	}
	if entries, err := os.ReadDir(e.cacheDir); err != nil || len(entries) != 0 {
		t.Fatal("filter persisted")
	}
	e.filteredPreviews.clear()
	if len(load("read", "1").Items) > 0 {
		t.Fatal("still cached")
	}
}
