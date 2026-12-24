package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"douyin/internal/yt"
)

// fakeYT is the YouTube a test plays against: one video, signed by
// whatever the test pairs or connects. Methods a test does not reach are
// the nil interface's and panic.
type fakeYT struct {
	yt.Service
	ws        *yt.WatchSession
	home      yt.PageSigning
	homeCalls int
}

func (f *fakeYT) HomeSigning(context.Context) (yt.PageSigning, error) {
	f.homeCalls++
	return f.home, nil
}

func (f *fakeYT) WaaCreate(context.Context) (*yt.BotGuardChallenge, error) {
	return nil, errors.New("unexpected WaaCreate")
}

func (f *fakeYT) HasSession() bool                                        { return false }
func (f *fakeYT) MediaHeaders() map[string]string                         { return map[string]string{} }
func (f *fakeYT) MediaClient() *http.Client                               { return http.DefaultClient }
func (f *fakeYT) SetSigning(string, int)                                  {}
func (f *fakeYT) Watch(context.Context, string) (*yt.WatchSession, error) { return f.ws, nil }
func (f *fakeYT) WatchDetail(_ context.Context, id, _ string, _ bool) (yt.VideoDetail, error) {
	if f.ws != nil && f.ws.Detail.ID != "" {
		return f.ws.Detail, nil
	}
	return yt.VideoDetail{
		Video: yt.Video{
			ID: id, Title: "Silicon Deep Dive", Author: "TechLab", ChannelID: "UC123",
			AuthorAvatar: "https://yt3.ggpht.com/avatar.jpg", ViewText: "94万次观看", PublishText: "2天前",
		},
		FullDescription: "Hardware pipeline overview.",
		LikesText:       "6.8K",
		SubCountText:    "42万位订阅者",
		CommentsToken:   "tok-root",
	}, nil
}
func (f *fakeYT) Comments(_ context.Context, token string) (yt.CommentPage, error) {
	switch token {
	case "tok-root":
		return yt.CommentPage{
			TotalText:    "2,410",
			Continuation: "tok-page2",
			HasMore:      true,
			Items: []yt.Comment{{
				ID: "yt-c1", Author: "Alice", Avatar: "https://yt3.ggpht.com/u1.jpg",
				Text: "Great breakdown!", TimeText: "1天前", Likes: "1.2K",
				ReplyCount: 4, ReplyToken: "tok-rep-c1", Pinned: true,
			}},
		}, nil
	case "tok-rep-c1":
		return yt.CommentPage{
			Items: []yt.Comment{{
				ID: "yt-r1", Author: "Bob", Avatar: "https://yt3.ggpht.com/u2.jpg",
				Text: "Agreed!", TimeText: "12小时前", Likes: "35",
			}},
		}, nil
	default:
		return yt.CommentPage{}, nil
	}
}
func (f *fakeYT) FetchText(context.Context, string) (string, error) {
	// Like player_es6_tcl, this needs mutable intrinsics and ES2020 syntax.
	return `var _yt_player={};(function(g){var window=this;
Object.defineProperty(Symbol, "dispose", {value: Symbol.dispose ?? Symbol("dispose")});
var slots = [];
g.Q = function() {};
g.Q.prototype.set = function(k,v) { this[k] = v; };
g.Q.prototype.get = function(k) { return this[k]; };
g.Q.prototype.sign = function() { this.n = this.n.split("").reverse().join("") + this.key; };
Sg=function(a,b,c){c=c??document?.location.href;var key=slots[0]%10;a=new g.Q(a,!0);a.key=key;slots[0]=0;return a};
function caller(){slots[0]=17;u=Sg("url");}
})(_yt_player);`, nil
}
func (f *fakeYT) WaaGenerateIT(_ context.Context, bg, _ string) (string, int, error) {
	if bg != "bg-snapshot" {
		return "", 0, errors.New("unexpected snapshot " + bg)
	}
	return "integrity", 43200, nil
}

