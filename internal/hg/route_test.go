package hg

import (
	"context"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"douyin/engineering/cache/netprobe"
)

func TestHongguoRouteProbe(t *testing.T) {
	if os.Getenv("MYDOUYIN_ROUTE") != "1" {
		t.Skip("live guest route")
	}
	c, err := New(Config{ProfileDir: t.TempDir(), Direct: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	tr, img := c.sdkHTTP.Transport, c.imgClient.Transport
	defer func() { c.sdkHTTP.Transport, c.imgClient.Transport = tr, img }()
	c.sdkHTTP.Transport = netprobe.Transport{Base: tr, Mode: "hongguo", Logf: t.Logf}
	c.imgClient.Transport = netprobe.Transport{Base: img, Mode: "hongguo", Logf: t.Logf}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	rows, err := c.HomePreview(ctx)
	if err != nil || len(rows) != 3 {
		t.Fatalf("home %T", err)
	}
	page, err := c.Discover(ctx, "推荐", "")
	if err != nil || len(page.Items) == 0 {
		t.Fatalf("discover %T", err)
	}
	var ids []string
	for _, v := range rows {
		ids = append(ids, v.ID)
	}
	details, err := c.GetSeriesBatch(ctx, ids)
	if err != nil || len(details) != len(rows) {
		t.Fatalf("details %d %T", len(details), err)
	}
	for i, row := range rows {
		if details[i].ID != row.ID || details[i].Title != row.Title || details[i].EpisodeCount == 0 {
			t.Error("invalid public card", i)
		}
	}
	t.Logf("verified details=%d discover=%d", len(details), len(page.Items))
}

// Run under the real guest SDK. Never log the URL query, body or profile.
func TestShortFilterTimingProbe(t *testing.T) {
	if os.Getenv("MYDOUYIN_HG_TIMING") != "1" {
		t.Skip("live category timing")
	}
	c, err := New(Config{ProfileDir: t.TempDir(), Direct: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	tr := c.sdkHTTP.Transport
	defer func() { c.sdkHTTP.Transport = tr }()
	trace := netprobe.Transport{Base: tr, Mode: "category", Logf: t.Logf}
	var last time.Time
	c.sdkHTTP.Transport = homeTransport(func(req *http.Request) (*http.Response, error) {
		resp, err := trace.RoundTrip(req)
		if err == nil {
			resp.Body = &categoryTimer{ReadCloser: resp.Body, done: &last}
		}
		return resp, err
	})
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	for _, g := range []string{"comic_series", "short_play"} {
		seen := map[string]bool{}
		cursor := ""
		for n := 1; n <= 2; n++ {
			last = time.Time{}
			start := time.Now()
			p, err := c.ShortFilter(ctx, g, nil, cursor)
			end := time.Now()
			before := len(seen)
			for _, s := range p.Items {
				if s.Title != "" && s.ID != "" {
					seen[s.ID] = true
				}
			}
			if last.IsZero() {
				t.Fatalf("no response body %T", err)
			}
			t.Logf("LAND,%s,%d,%.2f,%.2f,%d,%d", g, n, end.Sub(start).Seconds()*1000, end.Sub(last).Seconds()*1000, len(p.Items), len(seen)-before)
			if err != nil || before == len(seen) || (n == 1 && (!p.HasMore || p.Cursor == "")) {
				t.Fatalf("response %T", err)
			}
			cursor = p.Cursor
		}
	}
}

type categoryTimer struct {
	io.ReadCloser
	done *time.Time
}

func (b *categoryTimer) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	*b.done = time.Now()
	return n, err
}
