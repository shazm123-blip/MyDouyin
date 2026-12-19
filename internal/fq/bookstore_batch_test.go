package fq

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestLibraryBatchRestoresObfuscatedRows(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/service/2/device_register/":
			w.Write([]byte(`{"device_id_str":"7100000000000001","install_id_str":"7100000000000002"}`))
		case "/api/library/book_list":
			w.Write([]byte(`{"data":{"has_more":true,"book_list":[{"book_id":"7143038691944959011","book_name":"\ue123","author":"甲"},{"book_id":"7276384138653862966","book_name":"书乙","author":"\ue123"}]}}`))
		case "/reading/bookapi/multi-detail/v":
			calls.Add(1)
			w.Write([]byte(`{"code":0,"data":[{"book_id":"7276384138653862966","book_name":"书乙","author":"乙","score":"8.4"},{"book_id":"7143038691944959011","book_name":"书甲","author":"甲","score":"9.1"}]}`))
		default:
			t.Errorf("unexpected %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig(t.TempDir())
	cfg.DisableOHG = true
	cfg.QPS, cfg.Burst = 100, 100
	cfg.WebBaseURL, cfg.AppAPIOrigin, cfg.AppRegisterOrigin = srv.URL, srv.URL, srv.URL
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	for i := 0; i < 2; i++ {
		p, err := svc.LibraryPage(t.Context(), i, -1, 1, -1, -1, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Items) != 2 || p.Items[0].Title != "书甲" || p.Items[0].Score != "9.1" || p.Items[1].Author != "乙" || p.NextOffset != i+1 || !p.HasMore || calls.Load() != int32(i+1) {
			t.Fatalf("page=%+v batch calls=%d", p, calls.Load())
		}
	}
}

func TestChartUndefined(t *testing.T) {
	data, err := extractInitialState(`<script>window.__INITIAL_STATE__={"a":undefined,"title":"\"undefined\"","items":[undefined,2]};</script>`)
	var v struct {
		Title string
		Items []any
	}
	if err != nil || json.Unmarshal(data, &v) != nil || v.Title != `"undefined"` || len(v.Items) != 2 || v.Items[0] != nil {
		t.Fatalf("%s %v", data, err)
	}
	if _, err := extractInitialState(`window.__INITIAL_STATE__={"a":undefinedOther}`); err == nil {
		t.Fatal("invalid expression accepted")
	}
}

func TestLibraryEmptyBodyIsNotEndOfList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer srv.Close()
	cfg := DefaultConfig(t.TempDir())
	cfg.WebBaseURL, cfg.HTTPClient, cfg.DisableOHG = srv.URL, srv.Client(), true
	s, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if page, err := s.LibraryPage(t.Context(), 1, -1, 1014, -1, -1, 0); page != nil || err == nil || err.Error() != "番茄暂未返回分类书目，请稍后重试" {
		t.Fatalf("page=%v error=%v", page, err)
	}
}