func fakeWatch() *yt.WatchSession {
	return &yt.WatchSession{
		VideoID:         "dQw4w9WgXcQ",
		Detail:          yt.VideoDetail{Video: yt.Video{ID: "dQw4w9WgXcQ", Title: "t", DurationSec: 10}},
		ServerABRURL:    "https://rr1.googlevideo.com/videoplayback?n=ORIG&x=1",
		UstreamerConfig: []byte{1},
		PlayerJSURL:     "https://www.youtube.com/s/player/abc/player_es6.vflset/en_US/base.js",
		BgChallenge:     &yt.BotGuardChallenge{Program: "p", GlobalName: "bgvm", InterpreterJS: "/*vm*/"},
		YTCfgRaw:        `{"page":"watch"}`,
		Formats: []yt.Format{
			{Itag: 137, IsVideo: true, MimeType: "video/mp4", Codecs: "avc1.640028", Width: 1920, Height: 1080, Bitrate: 4000000},
			{Itag: 140, IsAudio: true, MimeType: "audio/mp4", Codecs: "mp4a.40.2", Bitrate: 128000},
		},
	}
}

// startYTCore starts a core whose YouTube is fake.
func startYTCore(t *testing.T) *Core {
	t.Helper()
	old := newYTService
	newYTService = func(yt.Config) yt.Service { return &fakeYT{ws: fakeWatch()} }
	t.Cleanup(func() { newYTService = old })
	c, err := Start(t.TempDir(), t.TempDir(), Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c
}

type errorEnvelope struct {
	Error Error `json:"error"`
}

func postPlay(t *testing.T, c *Core, id string) (int, errorEnvelope) {
	t.Helper()
	body, _ := json.Marshal(PlayRequest{Source: ModeYouTube, ID: id})
	req, _ := http.NewRequest(http.MethodPost, c.Info().APIBaseURL+"/api/v1/play", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+c.Info().Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var env errorEnvelope
	_ = json.NewDecoder(resp.Body).Decode(&env)
	return resp.StatusCode, env
}

func TestYTBotChallengeDoesNotAskForDeviceLogin(t *testing.T) {
	c := startYTCore(t)
	newYTService = func(yt.Config) yt.Service {
		return &fakeYT{ws: &yt.WatchSession{NeedSignIn: true, PlayabilityErr: "请登录，以便我们确认你不是聊天机器人"}}
	}
	status, env := postPlay(t, c, "dQw4w9WgXcQ")
	if status != http.StatusForbidden || env.Error.Code != "youtube_verification" || env.Error.Action != ActionProxy {
		t.Fatalf("play test: HTTP %d, %+v", status, env.Error)
	}
}

// fakeCompanion is a paired desktop whose YouTube signer fails as told.
type fakeCompanion struct {
	mu   sync.Mutex
	asks []YTPrepare
}

func (f *fakeCompanion) Online() bool { return true }
func (f *fakeCompanion) WebEval(context.Context, string, string, string, string) (WebResult, error) {
	return WebResult{}, errors.New("not here")
}
func (f *fakeCompanion) YTPrepare(_ context.Context, req YTPrepare) (YTPrepared, error) {
	f.mu.Lock()
	f.asks = append(f.asks, req)
	f.mu.Unlock()
	return YTPrepared{}, errors.New("desktop signer says no")
}

func TestYTPlaySignsThroughPairedCompanion(t *testing.T) {
	c := startYTCore(t)
	comp := &fakeCompanion{}
	c.env.setOffload(comp)

	status, env := postPlay(t, c, "dQw4w9WgXcQ")

	comp.mu.Lock()
	asks := append([]YTPrepare(nil), comp.asks...)
	comp.mu.Unlock()
	ws := fakeWatch()
	if len(asks) != 1 || asks[0].VideoID != ws.VideoID || asks[0].ServerABRURL != ws.ServerABRURL || asks[0].PlayerJSURL != ws.PlayerJSURL || asks[0].OrigN != "" {
		t.Fatalf("companion asked %+v", asks)
	}
	if ch := asks[0].BgChallenge; ch == nil || yt.BotGuardChallenge(*ch) != *ws.BgChallenge || asks[0].YTCfgRaw != ws.YTCfgRaw {
		t.Fatal("companion did not receive the watch challenge and ytcfg")
	}
	// With no WebView to fall back on, the companion's own failure is the answer.
	if status != http.StatusBadGateway || !strings.Contains(env.Error.Message, "desktop signer says no") {
		t.Fatalf("got %d %+v", status, env)
	}
}

func TestYouTubePlayWithoutSignerAsksForCompanion(t *testing.T) {
	c := startYTCore(t)

	status, env := postPlay(t, c, "dQw4w9WgXcQ")

	if status != http.StatusServiceUnavailable || env.Error.Code != "need_companion" || env.Error.Action != ActionCompanion {
		t.Fatalf("got %d %+v", status, env)
	}
	if !strings.Contains(env.Error.Message, "客厅伴侣") {
		t.Fatalf("message gives no way out: %q", env.Error.Message)
	}
}

func TestYTSolveNWithoutWebView(t *testing.T) {
	e := &env{}
	sign := newYTSigner(e, &fakeYT{})
	jsURL := fakeWatch().PlayerJSURL
	if testingTVCore {
		if n, err := sign.solveN(t.Context(), jsURL, "abc"); err == nil || !strings.Contains(err.Error(), "客厅伴侣") || n != "" {
			t.Fatalf("tvcore standalone solveN = %q, %v; want need_companion error", n, err)
		}
		return
	}
	if n, err := sign.solveN(t.Context(), jsURL, "abc"); err != nil || n != "cba7" {
		t.Fatalf("standalone solveN = %q, %v", n, err)
	}
	e.setOffload(&fakeCompanion{})
	if n, err := sign.solveN(t.Context(), jsURL, "def"); err != nil || n != "fed7" {
		t.Fatalf("after companion failure solveN = %q, %v", n, err)
	}
}

func TestYTPrepareUsesTVWebViewOnlyForBotGuard(t *testing.T) {
	c := startYTCore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	u := strings.Replace(c.Info().APIBaseURL, "http://", "ws://", 1) + "/api/v1/native/bridge?token=" + url.QueryEscape(c.Info().Token)
	conn, _, err := websocket.Dial(ctx, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	for !c.env.bridge.Connected() {
		if ctx.Err() != nil {
			t.Fatal("bridge never connected")
		}
		time.Sleep(10 * time.Millisecond)
	}
	a, err := c.mode(ModeYouTube)
	if err != nil {
		t.Fatal(err)
	}

	m := a.(*ytMode)
	svc := m.svc.(*fakeYT)
	ws := svc.ws
	ws.BgChallenge, ws.YTCfgRaw = nil, ""
	svc.home = yt.PageSigning{
		BgChallenge: &yt.BotGuardChallenge{Program: "home1", GlobalName: "bgvm", InterpreterJS: "/*vm*/"},
		YTCfgRaw:    `{"page":1}`,
	}
	_, _, err = m.sign.prepare(ctx, ws)
	wantSubstr := "未启用内置 WebView"
	if testingTVCore {
		wantSubstr = "客厅伴侣"
	}
	if err == nil || !strings.Contains(err.Error(), wantSubstr) {
		t.Fatalf("unexpected bridge result: %v", err)
	}
}

func TestAppleDirectRenditions(t *testing.T) {
	makeVideo := func(id, h int, codec, mime string) yt.Format {
		return yt.Format{Itag: id, Width: h * 16 / 9, Height: h, IsVideo: true, FPS: 60, Codecs: codec, MimeType: mime, URL: "https://example.test/video"}
	}
	formats := []yt.Format{makeVideo(315, 2160, "vp09.00", "video/webm"), makeVideo(701, 2160, "av01.0", "video/mp4"), makeVideo(308, 1440, "vp09.00", "video/webm"), makeVideo(299, 1080, "avc1.64", "video/mp4"), makeVideo(337, 2160, "vp09.02", "video/webm")}
	for _, tc := range []struct {
		want        int
		av1, audio  bool
		itag, count int
	}{{0, false, true, 315, 3}, {2160, true, true, 701, 3}, {1440, true, true, 308, 3}, {1080, false, true, 299, 3}, {0, false, false, 299, 1}, {1600, false, true, 308, 3}} {
		video, options := directVideo(formats, tc.want, 0, tc.av1, tc.audio, nil)
		if video == nil || video.Itag != tc.itag || len(options) != tc.count {
			t.Fatalf("%+v: %v %v", tc, video, options)
		}
		active := 0
		for _, v := range options {
			if v.Active {
				active++
				if v.ID != fmt.Sprint(video.Res()) {
					t.Fatal(v)
				}
			}
		}
		if active != 1 {
			t.Fatal(options)
		}
	}
}

func TestAndroidDirectRenditions(t *testing.T) {
	formats := []yt.Format{
		{Itag: 315, Width: 3840, Height: 2160, FPS: 60, IsVideo: true, Codecs: "vp9", MimeType: "video/webm", URL: "4k"},
		{Itag: 308, Width: 2560, Height: 1440, FPS: 60, IsVideo: true, Codecs: "vp09.00.51.08", MimeType: "video/webm", URL: "2k"},
		{Itag: 337, Width: 3840, Height: 2160, FPS: 30, IsVideo: true, Codecs: "vp09.02", IsHDR: true, MimeType: "video/webm", URL: "hdr"},
		{Itag: 701, Width: 3840, Height: 2160, FPS: 30, IsVideo: true, Codecs: "av01.0.12M.08", MimeType: "video/mp4", URL: "av1"},
		{Itag: 299, Width: 1920, Height: 1080, FPS: 30, IsVideo: true, Codecs: "avc1.64", MimeType: "video/mp4", URL: "hd"},
	}
	vp9 := VideoDecodeLimit{Codec: "vp9", Width: 3840, Height: 2160, FPS: 60}
	for _, tc := range []struct {
		limits      []VideoDecodeLimit
		want        int
		audio       bool
		itag, count int
	}{
		{[]VideoDecodeLimit{vp9}, 0, true, 315, 3},
		{[]VideoDecodeLimit{vp9}, 1440, true, 308, 3},
		{[]VideoDecodeLimit{vp9}, 1080, true, 299, 3},
		{[]VideoDecodeLimit{vp9}, 2160, false, 299, 1},
		{[]VideoDecodeLimit{{Codec: "vp9", Width: 3840, Height: 2160, FPS: 30}, {Codec: "vp9", Width: 2560, Height: 1440, FPS: 60}}, 2160, true, 308, 2},
		{[]VideoDecodeLimit{{Codec: "vp9", Width: 1920, Height: 1080, FPS: 60}}, 0, true, 299, 1},
		{[]VideoDecodeLimit{{Codec: "av1", Width: 3840, Height: 2160, FPS: 30}}, 0, true, 701, 2},
	} {
		v, options := directVideo(formats, tc.want, 0, false, tc.audio, tc.limits)
		if v == nil || v.Itag != tc.itag || len(options) != tc.count {
			t.Fatalf("%+v: %v %v", tc, v, options)
		}
		for _, q := range options {
			if q.Active != (q.ID == fmt.Sprint(v.Res())) {
				t.Fatal(options)
			}
		}
	}
}

func TestAndroidDirectHDRRenditionsAndFallback(t *testing.T) {
	formats := []yt.Format{
		{Itag: 315, Width: 3840, Height: 2160, FPS: 60, IsVideo: true, Codecs: "vp09.00.51.08", MimeType: "video/webm", URL: "4k-sdr"},
		{Itag: 337, Width: 3840, Height: 2160, FPS: 60, IsVideo: true, Codecs: "vp09.02.51.10", IsHDR: true, MimeType: "video/webm", URL: "4k-vp9-hdr"},
		{Itag: 701, Width: 3840, Height: 2160, FPS: 60, IsVideo: true, Codecs: "av01.0.13M.10.0.110.09.16.09.0", IsHDR: true, MimeType: "video/mp4", URL: "4k-av1-hdr"},
		{Itag: 308, Width: 2560, Height: 1440, FPS: 60, IsVideo: true, Codecs: "vp09.00.51.08", MimeType: "video/webm", URL: "2k-sdr"},
		{Itag: 299, Width: 1920, Height: 1080, FPS: 60, IsVideo: true, Codecs: "avc1.64002a", MimeType: "video/mp4", URL: "1080-sdr"},
	}

	// HDR-capable VP9 TV prefers 4K HDR on auto, exposes both 4K HDR and 4K SDR, and lets user pick SDR.
	vp9HDR := []VideoDecodeLimit{{Codec: "vp9", Width: 3840, Height: 2160, FPS: 60, HDR: true}}
	v, opts := directVideo(formats, 0, 0, false, true, vp9HDR)
	if v == nil || v.Itag != 337 {
		t.Fatalf("auto on VP9 HDR TV = %+v, want itag 337", v)
	}
	if len(opts) != 4 || opts[0].ID != "2160hdr" || !opts[0].Active || !strings.Contains(opts[0].Label, "HDR") || opts[1].ID != "2160" || strings.Contains(opts[1].Label, "HDR") {
		t.Fatalf("unexpected quality list: %+v", opts)
	}
	wantH, hdrPref := ytWantQuality("2160", 0)
	vSDR, optsSDR := directVideo(formats, wantH, hdrPref, false, true, vp9HDR)
	if vSDR == nil || vSDR.Itag != 315 || optsSDR[0].Active || !optsSDR[1].Active {
		t.Fatalf("explicit 2160 SDR pick = %+v opts=%+v", vSDR, optsSDR)
	}
	wantH, hdrPref = ytWantQuality("2160hdr", 0)
	vHDR, _ := directVideo(formats, wantH, hdrPref, false, true, vp9HDR)
	if vHDR == nil || vHDR.Itag != 337 {
		t.Fatalf("explicit 2160hdr pick = %+v, want itag 337", vHDR)
	}

	// TV with AV1 10-bit HDR prefers AV1 MP4 (rank 4) over VP9 WebM (rank 3).
	av1AndVP9HDR := []VideoDecodeLimit{
		{Codec: "vp9", Width: 3840, Height: 2160, FPS: 60, HDR: true},
		{Codec: "av1", Width: 3840, Height: 2160, FPS: 60, HDR: true},
	}
	vAV1, _ := directVideo(formats, 0, 0, false, true, av1AndVP9HDR)
	if vAV1 == nil || vAV1.Itag != 701 {
		t.Fatalf("AV1+VP9 HDR TV auto = %+v, want AV1 itag 701", vAV1)
	}

	// Non-HDR TV stays strictly SDR (ignores both vp09.02 and av01 10-bit HDR).
	sdrOnly := []VideoDecodeLimit{
		{Codec: "vp9", Width: 3840, Height: 2160, FPS: 60, HDR: false},
		{Codec: "av1", Width: 3840, Height: 2160, FPS: 60, HDR: false},
	}
	vNoHDR, optsNoHDR := directVideo(formats, 0, 0, false, true, sdrOnly)
	if vNoHDR == nil || vNoHDR.Itag != 315 || len(optsNoHDR) != 3 {
		t.Fatalf("SDR-only TV = %+v opts=%+v", vNoHDR, optsNoHDR)
	}
	for _, q := range optsNoHDR {
		if strings.Contains(q.Label, "HDR") || strings.HasSuffix(q.ID, "hdr") {
			t.Fatalf("SDR-only TV exposed HDR option: %+v", optsNoHDR)
		}
	}
}

type probeYT struct {
	fakeYT
	client *http.Client
}

func (f *probeYT) MediaClient() *http.Client { return f.client }

func TestAndroidYouTube1440CodecRecovery(t *testing.T) {
	av1 := yt.Format{Itag: 400, Width: 2560, Height: 1440, FPS: 30, IsVideo: true, Codecs: "av01.0.12M.08", MimeType: "video/mp4", URL: "https://v.googlevideo.com/av1?clen=1000"}
	vp9 := yt.Format{Itag: 308, Width: 2560, Height: 1440, FPS: 60, IsVideo: true, Codecs: "vp9", MimeType: "video/webm", URL: "https://v.googlevideo.com/vp9?clen=1000"}
	hd := yt.Format{Itag: 137, Width: 1920, Height: 1080, FPS: 30, IsVideo: true, Codecs: "avc1.640028", MimeType: "video/mp4", URL: "1080"}
	av1HDR, vp9HDR := av1, vp9
	av1HDR.IsHDR, av1HDR.Codecs = true, "av01.0.12M.10"
	vp9HDR.IsHDR, vp9HDR.Codecs = true, "vp9.2"
	both := []VideoDecodeLimit{
		{Codec: "av1", Width: 2560, Height: 1440, FPS: 30, HDR: true},
		{Codec: "vp9", Width: 2560, Height: 1440, FPS: 60, HDR: true},
	}
	formats := []yt.Format{vp9, av1, hd}
	for _, tc := range []struct {
		name, quality, pin string
		formats            []yt.Format
		limits             []VideoDecodeLimit
		deny               string
		want               int // zero expects an error
		other              string
	}{
		{"auto", "", "", formats, both, "", 400, "vp9"},
		{"AV1 tail rejected", "1440", "", formats, both, "/av1", 308, "av1"},
		{"VP9 to AV1", "1440", "av1", formats, both, "", 400, ""},
		{"AV1 to VP9", "1440", "vp9", formats, both, "", 308, ""},
		{"VP9 only", "1440", "", formats, both[1:], "", 308, ""},
		{"hardware missing", "1440", "vp9", formats, both[:1], "", 0, ""},
		{"new response lost 1440", "1440", "av1", []yt.Format{hd}, both, "", 0, ""},
		{"other HDR tier", "1440", "", []yt.Format{av1, vp9HDR}, both, "", 400, ""},
		{"preserve HDR", "1440hdr", "vp9", []yt.Format{av1HDR, vp9HDR, vp9}, both, "", 308, ""},
		{"refuse SDR replacement", "1440hdr", "vp9", []yt.Format{av1HDR, vp9}, both, "", 0, ""},
		{"1080 unchanged", "1080", "", formats, both, "", 137, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.UserAgent() != "tv" || r.URL.Path == "/1080" {
					t.Errorf("unexpected probe: %s %s", r.UserAgent(), r.URL.Path)
				}
				code := 206
				if r.URL.Path == tc.deny && r.Header.Get("Range") == "bytes=984-999" {
					code = 403
				}
				return &http.Response{StatusCode: code, Body: http.NoBody}, nil
			})}
			m := &ytMode{e: &env{androidVideoLimits: tc.limits}, svc: &probeYT{client: client}}
			height, hdr := ytWantQuality(tc.quality, 0)
			v, choices := directVideo(tc.formats, height, hdr, false, true, tc.limits)
			req := PlayRequest{Quality: tc.quality, VideoCodec: tc.pin}
			got, other, err := m.androidYouTubeCodec(t.Context(), "tv", tc.formats, v, choices, req, true)
			if tc.want == 0 {
				if err == nil {
					t.Fatalf("accepted wrong fallback: %+v", got)
				}
				return
			}
			if err != nil || got == nil || got.Itag != tc.want || other != tc.other {
				t.Fatalf("got %+v, alternate=%q, err=%v", got, other, err)
			}
			if tc.quality != "" && activeQuality(choices) != tc.quality {
				t.Fatalf("changed tier: %+v", choices)
			}
			if tc.want == 308 && (!strings.Contains(choices[0].Label, "60 fps") || got.IsHDR != (tc.quality == "1440hdr")) {
				t.Fatalf("wrong VP9 label or dynamic range: %+v %+v", choices, got)
			}
		})
	}
}

