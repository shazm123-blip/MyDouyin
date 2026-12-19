package fq

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestConcurrentCoverRenewalBatchesAndPreservesProgress(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/service/2/device_register/":
			io.WriteString(w, `{"device_id_str":"7100000000000001","install_id_str":"7100000000000002"}`)
		case "/reading/bookapi/multi-detail/v":
			requests.Add(1)
			io.WriteString(w, `{"code":0,"data":[{"book_id":"7143038691944959011","thumb_url":"https://cdn.example/a"},{"book_id":"7276384138653862966","expand_thumb_url":"https://cdn.example/b"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig(t.TempDir())
	cfg.DisableOHG = true
	cfg.WebBaseURL, cfg.AppAPIOrigin, cfg.AppRegisterOrigin = srv.URL, srv.URL, srv.URL
	cfg.QPS, cfg.Burst = 100, 100
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	ids := []string{"7143038691944959011", "7276384138653862966"}
	ch := make(chan string, 2)
	for _, id := range ids {
		go func() { ch <- svc.BatchBookCover(context.Background(), id) }()
	}
	results := map[string]bool{}
	for range ids {
		results[<-ch] = true
	}
	if !results["https://cdn.example/a"] || !results["https://cdn.example/b"] || requests.Load() != 1 {
		t.Fatalf("bad batch %v, requests=%d", results, requests.Load())
	}
	newer := "https://cdn.example/new"
	if _, err := svc.SetProgress(ShelfItem{BookID: ids[0], CoverURL: newer, LastOrder: 9}); err != nil {
		t.Fatal(err)
	}
	svc.RememberBookCover(ids[0], "old", "https://cdn.example/a")
	got, _ := svc.GetShelfItem(BuiltinSourceID, ids[0])
	if got.CoverURL != newer || got.LastOrder != 9 {
		t.Fatal("late cover replaced newer metadata")
	}
}
