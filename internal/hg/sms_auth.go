// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package hg

import (
	"context"
	"net/http"
	"time"

	"douyin/internal/bytelogin"
	"douyin/internal/hg/hgsign"
	"douyin/internal/netproxy"
)

const (
	defaultSMSPassportBase = bytelogin.DefaultPassportOrigin
	smsPassportUA          = appPackage + "/" + appVersionCode + " (Linux; U; Android 16; zh_CN; 25053RT47C; Build/BP2A.250605.031.A3)"
)

// SMSSendResult is returned by AccountService.SendSMSCode.
type SMSSendResult = bytelogin.SendResult

// SMSVerifyResult is returned by AccountService.VerifySMSCode.
type SMSVerifyResult struct {
	Success         bool    `json:"success"`
	Account         Account `json:"account,omitempty"`
	CanRetryCode    bool    `json:"can_retry_code,omitempty"`
	CaptchaRequired bool    `json:"captcha_required,omitempty"`
	RetrySeconds    int     `json:"retry_seconds,omitempty"`
	ErrorCode       int64   `json:"error_code,omitempty"`
	Notice          string  `json:"notice"`
}

// ParsePhoneNumber normalizes a phone number to "+<cc> <digits>".
// Plain numbers default to China mainland (+86). International numbers must
// include a space or hyphen after the country code, e.g. "+886 0912345678".
func ParsePhoneNumber(raw string) (string, error) {
	return bytelogin.ParsePhoneNumber(raw)
}

func (s *AccountService) newSMSClient() *bytelogin.SMSClient {
	return bytelogin.NewSMSClient(bytelogin.Config{
		Device: bytelogin.DeviceProfile{
			Channel:        "update_64",
			AppID:          appAID,
			AppName:        appName,
			VersionCode:    appVersionCode,
			VersionName:    appVersionName,
			DevicePlatform: "android",
			Model:          "25053RT47C",
			Brand:          "Redmi",
			OSAPI:          "36",
			OSVersion:      "16",
			Resolution:     "1280*2772",
			DPI:            "520",
		},
		UserAgent: smsPassportUA,
		PassportOrigin: func() string {
			return s.smsPassport
		},
		HTTPClient: func() *http.Client {
			return netproxy.AccountClient(s.httpClient())
		},
		Now: func() time.Time {
			return s.now()
		},
		MaxResponseBytes: maxAccountBodyBytes,
		Signer: bytelogin.Signer{
			EncodeForm: hgsign.EncodeForm,
			SignPassportGET: func(apiPath string, pairs [][2]string, nowMillis int64, deviceID string) (string, map[string]string) {
				return hgsign.SignPassportGET(apiPath, pairs, nowMillis, deviceID, appVersionName, nil)
			},
			SignFormPOST: func(apiPath string, pairs [][2]string, nowMillis int64, deviceID string, body []byte) (string, map[string]string) {
				return hgsign.SignFormPOST(apiPath, pairs, nowMillis, deviceID, appVersionName, body, nil)
			},
		},
		AllowCookie: func(name, val string) bool {
			return authCookieNames[name] && validHeaderToken(val)
		},
		HasSessionCookie:    hasHGSessionCookie,
		ValidateHeaderToken: validHeaderToken,
		CaptchaNotice:       "平台要求先完成滑块验证，请切换「网页登录」或「扫码登录」完成验证",
		SendFailedNotice:    "验证码发送失败，请稍后重试或改用扫码/网页登录",
		NoSessionNotice:     "登录未成功，平台未下发登录态，请改用扫码或网页登录",
	})
}

func hasHGSessionCookie(cookies map[string]string) bool {
	for name, val := range cookies {
		if IsSessionCookie(name) && val != "" {
			return true
		}
	}
	return false
}

// SMSCooldownSeconds reports remaining seconds before the given mobile number
// (or the client globally after rate limiting) may request another SMS code.
func (s *AccountService) SMSCooldownSeconds(rawMobile string) int {
	return s.sms.CooldownSeconds(rawMobile)
}

// SendSMSCode sends a mobile SMS verification code via ByteDance's passport
// service for Hongguo account login.
func (s *AccountService) SendSMSCode(ctx context.Context, rawMobile string) SMSSendResult {
	if s.sessionPath == "" {
		return SMSSendResult{Notice: ErrNoProfileDir.Error()}
	}
	return s.sms.SendCode(ctx, rawMobile)
}

// VerifySMSCode validates an SMS verification code and saves the verified
// Hongguo account session.
func (s *AccountService) VerifySMSCode(ctx context.Context, rawCode string) SMSVerifyResult {
	if s.sessionPath == "" {
		return SMSVerifyResult{Notice: ErrNoProfileDir.Error()}
	}
	s.mu.Lock()
	acctGen := s.gen
	s.mu.Unlock()

	res := s.sms.VerifyCode(ctx, rawCode)
	if !res.Success {
		return SMSVerifyResult{
			CanRetryCode:    res.CanRetryCode,
			CaptchaRequired: res.CaptchaRequired,
			RetrySeconds:    res.RetrySeconds,
			ErrorCode:       res.ErrorCode,
			Notice:          res.Notice,
		}
	}

	cand, err := buildCookieSession(res.Cookies, res.Token)
	if err != nil {
		return SMSVerifyResult{
			Notice: "登录未成功，平台未下发登录态，请改用扫码或网页登录",
		}
	}

	acc, err := s.verifyAndSaveLogin(ctx, cand, acctGen)
	if err != nil {
		return SMSVerifyResult{Notice: bytelogin.SafeMessage(err.Error())}
	}

	s.sms.FinishAttempt(res.Attempt)
	return SMSVerifyResult{
		Success: true,
		Account: acc,
		Notice:  "登录成功",
	}
}
