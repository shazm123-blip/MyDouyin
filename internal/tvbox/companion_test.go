package tvbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// fakeCompanion mimics a remote companion T3 HTTP server.
type fakeCompanion struct {
	srv  *httptest.Server
	port int

	mu        sync.Mutex
	calls     []map[string]string
	cancels   []string
	resets    int
	shutdowns int
	cancelled chan string
}

func newFakeCompanion(t *testing.T) *fakeCompanion {
	t.Helper()
	f := &fakeCompanion{cancelled: make(chan string, 4)}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	u, _ := url.Parse(f.srv.URL)
	f.port, _ = strconv.Atoi(u.Port())
	return f
}

func (f *fakeCompanion) serve(w http.ResponseWriter, r *http.Request) {
	var body map[string]string
	if r.Method == http.MethodPost {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	f.mu.Lock()
	switch r.URL.Path {
	case "/spider/call":
		f.calls = append(f.calls, body)
	case "/spider/cancel":
		f.cancels = append(f.cancels, body["rpcId"])
	case "/spider/reset":
		f.resets++
	case "/shutdown":
		f.shutdowns++
	}
	f.mu.Unlock()

	switch r.URL.Path {
	case "/health":
		fmt.Fprintf(w, `{"status":"ok","version":"1.2.3","javaVersion":"21.0.5","port":%d}`, f.port)
	case "/spider/call":
		if body["siteKey"] == "slow" {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		}
		io.WriteString(w, spiderReplyFor(body))
	case "/spider/cancel":
		f.cancelled <- body["rpcId"]
		io.WriteString(w, `{"code":0}`)
	default:
		io.WriteString(w, `{"code":0}`)
	}
}

func (f *fakeCompanion) lastCall(method string) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.calls) - 1; i >= 0; i-- {
		if f.calls[i]["method"] == method {
			return f.calls[i]
		}
	}
	return nil
}

func (f *fakeCompanion) count(get func(*fakeCompanion) int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return get(f)
}

func okData(data string) string { return `{"code":0,"data":` + data + `}` }

func spiderReplyFor(req map[string]string) string {
	switch req["siteKey"] {
	case "broken":
		return `{"code":1,"error":"站点暂不可用","detail":"java.net.ConnectException: refused"}`
	case "login":
		return `{"code":2,"stage":"interaction","error":"站源需要先在弹出的窗口里完成操作（如扫码登录网盘）后才能继续"}`
	}
	switch req["method"] {
	case "homeContent":
		home := `{"class":[{"type_id":"1","type_name":"电影"},{"type_id":"2","type_name":"剧集"}],` +
			`"filters":{"1":[{"key":"year","name":"年份","value":[{"n":"2024","v":"2024"}]}]},"list":[]}`
		b, _ := json.Marshal(home)
		return okData(string(b))
	case "homeVideoContent":
		return okData(`{"list":[{"vod_id":"rec1","vod_name":"推荐片","vod_pic":"http://img.example/r.jpg"}]}`)
	case "categoryContent":
		return okData(`{"page":1,"pagecount":3,"list":[{"vod_id":"c1","vod_name":"分类片"}]}`)
	case "detailContent":
		if req["id"] == "disk" {
			return okData(`{"list":[{"vod_id":"disk","vod_name":"火旺",` +
				`"vod_play_from":"夸克原画#0102$$$夸克原画#0103$$$夸克智#0102$$$夸克智#0103$$$百度原画#0102",` +
				`"vod_play_url":"[1.13GB] E01.iso$q1#[1.71GB] E02.iso$q2#[1.71GB] E03.iso$q3$$$E01.iso$q4$$$E01.iso$t1$$$E01.iso$t4$$$E01.iso$b1"}]}`)
		}
		if req["id"] == "pending" {
			return okData(`{"list":[{"vod_id":"pending","vod_play_from":"夸克原画#0102$$$百度原画#0103","vod_play_url":""}]}`)
		}
		return okData(`{"list":[{"vod_id":"` + req["id"] + `","vod_name":"详情片","vod_play_from":"夸克$$$线路2",` +
			`"vod_play_url":"第1集$ep1#第2集$ep2$$$正片$ep3"}]}`)
	case "searchContent":
		return okData(`{"list":[{"vod_id":"s1","vod_name":"` + req["wd"] + `"}]}`)
	case "playerContent":
		return okData(`{"parse":0,"url":["原画","http://cdn.example/中文 路径/a.m3u8","标清","http://cdn.example/b.m3u8"],` +
			`"header":{"Referer":"http://ref.example/"},"subs":[{"url":"http://cdn.example/a.srt","name":"中字","format":"srt"}]}`)
	}
	return `{"code":1,"error":"unknown method"}`
}

