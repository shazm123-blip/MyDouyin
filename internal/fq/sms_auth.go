// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"douyin/internal/bytelogin"
	"douyin/internal/httpbody"
	"douyin/internal/netproxy"
	fqsign "douyin/internal/sign/fq"
)

const (
	defaultPassportAPIOrigin = bytelogin.DefaultPassportOrigin
	passportIdentityPath     = "/passport/account/info/v2/"
	smsRequestTimeout        = bytelogin.RequestTimeout
	maxPassportResponseBytes = bytelogin.MaxResponseBytes
)

// SMSSendResult is returned by Service.SendSMSCode.
type SMSSendResult = bytelogin.SendResult

// SMSVerifyResult is returned by Service.VerifySMSCode.
type SMSVerifyResult struct {
	Success         bool       `json:"success"`
	Auth            AuthStatus `json:"auth,omitempty"`
	CanRetryCode    bool       `json:"can_retry_code,omitempty"`
	CaptchaRequired bool       `json:"captcha_required,omitempty"`
	RetrySeconds    int        `json:"retry_seconds,omitempty"`
	ErrorCode       int64      `json:"error_code,omitempty"`
	Notice          string     `json:"notice"`
}

type smsAuthManager struct {
	sms            *bytelogin.SMSClient
	httpClient     *http.Client
	limiter        *HostLimiter
	auth           *AuthManager
	passportOrigin string
	webBaseURL     string
	appUA          string
	webUA          string
}

func newSMSAuthManager(auth *AuthManager, hc *http.Client, limiter *HostLimiter, passportOrigin, webBaseURL, webUA string, now func() time.Time) *smsAuthManager {
	if now == nil {
		now = time.Now
	}
	origin := cmp.Or(strings.TrimRight(strings.TrimSpace(passportOrigin), "/"), defaultPassportAPIOrigin)
	web := cmp.Or(strings.TrimRight(strings.TrimSpace(webBaseURL), "/"), defaultWebBaseURL)
	if strings.TrimSpace(webUA) == "" {
		webUA = defaultUserAgent
	}
	dev := defaultAppDevice()
	appUA := appUserAgent(dev)
	acctHC := netproxy.AccountClient(hc)

	m := &smsAuthManager{
		httpClient:     acctHC,
		limiter:        limiter,
		auth:           auth,
		passportOrigin: origin,
		webBaseURL:     web,
		appUA:          appUA,
		webUA:          webUA,
	}
	var beforeReq func(ctx context.Context, host string) error
	if limiter != nil {
		beforeReq = limiter.Wait
	}
	m.sms = bytelogin.NewSMSClient(bytelogin.Config{
		Device: bytelogin.DeviceProfile{
			Channel:        dev.Channel,
			AppID:          appAid,
			AppName:        appName,
			VersionCode:    appVersionCode,
			VersionName:    appVersionName,
			DevicePlatform: appDevicePlat,
			Model:          dev.Model,
			Brand:          dev.Brand,
			OSAPI:          strconv.Itoa(dev.OSAPI),
			OSVersion:      dev.OSVersion,
			Resolution:     dev.Resolution,
			DPI:            strconv.Itoa(dev.DPI),
		},
		UserAgent:        appUA,
		ExtraHeaders:     map[string]string{"x-ss-dp": appAid},
		PassportOrigin:   func() string { return origin },
		HTTPClient:       func() *http.Client { return acctHC },
		BeforeRequest:    beforeReq,
		Now:              now,
		MaxResponseBytes: maxPassportResponseBytes,
		Signer: bytelogin.Signer{
			EncodeForm: fqsign.EncodeForm,
			SignPassportGET: func(apiPath string, pairs [][2]string, nowMillis int64, deviceID string) (string, map[string]string) {
				signed := fqsign.SignPassportGET(apiPath, pairs, nowMillis, deviceID, appVersionName, nil)
				return signed.Query, signed.Headers
			},
			SignFormPOST: func(apiPath string, pairs [][2]string, nowMillis int64, deviceID string, body []byte) (string, map[string]string) {
				signed := fqsign.SignFormPOST(apiPath, pairs, nowMillis, deviceID, appVersionName, body, nil)
				return signed.Query, signed.Headers
			},
		},
		AllowCookie: func(name, val string) bool {
			return allowedFanqieCookies[name] && validateCookiePair(name, val) == nil
		},
		HasSessionCookie: hasAuthSessionCookie,
	})
	return m
}

