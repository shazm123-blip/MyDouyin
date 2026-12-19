package core

import (
	"testing"
	"time"

	"douyin/internal/assetcache"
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
