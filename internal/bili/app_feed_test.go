package bili

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSetAuthorBlockedAndUnblocked(t *testing.T) {
	t.Parallel()
	var acts []string
	var fids []string
	var csrfs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3","b_4":"B4"}}`))
		case "/x/relation/modify":
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			acts = append(acts, r.Form.Get("act"))
			fids = append(fids, r.Form.Get("fid"))
			csrfs = append(csrfs, r.Form.Get("csrf"))
			_, _ = w.Write([]byte(`{"code":0,"message":"0"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Config{BaseURL: srv.URL, HTTPClient: srv.Client()})
	if err := c.SetAuthorBlocked(context.Background(), 12345, true); err == nil {
		t.Fatalf("expected error when signed out")
	}

	c.SetSession(Session{SESSDATA: "SESS", BiliJCT: "CSRF_TOK", DedeUserID: "1"})
	if err := c.SetAuthorBlocked(context.Background(), 12345, true); err != nil {
		t.Fatalf("block failed: %v", err)
	}
	if err := c.SetAuthorBlocked(context.Background(), 12345, false); err != nil {
		t.Fatalf("unblock failed: %v", err)
	}
	if len(acts) != 2 || acts[0] != "5" || acts[1] != "6" || fids[0] != "12345" || csrfs[0] != "CSRF_TOK" {
		t.Fatalf("unexpected relation/modify calls: acts=%v fids=%v csrfs=%v", acts, fids, csrfs)
	}
}