// ParsePhoneNumber normalizes a phone number to "+<cc> <digits>".
// Plain numbers default to China mainland (+86). International numbers must
// include a space or hyphen after the country code, e.g. "+886 0912345678".
func ParsePhoneNumber(raw string) (string, error) {
	return bytelogin.ParsePhoneNumber(raw)
}

func (m *smsAuthManager) Reset() {
	if m == nil {
		return
	}
	m.sms.Reset()
}

func (m *smsAuthManager) CooldownSeconds(rawMobile string) int {
	if m == nil {
		return 0
	}
	return m.sms.CooldownSeconds(rawMobile)
}

// SendCode sends an SMS verification code for Fanqie Novel login.
func (m *smsAuthManager) SendCode(ctx context.Context, rawMobile string) SMSSendResult {
	return m.sms.SendCode(ctx, rawMobile)
}

// VerifyCode validates an SMS verification code and establishes the Fanqie session.
func (m *smsAuthManager) VerifyCode(ctx context.Context, rawCode string) SMSVerifyResult {
	res := m.sms.VerifyCode(ctx, rawCode)
	if !res.Success {
		return SMSVerifyResult{
			CanRetryCode:    res.CanRetryCode,
			CaptchaRequired: res.CaptchaRequired,
			RetrySeconds:    res.RetrySeconds,
			ErrorCode:       res.ErrorCode,
			Notice:          res.Notice,
		}
	}

	uid, nick, avatar, isVIP, err := m.verifyCandidateSession(ctx, res.Cookies)
	if err != nil {
		return SMSVerifyResult{Notice: err.Error()}
	}

	if !m.sms.FinishAttempt(res.Attempt) {
		return SMSVerifyResult{Notice: "登录流程已变更，请重新操作"}
	}

	st, err := m.auth.setVerifiedCookies(res.Cookies, uid, nick, avatar, isVIP)
	if err != nil {
		return SMSVerifyResult{Notice: "保存登录凭证失败：" + bytelogin.SafeMessage(err.Error())}
	}
	return SMSVerifyResult{
		Success: true,
		Auth:    st,
		Notice:  "登录成功",
	}
}

func (m *smsAuthManager) verifyCandidateSession(ctx context.Context, cookies map[string]string) (uid, nick, avatar string, isVIP bool, err error) {
	cookieHeader := formatCookieHeader(cookies)
	if u, n, av, vip, ok := m.probeWebUserInfo(ctx, cookieHeader); ok {
		return u, n, av, vip, nil
	}
	if u, n, av, ok := m.probePassportUserInfo(ctx, cookieHeader); ok {
		return u, n, av, false, nil
	}
	return "", "", "", false, errors.New("登录凭据无效或已过期，请重新登录")
}

