package hg

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/beilunyang/openhongguo/adapters/memstore"
	"github.com/beilunyang/openhongguo/sdk"
)

type discoverReplay struct {
	bodies  map[string][]byte
	compact bool
}

func (r discoverReplay) Do(_ context.Context, q *sdk.Request) (*sdk.Response, error) {
	u, err := url.Parse(q.URL)
	if err != nil {
		return nil, err
	}
	body := r.bodies[u.Path]
	if len(body) == 0 {
		return nil, errors.New("unexpected SDK call")
	}
	if r.compact {
		body = compactDiscoverBody(u.Path, body)
	}
	return &sdk.Response{StatusCode: 200, Body: body}, nil
}

func replayClient(t testing.TB, replay discoverReplay) *sdk.Client {
	t.Helper()
	store := memstore.New()
	if err := store.Save(t.Context(), &sdk.DeviceProfile{DeviceID: "7100000000000001", InstallID: "7200000000000001", TTReq: "guest"}); err != nil {
		t.Fatal(err)
	}
	sc, err := sdk.NewClient(sdk.Options{Transport: replay, ProfileStore: store, DeviceResets: new(int)})
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

func discoverFixture() map[string][]byte {
	episode := `{"extra":"` + strings.Repeat("a", 40<<10) + `","title":"[]\",}","nested":[1,{"video_list":[1]}]}`
	list := `[` + episode + "," + episode + `]`
	tab := `{"code":0,"data":{"tab_item":[{"tab_type":16,"session_id":"session","client_template":7,"cell_data":[{"cell_id_str":"7100000000000301","show_type":407,"cell_data":[{"video_data":{"series_id":7100000000000000001,"video_detail":{"series_title":"甲","series_cover":"cover","video_list":` + list + `}}}]}]}]}}`
	cell := `{"code":0,"data":{"has_more":true,"next_offset":6,"session_id":"second","cell_view":{"cell_data":[{"video_data":[{"series_id":"7100000000000000002","video_detail":{"series_title":"乙","episode_cnt":100,"video_list":` + list + `}},{"series_id":"7100000000000000003","video_detail":{"series_title":"丙","video_list":` + list + `}}]}]}}}`
	return map[string][]byte{mallTabPath: []byte(tab), mallChangePath: []byte(cell)}
}

func TestDiscoverCompaction(t *testing.T) {
	bodies := discoverFixture()
	for path, body := range bodies {
		compact := compactDiscoverBody(path, body)
		if len(compact) >= 1024 || !bytes.Contains(compact, []byte("[null,null]")) {
			t.Fatal("large list retained", path, len(compact))
		}
		for _, other := range []string{"/novel/player/video_detail/v1/", mallTabPath + "/", "/other"} {
			if !bytes.Equal(body, compactDiscoverBody(other, body)) {
				t.Fatal("unrelated call changed")
			}
		}
		invalid := body[:len(body)-1]
		if !bytes.Equal(compactDiscoverBody(path, invalid), invalid) {
			t.Fatal("truncated response changed")
		}
	}
	opts := sdk.DiscoverOptions{Channel: "推荐"}
	full, e1 := replayClient(t, discoverReplay{bodies, false}).Discover(t.Context(), opts)
	got, e2 := replayClient(t, discoverReplay{bodies, true}).Discover(t.Context(), opts)
	if e1 != nil || e2 != nil || !reflect.DeepEqual(got, full) || len(got.Items) != 3 || got.Cursor == "" || !got.HasMore || got.Items[0].EpisodeCount != 2 || got.Items[1].EpisodeCount != 100 || got.Items[2].EpisodeCount != 2 {
		t.Fatal("SDK cards or continuation changed", e1, e2)
	}
}

func TestDiscoverCompactionScope(t *testing.T) {
	large := strings.Repeat("a", 67<<10)
	raw := []byte(`{"code":123,"video_list":["` + large + `"],"video_detail":{"video_list":null},"data":{"title":"video_list"}}`)
	if !bytes.Equal(raw, compactDiscoverBody(mallTabPath, raw)) {
		t.Fatal("unrelated list changed")
	}
}

func TestDiscoverWaitBudget(t *testing.T) {
	w := &discoverWait{limit: 3400 * time.Millisecond}
	if w.headers("/other", 9*time.Second) != 0 || w.headers(mallTabPath, 9*time.Second) != w.limit || w.headers(mallTabPath, 9*time.Second) != 0 || w.headers(mallChangePath, 5*time.Second) != 0 {
		t.Fatal("unbounded retry or insufficient time")
	}
	w = &discoverWait{limit: 3400 * time.Millisecond}
	if w.headers(mallChangePath, 5900*time.Millisecond) != 3200*time.Millisecond || w.headers(mallChangePath, 6500*time.Millisecond) != 0 {
		t.Fatal("bad change budget")
	}
}

func TestDiscoverWaitRecovery(t *testing.T) {
	for _, stage := range []string{mallTabPath, mallChangePath} {
		t.Run(stage, func(t *testing.T) {
			bodies := discoverFixture()
			attempts := 0
			tr := &rawHTTPTransport{client: &http.Client{Transport: homeTransport(func(req *http.Request) (*http.Response, error) {
				path := req.URL.Path
				if path == stage {
					attempts++
					if attempts == 1 {
						<-req.Context().Done()
						return nil, req.Context().Err()
					}
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(bodies[path])), ContentLength: int64(len(bodies[path]))}, nil
			})}}
			store := memstore.New()
			if err := store.Save(t.Context(), &sdk.DeviceProfile{DeviceID: "7100000000000001", InstallID: "7200000000000001", TTReq: "guest"}); err != nil {
				t.Fatal(err)
			}
			sc, err := sdk.NewClient(sdk.Options{Transport: tr, ProfileStore: store, RetryAttempts: 2})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			ctx = context.WithValue(ctx, discoverWaitKey{}, &discoverWait{limit: 15 * time.Millisecond})
			p, err := sc.Discover(ctx, sdk.DiscoverOptions{Channel: "推荐"})
			if err != nil || attempts != 2 || p.Cursor == "" || len(p.Items) != 3 {
				t.Fatal("SDK retry did not recover", attempts, err)
			}
		})
	}
}

