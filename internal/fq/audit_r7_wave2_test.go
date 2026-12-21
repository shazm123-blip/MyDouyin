package fq

import (
	"net/http"
	"testing"
	"time"
)

func TestServiceTrimClearsTransientCachesAndPreservesPositiveScores(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	svc, err := NewService(Config{
		Dir:               t.TempDir(),
		DisableOHG:        true,
		DisableAppChannel: true,
		Now:               func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	// Populate transient caches (dirMem, audioToneCache, negative score cache)
	// and durable positive score cache.
	svc.dirMem.put("book-1", &Directory{BookID: "book-1", FetchedAt: now})
	svc.audioToneCache.Set("book-1", &AudioToneInfo{})
	svc.scoreCache.PutBatch(map[string]string{
		"pos-book": "9.4",
		"neg-book": "",
	})

	if _, ok := svc.dirMem.get("book-1", now, time.Hour); !ok {
		t.Fatal("expected dirMem entry before Trim")
	}
	if _, ok := svc.audioToneCache.Get("book-1"); !ok {
		t.Fatal("expected audioToneCache entry before Trim")
	}
	if score, hit := svc.scoreCache.Get("neg-book"); !hit || score != "" {
		t.Fatalf("expected negative score cache hit before Trim, got (%q, %v)", score, hit)
	}

	svc.Trim()

	if _, ok := svc.dirMem.get("book-1", now, time.Hour); ok {
		t.Fatal("dirMem was not cleared by Trim")
	}
	if _, ok := svc.audioToneCache.Get("book-1"); ok {
		t.Fatal("audioToneCache was not cleared by Trim")
	}
	if _, hit := svc.scoreCache.Get("neg-book"); hit {
		t.Fatal("negative score cache entry was not cleared by Trim")
	}
	if score, hit := svc.scoreCache.Get("pos-book"); !hit || score != "9.4" {
		t.Fatalf("positive score cache entry lost on Trim: got (%q, %v)", score, hit)
	}

	// Nil receiver must be a no-op.
	var nilSvc *Service
	nilSvc.Trim()
}

func TestNewHTTPClientDynamicEnvProxy(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "http://fanqienovel.com/page/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:18201")
	t.Setenv("http_proxy", "")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	hc := NewHTTPClient(nil, 5*time.Second)
	tr, ok := hc.Transport.(*http.Transport)
	if !ok || tr.Proxy == nil {
		t.Fatalf("unexpected transport: %T", hc.Transport)
	}
	if u, err := tr.Proxy(req); err != nil || u == nil || u.Host != "127.0.0.1:18201" {
		t.Fatalf("initial proxy = (%v, %v), want 127.0.0.1:18201", u, err)
	}

	t.Setenv("HTTP_PROXY", "http://127.0.0.1:18202")
	if u, err := tr.Proxy(req); err != nil || u == nil || u.Host != "127.0.0.1:18202" {
		t.Fatalf("updated proxy = (%v, %v), want 127.0.0.1:18202", u, err)
	}
}
