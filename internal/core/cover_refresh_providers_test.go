//go:build !tvcore

package core

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"douyin/internal/fq"
	"douyin/internal/xm"
)

func TestFanqieExpiredHistoryCover(t *testing.T) {
	for _, staleCandidate := range []bool{false, true} {
		t.Run(fmt.Sprintf("stale-candidate=%t", staleCandidate), func(t *testing.T) { testFanqieHistoryCover(t, staleCandidate) })
	}
}

func testFanqieHistoryCover(t *testing.T, staleCandidate bool) {
	trustImageHosts(t)
	const id = "7200000000000000099"
	var detail, stale, fresh atomic.Int32
	var origin string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page/" + id:
			detail.Add(1)
			fmt.Fprintf(w, `<html><script>window.__INITIAL_STATE__={"page":{"bookId":%q,"bookName":"Test","score":"8.9","thumbUri":%q}};</script></html>`, id, origin+"/fresh.jpg")
		case "/batch.jpg":
			w.WriteHeader(http.StatusForbidden)
		case "/old.jpg":
			stale.Add(1)
			w.WriteHeader(403)
		case "/fresh.jpg":
			fresh.Add(1)
			w.Header().Set("Content-Type", "image/jpeg")
			io.WriteString(w, "\xff\xd8\xfffixture")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	origin = server.URL
	swap(t, &newFQService, func(cfg fq.Config) (*fq.Service, error) {
		cfg.DisableOHG = true
		cfg.WebBaseURL = origin
		cfg.QPS, cfg.Burst = 100, 100
		return fq.NewService(cfg)
	})
	c := startCore(t, Config{})
	f, err := c.fanqie()
	if err != nil {
		t.Fatal(err)
	}
	old := origin + "/old.jpg?x-expires=100&x-signature=expired"
	it, err := f.svc.SetProgress(fq.ShelfItem{BookID: id, CoverURL: old, LastItemID: "123", LastOrder: 7, Score: "8.9"})
	if err != nil {
		t.Fatal(err)
	}
	page, err := f.Feed(context.Background(), FeedQuery{Channel: "recent"})
	if err != nil || len(page.Items) != 1 || detail.Load() != 0 {
		t.Fatalf("feed should not wait for cover details: %v", err)
	}
	if staleCandidate {
		// An unusable cached address must not preempt fresh detail.
		f.svc.RememberBookCover(id, old, origin+"/batch.jpg")
	}
	resp, body := coverBytes(t, c, page.Items[0].Cover, "image/jpeg")
	if resp.StatusCode != 200 || !strings.HasSuffix(string(body), "fixture") || fresh.Load() != 1 || stale.Load() != 0 {
		t.Fatalf("expired cover: HTTP %d stale=%d fresh=%d", resp.StatusCode, stale.Load(), fresh.Load())
	}
	got, ok := f.svc.GetShelfItem(fq.BuiltinSourceID, id)
	if !ok || got.CoverURL != origin+"/fresh.jpg" || got.LastOrder != 7 || got.LastItemID != it.LastItemID || !got.LastReadAt.Equal(it.LastReadAt) || !got.UpdatedAt.Equal(it.UpdatedAt) {
		t.Fatal("refresh must update only cover metadata")
	}
	coverBytes(t, c, page.Items[0].Cover, "image/jpeg")
	if detail.Load() != 1 {
		t.Fatal("same stale card repeated metadata request")
	}
}

type coverXM struct{ fakeCoreXMService }

func (*coverXM) AlbumDetail(_ context.Context, id string) (xm.Album, error) {
	return xm.Album{ID: id, CoverURL: "//imagev2.xmcdn.com/x.jpg"}, nil
}

func TestCoverXimalayaFallback(t *testing.T) {
	x := &ximalayaMode{svc: &coverXM{}}
	if got := x.freshCover(t.Context(), "123:456", "old"); got != "https://imagev2.xmcdn.com/x.jpg" {
		t.Errorf("unexpected album cover %q", got)
	}
	if got := x.freshCover(t.Context(), "../bad", "old"); got != "" {
		t.Error("invalid album id")
	}
}
