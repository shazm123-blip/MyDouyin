//go:build !applecore && !tvcore

package core

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket/wsjson"
)

func TestDouyinTVQRLoginPersistsOnlyConfirmedSession(t *testing.T) {
	c := startCore(t, Config{})
	profile := c.env.profileDir
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "cookies.json"), []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	conn := dialWS(t, c, "/api/v1/native/bridge")
	go func() {
		ctx := context.Background()
		for _, r := range []struct {
			value, cookies string
			mainSite       bool
		}{
			{`{"src":"data:image/png;base64,AAAA"}`, "", false},
			{`{"scanned":true}`, "sessionid=test-session", false},
			{`"invalid"`, "sessionid=test-session", true},
			{`{"signedIn":true}`, "sessionid=test-session", false},
			{`"valid"`, "sessionid=verified-test-session", true},
		} {
			var req bridgeRequest
			if err := wsjson.Read(ctx, conn, &req); err != nil {
				return
			}
			params := req.Params.(map[string]any)
			want := "https://creator.douyin.com/?tv_login="
			if r.mainSite {
				want = "https://www.douyin.com/user/self"
			}
			if req.Method != "webview.eval" || !strings.HasPrefix(params["url"].(string), want) || params["blank"] != false {
				t.Errorf("unexpected login bridge request: %s %v", req.Method, params["url"])
			}
			if err := wsjson.Write(ctx, conn, map[string]any{"id": req.ID, "result": map[string]any{"value": r.value, "cookies": r.cookies}}); err != nil {
				return
			}
		}
	}()
	const authPath = "/api/v1/auth/douyin/qr/"
	var start QRStart
	if status := call(t, c, http.MethodPost, authPath+"start", nil, &start); status != 200 || start.SessionID == "" {
		t.Fatalf("QR start: status %d, %+v", status, start)
	}
	poll := func(want string) QRPoll {
		t.Helper()
		var out QRPoll
		if status := call(t, c, http.MethodGet, authPath+"poll?sessionId="+start.SessionID, nil, &out); status != 200 || out.Status != want {
			t.Fatalf("QR poll: status %d, %+v, want %s", status, out, want)
		}
		return out
	}
	if qr := poll(QRWaiting); !strings.HasPrefix(qr.QRURL, "data:image/") {
		t.Fatalf("missing QR image: %+v", qr)
	}
	poll(QRScanned)
	if raw, _ := os.ReadFile(filepath.Join(profile, "cookies.json")); string(raw) != "[]" {
		t.Fatal("unconfirmed cookies were saved")
	}
	poll(QRConfirmed)
	poll(QRExpired)
	var auth struct{ Modes map[Mode]AuthState }
	if status := call(t, c, http.MethodGet, "/api/v1/auth/status", nil, &auth); status != 200 || !auth.Modes[ModeDouyin].SignedIn {
		t.Fatalf("saved login: HTTP %d, %+v", status, auth.Modes[ModeDouyin])
	}
}

func TestWebWithoutCompanionOrBridgeAsksForTheCompanion(t *testing.T) {
	c := startCore(t, Config{})
	_, err := c.env.Web("tiktok").Eval(context.Background(), "return 1")
	if e := asError(err); e.Action != ActionCompanion {
		t.Fatalf("err = %+v", e)
	}
}

func TestNativeBridgeRoundTrip(t *testing.T) {
	c := startCore(t, Config{})
	conn := dialWS(t, c, "/api/v1/native/bridge")
	go func() { // the Android app's side
		ctx := context.Background()
		for {
			var req bridgeRequest
			if err := wsjson.Read(ctx, conn, &req); err != nil {
				return
			}
			p := req.Params.(map[string]any)
			_ = wsjson.Write(ctx, conn, map[string]any{"id": req.ID, "result": map[string]any{
				"value": `{"echo":` + jsonString(p["url"].(string)) + `}`, "cookies": "sessionid=abc; ttwid=1",
			}})
		}
	}()
	deadline := time.Now().Add(3 * time.Second)
	for !c.env.bridge.Connected() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	w := c.env.Web("douyin")
	v, err := w.Eval(context.Background(), "return 1")
	if err != nil || string(v) != `{"echo":"https://www.douyin.com/?recommend=1"}` {
		t.Fatalf("eval = %s, %v", v, err)
	}
	cs, err := w.Cookies()
	if err != nil || len(cs) != 2 || cs[0].Name != "sessionid" || cs[0].Domain != ".douyin.com" {
		t.Fatalf("cookies = %+v, %v", cs, err)
	}
}