// Keep real payloads in memory only. Run both decoders against the exact same
// tab and continuation, alternating order to include the compaction cost.
func TestDiscoverReplayProbe(t *testing.T) {
	if os.Getenv("MYDOUYIN_HG_REPLAY") != "1" {
		t.Skip("live SDK replay")
	}
	c, err := New(Config{ProfileDir: t.TempDir(), Direct: true})
	if err != nil {
		t.Fatal(err)
	}
	base := c.sdkHTTP.Transport
	defer c.CloseIdleConnections()
	defer func() { c.sdkHTTP.Transport = base }()
	bodies := map[string][]byte{}
	c.sdkHTTP.Transport = homeTransport(func(req *http.Request) (*http.Response, error) {
		resp, err := base.RoundTrip(req)
		path := req.URL.Path
		if err != nil || resp.StatusCode != 200 || (path != mallTabPath && path != mallChangePath) {
			return resp, err
		}
		defer resp.Body.Close()
		data, err := readSDKBody(resp)
		if err != nil {
			return nil, err
		}
		bodies[path] = data
		resp.Body = io.NopCloser(bytes.NewReader(data))
		return resp, nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	live, err := c.Discover(ctx, "推荐", "")
	if err != nil || len(bodies) != 2 {
		t.Fatalf("network %T, replies %d", err, len(bodies))
	}
	clients := [2]*sdk.Client{replayClient(t, discoverReplay{bodies, false}), replayClient(t, discoverReplay{bodies, true})}
	var totals [2]time.Duration
	for i := range 6 {
		for j := range 2 {
			mode := (i + j) % 2
			st := time.Now()
			page, err := clients[mode].Discover(t.Context(), sdk.DiscoverOptions{Channel: "推荐"})
			elapsed := time.Since(st)
			if err != nil || !reflect.DeepEqual(mapSummaryPage(page), live) {
				t.Fatalf("replay mismatch in mode %d", mode)
			}
			if i > 0 {
				totals[mode] += elapsed
			}
		}
	}
	size, small := 0, 0
	for path, data := range bodies {
		size += len(data)
		small += len(compactDiscoverBody(path, data))
	}
	t.Logf("REPLAY,%d,%d,%d,%.2f,%.2f", size, small, len(live.Items), totals[0].Seconds()*200, totals[1].Seconds()*200)
}

func TestDiscoverWaitOnlyBeforeHeaders(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, discoverWaitKey{}, &discoverWait{limit: 15 * time.Millisecond})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.invalid"+mallTabPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	var sent context.Context
	tr := &rawHTTPTransport{client: &http.Client{Transport: homeTransport(func(req *http.Request) (*http.Response, error) {
		sent = req.Context()
		return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
	})}}
	resp, release, err := tr.send(req)
	defer release()
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	select {
	case <-sent.Done():
		t.Fatal("deadline cancelled streaming response")
	case <-time.After(35 * time.Millisecond):
	}
	cancel()
	select {
	case <-sent.Done():
	case <-time.After(time.Second):
		t.Fatal("lost parent cancellation")
	}
}

func TestDiscoverNextLiveProbe(t *testing.T) {
	if os.Getenv("MYDOUYIN_HG_NEXT") != "1" {
		t.Skip("live official continuation")
	}
	c, err := New(Config{ProfileDir: t.TempDir(), Direct: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(t.Context(), 16*time.Second)
	defer cancel()
	start := time.Now()
	page, err := c.Discover(ctx, "推荐", "")
	if err != nil || len(page.Items) == 0 || !page.HasMore || page.Cursor == "" {
		t.Fatalf("first page %T", err)
	}
	first := time.Since(start)
	start = time.Now()
	next, err := c.Discover(ctx, "推荐", page.Cursor)
	duration := time.Since(start)
	if err != nil || len(next.Items) == 0 || next.Cursor == page.Cursor {
		t.Fatalf("continuation %T", err)
	}
	seen := make(map[string]bool)
	for _, row := range page.Items {
		seen[row.ID] = true
	}
	added := 0
	for _, row := range next.Items {
		if row.ID != "" && row.Title != "" && !seen[row.ID] {
			added++
			seen[row.ID] = true
		}
	}
	t.Logf("HG_NEXT,%.2f,%d,%.2f,%d,%d", first.Seconds()*1000, len(page.Items), duration.Seconds()*1000, len(next.Items), added)
	if added == 0 {
		t.Fatal("no new cards")
	}
}
