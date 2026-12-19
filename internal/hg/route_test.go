package hg

import (
	"context"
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
