package core

import "testing"

func TestSafeCatalogJSONZeroAllocScan(t *testing.T) {
	safe := []byte(`{"items":[{"id":"1","title":"Normal Title","score":"9.4"}]}`)
	if !safeCatalogJSON(safe) {
		t.Fatal("expected clean catalog JSON to pass safeCatalogJSON")
	}
	for _, bad := range [][]byte{
		[]byte(`{"title":"http://example.com"}`),
		[]byte(`{"title":"LOCALHOST:8080"}`),
		[]byte(`{"title":"X-Signature=abc"}`),
		[]byte(`{"title":"Bearer secret"}`),
		[]byte(`{"title":"a=1&Token=xyz"}`),
		[]byte(`{"title":"Cookie=sid"}`),
	} {
		if safeCatalogJSON(bad) {
			t.Fatalf("expected %q to be rejected by safeCatalogJSON", string(bad))
		}
	}
}

func TestEnvAPIBaseAtomicRoundTrip(t *testing.T) {
	var e env
	if got := e.getAPIBase(); got != "" {
		t.Fatalf("empty getAPIBase = %q, want empty", got)
	}
	e.setAPIBase("http://127.0.0.1:41234")
	if got := e.getAPIBase(); got != "http://127.0.0.1:41234" {
		t.Fatalf("getAPIBase = %q, want http://127.0.0.1:41234", got)
	}
}

func TestPublicCardsIsolatesSingleUnsafeCardWithoutDroppingWholePage(t *testing.T) {
	items := []MediaCard{
		{Source: ModeBili, ID: "BV1good000001", Title: "正常视频 1"},
		{Source: ModeBili, ID: "BV1url0000002", Title: "如何配置 http://localhost:8080 代理"},
		{Source: ModeBili, ID: "BV1good000003", Title: "正常视频 2"},
	}
	out := publicCards(ModeBili, items, 10)
	if len(out) != 2 || out[0].ID != "BV1good000001" || out[1].ID != "BV1good000003" {
		t.Fatalf("publicCards = %+v, want only the two safe cards retained", out)
	}
}
