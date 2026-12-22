package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"douyin/internal/yt"
)

// ytSigner gets proof tokens from a paired companion. Player n parameters
// can also be solved locally on platforms with a player runtime.
type ytSigner struct {
	e     *env
	local *ytLocalSigner
}

func newYTSigner(e *env, svc yt.Service) *ytSigner {
	return &ytSigner{e: e, local: &ytLocalSigner{e: e, svc: svc}}
}

func (s *ytSigner) canSign() bool {
	return s.e.companion() != nil
}

func errNoYTSigner() *Error {
	return ErrNeedCompanion("YouTube 播放需要网页签名：请在电脑上打开 MyMedia 的「客厅伴侣服务」并配对")
}

// prepare gives ws's SABR URL with its n solved and a poToken for its video.
func (s *ytSigner) prepare(ctx context.Context, ws *yt.WatchSession) (string, []byte, error) {
	if o := s.e.companion(); o != nil {
		req := YTPrepare{VideoID: ws.VideoID, ServerABRURL: ws.ServerABRURL, PlayerJSURL: ws.PlayerJSURL}
		if ws.BgChallenge != nil {
			req.BgChallenge, req.YTCfgRaw = (*YTBgChallenge)(ws.BgChallenge), ws.YTCfgRaw
		}
		r, err := o.YTPrepare(ctx, req)
		if err == nil {
			u := r.SolvedURL
			if u == "" {
				u = ws.ServerABRURL
			}
			return u, r.PoToken, nil
		}
		return "", nil, err
	}
	if s.e.bridge.WebViewConnected() {
		return "", nil, ErrUnsupported("当前版本未启用内置 WebView，请使用客厅伴侣")
	}
	return "", nil, errNoYTSigner()
}

// mintPo renews the video's proof after SABR rejects it (status 3).
func (s *ytSigner) mintPo(ctx context.Context, videoID string) ([]byte, error) {
	if o := s.e.companion(); o != nil {
		r, err := o.YTPrepare(ctx, YTPrepare{VideoID: videoID})
		if err == nil && len(r.PoToken) > 0 {
			return r.PoToken, nil
		}
		if err == nil {
			err = errors.New("伴侣没有返回播放凭据")
		}
		return nil, err
	}
	return nil, errNoYTSigner()
}

