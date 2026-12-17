// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParsePhoneNumber(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"13800138000", "+86 13800138000", false},
		{"138-0013-8000", "+86 13800138000", false},
		{"+86 13800138000", "+86 13800138000", false},
		{"+86-138 0013 8000", "+86 13800138000", false},
		{"+886 0912345678", "+886 0912345678", false},
		{"", "", true},
		{"+8860912345678", "", true},
		{"23800138000", "", true},
		{"1380013800", "", true},
		{"1380013800a", "", true},
	}
	for _, tc := range cases {
		got, err := ParsePhoneNumber(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParsePhoneNumber(%q) = %q, want error", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParsePhoneNumber(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParsePhoneNumber(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func newTestSMSService(t *testing.T, handler http.HandlerFunc, nowFn func() time.Time) (*Service, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	cfg := DefaultConfig("")
	cfg.DisableOHG = true
	cfg.DisableAppChannel = true
	cfg.QPS = 100
	cfg.Burst = 100
	cfg.WebBaseURL = srv.URL
	cfg.PassportAPIOrigin = srv.URL
	cfg.HTTPClient = srv.Client()
	cfg.Now = nowFn
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc, srv
}

func TestSMSLoginEndToEndFallbackAndIdentityVerification(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	var sawSendQuery url.Values
	var sawSendHeaders http.Header
	var secondForm url.Values

	now := time.Date(2026, 12, 17, 18, 0, 0, 0, time.UTC)
	svc, _ := newTestSMSService(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/passport/mobile/send_code/v1/":
			mu.Lock()
			sawSendQuery = r.URL.Query()
			sawSendHeaders = r.Header.Clone()
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": "success",
				"data": map[string]any{
					"mobile_ticket": "ticket-1",
					"mobile":        "+86 138******00",
					"retry_time":    60,
				},
			})
		case "/passport/mobile/sms_login/":
			// First verify endpoint rotates ticket and returns error_code 1 -> triggers fallback.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": "error",
				"data": map[string]any{
					"error_code":    1,
					"mobile_ticket": "ticket-2",
				},
			})
		case "/passport/mobile/sms_login_only/":
			body, _ := io.ReadAll(r.Body)
			parsed, _ := url.ParseQuery(string(body))
			mu.Lock()
			secondForm = parsed
			mu.Unlock()
			if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || r.Header.Get("x-ss-stub") == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "sessionid", Value: "sms-sess-123", Path: "/"})
			http.SetCookie(w, &http.Cookie{Name: "sid_tt", Value: "sms-sid-123", Path: "/"})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": "success",
				"data":    map[string]any{"user_id": 888001},
			})
		case "/api/reader/user/info":
			if !strings.Contains(r.Header.Get("Cookie"), "sessionid=sms-sess-123") {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"id":       "888001",
					"nickname": "番茄短信读者",
					"is_vip":   true,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}, func() time.Time { return now })

	sendRes := svc.SendSMSCode(context.Background(), "13800138000")
	if !sendRes.Success || sendRes.RetrySeconds != 60 || sendRes.MaskedMobile != "+86 138******00" {
		t.Fatalf("SendSMSCode = %+v", sendRes)
	}
	// Verify passport protocol invariants: aid=1967, no device_id/iid in query, signed headers present.
	if sawSendQuery.Get("aid") != appAid || sawSendQuery.Get("app_name") != appName {
		t.Fatalf("unexpected aid/app_name in query: %v", sawSendQuery)
	}
	if sawSendQuery.Get("device_id") != "" || sawSendQuery.Get("iid") != "" {
		t.Fatalf("query must omit device_id/iid to avoid 2046, got %v", sawSendQuery)
	}
	if sawSendQuery.Get("mobile") != "+86 13800138000" || sawSendQuery.Get("type") != "24" {
		t.Fatalf("unexpected mobile/type in query: %v", sawSendQuery)
	}
	for _, h := range []string{"x-gorgon", "x-helios", "x-medusa", "x-khronos", "x-ladon", "x-argus"} {
		if sawSendHeaders.Get(h) == "" {
			t.Fatalf("missing signature header %s", h)
		}
	}

	// Resending within cooldown is blocked locally without hitting network.
	again := svc.SendSMSCode(context.Background(), "13800138000")
	if again.Success || again.RetrySeconds <= 0 {
		t.Fatalf("expected cooldown block, got %+v", again)
	}
	if cd := svc.SMSCooldownSeconds("13800138000"); cd != 60 {
		t.Fatalf("SMSCooldownSeconds = %d, want 60", cd)
	}

	// Verify code -> falls back from sms_login to sms_login_only with rotated mobile_ticket.
	verifyRes := svc.VerifySMSCode(context.Background(), "123456")
	if !verifyRes.Success {
		t.Fatalf("VerifySMSCode failed: %+v", verifyRes)
	}
	if secondForm.Get("mobile_ticket") != "ticket-2" || secondForm.Get("code") != "123456" {
		t.Fatalf("second verify attempt form = %v, want rotated ticket-2", secondForm)
	}
	if !verifyRes.Auth.Authenticated || verifyRes.Auth.UserID != "888001" || verifyRes.Auth.Nickname != "番茄短信读者" || !verifyRes.Auth.IsVIP {
		t.Fatalf("unexpected auth status: %+v", verifyRes.Auth)
	}
	if got := svc.AuthStatus(); !got.Authenticated || got.Nickname != "番茄短信读者" {
		t.Fatalf("persisted AuthStatus = %+v", got)
	}
}

