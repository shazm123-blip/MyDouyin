package fq

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"douyin/engineering/cache/netprobe"
)

func TestFanqieDefaultDirect(t *testing.T) {
	cfg := DefaultConfig("")
	if cfg.ProxyFunc == nil {
		t.Fatal("built-in requests would inherit environment proxy")
	}
	for _, origin := range []string{defaultWebBaseURL, "https://" + appAPIHost, "https://" + appRegisterHost, defaultSearchBaseURL} {
		req, _ := http.NewRequest("GET", origin, nil)
		if p, err := cfg.ProxyFunc(req); err != nil || p != nil {
			t.Fatal("expected direct route", origin)
		}
	}
}

func TestFanqieRouteProbe(t *testing.T) {
	if os.Getenv("MYDOUYIN_ROUTE") != "1" {
		t.Skip("live guest route")
	}
	cfg := DefaultConfig(t.TempDir())
	hc := NewHTTPClient(cfg.ProxyFunc, 12*time.Second)
	base := hc.Transport.(*http.Transport)
	defer base.CloseIdleConnections()
	hc.Transport = netprobe.Transport{Base: base, Mode: "fanqie", Logf: t.Logf}
	cfg.OHGTransport = &ohgHTTPTransport{client: hc}
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	web := svc.httpClient.Transport.(*http.Transport)
	defer web.CloseIdleConnections()
	svc.httpClient.Transport = netprobe.Transport{Base: web, Mode: "fanqie", Logf: t.Logf}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	rows, err := svc.RecommendationPreview(ctx)
	if err != nil || len(rows) == 0 {
		t.Errorf("public preview %T", err)
	}
	page, err := svc.Discover(ctx, "")
	if err != nil || page == nil || len(page.Items) == 0 || page.SourceName != SourceOHG {
		t.Fatalf("app recommendation %T", err)
	}
	t.Logf("public=%d discover=%d", len(rows), len(page.Items))
}
