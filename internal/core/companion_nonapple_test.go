//go:build !applecore

package core

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"context"
	"douyin/internal/companion"
	"douyin/internal/hub"
	"douyin/internal/tvbox"
	"io"
	"net/http"
)

func newTVBoxImportCore(t *testing.T) *Core {
	t.Helper()
	return &Core{
		env:   &env{profileDir: filepath.Join(t.TempDir(), "Douyin"), cacheDir: t.TempDir(), settings: openSettings("")},
		modes: map[Mode]*lazyMode{ModeTVBox: {mode: ModeTVBox}},
	}
}

func tvboxImportFiles(id string) []companion.File {
	return []companion.File{
		{
			Path: "Douyin/tvbox/tvbox-state.json",
			Data: fmt.Appendf(nil, `{"activeSubId":%q,"subscriptions":[{"id":%q,"url":%q}]}`, id, id, "https://"+id+".example/config"),
		},
		{Path: "Douyin/tvbox/tvbox-favorites.json", Data: fmt.Appendf(nil, `[{"siteKey":%q,"vodId":"favorite"}]`, id)},
		{Path: "Douyin/tvbox/tvbox-history.json", Data: fmt.Appendf(nil, `[{"siteKey":%q,"vodId":"series","episodeIdx":4,"position":90000000000}]`, id)},
	}
}

func TestImportFilesTVBox(t *testing.T) {
	c := newTVBoxImportCore(t)
	a, err := c.mode(ModeTVBox)
	if err != nil {
		t.Fatal(err)
	}
	old := a.(*tvboxMode).store
	if _, _, err := old.AddSubscription("TV", "https://tv.example/config"); err != nil {
		t.Fatal(err)
	}
	if _, err := old.ToggleFavorite(tvbox.FavoriteEntry{SiteKey: "tv", VodID: "old"}); err != nil {
		t.Fatal(err)
	}
	if err := old.SaveHistory(tvbox.HistoryEntry{SiteKey: "tv", VodID: "old", EpisodeIdx: 1}); err != nil {
		t.Fatal(err)
	}

	files := tvboxImportFiles("pc")
	if n, err := c.importFiles(files); err != nil || n != len(files) {
		t.Fatalf("imported %d files: %v", n, err)
	}
	for _, f := range files {
		got, err := os.ReadFile(filepath.Join(filepath.Dir(c.env.profileDir), filepath.FromSlash(f.Path)))
		if err != nil || !bytes.Equal(got, f.Data) {
			t.Errorf("%s after import = %s, %v; want %s", f.Path, got, err, f.Data)
		}
	}
	a, err = c.mode(ModeTVBox)
	if err != nil {
		t.Fatal(err)
	}
	s := a.(*tvboxMode).store
	if st := s.LoadState(); st.ActiveSubID != "pc" || len(st.Subscriptions) != 1 ||
		st.Subscriptions[0].ID != "pc" || st.Subscriptions[0].URL != "https://pc.example/config" {
		t.Errorf("reopened subscriptions = %+v", st)
	}
	if f := s.Favorites(); len(f) != 1 || f[0].SiteKey != "pc" || f[0].VodID != "favorite" {
		t.Errorf("reopened favorites = %+v", f)
	}
	if h := s.History(); len(h) != 1 || h[0].SiteKey != "pc" || h[0].VodID != "series" ||
		h[0].EpisodeIdx != 4 || h[0].Position != 90*time.Second {
		t.Errorf("reopened history = %+v", h)
	}
}

func TestImportFilesTVBoxConcurrent(t *testing.T) {
	c := newTVBoxImportCore(t)
	first, second := tvboxImportFiles("first"), tvboxImportFiles("second")
	if _, err := c.importFiles(first); err != nil {
		t.Fatal(err)
	}

	check := func() {
		t.Helper()
		a, err := c.mode(ModeTVBox)
		if err != nil {
			t.Error(err)
			return
		}
		s := a.(*tvboxMode).store
		st, f, h := s.LoadState(), s.Favorites(), s.History()
		id := st.ActiveSubID
		if (id != "first" && id != "second") || len(st.Subscriptions) != 1 || st.Subscriptions[0].ID != id ||
			len(f) != 1 || f[0].SiteKey != id || len(h) != 1 || h[0].SiteKey != id {
			t.Errorf("mixed import: state %+v, favorites %+v, history %+v", st, f, h)
		}
	}
	// Pairing can start a sync while the user requests another and opens MyTV.
	for range 10 {
		start := make(chan struct{})
		var wg sync.WaitGroup
		for _, files := range [][]companion.File{first, second} {
			wg.Go(func() {
				<-start
				if n, err := c.importFiles(files); err != nil || n != len(files) {
					t.Errorf("imported %d files: %v", n, err)
				}
			})
		}
		close(start)
		check()
		wg.Wait()
		check()
	}
}

