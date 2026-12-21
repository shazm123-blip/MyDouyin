package core

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

type coverRetry struct {
	base
	next  string
	calls atomic.Int32
}

func (a *coverRetry) freshCover(_ context.Context, id, old string) string {
	a.calls.Add(1)
	return a.next
}

func TestCoverRetryRevalidatesOrigin(t *testing.T) {
	a := &coverRetry{next: "http://127.0.0.1/private"}
	prev := constructors[ModeFanqie]
	constructors[ModeFanqie] = func(*env) (adapter, error) { return a, nil }
	t.Cleanup(func() { constructors[ModeFanqie] = prev })
	c := startCore(t, Config{})
	old := "https://203.0.113.5/stale"
	var hits atomic.Int32
	swap(t, &directImageClient, &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		if r.URL.String() != old {
			t.Errorf("unexpected fetch %s", r.URL.Host)
		}
		return &http.Response{StatusCode: 403, Status: "403 Forbidden", Body: io.NopCloser(strings.NewReader(""))}, nil
	})})
	resp, _ := coverBytes(t, c, c.env.coverURL(ModeFanqie, "123", old), "")
	if resp.StatusCode != 400 || hits.Load() != 1 || a.calls.Load() != 1 {
		t.Fatalf("blocked renewed URL: %d, %d fetches, %d refreshes", resp.StatusCode, hits.Load(), a.calls.Load())
	}
	resp, _ = coverBytes(t, c, c.env.ImageURL(ModeFanqie, old), "")
	if resp.StatusCode != 502 || a.calls.Load() != 1 {
		t.Fatal("an ordinary image must not refresh book metadata")
	}
}