func TestAndroidYouTubeWebMWithSeparateAudio(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/video" {
			w.Header().Set("Content-Type", "video/webm")
		} else {
			w.Header().Set("Content-Type", "audio/mp4")
		}
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(strings.Repeat("x", 65536)))
	}))
	defer server.Close()
	e := &env{settings: &settingsStore{}, androidVideoLimits: []VideoDecodeLimit{{Codec: "vp9", Width: 3840, Height: 2160, FPS: 60}}}
	m := &ytMode{e: e, svc: &fakeYT{}}
	ws := &yt.WatchSession{Formats: []yt.Format{
		{Itag: 315, IsVideo: true, Codecs: "vp9", MimeType: "video/webm", Width: 3840, Height: 2160, FPS: 60, URL: server.URL + "/video"},
		{Itag: 140, IsAudio: true, Codecs: "mp4a.40.2", MimeType: "audio/mp4", URL: server.URL + "/audio"},
	}}
	scope := newScope(e)
	defer scope.release()
	session, err := m.playDirectSession(context.Background(), scope, PlayRequest{Quality: "2160"}, "test", ws, ws, nil)
	if err != nil {
		t.Fatal(err)
	}
	if session.StreamType != "webm-vp9" || session.StreamURL == "" || session.AudioURL == "" || session.StreamURL == session.AudioURL || len(session.Qualities) != 1 || !session.Qualities[0].Active || session.Qualities[0].ID != "2160" {
		t.Fatalf("%+v", session)
	}
}