func TestImportFilesTVBoxPendingProgress(t *testing.T) {
	c := newTVBoxImportCore(t)
	log, err := hub.OpenLog("")
	if err != nil {
		t.Fatal(err)
	}
	c.env.hub = log
	c.comp = &companionState{client: &companion.Client{}}
	a, err := c.mode(ModeTVBox)
	if err != nil {
		t.Fatal(err)
	}
	tv := a.(*tvboxMode)
	tv.mu.Lock() // Hold Report before it saves the old episode history.
	req := httptest.NewRequest("POST", "/api/v1/play/progress", strings.NewReader(`{"source":"tvbox","id":"tv::old","episodeIndex":1}`))
	_, err = c.progress(req)
	if c.profileMu.TryLock() {
		c.profileMu.Unlock()
		t.Error("an import could close MyTV with a progress report still pending")
	}
	tv.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	f := companion.File{Path: "Douyin/tvbox/tvbox-history.json", Data: []byte(`[]`)}
	if _, err := c.importFiles([]companion.File{f}); err != nil {
		t.Fatal(err)
	}
	if h := tv.store.History(); len(h) != 1 || h[0].VodID != "old" {
		t.Fatalf("pending progress did not finish: %+v", h)
	}
	path := filepath.Join(tv.dir, "tvbox-history.json")
	if b, err := os.ReadFile(path); err != nil || !bytes.Equal(b, f.Data) {
		t.Errorf("history after pending progress and import = %s, %v", b, err)
	}
}

func TestSlowUploadDoesNotHoldProfiles(t *testing.T) {
	c := newTVBoxImportCore(t)
	pr, pw := io.Pipe()
	var got map[string]string
	done := make(chan error, 1)
	go func() {
		_, err := c.usingModes(func(r *http.Request) (any, error) {
			return nil, decodeBody(r, &got)
		})(httptest.NewRequest("POST", "/api/v1/tvbox/sources", pr))
		done <- err
	}()
	io.WriteString(pw, `{"url":`)
	if !c.profileMu.TryLock() {
		t.Fatal("a request still uploading its body blocks companion import")
	}
	c.profileMu.Unlock()
	io.WriteString(pw, `"https://tv.example/config"}`)
	pw.Close()
	if err := <-done; err != nil || got["url"] != "https://tv.example/config" {
		t.Fatalf("body = %v, %v", got, err)
	}
}

