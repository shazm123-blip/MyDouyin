package core

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/hg"
)

type hgFirstFixture struct {
	hg.Service
	feed   func(context.Context) (hg.Page[hg.Series], error)
	filter func(context.Context, string) (hg.Page[hg.Series], error)
}

func (f hgFirstFixture) Discover(ctx context.Context, _, _ string) (hg.Page[hg.Series], error) {
	return f.feed(ctx)
}
func (f hgFirstFixture) ShortFilter(ctx context.Context, genre string, _ map[string]string, _ string) (hg.Page[hg.Series], error) {
	return f.filter(ctx, genre)
}

func TestHongguoFirstStable(t *testing.T) {
	for _, accepted := range []bool{true, false} {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		shown := make(chan struct{})
		f := hgFirstFixture{
			filter: func(ctx context.Context, genre string) (hg.Page[hg.Series], error) {
				rows := []hg.Series{{ID: "x", Title: "upcoming", CoverURL: "a", ReleaseStatus: hg.ReleaseUpcoming}, {ID: "invalid"}}
				for _, id := range []string{"a", "a", "b", "c", "d"} {
					rows = append(rows, hg.Series{ID: id, Title: id, CoverURL: "cover"})
				}
				return hg.Page[hg.Series]{Items: rows, Cursor: "wrong"}, nil
			},
			feed: func(ctx context.Context) (hg.Page[hg.Series], error) {
				select {
				case <-ctx.Done():
					return hg.Page[hg.Series]{}, ctx.Err()
				case <-shown:
				}
				return hg.Page[hg.Series]{Items: []hg.Series{{ID: "b", Title: "fresh"}, {ID: "z"}}, Cursor: "main", HasMore: true}, nil
			},
		}
		var observed []hg.Series
		p, err := firstHongguo(ctx, f, "推荐", "short_play", func(rows []hg.Series, source string) bool {
			if source != "catalog" {
				t.Error(source)
			}
			observed = rows
			close(shown)
			return accepted
		}, 0)
		cancel()
		if err != nil || len(observed) != 3 || observed[0].ID != "a" || observed[1].Title != "b" || observed[2].ID != "c" || p.Cursor != "main" || !p.HasMore {
			t.Fatal("invalid early or final page", err, p)
		}
		if accepted && (len(p.Items) != 4 || p.Items[0].ID != "a" || p.Items[1].Title != "fresh" || p.Items[3].ID != "z") {
			t.Fatal("unstable rows", p)
		}
		if !accepted && (len(p.Items) != 2 || p.Items[0].ID != "b") {
			t.Fatal("rejected preview leaked")
		}
	}
}