func TestIOSYouTubeWebMRetains4KWithIndexedOrRawAudio(t *testing.T) {
	// Eight-byte init followed by a v0 sidx with one 2-second segment.
	audio := make([]byte, 65536)
	copy(audio, "\x00\x00\x00\x08moov\x00\x00\x00\x2csidx")
	audio[8+19], audio[8+31], audio[8+35], audio[8+39] = 1, 1, 64, 2
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/audio" {
			w.Header().Set("Content-Type", "audio/mp4")
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(audio))
			return
		}
		w.Header().Set("Content-Type", "video/webm")
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(strings.Repeat("v", 65536)))
	}))
	defer server.Close()
	e := &env{settings: &settingsStore{}, applePlayback: true}
	m := &ytMode{e: e, svc: &fakeYT{}, indexedWebMAudio: true}
	for _, index := range []string{"8-51", "8-20"} {
		ws := &yt.WatchSession{Formats: []yt.Format{
			{Itag: 315, IsVideo: true, Codecs: "vp9", MimeType: "video/webm", Width: 3840, Height: 2160, FPS: 60, URL: server.URL + "/video"},
			{Itag: 140, IsAudio: true, Codecs: "mp4a.40.2", MimeType: "audio/mp4", URL: server.URL + "/audio", InitRange: "0-7", IndexRange: index},
		}}
		scope := newScope(e)
		defer scope.release()
		s, err := m.playDirectSession(context.Background(), scope, PlayRequest{}, "test", ws, ws, nil)
		if err != nil || s.StreamType != "webm-vp9" || len(s.Qualities) != 1 || s.Qualities[0].ID != "2160" ||
			!s.Qualities[0].Active || s.AudioURL == "" || strings.HasSuffix(s.AudioURL, ".m3u8") != (index == "8-51") {
			t.Fatalf("index %s: session %+v, err %v", index, s, err)
		}
	}
}

