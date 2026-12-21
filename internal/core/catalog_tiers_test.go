package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/assetcache"
)

func tierLoad(ctx context.Context, s *catalogCache, key string, p FeedPage, force bool, publish func(context.Context, FeedPage, []byte), pack func(FeedPage) *sharedFeed) (FeedPage, error) {
	return catalogLoadModeCtx(ctx, s, ModeBili, key, func() time.Duration { return time.Hour }, force, func() bool { return true },
		func() (FeedPage, error) { return p, nil }, func(FeedPage) bool { return true }, publish, pack)
}

func TestCatalogPrefetchAdmission(t *testing.T) {
	for _, scenario := range []string{"slots", "bytes", "boundary", "expired", "late-fill", "foreground", "invalidated"} {
		t.Run(scenario, func(t *testing.T) {
			s := catalogEnv(t, t.TempDir()).catalog
			now := time.Now()
			s.now = func() time.Time { return now }
			ctx := assetcache.Speculative(t.Context())
			page := FeedPage{Items: []MediaCard{{Source: ModeBili, ID: "id"}}}
			blob, _ := json.Marshal(page)
			wantPack, wantSave, wantPublish := true, true, true
			fill := func() {
				for i := range catalogSlots - 6 {
					s.putLocked(fmt.Sprint(i), []byte("{}"), time.Minute, nil)
				}
			}
			switch scenario {
			case "slots":
				fill()
				wantPack, wantSave = false, false
			case "bytes", "boundary":
				s.limit = 10 * len(blob)
				size := 7 * len(blob)
				if scenario == "bytes" {
					size++
					wantPack, wantSave = false, false
				}
				s.putLocked("bulk", make([]byte, size), time.Minute, nil)
			case "expired":
				fill()
			case "foreground":
				fill()
				ctx = t.Context()
			case "late-fill":
				wantSave = false
			case "invalidated":
				wantPack, wantSave, wantPublish = false, false, false
			}
			packed, published := false, false
			_, err := catalogLoadModeCtx(ctx, s, ModeBili, "new", func() time.Duration { return time.Hour }, false, func() bool { return true },
				func() (FeedPage, error) {
					if scenario == "expired" {
						now = now.Add(time.Minute)
					}
					if scenario == "invalidated" {
						s.resetMode(ModeBili)
					}
					return page, nil
				}, func(FeedPage) bool { return true },
				func(ctx context.Context, p FeedPage, b []byte) { published = len(b) == len(blob) },
				func(p FeedPage) *sharedFeed {
					packed = true
					if scenario == "late-fill" {
						s.mu.Lock()
						fill()
						s.mu.Unlock()
					}
					return shareFeed(t.Name(), p)
				})
			_, saved := s.entries["new"]
			if (err != nil && !(scenario == "invalidated" && errors.Is(err, context.Canceled))) || packed != wantPack || published != wantPublish || saved != wantSave {
				t.Fatalf("pack=%v saved=%v published=%v err=%v", packed, saved, published, err)
			}
		})
	}
}