func (m *smsAuthManager) probeWebUserInfo(ctx context.Context, cookieHeader string) (uid, nick, avatar string, isVIP, ok bool) {
	if m.httpClient == nil {
		return "", "", "", false, false
	}
	endpoint := m.webBaseURL + "/api/reader/user/info"
	resp, body, err := DoWithRetry(ctx, m.httpClient, m.limiter, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", m.webUA)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Referer", m.webBaseURL+"/")
		req.Header.Set("Cookie", cookieHeader)
		return req, nil
	}, maxChapterBytes)
	if err != nil || resp == nil || resp.StatusCode != http.StatusOK {
		return "", "", "", false, false
	}
	var env struct {
		Code flexInt `json:"code"`
		Data struct {
			ID         flexString `json:"id"`
			UserID     flexString `json:"user_id"`
			UserIDCam  flexString `json:"userId"`
			UID        flexString `json:"uid"`
			Name       string     `json:"name"`
			Nickname   string     `json:"nickname"`
			NickName   string     `json:"nick_name"`
			ScreenName string     `json:"screen_name"`
			AvatarURL  string     `json:"avatar_url"`
			AvatarCam  string     `json:"avatarUrl"`
			Avatar     string     `json:"avatar"`
			IsVIP      flexBool   `json:"is_vip"`
			IsVIPCam   flexBool   `json:"isVip"`
			IsSVIP     flexBool   `json:"is_svip"`
			VIPStatus  flexInt    `json:"vip_status"`
			IsLogin    *flexBool  `json:"is_login"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &env) != nil {
		return "", "", "", false, false
	}
	uid = cmp.Or(env.Data.ID.String(), env.Data.UserID.String(), env.Data.UserIDCam.String(), env.Data.UID.String())
	nick = strings.TrimSpace(cmp.Or(
		strings.TrimSpace(env.Data.Nickname),
		strings.TrimSpace(env.Data.NickName),
		strings.TrimSpace(env.Data.Name),
		strings.TrimSpace(env.Data.ScreenName),
	))
	avatar = strings.TrimSpace(cmp.Or(
		strings.TrimSpace(env.Data.AvatarURL),
		strings.TrimSpace(env.Data.AvatarCam),
		strings.TrimSpace(env.Data.Avatar),
	))
	if env.Code.Int() != 0 || (env.Data.IsLogin != nil && !env.Data.IsLogin.Bool()) || (uid == "" && nick == "") {
		return "", "", "", false, false
	}
	isVIP = env.Data.IsVIP.Bool() || env.Data.IsVIPCam.Bool() || env.Data.IsSVIP.Bool() || env.Data.VIPStatus.Int() > 0
	return uid, nick, avatar, isVIP, true
}

func (m *smsAuthManager) probePassportUserInfo(ctx context.Context, cookieHeader string) (uid, nick, avatar string, ok bool) {
	if m.httpClient == nil {
		return "", "", "", false
	}
	endpoint := m.passportOrigin + passportIdentityPath + "?aid=" + appAid + "&account_sdk_source=app&language=zh"
	reqCtx, cancel := context.WithTimeout(ctx, smsRequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", "", "", false
	}
	req.Header.Set("User-Agent", m.appUA)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", cookieHeader)
	if m.limiter != nil {
		if err := m.limiter.Wait(reqCtx, req.URL.Hostname()); err != nil {
			return "", "", "", false
		}
	}
	resp, err := m.httpClient.Do(req)
	if err != nil || resp == nil {
		return "", "", "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", "", false
	}
	raw, err := httpbody.Read(resp, maxPassportResponseBytes)
	if err != nil {
		return "", "", "", false
	}
	var parsed bytelogin.PassportReply
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&parsed) != nil || strings.ToLower(strings.TrimSpace(parsed.Message)) != "success" {
		return "", "", "", false
	}
	data := parsed.DataMap()
	uid = cmp.Or(bytelogin.JSONString(data, "user_id_str"), bytelogin.JSONString(data, "user_id"))
	if uid == "" || uid == "0" || !isValidUserID(uid) {
		return "", "", "", false
	}
	nick = cmp.Or(bytelogin.JSONString(data, "name"), bytelogin.JSONString(data, "screen_name"), bytelogin.JSONString(data, "username"))
	avatar = cmp.Or(bytelogin.JSONString(data, "avatar_url"), bytelogin.JSONString(data, "avatar"))
	return uid, nick, avatar, true
}

func isValidUserID(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return s != "0"
}
