// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package bytelogin

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestParsePhoneNumberAndHelpers(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"13800138000", "+86 13800138000", false},
		{"138-0013-8000", "+86 13800138000", false},
		{"+86 (138) 0013-8000", "+86 13800138000", false},
		{"+886 0912345678", "+886 0912345678", false},
		{"+852-91234567", "+852 91234567", false},
		{"", "", true},
		{"+8860912345678", "", true},
		{"23800138000", "", true},
		{"1380013800", "", true},
		{"1380013800a", "", true},
		{"+12345 1234567", "", true},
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

	if got := MaskPhoneNumber("+86 13800138000"); got != "+86******00" {
		t.Fatalf("MaskPhoneNumber = %q", got)
	}
	if got := MaskPhoneNumber("12345"); got != "****" {
		t.Fatalf("MaskPhoneNumber(short) = %q", got)
	}

	raw := "see https://evil.example/a?x=1 sessionid=secret123 sid_tt=abc"
	redacted := SafeMessage(raw)
	if strings.Contains(redacted, "evil.example") || strings.Contains(redacted, "secret123") || strings.Contains(redacted, "abc") {
		t.Fatalf("SafeMessage leaked sensitive data: %q", redacted)
	}
	if got := len([]rune(SafeMessage(strings.Repeat("汉", 250)))); got != 200 {
		t.Fatalf("SafeMessage rune cap = %d, want 200", got)
	}

	m := map[string]any{
		"str":   "  hi ",
		"num":   json.Number("42"),
		"flt":   float64(7),
		"bool":  true,
		"intSt": " 99 ",
	}
	if JSONString(m, "str") != "hi" || JSONString(m, "num") != "42" || JSONString(m, "flt") != "7" || JSONString(m, "bool") != "true" {
		t.Fatalf("JSONString unexpected results: %+v", m)
	}
	if n, ok := JSONInt64(m, "num"); !ok || n != 42 {
		t.Fatalf("JSONInt64(num) = (%d, %v)", n, ok)
	}
	if n, ok := JSONInt64(m, "intSt"); !ok || n != 99 {
		t.Fatalf("JSONInt64(intSt) = (%d, %v)", n, ok)
	}
}

func testSigner() Signer {
	encode := func(pairs [][2]string) string {
		vals := url.Values{}
		for _, kv := range pairs {
			vals.Set(kv[0], kv[1])
		}
		return vals.Encode()
	}
	return Signer{
		EncodeForm: encode,
		SignPassportGET: func(apiPath string, pairs [][2]string, nowMillis int64, deviceID string) (string, map[string]string) {
			return encode(pairs), map[string]string{"x-test-sig": "get"}
		},
		SignFormPOST: func(apiPath string, pairs [][2]string, nowMillis int64, deviceID string, body []byte) (string, map[string]string) {
			return encode(pairs), map[string]string{"x-test-sig": "post", "Content-Type": "application/x-www-form-urlencoded"}
		},
	}
}

func TestSMSClientGzipSendVerifyFallbackAndReset(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	var beforeCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/passport/mobile/send_code/v1/":
			if r.Header.Get("x-ss-dp") != "9999" || r.Header.Get("x-test-sig") != "get" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			_ = json.NewEncoder(gz).Encode(map[string]any{
				"message": "success",
				"data": map[string]any{
					"mobile_ticket": "tk-1",
					"retry_time":    45,
				},
			})
			_ = gz.Close()
		case "/passport/mobile/sms_login/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": "error",
				"data":    map[string]any{"error_code": 1, "mobile_ticket": "tk-2"},
			})
		case "/passport/mobile/sms_login_only/":
			http.SetCookie(w, &http.Cookie{Name: "sessionid", Value: "s-ok", Path: "/"})
			http.SetCookie(w, &http.Cookie{Name: "blocked", Value: "nope", Path: "/"})
			w.Header().Set("x-tt-token", "tok-1")
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "success", "data": map[string]any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewSMSClient(Config{
		Device: DeviceProfile{
			Channel:     "update_64",
			AppID:       "9999",
			AppName:     "testapp",
			VersionCode: "100",
			VersionName: "1.0.0",
			Model:       "Pixel",
			Brand:       "Google",
			OSAPI:       "36",
			OSVersion:   "16",
			Resolution:  "1080*2400",
			DPI:         "420",
		},
		UserAgent:           "TestUA/1.0",
		ExtraHeaders:        map[string]string{"x-ss-dp": "9999"},
		PassportOrigin:      func() string { return srv.URL },
		HTTPClient:          func() *http.Client { return srv.Client() },
		BeforeRequest:       func(ctx context.Context, host string) error { beforeCalls++; return nil },
		Now:                 func() time.Time { return now },
		Signer:              testSigner(),
		AllowCookie:         func(name, val string) bool { return name == "sessionid" },
		HasSessionCookie:    func(cookies map[string]string) bool { return cookies["sessionid"] != "" },
		ValidateHeaderToken: func(token string) bool { return token != "" },
	})

	sendRes := client.SendCode(context.Background(), "13800138000")
	if !sendRes.Success || sendRes.RetrySeconds != 45 || sendRes.MaskedMobile != "+86******00" {
		t.Fatalf("SendCode = %+v", sendRes)
	}
	if beforeCalls != 1 {
		t.Fatalf("beforeCalls = %d, want 1", beforeCalls)
	}
	if cd := client.CooldownSeconds("13800138000"); cd != 45 {
		t.Fatalf("CooldownSeconds = %d, want 45", cd)
	}

	verifyRes := client.VerifyCode(context.Background(), "123456")
	if !verifyRes.Success || verifyRes.Cookies["sessionid"] != "s-ok" || verifyRes.Cookies["blocked"] != "" || verifyRes.Token != "tok-1" {
		t.Fatalf("VerifyCode = %+v", verifyRes)
	}
	if !client.FinishAttempt(verifyRes.Attempt) {
		t.Fatal("FinishAttempt returned false")
	}
	// After FinishAttempt, pending login is cleared.
	afterFinish := client.VerifyCode(context.Background(), "123456")
	if afterFinish.Success || !strings.Contains(afterFinish.Notice, "请先获取") {
		t.Fatalf("VerifyCode after finish = %+v", afterFinish)
	}

	// Reset invalidates previous attempts.
	now = now.Add(60 * time.Second)
	if res := client.SendCode(context.Background(), "13800138000"); !res.Success {
		t.Fatalf("second SendCode = %+v", res)
	}
	client.Reset()
	if client.FinishAttempt(verifyRes.Attempt) {
		t.Fatal("FinishAttempt succeeded after Reset")
	}
}