// solveN solves an n parameter a SABR redirect brings, by jsURL's player.
func (s *ytSigner) solveN(ctx context.Context, jsURL, origN string) (string, error) {
	if origN == "" || jsURL == "" {
		return origN, nil
	}
	if o := s.e.companion(); o != nil {
		r, err := o.YTPrepare(ctx, YTPrepare{PlayerJSURL: jsURL, OrigN: origN})
		if err == nil && r.SolvedN != "" {
			return r.SolvedN, nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, ytSignTimeout)
	defer cancel()
	return s.local.solveN(ctx, jsURL, origN)
}

type ytLocalSigner struct {
	e   *env
	svc yt.Service

	mu      sync.Mutex
	player  ytNPlayer
	loading map[string]*ytJSLoad
}

type ytJSLoad struct {
	done chan struct{}
	code string
	err  error
}

const ytSignTimeout = 45 * time.Second

func (w *ytLocalSigner) solveN(ctx context.Context, jsURL, origN string) (string, error) {
	w.mu.Lock()
	if w.player.url == jsURL {
		solved, err := w.player.call(ctx, origN)
		w.mu.Unlock()
		if err != nil {
			return "", err
		}
		if solved == "" || solved == origN {
			return "", errors.New("求解 n 参数失败")
		}
		return solved, nil
	}
	// Singleflight fetch of base.js off w.mu so network download never blocks
	// concurrent callers or trim() calls.
	if w.loading == nil {
		w.loading = make(map[string]*ytJSLoad)
	}
	load := w.loading[jsURL]
	owner := false
	if load == nil {
		load = &ytJSLoad{done: make(chan struct{})}
		w.loading[jsURL] = load
		owner = true
	}
	w.mu.Unlock()

	if owner {
		code, err := w.fetchJS(ctx, jsURL)
		load.code, load.err = code, err
		w.mu.Lock()
		delete(w.loading, jsURL)
		w.mu.Unlock()
		close(load.done)
	} else {
		select {
		case <-load.done:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if load.err != nil {
		return "", fmt.Errorf("下载播放器脚本失败：%w", load.err)
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.player.url != jsURL {
		if err := w.compileSignerLocked(ctx, jsURL, load.code); err != nil {
			return "", err
		}
	}
	solved, err := w.player.call(ctx, origN)
	if err != nil {
		return "", err
	}
	if solved == "" || solved == origN {
		return "", errors.New("求解 n 参数失败")
	}
	return solved, nil
}

func (w *ytLocalSigner) solveNLocked(ctx context.Context, jsURL, origN string) (string, error) {
	if w.player.url != jsURL {
		code, err := w.fetchJS(ctx, jsURL)
		if err != nil {
			return "", fmt.Errorf("下载播放器脚本失败：%w", err)
		}
		if err := w.compileSignerLocked(ctx, jsURL, code); err != nil {
			return "", err
		}
	}
	solved, err := w.player.call(ctx, origN)
	if err != nil {
		return "", err
	}
	if solved == "" || solved == origN {
		return "", errors.New("求解 n 参数失败")
	}
	return solved, nil
}

func (w *ytLocalSigner) compileSignerLocked(ctx context.Context, jsURL, code string) error {
	signer, err := yt.FindPlayerSigner(code)
	if err != nil {
		return err
	}
	body, err := yt.UnwrapPlayerIIFE(code)
	if err != nil {
		return err
	}
	source := `(function(){
var loc = { hash:"", host:"www.youtube.com", hostname:"www.youtube.com", href:"https://www.youtube.com/watch?v=dQw4w9WgXcQ", origin:"https://www.youtube.com", pathname:"/watch", protocol:"https:", search:"?v=dQw4w9WgXcQ" };
globalThis.location = loc;
globalThis.window = globalThis.self = globalThis;
globalThis.document = { location: loc };
globalThis.navigator = { userAgent: "Mozilla/5.0" };
globalThis.XMLHttpRequest = function(){};
var g = {}, _yt_player = g;
try { ` + body + ` } catch (e) {}
var fn = ` + signer.Name + `;
if (typeof fn !== "function") throw new Error("签名函数没有生成");
return function(nVal) {
	` + signer.Setup + `
	var u = fn('https://youtube.com/watch?v=dQw4w9WgXcQ', 's', undefined);
	u.set('n', nVal);
	var proto = Object.getPrototypeOf(u);
	var keys = Object.keys(proto).concat(Object.getOwnPropertyNames(proto));
	for (var i = 0; i < keys.length; i++) {
		var k = keys[i];
		if (['constructor','set','get','clone'].indexOf(k) === -1) { u[k](); break; }
	}
	return u.get('n');
};
})()`
	player, err := compileYTNPlayer(ctx, jsURL, source)
	if err != nil {
		return err
	}
	w.player.trim()
	w.player = player
	if sts := yt.ExtractSTS(code); sts > 0 {
		w.svc.SetSigning(jsURL, sts)
	}
	return nil
}

func (w *ytLocalSigner) trim() {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.player.trim()
	w.mu.Unlock()
}

// Cache player scripts only when their URL includes the immutable version.
func (w *ytLocalSigner) fetchJS(ctx context.Context, rawURL string) (string, error) {
	immutable := strings.Contains(rawURL, "/s/player/")
	dir := filepath.Join(w.e.cacheDir, "yt-js")
	sum := sha256.Sum256([]byte(rawURL))
	path := filepath.Join(dir, hex.EncodeToString(sum[:8])+".js")
	if immutable && w.e.cacheDir != "" {
		if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
			return string(b), nil
		}
	}
	text, err := w.svc.FetchText(ctx, rawURL)
	if err != nil {
		return "", err
	}
	if immutable && w.e.cacheDir != "" && text != "" && writeFileAtomic(path, []byte(text)) == nil {
		ytPruneJSCache(dir, 3)
	}
	return text, nil
}

// ytPruneJSCache keeps the keep newest scripts of dir.
func ytPruneJSCache(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type file struct {
		path string
		mod  time.Time
	}
	var files []file
	for _, e := range entries {
		if info, err := e.Info(); err == nil && !e.IsDir() && strings.HasSuffix(e.Name(), ".js") {
			files = append(files, file{filepath.Join(dir, e.Name()), info.ModTime()})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	for i := keep; i < len(files); i++ {
		_ = os.Remove(files[i].path)
	}
}
