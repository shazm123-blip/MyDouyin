package core

import (
	"bytes"
	"context"
	"image"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"douyin/internal/hub"
)

// TestPublicThumbnailProbe uses a disposable guest profile. Log only aggregate
// coverage and timings, never user data, request URLs or token-bearing errors.
func TestPublicThumbnailProbe(t *testing.T) {
	if os.Getenv("MYDOUYIN_THUMB_PROBE") != "1" {
		t.Skip("opt-in public thumbnail probe")
	}
	c := startCore(t, Config{EnabledModes: []Mode{ModeBili, ModeYouTube}, DisablePlugins: true, DisableWebView: true, PreserveEnv: true})
	for _, m := range []Mode{ModeBili, ModeYouTube} {
		t.Run(string(m), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			a, err := c.mode(m)
			if err != nil {
				t.Fatal("guest adapter unavailable")
			}
			page, err := a.Feed(ctx, FeedQuery{Channel: "home"})
			if err != nil {
				t.Fatal("guest feed unavailable")
			}
			var eligible []MediaCard
			var live int
			for _, card := range page.Items {
				if card.IsLive {
					live++
					continue
				}
				u, err := url.Parse(card.Cover)
				if err == nil && u.Query().Get("cache") == thumbnailStore {
					eligible = append(eligible, card)
				}
			}
			t.Logf("feed=%d eligible=%d live=%d other=%d", len(page.Items), len(eligible), live, len(page.Items)-len(eligible)-live)
			if len(eligible) == 0 {
				t.Fatal("no eligible video thumbnails")
			}
			read := func(raw string) ([]byte, time.Duration) {
				req := httptest.NewRequestWithContext(ctx, "GET", raw, nil)
				req.Header.Set("Authorization", "Bearer "+c.env.token)
				rec := httptest.NewRecorder()
				begin := time.Now()
				c.ServeEmbedded(rec, req)
				d := time.Since(begin)
				if rec.Code != 200 {
					t.Fatalf("thumbnail HTTP %d", rec.Code)
				}
				return rec.Body.Bytes(), d
			}
			for i, card := range eligible[:min(3, len(eligible))] {
				before := c.env.thumbnails.Stats()
				cold, d1 := read(card.Cover)
				history := c.itemCard(hub.Item{ID: card.ID, Source: hubSource(m), Cover: rawCover(card.Cover)})
				warm, d2 := read(history.Cover)
				after := c.env.thumbnails.Stats()
				t.Logf("sample=%d bytes=%d first=%s history=%s writes=%d hits=%d", i+1, len(cold), d1, d2, after.Writes-before.Writes, after.Hits-before.Hits)
				if !bytes.Equal(cold, warm) || after.Hits == before.Hits {
					t.Error("history did not reuse the same image")
				}
			}
			// Other endpoints may legitimately return a different crop, a newer
			// resource, or omit the sampled video. Report those separately.
			sample := eligible[0]
			check := func(name string, cards []MediaCard, err error) {
				if err != nil {
					t.Logf("%s unavailable", name)
					return
				}
				for _, card := range cards {
					if card.ID != sample.ID {
						continue
					}
					first, _ := url.Parse(sample.Cover)
					next, err := url.Parse(card.Cover)
					if err != nil || first.Query().Get("ck") != next.Query().Get("ck") {
						t.Logf("%s different artwork variant", name)
						return
					}
					before := c.env.thumbnails.Stats()
					_, d := read(card.Cover)
					if c.env.thumbnails.Stats().Hits != before.Hits+1 {
						t.Errorf("%s repeated fetch", name)
					}
					t.Logf("%s reused=%s", name, d)
					return
				}
				t.Logf("%s sample absent from first page", name)
			}
			detail, err := a.Detail(ctx, DetailQuery{ID: sample.ID, Extra: sample.Extra})
			check("detail", []MediaCard{detail.Card}, err)
			result, err := a.Search(ctx, sample.ID, "")
			check("search", result.Items, err)
			if sample.AuthorID != "" {
				author, err := a.Feed(ctx, FeedQuery{Channel: "author:" + sample.AuthorID})
				check("author", author.Items, err)
			} else {
				t.Log("author unavailable")
			}

		})
	}
}

// Exercise saved display and local-only URLs without relying on the live
// URL staying valid. Report only aggregates, never tokens or user data.
func TestPublicPosterProbe(t *testing.T) {
	if os.Getenv("MYDOUYIN_POSTER_PROBE") != "1" {
		t.Skip("opt-in guest poster probe")
	}
	modes := []Mode{ModeHongguo, ModeFanqie, ModeXimalaya, ModeBili, ModeYouTube}
	c := startCore(t, Config{EnabledModes: modes, DisablePlugins: true, DisableWebView: true, PreserveEnv: true})
	for _, m := range modes {
		t.Run(string(m), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			a, err := c.mode(m)
			if err != nil {
				t.Fatal("adapter unavailable")
			}
			channel := "home"
			if m == ModeHongguo || m == ModeFanqie {
				channel = "discover"
			}
			p, err := a.Feed(ctx, FeedQuery{Channel: channel})
			if err != nil {
				t.Fatal("feed unavailable")
			}
			cards := p.Items
			for _, s := range p.Shelves {
				cards = append(cards, s.Items...)
			}
			saved := make([]MediaCard, 0, 6)
			for _, card := range cards {
				u, _ := url.Parse(card.Cover)
				if u == nil || u.Query().Get("cache") != thumbnailStore || card.IsLive || card.Source != m {
					continue
				}
				saved = append(saved, card)
				if len(saved) == 6 {
					break
				}
			}
			if len(saved) == 0 {
				t.Fatal("no eligible posters")
			}
			before := c.env.thumbnails.Stats()
			read := func(raw string) []byte {
				req := httptest.NewRequestWithContext(ctx, "GET", raw, nil)
				req.Header.Set("Authorization", "Bearer "+c.env.token)
				rec := httptest.NewRecorder()
				c.ServeEmbedded(rec, req)
				if rec.Code != 200 {
					t.Fatalf("HTTP %d", rec.Code)
				}
				return rec.Body.Bytes()
			}
			for _, card := range saved {
				first := read(card.Cover)
				cfg, _, _ := image.DecodeConfig(bytes.NewReader(first))
				t.Logf("size=%dx%d kind=%s", cfg.Width, cfg.Height, hgImageType(first))
				page := FeedPage{Items: previewCards(m, []MediaCard{card}, 1)}
				if len(page.Items) != 1 {
					t.Fatal("missing preview")
				}
				local := c.env.bindPreview(page).Items[0].Cover
				display := c.env.displaySnapshot(page).Items[0].Cover
				if !bytes.Equal(first, read(local)) || !bytes.Equal(first, read(display)) {
					t.Fatal("poster mismatch")
				}
			}
			after := c.env.thumbnails.Stats()
			t.Logf("samples=%d fetches=%d writes=%d local hits=%d", len(saved), after.Fetches-before.Fetches, after.Writes-before.Writes, after.Hits-before.Hits)
			if int(after.Writes-before.Writes) > len(saved) || int(after.Hits-before.Hits) < len(saved)*2 {
				t.Fail()
			}
		})
	}
}
