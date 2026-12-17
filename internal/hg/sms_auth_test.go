// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package hg

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestSMSAccount(t *testing.T) (*AccountService, *accountFixture, *time.Time) {
	t.Helper()
	s, f := newTestAccount(t)
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	s.smsPassport = s.passport
	s.sms = newSMSAuthState()
	s.now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	return s, f, &now
}

func TestParsePhoneNumber(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"13800138000", "+86 13800138000", false},
		{"138-0013-8000", "+86 13800138000", false},
		{"+86 138 0013 8000", "+86 13800138000", false},
		{"+886 0912345678", "+886 0912345678", false},
		{"+852-91234567", "+852 91234567", false},
		{"", "", true},
		{"12345", "", true},
		{"+8860912345678", "", true},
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
		if err != nil || got != tc.want {
			t.Errorf("ParsePhoneNumber(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
}

func TestSMSLoginSendAndVerifyFallbackSavesSession(t *testing.T) {
	s, f, now := newTestSMSAccount(t)

	var gotSendQuery url.Values
	var gotSendHeaders http.Header
	f.handle("/passport/mobile/send_code/v1/", func(w http.ResponseWriter, r *http.Request) {
		gotSendQuery = r.URL.Query()
		gotSendHeaders = r.Header.Clone()
		writeJSON(w, map[string]any{
			"message": "success",
			"data": map[string]any{
				"mobile":        "+86 138******00",
				"mobile_ticket": "ticket-1",
				"retry_time":    60,
			},
		})
	})

	var smsLoginBody string
	var smsLoginHeaders http.Header
	f.handle("/passport/mobile/sms_login/", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		smsLoginBody = string(raw)
		smsLoginHeaders = r.Header.Clone()
		writeJSON(w, map[string]any{
			"message": "error",
			"data": map[string]any{
				"error_code":    1,
				"mobile_ticket": "ticket-2",
			},
		})
	})

	var secondBody string
	f.handle("/passport/mobile/sms_login_only/", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		secondBody = string(raw)
		http.SetCookie(w, &http.Cookie{Name: "sessionid", Value: "hg-sms-sess", Path: "/"})
		http.SetCookie(w, &http.Cookie{Name: "sid_tt", Value: "hg-sms-sid", Path: "/"})
		http.SetCookie(w, &http.Cookie{Name: "ignored_cookie", Value: "drop-me", Path: "/"})
		w.Header().Set("x-tt-token", "hg-sms-token")
		writeJSON(w, map[string]any{
			"message": "success",
			"data":    map[string]any{"user_id": 888},
		})
	})

	f.handle("/reading/user/info/v1/", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Cookie"), "sessionid=hg-sms-sess") || r.Header.Get("x-tt-token") != "hg-sms-token" {
			t.Errorf("profile request cookie=%q token=%q", r.Header.Get("Cookie"), r.Header.Get("x-tt-token"))
		}
		profileOK(w, r)
	})

	ctx := context.Background()
	sendRes := s.SendSMSCode(ctx, "13800138000")
	if !sendRes.Success || sendRes.MaskedMobile != "+86 138******00" || sendRes.RetrySeconds != 60 {
		t.Fatalf("SendSMSCode = %+v", sendRes)
	}
	if gotSendQuery.Get("aid") != appAID || gotSendQuery.Get("app_name") != appName || gotSendQuery.Get("type") != "24" || gotSendQuery.Get("mobile") != "+86 13800138000" {
		t.Fatalf("send_code query = %v", gotSendQuery)
	}
	for _, omitted := range []string{"device_id", "iid", "cdid", "openudid"} {
		if gotSendQuery.Has(omitted) {
			t.Fatalf("send_code query unexpectedly carried %s=%q", omitted, gotSendQuery.Get(omitted))
		}
	}
	for _, hdr := range []string{"x-gorgon", "x-helios", "x-medusa", "x-khronos"} {
		if gotSendHeaders.Get(hdr) == "" {
			t.Fatalf("send_code missing signed header %s", hdr)
		}
	}

	// Cooldown blocks immediate re-send for the same number.
	if rem := s.SMSCooldownSeconds("13800138000"); rem != 60 {
		t.Fatalf("SMSCooldownSeconds = %d, want 60", rem)
	}
	blocked := s.SendSMSCode(ctx, "13800138000")
	if blocked.Success || blocked.RetrySeconds != 60 || f.count("/passport/mobile/send_code/v1/") != 1 {
		t.Fatalf("expected cooldown block, got %+v (hits=%d)", blocked, f.count("/passport/mobile/send_code/v1/"))
	}

	// Verify falls through sms_login/ (error_code=1 + rotated ticket-2) to sms_login_only/.
	verifyRes := s.VerifySMSCode(ctx, "654321")
	if !verifyRes.Success || verifyRes.Account.Name != "红果用户甲" || verifyRes.Account.BizUserID != "7001" {
		t.Fatalf("VerifySMSCode = %+v", verifyRes)
	}
	if smsLoginHeaders.Get("Content-Type") != "application/x-www-form-urlencoded" {
		t.Fatalf("sms_login Content-Type = %q", smsLoginHeaders.Get("Content-Type"))
	}
	sum := md5.Sum([]byte(smsLoginBody))
	if wantStub := strings.ToUpper(hex.EncodeToString(sum[:])); smsLoginHeaders.Get("x-ss-stub") != wantStub {
		t.Fatalf("sms_login x-ss-stub = %q, want %q", smsLoginHeaders.Get("x-ss-stub"), wantStub)
	}
	if !strings.Contains(smsLoginBody, "mobile=%2B86%2013800138000") || !strings.Contains(smsLoginBody, "mobile_ticket=ticket-1") {
		t.Fatalf("sms_login body = %q", smsLoginBody)
	}
	if !strings.Contains(secondBody, "mobile_ticket=ticket-2") {
		t.Fatalf("sms_login_only did not receive rotated ticket-2: %q", secondBody)
	}
	if !s.LoggedIn() || s.CurrentAccount().Name != "红果用户甲" {
		t.Fatalf("account not logged in after verify: loggedIn=%v acct=%+v", s.LoggedIn(), s.CurrentAccount())
	}
	if _, err := os.Stat(s.sessionPath); err != nil {
		t.Fatalf("session file not persisted: %v", err)
	}

	// Advance clock past cooldown to verify expiry.
	*now = now.Add(61 * time.Second)
	if rem := s.SMSCooldownSeconds("13800138000"); rem != 0 {
		t.Fatalf("cooldown did not expire: %d", rem)
	}
}

