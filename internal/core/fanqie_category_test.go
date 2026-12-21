//go:build !tvcore

package core

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"douyin/internal/fq"
	"github.com/beilunyang/openhongguo/sdk"
)

type categoryTransport struct {
	pages []url.Values
	fail  bool
}

func (tr *categoryTransport) Do(_ context.Context, req *sdk.Request) (*sdk.Response, error) {
	u, err := url.Parse(req.URL)
	if err != nil {
		return nil, err
	}
	reply := func(s string) (*sdk.Response, error) { return &sdk.Response{StatusCode: 200, Body: []byte(s)}, nil }
	switch u.Path {
	case "/service/2/device_register/":
		return reply(`{"new_user":1,"device_id_str":"7100000000000001","install_id_str":"7100000000000002"}`)
	case "/reading/bookapi/new_category/landing/v1/":
		tr.pages = append(tr.pages, u.Query())
		if tr.fail {
			return reply(`{"code":10001,"message":"failed"}`)
		}
		if len(tr.pages) == 2 {
			return reply(`{"code":101116,"message":"SERVICE_ERROR"}`)
		}
		return reply(`{"code":0,"message":"SUCCESS","data":{"offset":17,"has_more":true,"category":{"id":1014,"name":"都市高武"},"book_info":[{"book_id":"7276384138653862966","book_name":"分类书","author":"作者","category":"都市高武","word_number":"400000","score":"9.8"},{"book_id":"7276384138653862967","book_name":"长篇","word_number":"500000","score":"9.7"}]}}`)
	}
	return nil, fmt.Errorf("unexpected path %s", u.Path)
}

func TestFanqieCategorySourceAndPreview(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/author/book/category_list/v0/":
			fmt.Fprint(w, `{"code":0,"data":[{"category_id":1014,"label":"主分类","name":"都市高武"}]}`)
		case "/api/library/book_list":
			fmt.Fprint(w, `{"data":{"book_list":[{"book_id":"7200000000000000101","book_name":"网页书","score":"9.1"}],"has_more":true}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer web.Close()
	tr := &categoryTransport{}
	cfg := fq.DefaultConfig(t.TempDir())
	cfg.OHGTransport = tr
	cfg.DisableAppChannel = true
	cfg.WebBaseURL = web.URL
	svc, err := fq.NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	e := &env{cacheDir: t.TempDir()}
	f := &fanqieMode{e: e, svc: svc}
	ctx := t.Context()
	q := FeedQuery{Channel: "category", Filter: url.Values{"gender": {"-1"}}}
	save := func() FeedPage {
		t.Helper()
		p, err := e.recommendationFeed(ctx, ModeFanqie, f, q, "save")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	read := func() FeedPage {
		t.Helper()
		// A new environment has no in-memory previews.
		fresh := &env{cacheDir: e.cacheDir}
		p, err := fresh.recommendationFeed(ctx, ModeFanqie, f, q, "read")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	save()
	if p := read(); len(p.Filters) != 1 || len(p.Filters[0].Options) != 2 {
		t.Fatalf("directory %+v", p)
	}
	q.Filter.Set("category", "1014")
	live := save()
	if len(live.Items) != 2 || live.NextCursor != "app:17" || len(tr.pages) != 1 || tr.pages[0].Get("sort_by") != "24" || tr.pages[0].Has("query_gender") {
		t.Fatalf("wrong first page %+v, calls %d", live, len(tr.pages))
	}
	if p := read(); len(p.Items) != 2 || p.HasMore || p.NextCursor != "" || len(tr.pages) != 1 {
		t.Fatalf("bad preview %+v", p)
	}
	q.Cursor = live.NextCursor
	if p := save(); p.HasMore || len(tr.pages) != 3 || tr.pages[2].Get("offset") != "17" {
		t.Fatalf("repeated offset %+v", p)
	}
	tr.fail = true
	if _, err := f.Feed(ctx, q); err == nil {
		t.Fatal("app pagination switched to web")
	}
	q.Cursor = ""
	q.Filter.Set("sort", "1")
	if p := read(); len(p.Items) != 0 {
		t.Fatal("filter leaked across previews")
	}
	if p := save(); p.NextCursor != "1" || p.Items[0].Title != "网页书" {
		t.Fatalf("web fallback %+v", p)
	}
	tr.fail = false
	q.Cursor = "1"
	if p := save(); p.NextCursor != "2" || p.Items[0].Title != "网页书" {
		t.Fatalf("web cursor switched source %+v", p)
	}
	q.Cursor = ""

	q.Filter.Set("gender", "1")
	q.Filter.Set("status", "0")
	p := save()
	last := tr.pages[len(tr.pages)-1]
	if len(p.Items) != 2 || p.Items[0].Title != "分类书" || last.Get("query_gender") != "1" || last.Get("sort_by") != "76" || last.Get("book_status") != "0" {
		t.Fatalf("invalid filters %+v", p)
	}
	q.Filter.Set("words", "1")
	if p := save(); p.Items[0].Title != "网页书" {
		t.Fatal("exact word filter should use the web library")
	}
}

func TestFanqieDirectoryWarmupUsesDefaultOnly(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeFanqie}
	a.load = func(n int, q FeedQuery) (FeedPage, error) {
		return FeedPage{Filters: []FilterGroup{{Key: "category", Options: []FilterOption{{Value: fmt.Sprint(n)}}}}}, nil
	}
	q := FeedQuery{Channel: "category", Filter: url.Values{"gender": {"-1"}}}
	catalogPage(t, e, a, q, "prefer")
	mac := FeedQuery{Channel: "category"}
	if p := catalogPage(t, e, a, mac, "prefer"); a.feeds.Load() != 1 || len(p.Filters) != 1 {
		t.Fatal("default directory reloaded")
	}
	if p := catalogPage(t, e, a, mac, "read"); len(p.Filters) != 1 {
		t.Fatal("default snapshot not shared")
	}
	for _, filter := range []url.Values{{"gender": {"0"}}, {"gender": {"1"}}, {"category": {"1014"}}, {"gender": {"-1"}, "sort": {"0"}}} {
		if feedIdentity(a.mode, FeedQuery{Channel: "category", Filter: filter}, "a") == feedIdentity(a.mode, mac, "a") {
			t.Fatal("unrelated filter reused default")
		}
	}
}
