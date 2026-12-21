//go:build !applecore

package core

import (
	"net/http"
	"testing"
	"time"

	"douyin/internal/tvbox"
)

func TestDongpianDirectClientEnablesHTTP2(t *testing.T) {
	hc := dongpianDirectClient()
	tr, ok := hc.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("dongpianDirectClient transport = %T, want *http.Transport", hc.Transport)
	}
	if tr.TLSClientConfig == nil {
		t.Fatal("expected custom TLSClientConfig on dongpianDirectClient")
	}
	if !tr.ForceAttemptHTTP2 {
		t.Fatal("expected ForceAttemptHTTP2=true on dongpianDirectClient with custom TLSClientConfig")
	}
}

func TestTVBoxModeTrimForwardsToClient(t *testing.T) {
	svc := tvbox.New(tvbox.Config{})
	t.Cleanup(func() { _ = svc.Close() })
	m := &tvboxMode{svc: svc, tvboxCaches: newTVBoxCaches()}
	m.homes.put("k", &tvbox.HomeResult{})
	m.details.put("k", tvboxDetail{d: &tvbox.VodDetail{}, at: time.Now()})
	m.liveData.put("k", []tvbox.LiveGroup{{}})
	m.disc.put("k", tvboxDisc{more: true})
	if m.homes.store.Len() != 1 || m.details.store.Len() != 1 || m.liveData.store.Len() != 1 || m.disc.store.Len() != 1 {
		t.Fatal("TVBox caches not populated before Trim")
	}

	// Smoke-verify Trim clears mode caches and invokes svc.Trim without panic/race.
	m.Trim()

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.homes.store.Len() != 0 || m.details.store.Len() != 0 || m.liveData.store.Len() != 0 || m.disc.store.Len() != 0 {
		t.Fatalf("tvboxMode.Trim left caches populated: homes=%d details=%d live=%d disc=%d",
			m.homes.store.Len(), m.details.store.Len(), m.liveData.store.Len(), m.disc.store.Len())
	}
}

func TestR7TVBoxDetailExpiryPreservesFavoriteMetadata(t *testing.T) {
	srv := fakeTVBox(t, 1)
	svc := tvbox.New(tvbox.Config{})
	t.Cleanup(func() { _ = svc.Close() })
	m := &tvboxMode{svc: svc, store: tvbox.NewStore(t.TempDir()), tvboxCaches: newTVBoxCaches()}
	site := tvbox.Site{Key: "cms", Type: tvbox.SiteCMSJSON, API: srv.URL + "/api.php/provide/vod/"}
	id := tvboxID(site.Key, "42")
	stale := &tvbox.VodDetail{Vod: tvbox.Vod{Title: "已缓存标题", CoverURL: "cached.jpg"}}
	m.details.put(id, tvboxDetail{d: stale, at: time.Now().Add(-tvboxCacheTTL)})
	if _, err := m.Interact(t.Context(), Interaction{Action: "collect", ID: id, On: true}); err != nil {
		t.Fatal(err)
	}
	if got := m.store.Favorites(); len(got) != 1 || got[0].Title != stale.Vod.Title || got[0].CoverURL != stale.Vod.CoverURL {
		t.Fatalf("favorite lost last-known metadata: %+v", got)
	}
	d, err := m.vodDetail(t.Context(), site, "42")
	if err != nil || d == nil || d.Vod.Title != "三体" {
		t.Fatalf("playback reused expired detail: %+v, %v", d, err)
	}
	if cached, err := m.vodDetail(t.Context(), site, "42"); err != nil || cached != d {
		t.Fatalf("fresh detail was not reused: %p, %v", cached, err)
	}
}