func TestAndroidYouTubeHDRAndDolby51AudioSession(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/video") {
			w.Header().Set("Content-Type", "video/webm")
		} else {
			w.Header().Set("Content-Type", "audio/mp4")
		}
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(strings.Repeat("x", 65536)))
	}))
	defer server.Close()
	e := &env{
		settings:           &settingsStore{},
		androidVideoLimits: []VideoDecodeLimit{{Codec: "vp9", Width: 3840, Height: 2160, FPS: 60, HDR: true}},
		androidAudioCodecs: []string{"ec-3", "ac-3"},
	}
	m := &ytMode{e: e, svc: &fakeYT{}}
	ws := &yt.WatchSession{Formats: []yt.Format{
		{Itag: 337, IsVideo: true, Codecs: "vp09.02.51.10", IsHDR: true, MimeType: "video/webm", Width: 3840, Height: 2160, FPS: 60, URL: server.URL + "/video-hdr"},
		{Itag: 315, IsVideo: true, Codecs: "vp09.00.51.08", MimeType: "video/webm", Width: 3840, Height: 2160, FPS: 60, URL: server.URL + "/video-sdr"},
		{Itag: 328, IsAudio: true, Codecs: "ec-3", MimeType: "audio/mp4", AudioChannels: 6, Bitrate: 384000, URL: server.URL + "/audio-ec3"},
		{Itag: 380, IsAudio: true, Codecs: "ac-3", MimeType: "audio/mp4", AudioChannels: 6, Bitrate: 384000, URL: server.URL + "/audio-ac3"},
		{Itag: 140, IsAudio: true, Codecs: "mp4a.40.2", MimeType: "audio/mp4", AudioChannels: 2, Bitrate: 128000, URL: server.URL + "/audio-aac"},
	}}
	scope := newScope(e)
	defer scope.release()

	session, err := m.playDirectSession(context.Background(), scope, PlayRequest{}, "test", ws, ws, nil)
	if err != nil {
		t.Fatal(err)
	}
	if session.VideoCodec != "vp09.02.51.10" || len(session.Qualities) != 2 || session.Qualities[0].ID != "2160hdr" || !session.Qualities[0].Active {
		t.Fatalf("expected 4K HDR active, got codec=%q qualities=%+v", session.VideoCodec, session.Qualities)
	}
	if len(session.AudioQualities) != 3 || session.AudioQualities[0].ID != "ec-3" || !session.AudioQualities[0].Active || session.AudioQualities[0].Label != "杜比 5.1 (DD+)" {
		t.Fatalf("expected Dolby 5.1 DD+ active, got audioQualities=%+v", session.AudioQualities)
	}

	// User switches audio quality to AAC stereo explicitly.
	sessionAAC, err := m.playDirectSession(context.Background(), scope, PlayRequest{AudioQuality: "aac"}, "test", ws, ws, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessionAAC.AudioQualities) != 3 || sessionAAC.AudioQualities[0].Active || !sessionAAC.AudioQualities[2].Active || sessionAAC.AudioQualities[2].ID != "aac" {
		t.Fatalf("expected AAC stereo active, got audioQualities=%+v", sessionAAC.AudioQualities)
	}
}