func TestCatalogPrefetchLateForeground(t *testing.T) {
	s := catalogEnv(t, t.TempDir()).catalog
	for i := range catalogSlots - 6 {
		s.putLocked(fmt.Sprint(i), []byte("{}"), time.Hour, nil)
	}
	page := FeedPage{Items: []MediaCard{{ID: "visible"}}}
	// The first TTL check happens under mu. Hold the publication lock so
	// the foreground waiter can join after that check but before commit.
	ready := make(chan struct{})
	signal := sync.OnceFunc(func() { close(ready) })
	resume := sync.OnceFunc(s.beginPublication(ModeBili))
	defer resume()
	owner, waiter := make(chan error, 1), make(chan error, 1)
	joined := make(chan struct{})
	ctx := context.WithValue(assetcache.Speculative(t.Context()), promoteCatalogKey{}, joined)
	var packed, foreground atomic.Bool
	go func() {
		_, err := catalogLoadModeCtx(ctx, s, ModeBili, "join", func() time.Duration {
			signal()
			return time.Hour
		}, false, func() bool { return true }, func() (FeedPage, error) { return page, nil }, func(FeedPage) bool { return true },
			func(ctx context.Context, _ FeedPage, _ []byte) { foreground.Store(!assetcache.IsSpeculative(ctx)) },
			func(p FeedPage) *sharedFeed { packed.Store(true); return shareFeed(t.Name(), p) })
		owner <- err
	}()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("owner not at publication")
	}
	go func() {
		p, err := tierLoad(t.Context(), s, "join", FeedPage{}, false, nil, nil)
		if err == nil && !reflect.DeepEqual(p, page) {
			err = errors.New("lost response")
		}
		waiter <- err
	}()
	select {
	case <-joined:
	case <-time.After(3 * time.Second):
		resume()
		t.Fatal("foreground failed to join")
	}
	resume()
	if err := <-owner; err != nil {
		t.Fatal(err)
	}
	if err := <-waiter; err != nil {
		t.Fatal(err)
	}
	entry := s.entries["join"]
	if packed.Load() || !foreground.Load() || entry.page != nil || len(entry.data) == 0 {
		t.Fatal("failed to admit encoded foreground response")
	}
}

func TestCatalogTieredStorage(t *testing.T) {
	s := catalogEnv(t, t.TempDir()).catalog
	namespace := t.TempDir()
	s.limit = 5 * templateBytes * 3
	clock := time.Now()
	s.now = func() time.Time { return clock }
	load := func(ctx context.Context, key, id string, structured bool) FeedPage {
		t.Helper()
		clock = clock.Add(time.Second)
		c := MediaCard{ID: id, Source: ModeBili, Ref: 9223372036854775806, Extra: map[string]any{
			"i": 17, "id": int64(9223372036854775806), "u": uint64(18446744073709551614), "duration": 1.5, "raw": json.Number("9223372036854775805"), "flag": true, "k": "tag",
		}}
		if structured {
			c.Extra["tags"] = []string{"one", "two"}
		}
		p := FeedPage{Hero: &c, Items: []MediaCard{c}, Shelves: []Shelf{{ID: "s", Items: []MediaCard{c}}}, NextCursor: "private"}
		hit, err := tierLoad(ctx, s, key, p, false, nil, func(p FeedPage) *sharedFeed { return shareFeed(namespace, p) })
		if err != nil || !reflect.DeepEqual(p, hit) {
			t.Fatalf("%s mismatch %#v %v", key, hit, err)
		}
		return hit
	}
	bg := assetcache.Speculative(t.Context())
	for _, key := range []string{"a", "b", "c", "d"} {
		load(bg, key, key, false)
	}
	if s.entries["a"].page == nil || s.entries["d"].page != nil || len(s.entries["d"].data) == 0 {
		t.Fatal("unexpected cold admission")
	}
	load(bg, "share", "b", false)
	if b, shared := s.entries["b"].page, s.entries["share"].page; b == nil || shared == nil || shared.items[0].card != b.items[0].card || s.entries["share"].data != nil {
		t.Fatal("duplicate page failed to share templates at quota")
	}
	load(bg, "d", "d", false)
	original := s.entries["d"]
	hit := load(t.Context(), "d", "d", false)
	hit.Hero.Extra["k"] = "changed"
	hit.Items[0].Extra["id"] = 0
	hit.Shelves[0].Items[0].Title = "oops"
	if s.entries["d"].page != nil {
		t.Fatal("one scan should not promote")
	}
	load(t.Context(), "d", "d", false)
	hot := s.entries["d"]
	if s.entries["a"].page != nil || hot.page == nil || hot.until != original.until || hot.revision != original.revision {
		t.Fatal("promotion failed or renewed lifetime")
	}
	load(t.Context(), "d", "d", false)
	load(bg, "typed", "typed", true)
	if s.entries["typed"].page == nil {
		t.Fatal("typed extras must survive compact admission")
	}
	load(t.Context(), "typed", "typed", true)
	if st := s.metrics(); st.CompactHits != 3 || st.TemplateHits != 2 || st.SharedTemplates == 0 || st.NewTemplates == 0 || st.RepeatHits != 2 || st.Misses != 6 {
		t.Fatalf("unexpected metrics %+v", st)
	}
	s.trim()
	if s.metrics().Bytes != 0 || s.templateRoomLocked() != 3 {
		t.Fatal("trim leaked tier budget")
	}
}