func newCompanionClient(t *testing.T, cfg Config) *Client {
	t.Helper()
	c := New(cfg)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

var spiderSite = Site{
	Key: "wogg", Name: "玩偶", Type: SiteSpider, API: "csp_Wogg", Ext: `{"a":1}`,
	Jar: "http://jar.example/s.jar;md5;abc", Searchable: 1, Headers: map[string]string{"User-Agent": "okhttp"},
}

func TestCompanionExternalStatusLifecycle(t *testing.T) {
	c := newCompanionClient(t, Config{})
	if st := c.CompanionStatus(); st.Installed || st.Running || c.companionReady() {
		t.Fatalf("unconfigured companion should be idle: %+v", st)
	}
	if _, err := c.StartCompanion(context.Background()); !errors.Is(err, ErrUnsupportedType3) {
		t.Fatalf("StartCompanion without URL err = %v, want ErrUnsupportedType3", err)
	}

	fake := newFakeCompanion(t)
	st := c.ConfigureCompanion("/ignored/dir", "/ignored/java", fake.srv.URL+"/")
	if !st.Installed || st.Running || st.BaseURL != fake.srv.URL || !c.companionReady() {
		t.Fatalf("configured external companion = %+v", st)
	}
	st, err := c.StartCompanion(context.Background())
	if err != nil || !st.Running || st.Version != "1.2.3" || st.JavaVersion != "21.0.5" || st.Port != fake.port {
		t.Fatalf("StartCompanion = (%+v, %v)", st, err)
	}
	if err := c.StopCompanion(); err != nil || c.CompanionStatus().Running {
		t.Fatalf("StopCompanion = %v, status=%+v", err, c.CompanionStatus())
	}
	if fake.count(func(f *fakeCompanion) int { return f.shutdowns }) != 0 {
		t.Fatal("StopCompanion must never shut down an external companion")
	}
}

func TestCompanionLoadConfigType3(t *testing.T) {
	cfgJSON := `{"spider":"./jar/spider.jar;md5;abc","sites":[
		{"key":"wogg","name":"玩偶","type":3,"api":"csp_Wogg","searchable":1},
		{"key":"js","name":"JS","type":3,"api":"./lib/drpy2.min.js","ext":"./js/site.js","jar":"/own.jar;md5;def"},
		{"key":"py","name":"PY","type":3,"api":"py/x.py"},
		{"key":"hid","name":"隐藏","type":3,"api":"csp_X","hide":1},
		{"key":"cms","name":"CMS","type":1,"api":"https://cms.example/api.php/provide/vod"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, cfgJSON) }))
	defer srv.Close()
	ctx := context.Background()

	off := newCompanionClient(t, Config{})
	cfg, err := off.LoadConfig(ctx, srv.URL+"/cfg/sub.json", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Sites) != 1 || cfg.Diag.SkippedType3 != 4 || cfg.Diag.EnabledType3 != 0 || cfg.Diag.Hint == "" {
		t.Fatalf("not ready: sites %+v diag %+v", cfg.Sites, cfg.Diag)
	}

	on := newCompanionClient(t, Config{})
	on.ConfigureCompanion("", "", newFakeCompanion(t).srv.URL)
	cfg, err = on.LoadConfig(ctx, srv.URL+"/cfg/sub.json", "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Diag.EnabledType3 != 3 || cfg.Diag.SkippedType3 != 0 || len(cfg.Sites) != 4 || cfg.Diag.Hint != "" {
		t.Fatalf("ready: diag %+v sites %d", cfg.Diag, len(cfg.Sites))
	}
	want := map[string][2]string{
		"wogg": {"csp_Wogg", srv.URL + "/cfg/jar/spider.jar;md5;abc"},
		"js":   {srv.URL + "/cfg/lib/drpy2.min.js", srv.URL + "/own.jar;md5;def"},
		"py":   {srv.URL + "/cfg/py/x.py", srv.URL + "/cfg/jar/spider.jar;md5;abc"},
	}
	for _, s := range cfg.Sites[:3] {
		if w := want[s.Key]; s.Type != SiteSpider || s.API != w[0] || s.Jar != w[1] {
			t.Fatalf("%s: api %q jar %q, want %q", s.Key, s.API, s.Jar, w)
		}
	}
	if cfg.Sites[1].Ext != srv.URL+"/cfg/js/site.js" || !cfg.Sites[0].CanSearch() {
		t.Fatalf("js ext %q / wogg searchable %+v", cfg.Sites[1].Ext, cfg.Sites[0])
	}
}

func TestCompanionNetdiskDetail(t *testing.T) {
	fake := newFakeCompanion(t)
	c := newCompanionClient(t, Config{})
	c.ConfigureCompanion("", "", fake.srv.URL)
	ctx := context.Background()
	d, err := c.Detail(ctx, spiderSite, "disk")
	if err != nil || len(d.Routes) != 5 || len(d.Routes[0].Episodes) != 3 || d.Routes[0].Episodes[1].Name != "[1.71GB] E02.iso" {
		t.Fatalf("detail = %+v, %v", d, err)
	}
	if req := fake.lastCall("detailContent"); req["timeoutMs"] != "45000" {
		t.Fatalf("detail timeout too short for QR login: %v", req["timeoutMs"])
	}
	for i, flag := range []string{"夸克原画#0102", "夸克原画#0103", "夸克智#0102", "夸克智#0103", "百度原画#0102"} {
		r := d.Routes[i]
		if r.Flag != flag || len(r.Episodes) == 0 {
			t.Fatalf("route %d = %+v", i, r)
		}
	}
	if _, err := c.Play(ctx, spiderSite, d.Routes[0].Flag, d.Routes[0].Episodes[1].URL); err != nil {
		t.Fatal(err)
	}
	if req := fake.lastCall("playerContent"); req["flag"] != "夸克原画#0102" || req["id"] != "q2" {
		t.Fatalf("wrong player request: %v", req)
	}
	d, err = c.Detail(ctx, spiderSite, "pending")
	if err != nil || len(d.Routes) != 2 || d.Routes[1].Flag != "百度原画#0103" || len(d.Routes[0].Episodes) != 0 {
		t.Fatalf("missing pending routes: %+v, %v", d, err)
	}
}

func TestCompanionSpiderRPC(t *testing.T) {
	fake := newFakeCompanion(t)
	c := newCompanionClient(t, Config{})
	c.ConfigureCompanion("", "", fake.srv.URL)
	ctx := context.Background()

	home, err := c.Home(ctx, spiderSite)
	if err != nil {
		t.Fatal(err)
	}
	if len(home.Categories) != 2 || home.Categories[0].Filters[0].Options[0].Value != "2024" ||
		len(home.Items) != 1 || home.Items[0].Title != "推荐片" || home.Items[0].SiteKey != "wogg" {
		t.Fatalf("home = %+v", home)
	}
	call := fake.lastCall("homeContent")
	if call["siteKey"] != "wogg" || call["api"] != "csp_Wogg" || call["ext"] != `{"a":1}` || call["jar"] != spiderSite.Jar ||
		call["filter"] != "true" || call["rpcId"] == "" || call["timeoutMs"] != "90000" {
		t.Fatalf("homeContent request = %v", call)
	}
	if fake.lastCall("homeVideoContent") == nil {
		t.Fatal("empty homeContent list should fall back to homeVideoContent")
	}

	page, err := c.Category(ctx, spiderSite, "1", 2, map[string]string{"year": "2024"})
	if err != nil || len(page.Items) != 1 || !page.HasMore || page.PageCount != 3 {
		t.Fatalf("category = %+v, %v", page, err)
	}
	if call := fake.lastCall("categoryContent"); call["tid"] != "1" || call["pg"] != "2" || call["filter"] != "true" || call["extend"] != `{"year":"2024"}` || call["timeoutMs"] != "25000" {
		t.Fatalf("categoryContent request = %v", call)
	}

	det, err := c.Detail(ctx, spiderSite, "v/9")
	if err != nil || det.Vod.ID != "v/9" || len(det.Routes) != 2 || det.Routes[0].Flag != "夸克" || len(det.Routes[0].Episodes) != 2 {
		t.Fatalf("detail = %+v, %v", det, err)
	}

	res, err := c.Search(ctx, spiderSite, "繁花", 1)
	if err != nil || len(res.Items) != 1 || res.Items[0].Title != "繁花" {
		t.Fatalf("search = %+v, %v", res, err)
	}
	if call := fake.lastCall("searchContent"); call["wd"] != "繁花" || call["quick"] != "false" || call["pg"] != "1" {
		t.Fatalf("searchContent request = %v", call)
	}

	play, err := c.Play(ctx, spiderSite, "夸克", "ep1")
	if err != nil {
		t.Fatal(err)
	}
	if play.URL != "http://cdn.example/%E4%B8%AD%E6%96%87%20%E8%B7%AF%E5%BE%84/a.m3u8" || len(play.Streams) != 2 ||
		play.Streams[0].URL != play.URL || play.Streams[1].Label != "标清" ||
		play.Headers["Referer"] != "http://ref.example/" || play.Headers["User-Agent"] != "okhttp" ||
		len(play.Subs) != 1 || play.Subs[0].Name != "中字" {
		t.Fatalf("play = %+v", play)
	}
	if call := fake.lastCall("playerContent"); call["flag"] != "夸克" || call["id"] != "ep1" || call["timeoutMs"] != "45000" {
		t.Fatalf("playerContent request = %v", call)
	}

	if err := c.ResetCompanion(ctx); err != nil || fake.count(func(f *fakeCompanion) int { return f.resets }) != 1 {
		t.Fatalf("reset: %v", err)
	}
	st, err := c.StartCompanion(ctx)
	if err != nil || !st.Running || st.Version != "1.2.3" || st.JavaVersion != "21.0.5" || st.Port != fake.port {
		t.Fatalf("external start = %+v, %v", st, err)
	}
	if err := c.StopCompanion(); err != nil || c.CompanionStatus().Running || fake.count(func(f *fakeCompanion) int { return f.shutdowns }) != 0 {
		t.Fatal("stopping an external companion must not shut it down")
	}
}

func TestCompanionSearch(t *testing.T) {
	fake := newFakeCompanion(t)
	noSearch := spiderSite
	noSearch.Key, noSearch.Searchable = "nos", 0
	sites := []Site{spiderSite, noSearch}

	off := newCompanionClient(t, Config{})
	if _, err := off.Home(context.Background(), spiderSite); !errors.Is(err, ErrUnsupportedType3) {
		t.Fatalf("not ready Home err = %v", err)
	}
	if hits := off.SearchSites(context.Background(), sites, "x", nil); len(hits) != 0 {
		t.Fatalf("not ready search hits = %+v", hits)
	}

	on := newCompanionClient(t, Config{})
	on.ConfigureCompanion("", "", fake.srv.URL)
	hits := on.SearchSites(context.Background(), sites, "仙逆", nil)
	if len(hits) != 1 || hits[0].SiteKey != "wogg" || hits[0].Err != "" || len(hits[0].Items) != 1 {
		t.Fatalf("search hits = %+v", hits)
	}
}

func TestCompanionErrorsAndCancel(t *testing.T) {
	fake := newFakeCompanion(t)
	c := newCompanionClient(t, Config{})
	c.ConfigureCompanion("", "", fake.srv.URL)
	ctx := context.Background()

	broken := Site{Key: "broken", Name: "坏站", Type: SiteSpider, API: "csp_X"}
	_, err := c.Home(ctx, broken)
	if err == nil || !strings.Contains(err.Error(), "坏站") || !strings.Contains(err.Error(), "站点暂不可用") || !strings.Contains(err.Error(), "ConnectException") {
		t.Fatalf("code!=0 error = %v", err)
	}
	login := Site{Key: "login", Name: "网盘", Type: SiteSpider, API: "csp_Pan"}
	if _, err := c.Detail(ctx, login, "1"); err == nil || !strings.Contains(err.Error(), "交互") || !strings.Contains(err.Error(), "扫码登录") {
		t.Fatalf("interaction error = %v", err)
	}

	slow := Site{Key: "slow", Name: "慢站", Type: SiteSpider, API: "csp_Slow", Searchable: 1}
	sctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	_, err = c.Search(sctx, slow, "x", 1)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancelled search err = %v", err)
	}
	select {
	case id := <-fake.cancelled:
		if call := fake.lastCall("searchContent"); id == "" || call["rpcId"] != id {
			t.Fatalf("cancel rpcId %q, call %v", id, call)
		}
		if ms, _ := strconv.Atoi(fake.lastCall("searchContent")["timeoutMs"]); ms <= 0 || ms > 1000 {
			t.Fatalf("timeoutMs should follow the caller's deadline: %d", ms)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no /spider/cancel after ctx cancellation")
	}
}

func TestCompanionPendingInitRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCompanionClient(t, Config{})
		c.ConfigureCompanion("", "", "http://companion.test")
		site := Site{Key: "Douban", Name: "🍪┃片单┃精选", Type: SiteSpider, API: "csp_PianDan"}
		var calls []map[string]string
		ready := time.Now().Add(9 * time.Second)
		failure := `{"code":-1,"stage":"init","error":"站点暂不可用","detail":"站点组件尚未就绪，请稍后重试"}`
		c.companionHTTP().Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			status, data := http.StatusOK, `{"status":"ok"}`
			if r.URL.Path == "/spider/call" {
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					return nil, err
				}
				calls = append(calls, body)
				if time.Now().Before(ready) {
					status, data = http.StatusInternalServerError, failure
				} else {
					data = okData(`{"class":[{"type_id":"db_trend","type_name":"综合热榜"}],"list":[{"vod_id":"1","vod_name":"测试片"}]}`)
				}
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(data))}, nil
		})

		ctx := context.Background()
		home, err := c.Home(ctx, site)
		if err != nil || len(home.Categories) != 1 || home.Categories[0].ID != "db_trend" {
			t.Fatalf("cold catalog: %+v, %v", home, err)
		}
		if len(calls) < 2 || calls[0]["rpcId"] == calls[1]["rpcId"] || calls[0]["timeoutMs"] == calls[1]["timeoutMs"] {
			t.Fatalf("expected fresh RPCs sharing one timeout: %v", calls)
		}

		ready = time.Now().Add(time.Hour)
		for _, limit := range []time.Duration{companionCallTimeout, 500 * time.Millisecond} {
			calls = nil
			start := time.Now()
			callCtx := ctx
			if limit < companionCallTimeout {
				var cancel context.CancelFunc
				callCtx, cancel = context.WithTimeout(ctx, limit)
				defer cancel()
			}
			_, err := c.Home(callCtx, site)
			if err == nil || !strings.Contains(err.Error(), "尚未就绪") || time.Since(start) >= limit {
				t.Fatalf("pending after %s (limit %s): %v", time.Since(start), limit, err)
			}
		}

		calls = nil
		cancelCtx, cancel := context.WithCancel(ctx)
		time.AfterFunc(time.Second, cancel)
		if _, err := c.Home(cancelCtx, site); !errors.Is(err, context.Canceled) || len(calls) != 1 {
			t.Fatalf("cancelled pending: %v (%d calls)", err, len(calls))
		}

		calls = nil
		if _, err := c.Play(ctx, site, "f", "1"); err == nil || !strings.Contains(err.Error(), "尚未就绪") {
			t.Fatalf("play pending: %v", err)
		}
		failure = `{"code":-1,"stage":"call","error":"站点暂不可用","detail":"V2 error 4612"}`
		if _, err := c.Home(ctx, site); err == nil || !strings.Contains(err.Error(), "V2 error 4612") || len(calls) != 2 {
			t.Fatalf("permanent error: %v (%d calls)", err, len(calls))
		}
		calls = nil
		failure = `{"code":-1,"stage":"runtime_unsupported","error":"站点暂不可用","detail":"Fish 原生库版本尚未验证，无法解密配置"}`
		if _, err := c.Home(ctx, site); err == nil || !strings.Contains(err.Error(), "原生库版本尚未验证") || len(calls) != 1 {
			t.Fatalf("unsupported engine: %v (%d calls)", err, len(calls))
		}
	})
}
