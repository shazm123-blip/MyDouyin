package core

import (
	"context"
	"net/url"
	"testing"

	"douyin/internal/bili"
	"douyin/internal/hg"
)

// Keep these tests independent of adapters excluded from the TV build.
func TestCoverCacheIdentity(t *testing.T) {
	for m, host := range map[Mode]string{ModeBili: "i0.hdslb.com", ModeYouTube: "i.ytimg.com", ModeFanqie: "p3-novel-sign.byteimg.com", ModeHongguo: "p3-sign.byteimg.com", ModeXimalaya: "imagev2.xmcdn.com"} {
		e := &env{apiBase: "http://127.0.0.1:9991", token: "secret"}
		key := func(id, raw string) string {
			u, err := url.Parse(e.coverURL(m, id, raw))
			if err != nil {
				t.Fatal(err)
			}
			return u.Query().Get("ck")
		}
		raw := "https://" + host + "/abc.jpg?size=small"
		k := key("123", raw)
		e.token = "another"
		e.apiBase = "http://127.0.0.1:9992"
		if len(k) != 64 || key("123", raw) != k || key("123", raw+"&variant=2") == k || key("124", raw) == k || key("123", "https://private.test/a") != "" {
			t.Errorf("%s unsafe or unstable identity", m)
		}
		if m == ModeFanqie || m == ModeHongguo {
			if key("123", raw+"&x-signature=x&x-expires=9") != key("123", raw+"&x-signature=y&x-expires=10") {
				t.Fatalf("signature rotated for %s", m)
			}
		}
	}
}

type coverBili struct{ tvBiliService }

func (*coverBili) VideoDetail(_ context.Context, id string) (bili.VideoDetail, error) {
	return bili.VideoDetail{Video: bili.Video{BVID: id, Cover: "//i0.hdslb.com/b.jpg"}}, nil
}

type coverHG struct{ hg.Service }

func (*coverHG) GetSeries(_ context.Context, id string) (hg.Series, error) {
	return hg.Series{ID: id, CoverURL: "https://p3-sign.byteimg.com/h.jpg"}, nil
}

func TestCoverMetadataFallbacks(t *testing.T) {
	for _, tc := range []struct {
		adapter  coverRefresher
		id, want string
	}{
		{&biliMode{svc: &coverBili{}}, "BV1xx411c7mD", "https://i0.hdslb.com/b.jpg"},
		{&hongguoMode{svc: &coverHG{}}, "1234", "https://p3-sign.byteimg.com/h.jpg"},
		{&ytMode{}, "0SXVsOH_HLw", "https://i.ytimg.com/vi/0SXVsOH_HLw/hqdefault.jpg"},
	} {
		if got := tc.adapter.freshCover(t.Context(), tc.id, "old"); got != tc.want {
			t.Errorf("%T: %s", tc.adapter, got)
		}
		if got := tc.adapter.freshCover(t.Context(), "../bad", "old"); got != "" {
			t.Errorf("%T invalid id", tc.adapter)
		}
	}
}