func TestCatalogPromotionCannotReplaceNewPage(t *testing.T) {
	for _, action := range []string{"refresh", "reset", "expire", "cancel"} {
		t.Run(action, func(t *testing.T) {
			s := catalogEnv(t, t.TempDir()).catalog
			now := time.Now()
			s.now = func() time.Time { return now }
			p := FeedPage{Items: []MediaCard{{ID: "old"}}}
			raw, _ := json.Marshal(p)
			s.putModeLocked(ModeBili, "key", raw, time.Minute, nil)
			s.touchLocked("key", s.entries["key"], now)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			_, err := tierLoad(ctx, s, "key", p, false, nil, func(old FeedPage) *sharedFeed {
				switch action {
				case "refresh":
					_, err := tierLoad(t.Context(), s, "key", FeedPage{Items: []MediaCard{{ID: "new"}}}, true, nil, nil)
					if err != nil {
						t.Fatal(err)
					}
				case "reset":
					s.resetMode(ModeBili)
				case "expire":
					now = now.Add(time.Minute)
				case "cancel":
					cancel()
				}
				return shareFeed(t.Name(), old)
			})
			e, exists := s.entries["key"]
			if e.page != nil || e.promoting || (action == "reset" && exists) || (action == "cancel" && !errors.Is(err, context.Canceled)) {
				t.Fatalf("stale promotion published: %+v %v", e, err)
			}
			if action == "refresh" {
				var result FeedPage
				if e.decode(&result) != nil || result.Items[0].ID != "new" {
					t.Fatal("new entry overwritten")
				}
			}
		})
	}
}

func TestCatalogUnretainedTemplateIsCharged(t *testing.T) {
	ns := t.TempDir()
	p := FeedPage{Items: []MediaCard{{ID: "same"}}}
	discarded := shareFeed(ns, p)
	retry := shareFeed(ns, p)
	if discarded.items[0].card != retry.items[0].card || retry.created != 1 || retry.shared != 0 {
		t.Fatal("an unclaimed weak reference was counted as resident")
	}
}

func TestCatalogHighOverlapAvoidsDuplicateStorage(t *testing.T) {
	s := catalogEnv(t, t.TempDir()).catalog
	ns := t.TempDir()
	for i := range 4 {
		p := FeedPage{}
		for j := range 20 {
			id := fmt.Sprint(j)
			if j == 0 {
				id = fmt.Sprintf("page-%d", i)
			}
			p.Items = append(p.Items, MediaCard{ID: id})
		}
		key := fmt.Sprint(i)
		_, err := tierLoad(assetcache.Speculative(t.Context()), s, key, p, false, nil, func(p FeedPage) *sharedFeed { return shareFeed(ns, p) })
		if err != nil {
			t.Fatal(err)
		}
		e := s.entries[key]
		if e.page == nil || (i != 0 && (e.data != nil || e.page.created != 1 || e.page.shared != 19)) {
			t.Fatalf("page %d retained a duplicate encoding or lost sharing", i)
		}
	}
}

func TestCatalogOversizeTierSkipsRepeatPacking(t *testing.T) {
	s := catalogEnv(t, t.TempDir()).catalog
	s.limit = 5 * templateBytes
	ns := t.TempDir()
	p := FeedPage{Items: []MediaCard{{ID: "a"}, {ID: "b"}}}
	packs := 0
	for range 5 {
		hit, err := tierLoad(t.Context(), s, "oversize", p, false, nil, func(p FeedPage) *sharedFeed {
			packs++
			return shareFeed(ns, p)
		})
		if err != nil || !reflect.DeepEqual(hit, p) {
			t.Fatal(err)
		}
	}
	if packs != 1 || s.metrics().CompactHits != 4 || s.entries["oversize"].page != nil {
		t.Fatal("repacked page larger than tier")
	}
}
