package bili

import (
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/assetcache"
)

func TestRankingBoards(t *testing.T) {
	want := map[string]int{
		"全站": 0, "动画": 1005, "游戏": 1008, "鬼畜": 1007, "音乐": 1003, "舞蹈": 1004,
		"影视": 1001, "娱乐": 1002, "知识": 1010, "科技数码": 1012, "美食": 1020,
		"汽车": 1013, "时尚美妆": 1014, "体育运动": 1018, "动物": 1024,
	}
	const path = "/x/web-interface/ranking/v2"
	c, req := pgcTestServer(t, map[string]string{path: `{"code":0,"data":{"list":[{"bvid":"BVgame","title":"Game","pubdate":1797000000},{}]}}`})
	c.wbiKey, c.wbiAt = "test", time.Now()
	for _, board := range RankCategories {
		id, ok := want[board.Name]
		if !ok || id != board.ID {
			t.Fatalf("unexpected board %v", board)
		}
		delete(want, board.Name)
		videos, err := c.Ranking(t.Context(), board.ID)
		if err != nil || len(videos) != 1 || videos[0].BVID != "BVgame" || videos[0].PubDate.Unix() != 1797000000 {
			t.Fatalf("%v: videos=%v err=%v", board, videos, err)
		}
		q := req(path)
		if q.Get("rid") != itoa(id) || q.Get("type") != "all" || q.Get("w_rid") == "" {
			t.Fatalf("%v: unexpected ranking query %v", board, q)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing boards %v", want)
	}
}

func TestLiveRankingFreshness(t *testing.T) {
	if os.Getenv("BILI_LIVE_TEST") != "1" {
		t.Skip("set BILI_LIVE_TEST=1 to check live ranking dates")
	}
	c := New(Config{ProfileDir: t.TempDir(), Direct: true})
	for _, board := range RankCategories {
		videos, err := c.Ranking(assetcache.Speculative(t.Context()), board.ID)
		if IsRateLimited(err) {
			t.Fatalf("%v: paused after challenge: %v", board, err)
		}
		if err != nil {
			t.Errorf("%v: %v", board, err)
			continue
		}
		var newest time.Time
		for _, v := range videos {
			if v.PubDate.After(newest) {
				newest = v.PubDate
			}
		}
		t.Logf("%v: %d videos, newest %s", board, len(videos), newest.Format(time.DateOnly))
		if newest.Before(time.Now().AddDate(0, 0, -7)) {
			t.Errorf("%v: no recent videos", board)
		}
	}
}

func TestRankingChallengeBackoff(t *testing.T) {
	if !IsRateLimited(&apiError{Code: -352}) || !IsRateLimited(&apiError{Code: -412}) || !IsRateLimited(&apiError{Voucher: true}) ||
		IsRateLimited(&apiError{Code: -404}) || IsRateLimited(nil) {
		t.Fatal("unexpected challenge classification")
	}
}

func TestRankingWarmChallengeStopsAfterOneRequest(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"blocked", 200, `{"code":-352}`},
		{"limited", 200, `{"code":-412}`},
		{"voucher", 200, `{"code":0,"data":{"v_voucher":"challenge"}}`},
		{"http412", 412, ""},
		{"http429", 429, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path != rankingPath {
					t.Errorf("unexpected call %s", r.URL.Path)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := New(Config{BaseURL: srv.URL, HTTPClient: srv.Client(), ProfileDir: t.TempDir()})
			c.buvid3 = "test"
			c.wbiKey, c.wbiAt = "test", time.Now()
			if _, err := c.Ranking(assetcache.Speculative(t.Context()), 0); !IsRateLimited(err) || calls.Load() != 1 {
				t.Fatalf("calls=%d err=%v", calls.Load(), err)
			}
		})
	}
}
