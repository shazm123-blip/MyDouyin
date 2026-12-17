package fq

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLibraryAndSubchart(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/author/library/book_list/v0/":
			for k, v := range map[string]string{"gender": "0", "category_id": "747", "creation_status": "0", "word_count": "2", "sort": "1", "page_count": "6", "page_index": "2"} {
				if r.URL.Query().Get(k) != v {
					t.Errorf("%s: %s", k, r.URL.RawQuery)
				}
			}
			fmt.Fprint(w, `{"data":{"book_list":[{"book_id":"7200000000000000101","book_name":"分类书"}],"has_more":true}}`)
		case "/rank/0_1_747":
			fmt.Fprint(w, `<script>window.__INITIAL_STATE__={"rank":{"book_list":[{"bookId":"7200000000000000102","bookName":"榜单书"}]}};</script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig(t.TempDir())
	cfg.WebBaseURL = srv.URL
	cfg.HTTPClient = srv.Client()
	cfg.DisableOHG = true
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	b, e := svc.LibraryPage(ctx, 2, 0, 747, 0, 2, 1)
	if e != nil || len(b.Items) != 1 || b.Items[0].Title != "分类书" || !b.HasMore || b.NextOffset != 3 {
		t.Fatalf("library %v %v", b, e)
	}
	ranks, e := svc.WebChart(ctx, "0_1_747")
	if e != nil || len(ranks.Boards) != 1 || len(ranks.Boards[0].Items) != 1 || ranks.Boards[0].Items[0].Title != "榜单书" {
		t.Fatalf("chart %v %v", ranks, e)
	}
	if _, e = svc.WebChart(ctx, "2_2_747"); !errors.Is(e, ErrInvalidID) {
		t.Fatalf("invalid chart %v", e)
	}
	if _, e = svc.LibraryPage(ctx, 0, 0, 747, -1, 6, 0); !errors.Is(e, ErrInvalidID) {
		t.Fatalf("invalid filter %v", e)
	}
}