func TestSMSLoginRateLimitCaptchaErrorsAndLogoutReset(t *testing.T) {
	s, f, now := newTestSMSAccount(t)
	ctx := context.Background()

	// 1. Captcha challenge on send_code.
	f.handle("/passport/mobile/send_code/v1/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"message": "error",
			"data": map[string]any{
				"error_code":                  1105,
				"verify_center_decision_conf": `{"type":"slide"}`,
			},
		})
	})
	capRes := s.SendSMSCode(ctx, "13900139000")
	if capRes.Success || !capRes.CaptchaRequired || capRes.ErrorCode != 1105 {
		t.Fatalf("captcha send = %+v", capRes)
	}

	// 2. Platform rate limit (error_code=7) applies global cooldown.
	f.handle("/passport/mobile/send_code/v1/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"message": "error",
			"data": map[string]any{
				"error_code": 7,
				"retry_time": 120,
			},
		})
	})
	rateRes := s.SendSMSCode(ctx, "13900139000")
	if rateRes.Success || rateRes.ErrorCode != 7 || rateRes.RetrySeconds != 120 {
		t.Fatalf("rate limit send = %+v", rateRes)
	}
	// Different number is also blocked while platform sendUntil is active.
	otherBlocked := s.SendSMSCode(ctx, "13700137000")
	if otherBlocked.Success || otherBlocked.ErrorCode != 7 || otherBlocked.RetrySeconds != 120 {
		t.Fatalf("global rate limit did not block other number: %+v", otherBlocked)
	}
	*now = now.Add(121 * time.Second)

	// 3. Normal send -> 1102 (retryable wrong code) -> 1203 (expires pending session).
	f.handle("/passport/mobile/send_code/v1/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"message": "success",
			"data":    map[string]any{"mobile_ticket": "t-ok", "retry_time": 60},
		})
	})
	if res := s.SendSMSCode(ctx, "13900139000"); !res.Success {
		t.Fatalf("send failed: %+v", res)
	}

	f.handle("/passport/mobile/sms_login/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"message": "error",
			"data":    map[string]any{"error_code": 1102, "description": "验证码错误"},
		})
	})
	wrongRes := s.VerifySMSCode(ctx, "000000")
	if wrongRes.Success || !wrongRes.CanRetryCode || wrongRes.ErrorCode != 1102 {
		t.Fatalf("1102 verify = %+v", wrongRes)
	}

	f.handle("/passport/mobile/sms_login/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"message": "error",
			"data":    map[string]any{"error_code": 1203, "description": "验证码已失效"},
		})
	})
	expRes := s.VerifySMSCode(ctx, "000000")
	if expRes.Success || expRes.CanRetryCode || expRes.ErrorCode != 1203 {
		t.Fatalf("1203 verify = %+v", expRes)
	}
	// Subsequent verify is rejected locally because pending session is marked expired.
	afterExp := s.VerifySMSCode(ctx, "000000")
	if afterExp.Success || afterExp.ErrorCode != 1 {
		t.Fatalf("verify after 1203 = %+v", afterExp)
	}

	// 4. Logout resets any pending SMS session.
	*now = now.Add(61 * time.Second)
	if res := s.SendSMSCode(ctx, "13900139000"); !res.Success {
		t.Fatalf("second send failed: %+v", res)
	}
	if err := s.Logout(); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	afterLogout := s.VerifySMSCode(ctx, "123456")
	if afterLogout.Success || !strings.Contains(afterLogout.Notice, "先获取") {
		t.Fatalf("verify after logout = %+v", afterLogout)
	}
}
