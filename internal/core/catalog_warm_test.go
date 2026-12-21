package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/assetcache"
	"douyin/internal/bili"
)

func TestCatalogWarmPlan(t *testing.T) {
	apple := []Mode{ModeFanqie, ModeBili, ModeHongguo, ModeYouTube, ModeXimalaya}
	tv := []Mode{ModeBili, ModeYouTube, ModeTVBox, ModeRenren, ModeDongpian, ModeHongguo}
	for _, modes := range [][]Mode{apple, tv} {
		plan := warmPlan(modes, nil, ModeYouTube, false)
		if len(plan) == 0 || plan[0].Mode != ModeYouTube {
			t.Fatal("lost preferred source")
		}
		seen := map[Mode]bool{}
		secondary := false
		for _, job := range plan {
			if !job.Secondary && secondary {
				t.Fatal("rank before home")
			}
			secondary = job.Secondary
			seen[job.Mode] = true
			switch job.Channel {
			case "track", "history", "live", "subs", "mine", "shelf", "disk", "library":
				t.Fatal(job)
			}
		}
		if len(seen) != len(modes) {
			t.Fatal(plan)
		}
		for _, m := range modes {
			if !seen[m] {
				t.Fatal("missing", m)
			}
		}
	}
	for _, job := range warmPlan(apple, []Mode{ModeYouTube}, ModeYouTube, false) {
		if job.Mode == ModeYouTube {
			t.Fatal("hidden source")
		}
	}
	if len(warmPlan([]Mode{ModeDouyin, ModeTikTok, Mode("unknown")}, nil, "", false)) != 0 {
		t.Fatal("unapproved endpoint")
	}
	light := warmPlan(apple, nil, ModeBili, true)
	if len(light) != 2 || light[0].Mode != ModeBili || light[1].Channel != "category" {
		t.Fatal(light)
	}
}

func TestCatalogWarmFreshnessAndPromotion(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	a := &catalogFixture{mode: ModeBili}
	now := time.Now()
	e.catalog.now = func() time.Time { return now }
	q := FeedQuery{Channel: "home"}
	ctx := assetcache.Speculative(t.Context())
	if _, err := e.cachedFeed(ctx, a.mode, a, q, "save", "prefer"); err != nil {
		t.Fatal(err)
	}
	disk := e.catalog.disk
	before := disk.Stats().Unused
	if before == 0 || disk.Contains(catalogKey("last-page", string(a.mode))) {
		t.Fatal("warmup displaced navigation")
	}
	now = now.Add(14 * time.Minute)
	p, err := e.cachedFeed(ctx, a.mode, a, q, "read", "")
	if err != nil || !p.WarmFresh || p.NextCursor != "" || disk.Stats().Unused != before {
		t.Fatal("freshness or unintended promotion", err)
	}
	now = now.Add(time.Minute)
	p, err = e.cachedFeed(ctx, a.mode, a, q, "read", "")
	if err != nil || p.WarmFresh || len(p.Items) == 0 {
		t.Fatal("stale content should remain visible")
	}
	p = catalogPage(t, e, a, q, "read")
	if p.WarmFresh || disk.Stats().Unused >= before {
		t.Fatal("foreground failed to promote")
	}
	a.account = "other"
	if p, err = e.cachedFeed(ctx, a.mode, a, q, "read", ""); err != nil || len(p.Items) != 0 {
		t.Fatal("cross account")
	}
}

func TestCatalogWarmRecommendationGetsEarlySlot(t *testing.T) {
	modes := []Mode{ModeFanqie, ModeBili, ModeYouTube, ModeHongguo, ModeXimalaya}
	for _, preferred := range modes {
		jobs := warmPlan(modes, nil, preferred, false)
		expected := 0
		if preferred != ModeHongguo {
			expected = 1
		}
		if jobs[0].Mode != preferred || jobs[expected] != (warmJob{ModeHongguo, "recommend", false}) {
			t.Fatal(jobs)
		}
	}
	for _, job := range warmPlan(modes, nil, ModeHongguo, true) {
		if job.Channel == "recommend" {
			t.Fatal("full recommendation on metered network")
		}
	}
}