func TestCompanionMultiHistoryOfflineSnapshotSwitchAndRemove(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	srvA := companion.NewServer(companion.ServerConfig{StateDir: t.TempDir(), Name: "书房电脑"}, companion.Handlers{
		Export: func(context.Context, []string) (companion.Export, error) {
			return companion.Export{Files: []companion.File{
				{Path: "Douyin/settings.json", Data: []byte(`{"proxyUrl":"http://127.0.0.1:7891","tiktokRegion":"US"}`)},
				{Path: "Douyin/bilibili-session.json", Data: []byte(`{"SESSDATA":"sess-A"}`)},
				{Path: "Douyin/tvbox/tvbox-state.json", Data: []byte(`{"activeSubId":"sub-a","subscriptions":[{"id":"sub-a","name":"源A","url":"https://a.example/sub.json"}]}`)},
			}}, nil
		},
	})
	if err := srvA.Start(); err != nil {
		t.Fatal(err)
	}
	defer srvA.Close()

	srvB := companion.NewServer(companion.ServerConfig{StateDir: t.TempDir(), Name: "MyDouyin NAS"}, companion.Handlers{
		Export: func(context.Context, []string) (companion.Export, error) {
			return companion.Export{Files: []companion.File{
				{Path: "Douyin/settings.json", Data: []byte(`{"proxyUrl":"http://127.0.0.1:7892","tiktokRegion":"JP"}`)},
				{Path: "Douyin/youtube-session.json", Data: []byte(`{"yt":"sess-B"}`)},
				{Path: "Douyin/tvbox/tvbox-state.json", Data: []byte(`{"activeSubId":"sub-b","subscriptions":[{"id":"sub-b","name":"源B","url":"https://b.example/sub.json"}]}`)},
			}}, nil
		},
	})
	if err := srvB.Start(); err != nil {
		t.Fatal(err)
	}
	defer srvB.Close()

	srvC := companion.NewServer(companion.ServerConfig{StateDir: t.TempDir(), Name: "无代理设备"}, companion.Handlers{
		Export: func(context.Context, []string) (companion.Export, error) {
			return companion.Export{Files: []companion.File{
				{Path: "Douyin/settings.json", Data: []byte(`{"proxyUrl":"","tiktokRegion":"SG"}`)},
				{Path: "Douyin/tvbox/tvbox-state.json", Data: []byte(`{"activeSubId":"sub-c","subscriptions":[{"id":"sub-c","name":"源C","url":"https://c.example/sub.json"}]}`)},
			}}, nil
		},
	})
	if err := srvC.Start(); err != nil {
		t.Fatal(err)
	}
	defer srvC.Close()

	c := startCore(t, Config{DeviceID: "tv-history", DeviceName: "客厅电视"})
	events := dialWS(t, c, "/api/v1/events")

	// Seed local additive stores (hub history + live follows) to ensure switching never deletes them.
	c.env.hub.Record(hub.Item{Source: hub.Bili, ID: "BVLOCAL", Title: "本地记录", WatchedAt: time.Now()})
	localFollowsPath := filepath.Join(c.env.profileDir, "live-follows.json")
	if err := writeFileAtomic(localFollowsPath, []byte(`{"follows":[{"platform":"huya","roomId":"100","name":"本地主播"}]}`)); err != nil {
		t.Fatal(err)
	}

	// 1. Pair and sync Companion A.
	codeA, _ := srvA.NewCode()
	var pairA struct {
		PeerID string `json:"peerId"`
	}
	if st := call(t, c, "POST", "/api/v1/companion/pair", map[string]any{"host": "127.0.0.1", "port": srvA.Port(), "code": codeA}, &pairA); st != http.StatusOK {
		t.Fatalf("pair A: %d", st)
	}
	_ = readEvent(t, events, EvToast)

	if s := c.env.settings.Get(); s.ProxyURL != "http://127.0.0.1:7891" || s.TikTokRegion != "US" {
		t.Fatal("A did not populate the empty device proxy and region")
	}
	const localProxy = "http://192.168.1.10:8080"
	if st := call(t, c, "PUT", "/api/v1/settings", map[string]string{"proxyUrl": localProxy}, nil); st != http.StatusOK {
		t.Fatalf("change device proxy: %d", st)
	}
	if _, err := c.syncCompanion(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c.env.settings.Get().ProxyURL != localProxy {
		t.Fatal("syncing A again overwrote the device proxy")
	}

	// 2. Pair and sync Companion C (empty proxyUrl) then Companion B (proxyUrl B + youtube session).
	codeC, _ := srvC.NewCode()
	var pairC struct {
		PeerID string `json:"peerId"`
	}
	if st := call(t, c, "POST", "/api/v1/companion/pair", map[string]any{"host": "127.0.0.1", "port": srvC.Port(), "code": codeC}, &pairC); st != http.StatusOK {
		t.Fatalf("pair C: %d", st)
	}
	_ = readEvent(t, events, EvToast)
	if s := c.env.settings.Get(); s.ProxyURL != localProxy || s.TikTokRegion != "SG" {
		t.Fatal("C should preserve the device proxy and update the region")
	}

	codeB, _ := srvB.NewCode()
	var pairB struct {
		PeerID string `json:"peerId"`
	}
	if st := call(t, c, "POST", "/api/v1/companion/pair", map[string]any{"host": "127.0.0.1", "port": srvB.Port(), "code": codeB}, &pairB); st != http.StatusOK {
		t.Fatalf("pair B: %d", st)
	}
	_ = readEvent(t, events, EvToast)

	if s := c.env.settings.Get(); s.ProxyURL != localProxy || s.TikTokRegion != "JP" {
		t.Fatalf("settings after B = %+v", s)
	}
	if _, err := os.Stat(filepath.Join(c.env.profileDir, "bilibili-session.json")); !os.IsNotExist(err) {
		t.Fatalf("stale bilibili-session.json from A was not cleaned when syncing B: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(c.env.profileDir, "youtube-session.json")); err != nil || string(got) != `{"yt":"sess-B"}` {
		t.Fatalf("youtube-session.json after B = %s, %v", got, err)
	}

	// Verify GET /api/v1/companion/status returns all 3 saved peers with snapshot counts.
	var status struct {
		Paired     bool                 `json:"paired"`
		PeerID     string               `json:"peerId"`
		LastSyncAt string               `json:"lastSyncAt"`
		Saved      []savedCompanionView `json:"saved"`
	}
	if st := call(t, c, "GET", "/api/v1/companion/status", nil, &status); st != http.StatusOK {
		t.Fatalf("status: %d", st)
	}
	if !status.Paired || status.PeerID != pairB.PeerID || status.LastSyncAt == "" || len(status.Saved) != 3 {
		t.Fatalf("status = %+v", status)
	}

	// 3. Stop Companion A and C completely (OFFLINE!), then activate Companion A.
	srvA.Close()
	srvC.Close()

	var actA activateCompanionResult
	if st := call(t, c, "POST", "/api/v1/companion/activate", map[string]any{"peerId": pairA.PeerID}, &actA); st != http.StatusOK {
		t.Fatalf("activate A: %d", st)
	}
	if !actA.OK || actA.PeerID != pairA.PeerID || actA.PeerName != "书房电脑" || actA.Online || !actA.AppliedSnapshot || actA.LastSyncAt == "" {
		t.Fatalf("activate A result = %+v", actA)
	}

	// Companion A's cached settings, session, and TVBox subscription must be restored while A is offline.
	if s := c.env.settings.Get(); s.ProxyURL != localProxy || s.TikTokRegion != "US" {
		t.Fatalf("settings after offline switch to A = %+v", s)
	}
	if got, err := os.ReadFile(filepath.Join(c.env.profileDir, "bilibili-session.json")); err != nil || string(got) != `{"SESSDATA":"sess-A"}` {
		t.Fatalf("bilibili-session.json after offline switch to A = %s, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(c.env.profileDir, "youtube-session.json")); !os.IsNotExist(err) {
		t.Fatalf("stale youtube-session.json from B remained after switching to A: %v", err)
	}
	aMode, err := c.mode(ModeTVBox)
	if err != nil {
		t.Fatal(err)
	}
	if tvSt := aMode.(*tvboxMode).store.LoadState(); tvSt.ActiveSubID != "sub-a" {
		t.Fatalf("TVBox activeSubId after offline switch to A = %q, want sub-a", tvSt.ActiveSubID)
	}

	// Additive user stores (hub history & live-follows.json) must remain untouched.
	if _, err := os.Stat(localFollowsPath); err != nil {
		t.Fatalf("local live-follows.json was deleted on switch: %v", err)
	}
	if len(c.env.hub.Recent(0)) == 0 {
		t.Fatal("local hub watch history was cleared on switch")
	}

	// 4. Switch offline to Companion C (no proxy) without clearing the device proxy.
	var actC activateCompanionResult
	if st := call(t, c, "POST", "/api/v1/companion/activate", map[string]any{"peerId": pairC.PeerID}, &actC); st != http.StatusOK {
		t.Fatalf("activate C: %d", st)
	}
	if !actC.AppliedSnapshot || c.env.settings.Get().ProxyURL != localProxy || c.env.settings.Get().TikTokRegion != "SG" {
		t.Fatalf("offline switch to no-proxy C failed: res=%+v settings=%+v", actC, c.env.settings.Get())
	}

	// 5. Disconnect active companion (DELETE /api/v1/companion/pair) keeps saved history intact.
	if st := call(t, c, "DELETE", "/api/v1/companion/pair", nil, nil); st != http.StatusOK {
		t.Fatalf("disconnect: %d", st)
	}
	status = struct {
		Paired     bool                 `json:"paired"`
		PeerID     string               `json:"peerId"`
		LastSyncAt string               `json:"lastSyncAt"`
		Saved      []savedCompanionView `json:"saved"`
	}{}
	if st := call(t, c, "GET", "/api/v1/companion/status", nil, &status); st != http.StatusOK {
		t.Fatalf("status after disconnect: %d", st)
	}
	if status.Paired || len(status.Saved) != 3 {
		t.Fatalf("status after disconnect = %+v, want paired=false and 3 saved entries", status)
	}

	// 6. Permanently delete Companion A (DELETE /api/v1/companion/saved/{id}) removes record & snapshot file.
	snapAPath := c.companionSnapshotPath(pairA.PeerID)
	if _, err := os.Stat(snapAPath); err != nil {
		t.Fatalf("expected snapshot A at %s: %v", snapAPath, err)
	}
	if st := call(t, c, "DELETE", "/api/v1/companion/saved/"+pairA.PeerID, nil, nil); st != http.StatusOK {
		t.Fatalf("delete saved A: %d", st)
	}
	if _, err := os.Stat(snapAPath); !os.IsNotExist(err) {
		t.Fatalf("snapshot A file still exists after DELETE /saved: %v", err)
	}
	if st := call(t, c, "GET", "/api/v1/companion/status", nil, &status); st != http.StatusOK {
		t.Fatalf("status after remove A: %d", st)
	}
	if len(status.Saved) != 2 {
		t.Fatalf("saved count after remove A = %d, want 2", len(status.Saved))
	}
}