func TestAndroidYouTubeShortVP9Profile2(t *testing.T) {
	// VISIONOS uses the short vp9.2 spelling for itag 337.
	formats := []yt.Format{
		{Itag: 337, Width: 3840, Height: 2160, FPS: 30, IsVideo: true, Codecs: "vp9.2", MimeType: "video/webm", URL: "hdr"},
		{Itag: 313, Width: 3840, Height: 2160, FPS: 30, IsVideo: true, Codecs: "vp9", MimeType: "video/webm", URL: "sdr"},
	}
	for _, hdr := range []bool{true, false} {
		v, options := directVideo(formats, 0, 0, false, true, []VideoDecodeLimit{{Codec: "vp9", Width: 3840, Height: 2160, FPS: 30, HDR: hdr}})
		if v == nil || (v.Itag == 337) != hdr || (options[0].ID == "2160hdr") != hdr {
			t.Errorf("HDR=%v: video=%+v options=%+v", hdr, v, options)
		}
	}
}

func TestYouTubeDirectSessionCapsMaxHeightAndAllowsManualOverride(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/video") {
			w.Header().Set("Content-Type", "video/webm")
		} else {
			w.Header().Set("Content-Type", "audio/mp4")
		}
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(strings.Repeat("x", 65536)))
	}))
	defer server.Close()
	e := &env{settings: &settingsStore{}, applePlayback: true}
	m := &ytMode{e: e, svc: &fakeYT{}}
	ws := &yt.WatchSession{Formats: []yt.Format{
		{Itag: 315, IsVideo: true, Codecs: "vp9", MimeType: "video/webm", Width: 3840, Height: 2160, FPS: 60, URL: server.URL + "/video-2160"},
		{Itag: 303, IsVideo: true, Codecs: "vp9", MimeType: "video/webm", Width: 1920, Height: 1080, FPS: 60, URL: server.URL + "/video-1080"},
		{Itag: 140, IsAudio: true, Codecs: "mp4a.40.2", MimeType: "audio/mp4", URL: server.URL + "/audio"},
	}}
	scope := newScope(e)
	defer scope.release()

	// Auto quality on cellular caps at 1080p while keeping 4K selectable.
	capped, err := m.playDirectSession(context.Background(), scope, PlayRequest{MaxHeight: 1080}, "test", ws, ws, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(capped.Qualities) != 2 || capped.Qualities[0].ID != "2160" || capped.Qualities[0].Active ||
		capped.Qualities[1].ID != "1080" || !capped.Qualities[1].Active {
		t.Fatalf("expected 1080 active with 2160 selectable, got %+v", capped.Qualities)
	}

	// Explicit manual quality selection overrides MaxHeight.
	manual, err := m.playDirectSession(context.Background(), scope, PlayRequest{Quality: "2160", MaxHeight: 1080}, "test", ws, ws, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(manual.Qualities) != 2 || manual.Qualities[0].ID != "2160" || !manual.Qualities[0].Active {
		t.Fatalf("expected manual 2160 active, got %+v", manual.Qualities)
	}
}