func TestHongguoFirstNoLatePreview(t *testing.T) {
	started, done := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	f := hgFirstFixture{
		filter: func(ctx context.Context, genre string) (hg.Page[hg.Series], error) {
			close(started)
			<-ctx.Done()
			close(done)
			return hg.Page[hg.Series]{Items: []hg.Series{{ID: "late", Title: "late", CoverURL: "cover"}}}, nil
		},
		feed: func(ctx context.Context) (hg.Page[hg.Series], error) {
			select {
			case <-started:
			case <-ctx.Done():
			}
			return hg.Page[hg.Series]{}, context.DeadlineExceeded
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err := firstHongguo(ctx, f, "漫剧", "comic_series", func([]hg.Series, string) bool { calls.Add(1); return true }, 0)
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("side request not canceled")
	}
	if !errors.Is(err, context.DeadlineExceeded) || calls.Load() != 0 {
		t.Fatal(err, calls.Load())
	}
}

func TestHongguoFirstSkipsUnrelatedRequests(t *testing.T) {
	var unexpected atomic.Int32
	f := hgFirstFixture{
		filter: func(context.Context, string) (hg.Page[hg.Series], error) {
			unexpected.Add(1)
			return hg.Page[hg.Series]{}, nil
		},
		feed: func(ctx context.Context) (hg.Page[hg.Series], error) {
			select {
			case <-time.After(180 * time.Millisecond):
			case <-ctx.Done():
			}
			return hg.Page[hg.Series]{}, nil
		},
	}
	for _, tc := range []struct {
		ch, cursor      string
		signed, enabled bool
	}{
		{"推荐", "next", false, true}, {"真人剧", "", false, true}, {"推荐", "", true, true}, {"推荐", "", false, false},
	} {
		t.Run(tc.ch, func(t *testing.T) {
			t.Parallel()
			account := &fakeHGSyncAccount{}
			account.signedIn.Store(tc.signed)
			h := &hongguoMode{svc: f, acct: account}
			ctx := context.WithValue(t.Context(), hgFirstKey{}, hgFirstRequest{supplement: tc.enabled})
			_, err := h.discover(ctx, tc.ch, tc.cursor)
			if err != nil || unexpected.Load() != 0 {
				t.Fatal(err, unexpected.Load())
			}
		})
	}
}

type hgHomeFixture struct {
	hgFirstFixture
	home func(context.Context) ([]hg.Series, error)
}

func (f hgHomeFixture) HomePreview(ctx context.Context) ([]hg.Series, error) { return f.home(ctx) }

func TestHongguoFirstPublicAndFallback(t *testing.T) {
	for _, tc := range []struct {
		name, stage     string
		preload, broken bool
	}{
		{"cold", "home", false, false}, {"preload", "home", true, false}, {"fallback", "catalog", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			shown := make(chan struct{})
			var fallback atomic.Int32
			f := hgHomeFixture{
				home: func(web context.Context) ([]hg.Series, error) {
					if d, ok := web.Deadline(); !ok || time.Until(d) > time.Second {
						t.Error("missing home deadline")
					}
					if tc.broken {
						return nil, errors.New("no home")
					}
					return []hg.Series{{ID: "a", Title: "early", CoverURL: "cover"}}, nil
				},
				hgFirstFixture: hgFirstFixture{
					filter: func(context.Context, string) (hg.Page[hg.Series], error) {
						fallback.Add(1)
						return hg.Page[hg.Series]{Items: []hg.Series{{ID: "a", Title: "backup", CoverURL: "cover"}}}, nil
					},
					feed: func(ctx context.Context) (hg.Page[hg.Series], error) {
						select {
						case <-ctx.Done():
							return hg.Page[hg.Series]{}, ctx.Err()
						case <-shown:
						}
						return hg.Page[hg.Series]{Items: []hg.Series{{ID: "b"}, {ID: "a", Title: "main"}}, HasMore: true, Cursor: "next"}, nil
					},
				},
			}
			h := &hongguoMode{svc: f}
			ctx = context.WithValue(ctx, hgFirstKey{}, hgFirstRequest{supplement: !tc.preload, preloadHome: tc.preload, show: func(rows []hg.Series, stage string) bool {
				if len(rows) != 1 || rows[0].ID != "a" || stage != tc.stage {
					t.Error("bad first batch", stage)
				}
				close(shown)
				return true
			}})
			page, err := h.discover(ctx, "推荐", "")
			if err != nil || len(page.Items) != 2 || page.Items[0].Title != "main" || page.Items[1].ID != "b" || page.Cursor != "next" || !page.HasMore || tc.broken != (fallback.Load() == 1) {
				t.Fatal("main page changed", err, page)
			}
		})
	}
}

func TestHongguoFirstHomeCancellation(t *testing.T) {
	started, done := make(chan struct{}), make(chan struct{})
	f := hgHomeFixture{
		home: func(ctx context.Context) ([]hg.Series, error) {
			close(started)
			<-ctx.Done()
			close(done)
			return nil, ctx.Err()
		},
		hgFirstFixture: hgFirstFixture{
			filter: func(context.Context, string) (hg.Page[hg.Series], error) {
				t.Error("late fallback")
				return hg.Page[hg.Series]{}, nil
			},
			feed: func(ctx context.Context) (hg.Page[hg.Series], error) {
				select {
				case <-ctx.Done():
				case <-started:
				}
				return hg.Page[hg.Series]{}, errors.New("upstream unavailable")
			},
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	_, err := firstHongguo(ctx, f, "推荐", "short_play", func([]hg.Series, string) bool { t.Error("late event"); return false }, 0)
	if err == nil {
		t.Fatal("upstream failure hidden")
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("leaked home request")
	}
}

func TestHongguoFirstExpandedOrder(t *testing.T) {
	home := []hg.Series{{ID: "a", Title: "early"}, {ID: "b"}}
	tab := []hg.Series{{ID: "b", Title: "tab"}, {ID: "new"}, {ID: "dropped"}}
	visible := mergeHongguoRows(slices.Clone(home), tab)
	live := []hg.Series{{ID: "unseen"}, {ID: "new", Title: "latest"}, {ID: "b", Title: "updated"}, {ID: "unseen"}}
	got := orderHongguoRows(visible, mergeHongguoRows(home, live))
	want := []hg.Series{{ID: "a", Title: "early"}, {ID: "b", Title: "updated"}, {ID: "new", Title: "latest"}, {ID: "unseen"}}
	if !reflect.DeepEqual(got, want) || len(visible) != 4 || visible[1].Title != "tab" {
		t.Fatal("prefix, stale card or metadata", got, visible)
	}
}