func TestSMSLoginFallsBackToPassportIdentityWhenWebUserInfoUnavailable(t *testing.T) {
	now := time.Date(2026, 12, 17, 18, 0, 0, 0, time.UTC)
	svc, _ := newTestSMSService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/passport/mobile/send_code/v1/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": "success",
				"data":    map[string]any{"mobile_ticket": "t1", "retry_time": 60},
			})
		case "/passport/mobile/sms_login/":
			http.SetCookie(w, &http.Cookie{Name: "sessionid", Value: "mobile-only-sess", Path: "/"})
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "success", "data": map[string]any{}})
		case "/api/reader/user/info":
			// Simulate web reader endpoint rejecting mobile cookie.
			w.WriteHeader(http.StatusUnauthorized)
		case "/passport/account/info/v2/":
			if !strings.Contains(r.Header.Get("Cookie"), "sessionid=mobile-only-sess") {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": "success",
				"data": map[string]any{
					"user_id_str": "777002",
					"name":        "移动端读者",
				},
			})
		default:
			http.NotFound(w, r)
		}
	}, func() time.Time { return now })

	if res := svc.SendSMSCode(context.Background(), "13900139000"); !res.Success {
		t.Fatalf("SendSMSCode failed: %+v", res)
	}
	res := svc.VerifySMSCode(context.Background(), "654321")
	if !res.Success || res.Auth.UserID != "777002" || res.Auth.Nickname != "移动端读者" {
		t.Fatalf("expected passport identity fallback to succeed, got %+v", res)
	}
}

func TestSMSLoginRiskControlsAndErrors(t *testing.T) {
	var mode string
	now := time.Date(2026, 12, 17, 18, 0, 0, 0, time.UTC)
	svc, _ := newTestSMSService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/passport/mobile/send_code/v1/":
			switch mode {
			case "captcha":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"message": "error",
					"data": map[string]any{
						"error_code":                  1105,
						"verify_center_decision_conf": map[string]any{"type": "slide"},
					},
				})
			case "ratelimit":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"message": "error",
					"data":    map[string]any{"error_code": 7, "retry_time": 90},
				})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"message": "success",
					"data":    map[string]any{"mobile_ticket": "t1", "retry_time": 60},
				})
			}
		case "/passport/mobile/sms_login/":
			switch mode {
			case "wrongcode":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"message": "error",
					"data":    map[string]any{"error_code": 1102, "description": "验证码错误"},
				})
			case "expired1203":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"message": "error",
					"data":    map[string]any{"error_code": 1203, "description": "验证码已失效"},
				})
			}
		default:
			http.NotFound(w, r)
		}
	}, func() time.Time { return now })

	// 1. Captcha required
	mode = "captcha"
	res := svc.SendSMSCode(context.Background(), "13800138000")
	if res.Success || !res.CaptchaRequired || res.ErrorCode != 1105 {
		t.Fatalf("expected captcha flag, got %+v", res)
	}

	// 2. Global rate limit (error_code 7)
	mode = "ratelimit"
	res = svc.SendSMSCode(context.Background(), "13800138000")
	if res.Success || res.ErrorCode != 7 || res.RetrySeconds != 90 {
		t.Fatalf("expected rate limit 90s, got %+v", res)
	}
	// Another mobile number is also blocked by platform limit.
	res2 := svc.SendSMSCode(context.Background(), "13900139000")
	if res2.Success || res2.ErrorCode != 7 || res2.RetrySeconds != 90 {
		t.Fatalf("expected global rate limit on other number, got %+v", res2)
	}

	// Advance clock past rate limit.
	now = now.Add(95 * time.Second)
	mode = "ok"
	if res := svc.SendSMSCode(context.Background(), "13800138000"); !res.Success {
		t.Fatalf("SendSMSCode after cooldown failed: %+v", res)
	}

	// 3. Wrong code 1102 allows retry.
	mode = "wrongcode"
	vres := svc.VerifySMSCode(context.Background(), "000000")
	if vres.Success || !vres.CanRetryCode || vres.ErrorCode != 1102 {
		t.Fatalf("expected retryable 1102, got %+v", vres)
	}

	// 4. Error 1203 marks pending login expired; subsequent verify fails immediately without hitting network.
	mode = "expired1203"
	vres = svc.VerifySMSCode(context.Background(), "000000")
	if vres.Success || vres.CanRetryCode || vres.ErrorCode != 1203 {
		t.Fatalf("expected fatal 1203, got %+v", vres)
	}
	vres2 := svc.VerifySMSCode(context.Background(), "111111")
	if vres2.Success || vres2.ErrorCode != 1 {
		t.Fatalf("expected expired pending session error_code=1, got %+v", vres2)
	}

	// 5. ClearAuth clears pending state.
	if err := svc.ClearAuth(); err != nil {
		t.Fatalf("ClearAuth: %v", err)
	}
	vres3 := svc.VerifySMSCode(context.Background(), "111111")
	if vres3.Success || !strings.Contains(vres3.Notice, "请先获取短信验证码") {
		t.Fatalf("expected cleared pending state, got %+v", vres3)
	}
}
