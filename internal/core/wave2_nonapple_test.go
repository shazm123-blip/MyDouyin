//go:build !applecore && !tvcore

package core

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"

	"douyin/internal/plugin"
	"douyin/internal/rr"
)

type cacheableDongpianInstance struct {
	*fakeDongpianInstance
	detailCount atomic.Int32
}

func (f *cacheableDongpianInstance) Detail(ctx context.Context, variantID string) (plugin.WorkDetail, error) {
	f.detailCount.Add(1)
	return f.fakeDongpianInstance.Detail(ctx, variantID)
}

func (f *cacheableDongpianInstance) AllEpisodes(_ context.Context, _ string) ([]plugin.EpisodeItem, error) {
	return []plugin.EpisodeItem{
		{ID: "av_ep_101", Number: 1, Title: "第1集 七玄门"},
		{ID: "av_ep_102", Number: 2, Title: "第2集 墨大夫"},
	}, nil
}

func TestStartedPluginDetailHitsCatalogCacheAndReturnsFreshResume(t *testing.T) {
	c := startCore(t, Config{})
	dm, ok := c.Plugins().Manifest("dongpian")
	if !ok {
		t.Fatal("builtin dongpian manifest missing")
	}
	fake := &cacheableDongpianInstance{fakeDongpianInstance: &fakeDongpianInstance{cdnBase: "https://cdn.example"}}
	c.Plugins().RegisterCustom(dm, func(m plugin.Manifest, cfg plugin.RuntimeConfig, h *plugin.HistoryStore) (plugin.Instance, error) {
		fake.mu.Lock()
		fake.M = m
		fake.Hist = h
		fake.cfg = cfg
		fake.built = true
		fake.mu.Unlock()
		return fake, nil
	})

	// Trigger instantiation so Hist is wired up, then record started progress before first detail call.
	pm, err := c.mode(ModeDongpian)
	if err != nil {
		t.Fatal(err)
	}
	hStore := pm.(*pluginMode).hist()
	if hStore == nil {
		t.Fatal("expected dongpian history store")
	}
	hStore.Put(plugin.HistoryEntry{
		VariantID:   "av_fanren_s1",
		Title:       "凡人修仙传",
		EpisodeID:   "av_ep_102",
		EpisodeNum:  2,
		ProviderID:  "bytevod-lv5",
		PositionSec: 315,
		DurationSec: 1440,
	})

	var d1 Detail
	if st := call(t, c, "GET", "/api/v1/modes/dongpian/detail?id=av_fanren_s1&cache=prefer", nil, &d1); st != http.StatusOK {
		t.Fatalf("first dongpian detail status = %d", st)
	}
	if d1.ResumePositionSec != 315 || d1.ResumeEpisodeIndex != 1 || d1.ResumeRouteID != "bytevod-lv5" {
		t.Fatalf("first detail resume = route:%q ep:%d pos:%d", d1.ResumeRouteID, d1.ResumeEpisodeIndex, d1.ResumePositionSec)
	}

	// Clear pluginMode's internal bundle cache so a second call would hit fake.Detail if catalogCache missed!
	pm.(*pluginMode).bundles.clear()

	// Update progress to 600s before revisiting with cache=prefer.
	hStore.Put(plugin.HistoryEntry{
		VariantID:   "av_fanren_s1",
		Title:       "凡人修仙传",
		EpisodeID:   "av_ep_102",
		EpisodeNum:  2,
		ProviderID:  "bytevod-lv5",
		PositionSec: 600,
		DurationSec: 1440,
	})

	var d2 Detail
	if st := call(t, c, "GET", "/api/v1/modes/dongpian/detail?id=av_fanren_s1&cache=prefer", nil, &d2); st != http.StatusOK {
		t.Fatalf("second dongpian detail status = %d", st)
	}
	if fake.detailCount.Load() != 1 {
		t.Fatalf("expected catalogCache hit (1 plugin Detail call), got %d", fake.detailCount.Load())
	}
	if d2.ResumePositionSec != 600 || d2.ResumeEpisodeIndex != 1 || d2.ResumeRouteID != "bytevod-lv5" {
		t.Fatalf("second detail stale resume = route:%q ep:%d pos:%d, want 600 ep 1", d2.ResumeRouteID, d2.ResumeEpisodeIndex, d2.ResumePositionSec)
	}
}

type fakeRRDiskAcct struct {
	rr.Service
	loggedIn bool
	acctID   string
}

func (f *fakeRRDiskAcct) LoggedIn() bool             { return f.loggedIn }
func (f *fakeRRDiskAcct) CurrentAccount() rr.Account { return rr.Account{ID: f.acctID} }

func TestDiskCacheAccountTVModes(t *testing.T) {
	c := &Core{env: &env{
		profileDir:         t.TempDir(),
		androidVideoLimits: []VideoDecodeLimit{{Codec: "avc", Width: 1920, Height: 1080, FPS: 30}},
	}}

	if got := c.diskCacheAccount(&tvboxMode{}); got != "guest" {
		t.Fatalf("tvboxMode diskCacheAccount = %q, want guest", got)
	}
	if got := c.diskCacheAccount(&pluginMode{mode: ModeDongpian}); got != "guest" {
		t.Fatalf("dongpian pluginMode diskCacheAccount = %q, want guest", got)
	}
	if got := c.diskCacheAccount(&pluginMode{mode: Mode("other-plugin")}); got != "" {
		t.Fatalf("third-party pluginMode diskCacheAccount = %q, want empty", got)
	}

	rrSvc := &fakeRRDiskAcct{}
	rrAdapter := &renrenMode{svc: rrSvc}
	if got := c.diskCacheAccount(rrAdapter); got != "guest" {
		t.Fatalf("logged-out renrenMode diskCacheAccount = %q, want guest", got)
	}
	rrSvc.loggedIn = true
	if got := c.diskCacheAccount(rrAdapter); got != "" {
		t.Fatalf("logged-in renrenMode with empty ID = %q, want empty", got)
	}
	rrSvc.acctID = "rr-user-42"
	if got := c.diskCacheAccount(rrAdapter); got != "user:rr-user-42" {
		t.Fatalf("logged-in renrenMode diskCacheAccount = %q, want user:rr-user-42", got)
	}
}