func TestWarmCoverageOfPublicTabs(t *testing.T) {
	// Independent of the planner: every new public tab must have a job or an
	// explicit reason for exclusion. In particular "rank" is not "charts".
	checkPublicTabs(t, map[Mode]adapter{
		ModeBili: &biliMode{}, ModeYouTube: &ytMode{}, ModeHongguo: &hongguoMode{},
	})
	for mode, expected := range map[Mode][]string{
		ModeXimalaya: {"home", "filter", "rank"},
		ModeRenren:   {"home", "filter", "rank"},
		ModeDongpian: {"home", "movie", "series", "anime", "variety", "calendar"},
		ModeTVBox:    {"discover"},
	} {
		jobs := warmPlan([]Mode{mode}, nil, "", false)
		if len(jobs) != len(expected) {
			t.Fatal(mode, jobs)
		}
		for _, id := range expected {
			if !slices.ContainsFunc(jobs, func(j warmJob) bool { return j.Channel == id }) {
				t.Fatal(mode, id)
			}
		}
	}
}

func checkPublicTabs(t *testing.T, adapters map[Mode]adapter) {
	t.Helper()
	for mode, a := range adapters {
		tabs, err := a.Channels(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		jobs := warmPlan([]Mode{mode}, nil, "", false)
		seen := map[string]bool{}
		for _, job := range jobs {
			if seen[job.Channel] {
				t.Fatal("duplicate", job)
			}
			seen[job.Channel] = true
		}
		for _, tab := range tabs {
			switch tab.ID {
			case "dynamic", "live", "mine", "track", "shelf", "recent", "subs", "library":
				if seen[tab.ID] {
					t.Fatal("unsafe tab", tab)
				}
				continue
			}
			id := tab.ID
			if mode == ModeHongguo && id == "discover" {
				id = "recommend"
			}
			if !seen[id] {
				t.Errorf("missing %s/%s", mode, id)
			}
		}
	}

}

func TestWarmDirectoryAndFilterCoverage(t *testing.T) {
	var tabs []ChannelTab
	for _, id := range []string{"hc:10", "hc:10", "hc:0", "hc:-1", "hc:other", "cat:CHANNEL_KR", "cat:CHANNEL_INDEX", "mine", "home"} {
		tabs = append(tabs, ChannelTab{ID: id, Kind: "shelves"})
	}
	for m, want := range map[Mode]string{ModeXimalaya: "hc:10", ModeRenren: "cat:CHANNEL_KR"} {
		jobs := directoryJobs(m, tabs)
		if len(jobs) != 1 || jobs[0] != (warmJob{m, want, true}) {
			t.Fatal(jobs)
		}
	}
	if len(directoryJobs(ModeYouTube, tabs)) != 0 {
		t.Fatal("foreign tab")
	}
	for _, tc := range []struct {
		mode         Mode
		channel, key string
	}{
		{ModeBili, "home", "tid"}, {ModeBili, "hot", "rid"}, {ModeBili, "pgc", "type"},
		{ModeHongguo, "rank", "content"}, {ModeHongguo, "rank", "board"},
		{ModeXimalaya, "filter", "category"}, {ModeXimalaya, "rank", "board"},
		{ModeRenren, "filter", "dramaType"}, {ModeRenren, "rank", "board"},
	} {
		options := []FilterOption{{Value: ""}, {Value: "0"}, {Value: "0"}, {Value: "1"}}
		jobs := filteredJobs(tc.mode, tc.channel, []FilterGroup{{Key: tc.key, Options: options}, {Key: "sort", Options: options}})
		if len(jobs) != 2 || jobs[0].Filter[tc.key] != "0" || jobs[1].Filter[tc.key] != "1" {
			t.Fatal(tc, jobs)
		}
	}
	jobs := filteredJobs(ModeFanqie, "charts", []FilterGroup{{Key: "2", Options: []FilterOption{{Value: "42"}, {Value: "bad"}, {Value: "42"}}}})
	if len(jobs) != 2 || jobs[0].Filter["board"] != "0_2_42" || jobs[1].Filter["board"] != "0_1_42" {
		t.Fatal(jobs)
	}
}

func TestWarmFilterStageOnlyUsesVisibleAccountSnapshots(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	e.settings = &settingsStore{s: defaultSettings}
	a := &catalogFixture{mode: ModeBili, account: "alice"}
	a.load = func(i int, q FeedQuery) (FeedPage, error) {
		return FeedPage{Items: []MediaCard{{Source: ModeBili, ID: "demo"}}, Filters: []FilterGroup{{Key: "rid", Options: []FilterOption{{Value: "0"}}}}}, nil
	}
	c := &Core{env: e, modes: map[Mode]*lazyMode{ModeBili: {mode: ModeBili, a: a}}}
	if _, err := e.cachedFeed(assetcache.Speculative(t.Context()), ModeBili, a, FeedQuery{Channel: "hot"}, "save", "prefer"); err != nil {
		t.Fatal(err)
	}
	before := e.catalog.disk.Stats().Unused
	check := func(query, want string) {
		t.Helper()
		out, err := c.catalogWarmup(httptest.NewRequest("GET", "/catalog/warmup?stage=filters"+query, nil))
		raw, _ := json.Marshal(out)
		if err != nil || string(raw) != want {
			t.Fatal(string(raw), err)
		}
	}
	check("", `[{"mode":"bili","channel":"hot","secondary":true,"filter":{"rid":"0"}}]`)
	check("&light=1", "[]")
	a.account = "bob"
	check("", "[]")
	a.account = "alice"
	e.settings.s.HiddenModes = []Mode{ModeBili}
	check("", "[]")
	if a.feeds.Load() != 1 || e.catalog.disk.Stats().Unused != before {
		t.Fatal("planning fetched or promoted a page")
	}
}

type warmRankService struct {
	fakeBili
	calls int
}

func (s *warmRankService) Ranking(context.Context, int) ([]bili.Video, error) {
	s.calls++
	return nil, nil
}

func TestWarmRankCooldownDoesNotBlockForeground(t *testing.T) {
	svc := &warmRankService{}
	mode := &biliMode{e: &env{}, svc: svc, rankWarmAfter: time.Now().Add(time.Minute)}
	q := FeedQuery{Channel: biliChHot, Filter: url.Values{"rid": {"0"}}}
	if _, err := mode.Feed(assetcache.Speculative(t.Context()), q); err == nil || svc.calls != 0 {
		t.Fatal("continued a paused sweep")
	}
	if _, err := mode.Feed(t.Context(), q); err != nil || svc.calls != 1 {
		t.Fatal("foreground blocked", err)
	}
	mode.rankWarmAfter = time.Time{}
	if _, err := mode.Feed(assetcache.Speculative(t.Context()), q); err != nil || svc.calls != 2 {
		t.Fatal("cooldown did not expire", err)
	}
}

func TestWarmNestedBoardsAreSpecificToTheirParent(t *testing.T) {
	e := catalogEnv(t, t.TempDir())
	e.settings = &settingsStore{s: defaultSettings}
	a := &catalogFixture{mode: ModeHongguo, account: "drama"}
	c := &Core{env: e, modes: map[Mode]*lazyMode{ModeHongguo: {mode: ModeHongguo, a: a}}}
	a.load = func(_ int, q FeedQuery) (FeedPage, error) {
		group := FilterGroup{Key: "content", Options: []FilterOption{{Value: "series"}, {Value: "comic"}}}
		if q.Filter.Get("content") == "comic" {
			group = FilterGroup{Key: "board", Options: []FilterOption{{Value: "hot"}, {Value: "hot"}}}
		}
		return FeedPage{Items: []MediaCard{{Source: ModeHongguo, ID: "1"}}, Filters: []FilterGroup{group}}, nil
	}
	catalogPage(t, e, a, FeedQuery{Channel: "rank"}, "prefer")
	catalogPage(t, e, a, FeedQuery{Channel: "rank", Filter: url.Values{"content": {"comic"}}}, "prefer")
	result, err := c.catalogWarmup(httptest.NewRequest("GET", "/catalog/warmup?stage=boards", nil))
	jobs := result.([]filteredJob)
	if err != nil || len(jobs) != 1 || jobs[0].Filter["content"] != "comic" || jobs[0].Filter["board"] != "hot" || a.feeds.Load() != 2 {
		t.Fatal(jobs, err)
	}
}

func TestWarmSlotPerPlatform(t *testing.T) {
	e := &env{}
	release, err := e.warmSlot(t.Context(), ModeBili)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	other, err := e.warmSlot(ctx, ModeYouTube)
	if err != nil {
		t.Fatal("other platform blocked", err)
	}
	defer other()
	wait, stop := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stop()
	if _, err := e.warmSlot(wait, ModeBili); err != context.DeadlineExceeded {
		t.Fatal("second same-platform request did not wait", err)
	}
	release()
	next, err := e.warmSlot(ctx, ModeBili)
	if err != nil {
		t.Fatal("cancelled waiter held the slot", err)
	}
	next()
}

func TestWarmCatalogPartsInline(t *testing.T) {
	ctx, cancel := context.WithCancel(assetcache.Speculative(t.Context()))
	defer cancel()
	var wg sync.WaitGroup
	done := make(chan bool, 1)
	catalogPart(ctx, &wg, func() { done <- true })
	select {
	case <-done:
	default:
		t.Fatal("nested list scheduled asynchronously")
	}
	cancel()
	catalogPart(ctx, &wg, func() { t.Error("cancelled request still ran") })
	wg.Wait()
}

func TestWarmAllBiliRankingSnapshots(t *testing.T) {
	dir := t.TempDir()
	e := catalogEnv(t, dir)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			fmt.Fprint(w, `{"code":0,"data":{"b_3":"test"}}`)
		case "/x/web-interface/nav":
			fmt.Fprint(w, `{"code":-101,"data":{"wbi_img":{"img_url":"https://example.org/0123456789abcdef0123456789abcdef.png","sub_url":"https://example.org/abcdef0123456789abcdef0123456789.png"}}}`)
		case "/x/web-interface/ranking/v2":
			if calls.Add(1) == 1 {
				fmt.Fprint(w, `{"code":-352}`)
				return
			}
			fmt.Fprintf(w, `{"code":0,"data":{"list":[{"bvid":"BV%s","title":"board"}]}}`, r.URL.Query().Get("rid"))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	svc := bili.New(bili.Config{BaseURL: srv.URL, HTTPClient: srv.Client(), ProfileDir: t.TempDir()})
	b := &biliMode{e: e, svc: svc}
	ctx := assetcache.Speculative(t.Context())
	for _, rid := range []string{"-1", "00", "bogus", "999999"} {
		if _, err := b.Feed(ctx, FeedQuery{Channel: biliChHot, Filter: url.Values{"rid": {rid}}}); err == nil {
			t.Fatalf("accepted %s", rid)
		}
	}
	for _, board := range bili.RankCategories {
		q := FeedQuery{Channel: biliChHot, Filter: url.Values{"rid": {strconv.Itoa(board.ID)}}}
		if _, err := e.cachedFeed(ctx, ModeBili, b, q, "save", "prefer"); err == nil {
			t.Fatal("challenge or pause treated as a hit")
		}
	}
	if calls.Load() != 1 || e.catalog.disk.Stats().Writes != 0 || time.Until(b.rankWarmAfter) < 14*time.Minute {
		t.Fatal("challenge did not stop after a single request", calls.Load())
	}
	// Model a new sweep after expiry, with fresh results for every board.
	b.rankWarmAfter = time.Time{}
	for _, board := range bili.RankCategories {
		id := strconv.Itoa(board.ID)
		q := FeedQuery{Channel: biliChHot, Filter: url.Values{"rid": {id}}}
		if _, err := e.cachedFeed(ctx, ModeBili, b, q, "save", "prefer"); err != nil {
			t.Fatal(err)
		}
	}
	e.catalog.disk.Close()
	e = catalogEnv(t, dir)
	b.e = e
	b.rankWarmAfter = time.Now().Add(15 * time.Minute)
	for _, board := range bili.RankCategories {
		id := strconv.Itoa(board.ID)
		q := FeedQuery{Channel: biliChHot, Filter: url.Values{"rid": {id}}}
		page, err := e.cachedFeed(ctx, ModeBili, b, q, "read", "")
		if err != nil || len(page.Items) != 1 || page.Items[0].ID != "BV"+id || !page.WarmFresh {
			t.Fatalf("rid %s: %+v %v", id, page, err)
		}
	}
	if int(calls.Load()) != 1+len(bili.RankCategories) || e.catalog.disk.Stats().Writes != 0 {
		t.Fatal("readback network or disk write", calls.Load())
	}
}
