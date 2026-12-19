// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"douyin/internal/netproxy"
	fqsign "douyin/internal/sign/fq"
)

const (
	defaultPassportAPIOrigin = "https://security.snssdk.com"
	passportIdentityPath     = "/passport/account/info/v2/"
	passportBaselineDeviceID = "1905892595378490"
	passportSMSLoginType     = "24"
	smsRequestTimeout        = 15 * time.Second
	maxPassportResponseBytes = 4 << 20
)

var passportAPIAllowlist = map[string]bool{
	"/passport/mobile/send_code/v1/":       true,
	"/passport/mobile/sms_login/":          true,
	"/passport/mobile/sms_login_only/":     true,
	"/passport/mobile/sms_login_continue/": true,
	"/passport/mobile/validate_code/v1/":   true,
}

var (
	passportURLPattern  = regexp.MustCompile(`https?://[^ \t\r\n"']+`)
	passportCredPattern = regexp.MustCompile(`(?i)(sessionid(?:_ss)?|sid_tt|sid_guard|sid_ucp_v1|ssid_ucp_v1|tt_sessionid|uid_tt(?:_ss)?|passport_csrf_token|d_ticket)=[^; \t\r\n"']+`)
)

// SMSSendResult is returned by Service.SendSMSCode.
type SMSSendResult struct {
	Success         bool   `json:"success"`
	MaskedMobile    string `json:"masked_mobile,omitempty"`
	RetrySeconds    int    `json:"retry_seconds,omitempty"`
	CaptchaRequired bool   `json:"captcha_required,omitempty"`
	ErrorCode       int64  `json:"error_code,omitempty"`
	Notice          string `json:"notice"`
}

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

type pendingSMSLogin struct {
	mobile    string
	ticket    string
	loginType string
	deviceID  string
	expired   bool
}

type smsResendEntry struct {
	owner uint64
	until time.Time
}

type smsAuthManager struct {
	mu             sync.Mutex
	httpClient     *http.Client
	limiter        *HostLimiter
	auth           *AuthManager
	now            func() time.Time
	passportOrigin string
	webBaseURL     string
	device         appDevice
	appUA          string
	webUA          string

	gen         uint64
	pending     *pendingSMSLogin
	resend      map[string]smsResendEntry
	sendUntil   time.Time
	verifyUntil time.Time
}

func newSMSAuthManager(auth *AuthManager, hc *http.Client, limiter *HostLimiter, passportOrigin, webBaseURL, webUA string, now func() time.Time) *smsAuthManager {
	if now == nil {
		now = time.Now
	}
	origin := strings.TrimRight(strings.TrimSpace(passportOrigin), "/")
	if origin == "" {
		origin = defaultPassportAPIOrigin
	}
	web := strings.TrimRight(strings.TrimSpace(webBaseURL), "/")
	if web == "" {
		web = defaultWebBaseURL
	}
	if strings.TrimSpace(webUA) == "" {
		webUA = defaultUserAgent
	}
	dev := defaultAppDevice()
	return &smsAuthManager{
		httpClient:     netproxy.AccountClient(hc),
		limiter:        limiter,
		auth:           auth,
		now:            now,
		passportOrigin: origin,
		webBaseURL:     web,
		device:         dev,
		appUA:          appUserAgent(dev),
		webUA:          webUA,
		resend:         make(map[string]smsResendEntry),
	}
}

// ParsePhoneNumber normalizes a phone number to "+<cc> <digits>".
// Plain numbers default to China mainland (+86). International numbers must
// include a space or hyphen after the country code, e.g. "+886 0912345678".
func ParsePhoneNumber(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return "", errors.New("请输入手机号码")
	}
	if rest, ok := strings.CutPrefix(text, "+"); ok {
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		cc := rest[:i]
		after := rest[i:]
		if cc == "" || len(after) == 0 || (after[0] != ' ' && after[0] != '-') {
			return "", errors.New("境外号码请写成 +区号 号码，例如 +886 0912345678")
		}
		return formatPhoneNumber(cc, after[1:])
	}
	return formatPhoneNumber("86", text)
}

func formatPhoneNumber(cc, rawDigits string) (string, error) {
	if len(cc) == 0 || len(cc) > 4 || !isASCIIDigits(cc) {
		return "", errors.New("国家区号格式不正确")
	}
	var digits strings.Builder
	for _, r := range rawDigits {
		switch {
		case r >= '0' && r <= '9':
			digits.WriteRune(r)
		case r == ' ' || r == '-' || r == '(' || r == ')':
			continue
		default:
			return "", errors.New("手机号包含无效字符")
		}
	}
	d := digits.String()
	if cc == "86" {
		if len(d) != 11 || d[0] != '1' {
			return "", errors.New("请输入有效的 11 位中国大陆手机号")
		}
	} else if len(d) < 6 || len(d) > 15 {
		return "", errors.New("请输入有效的境外手机号码")
	}
	return "+" + cc + " " + d, nil
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func maskPhoneNumber(normalized string) string {
	runes := []rune(normalized)
	if len(runes) <= 5 {
		return "****"
	}
	head := string(runes[:3])
	tail := string(runes[len(runes)-2:])
	return head + "******" + tail
}

func safePassportMessage(text string) string {
	s := strings.TrimSpace(text)
	s = passportURLPattern.ReplaceAllString(s, "[url]")
	s = passportCredPattern.ReplaceAllString(s, "${1}=[redacted]")
	runes := []rune(s)
	if len(runes) > 200 {
		return string(runes[:200])
	}
	return s
}

func upsertQueryPair(pairs *[][2]string, key, value string) {
	for i := range *pairs {
		if (*pairs)[i][0] == key {
			(*pairs)[i][1] = value
			return
		}
	}
	*pairs = append(*pairs, [2]string{key, value})
}

func remainingSeconds(deadline, now time.Time) int {
	if deadline.IsZero() || !deadline.After(now) {
		return 0
	}
	diff := deadline.Sub(now)
	secs := int((diff + time.Second - 1) / time.Second)
	if secs < 0 {
		return 0
	}
	return secs
}

func clampInt64(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (m *smsAuthManager) Reset() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.gen++
	m.pending = nil
	m.mu.Unlock()
}

func (m *smsAuthManager) CooldownSeconds(rawMobile string) int {
	if m == nil {
		return 0
	}
	mobile, _ := ParsePhoneNumber(rawMobile)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sendRemainingLocked(mobile, m.now())
}

func (m *smsAuthManager) sendRemainingLocked(mobile string, now time.Time) int {
	for k, entry := range m.resend {
		if !entry.until.After(now) {
			delete(m.resend, k)
		}
	}
	deadline := m.sendUntil
	if mobile != "" {
		if entry, ok := m.resend[mobile]; ok && entry.until.After(deadline) {
			deadline = entry.until
		}
	}
	return remainingSeconds(deadline, now)
}

func (m *smsAuthManager) applySendLimitLocked(seconds int64, now time.Time) int {
	clamped := clampInt64(seconds, 60, 3600)
	deadline := now.Add(time.Duration(clamped) * time.Second)
	if deadline.After(m.sendUntil) {
		m.sendUntil = deadline
	}
	return remainingSeconds(m.sendUntil, now)
}

func (m *smsAuthManager) passportDevicePairs() [][2]string {
	d := m.device
	// Intentionally omit device_id, iid, cdid, and openudid from the URL query:
	// passport endpoints reject fresh/untrusted query device_ids with risk code 2046,
	// while x-medusa still signs with the stable baseline device_id.
	return [][2]string{
		{"ac", "wifi"},
		{"channel", d.Channel},
		{"aid", appAid},
		{"app_name", appName},
		{"version_code", appVersionCode},
		{"version_name", appVersionName},
		{"device_platform", appDevicePlat},
		{"os", "android"},
		{"ssmix", "a"},
		{"device_type", d.Model},
		{"device_brand", d.Brand},
		{"language", "zh"},
		{"os_api", strconv.Itoa(d.OSAPI)},
		{"os_version", d.OSVersion},
		{"manifest_version_code", appVersionCode},
		{"resolution", d.Resolution},
		{"dpi", strconv.Itoa(d.DPI)},
		{"update_version_code", appVersionCode},
		{"host_abi", "arm64-v8a"},
		{"dragon_device_type", "phone"},
		{"pv_player", appVersionCode},
		{"compliance_status", "0"},
		{"need_personal_recommend", "1"},
		{"player_so_load", "1"},
		{"is_android_pad_screen", "0"},
	}
}

func (m *smsAuthManager) signPassportRequest(apiPath string, params [][2]string, deviceID string, form bool) (string, map[string]string, []byte, error) {
	if !passportAPIAllowlist[apiPath] {
		return "", nil, nil, errors.New("不支持的短信登录接口")
	}
	if !isASCIIDigits(deviceID) {
		return "", nil, nil, errors.New("短信登录设备身份无效")
	}

	passportPairs := [][2]string{
		{"aid", appAid},
		{"app_name", appName},
		{"device_platform", appDevicePlat},
	}
	for _, kv := range params {
		if strings.TrimSpace(kv[1]) != "" {
			upsertQueryPair(&passportPairs, kv[0], kv[1])
		}
	}

	var body []byte
	if form {
		body = []byte(fqsign.EncodeForm(passportPairs))
	}

	basePairs := m.passportDevicePairs()
	if !form {
		for _, kv := range passportPairs {
			upsertQueryPair(&basePairs, kv[0], kv[1])
		}
	}

	nowMillis := m.now().UnixMilli()
	var signed fqsign.SignedQuery
	if form {
		signed = fqsign.SignFormPOST(apiPath, basePairs, nowMillis, deviceID, appVersionName, body, nil)
	} else {
		signed = fqsign.SignPassportGET(apiPath, basePairs, nowMillis, deviceID, appVersionName, nil)
	}

	headers := make(map[string]string, len(signed.Headers)+4)
	for k, v := range signed.Headers {
		headers[k] = v
	}
	headers["User-Agent"] = m.appUA
	headers["x-ss-dp"] = appAid
	headers["Accept-Encoding"] = "gzip"

	endpoint := m.passportOrigin + apiPath + "?" + signed.Query
	return endpoint, headers, body, nil
}

type passportReply struct {
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

func (p passportReply) dataMap() map[string]any {
	if p.Data != nil {
		return p.Data
	}
	return map[string]any{}
}

func jsonAnyString(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case json.Number:
		return strings.TrimSpace(x.String())
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		return ""
	}
}

func jsonAnyInt64(m map[string]any, key string) (int64, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	switch x := v.(type) {
	case json.Number:
		n, err := x.Int64()
		if err == nil {
			return n, true
		}
		f, err := x.Float64()
		if err == nil {
			return int64(f), true
		}
	case float64:
		return int64(x), true
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		if err == nil {
			return n, true
		}
	}
	return 0, false
}

func (m *smsAuthManager) doPassportRequest(ctx context.Context, apiPath string, params [][2]string, deviceID string, form bool) (passportReply, []*http.Cookie, error) {
	if m.httpClient == nil {
		return passportReply{}, nil, errors.New("HTTP 客户端未就绪")
	}
	endpoint, headers, body, err := m.signPassportRequest(apiPath, params, deviceID, form)
	if err != nil {
		return passportReply{}, nil, err
	}
	method := http.MethodGet
	if form {
		method = http.MethodPost
	}
	reqCtx, cancel := context.WithTimeout(ctx, smsRequestTimeout)
	defer cancel()

	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, endpoint, bodyReader)
	if err != nil {
		return passportReply{}, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if m.limiter != nil {
		if err := m.limiter.Wait(reqCtx, req.URL.Hostname()); err != nil {
			return passportReply{}, nil, err
		}
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return passportReply{}, nil, err
	}
	defer resp.Body.Close()

	var reader io.Reader = io.LimitReader(resp.Body, maxPassportResponseBytes)
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		zr, zerr := gzip.NewReader(resp.Body)
		if zerr != nil {
			return passportReply{}, resp.Cookies(), zerr
		}
		defer zr.Close()
		reader = io.LimitReader(zr, maxPassportResponseBytes)
	}
	raw, err := io.ReadAll(reader)
	if err != nil {
		return passportReply{}, resp.Cookies(), err
	}

	var parsed passportReply
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err != nil {
		return passportReply{
			Message: "error",
			Data: map[string]any{
				"description": fmt.Sprintf("短信登录接口返回非 JSON 内容 (HTTP %d)", resp.StatusCode),
			},
		}, resp.Cookies(), nil
	}
	return parsed, resp.Cookies(), nil
}

func absorbAllowedCookies(dst map[string]string, cookies []*http.Cookie) {
	for _, c := range cookies {
		if c == nil {
			continue
		}
		name := strings.TrimSpace(c.Name)
		val := strings.TrimSpace(c.Value)
		if name == "" {
			continue
		}
		if c.MaxAge < 0 || val == "" {
			delete(dst, name)
			continue
		}
		if !allowedFanqieCookies[name] {
			continue
		}
		if validateCookiePair(name, val) == nil {
			dst[name] = val
		}
	}
}

// SendCode sends an SMS verification code for Fanqie Novel login.
func (m *smsAuthManager) SendCode(ctx context.Context, rawMobile string) SMSSendResult {
	normalized, err := ParsePhoneNumber(rawMobile)
	if err != nil {
		return SMSSendResult{Notice: err.Error()}
	}

	now := m.now()
	m.mu.Lock()
	remaining := m.sendRemainingLocked(normalized, now)
	if remaining > 0 {
		platformLimited := remainingSeconds(m.sendUntil, now) > 0
		m.mu.Unlock()
		return smsSendLimitedResult(remaining, platformLimited)
	}
	m.gen++
	attempt := m.gen
	m.resend[normalized] = smsResendEntry{
		owner: attempt,
		until: now.Add(smsRequestTimeout),
	}
	m.mu.Unlock()

	params := [][2]string{
		{"mobile", normalized},
		{"type", passportSMSLoginType},
	}
	reply, _, callErr := m.doPassportRequest(ctx, "/passport/mobile/send_code/v1/", params, passportBaselineDeviceID, false)

	now = m.now()
	m.mu.Lock()
	if cur, ok := m.resend[normalized]; ok && cur.owner == attempt {
		delete(m.resend, normalized)
	}
	if callErr != nil {
		m.mu.Unlock()
		return SMSSendResult{Notice: "发送验证码失败，请检查网络后重试"}
	}

	data := reply.dataMap()
	errCode, _ := jsonAnyInt64(data, "error_code")
	if errCode == 7 {
		retryTime, ok := jsonAnyInt64(data, "retry_time")
		if !ok {
			retryTime = 60
		}
		rem := m.applySendLimitLocked(retryTime, now)
		replaced := m.gen != attempt
		m.mu.Unlock()
		if replaced {
			return SMSSendResult{Notice: "登录流程已变更，请重新操作"}
		}
		return smsSendLimitedResult(rem, true)
	}
	if _, hasVerify := data["verify_center_decision_conf"]; hasVerify {
		m.mu.Unlock()
		return SMSSendResult{
			CaptchaRequired: true,
			ErrorCode:       errCode,
			Notice:          "平台要求先完成滑块验证，请切换「网页登录」完成验证",
		}
	}
	if strings.ToLower(strings.TrimSpace(reply.Message)) != "success" {
		m.mu.Unlock()
		desc := safePassportMessage(jsonAnyString(data, "description"))
		notice := "验证码发送失败，请稍后重试或改用网页登录"
		if desc != "" {
			if errCode != 0 {
				notice = fmt.Sprintf("%s（错误码 %d）", desc, errCode)
			} else {
				notice = desc
			}
		}
		return SMSSendResult{
			ErrorCode: errCode,
			Notice:    notice,
		}
	}

	ticket := jsonAnyString(data, "mobile_ticket")
	masked := firstNonEmpty(jsonAnyString(data, "mobile"), maskPhoneNumber(normalized))
	retryTime, ok := jsonAnyInt64(data, "retry_time")
	if !ok {
		retryTime = 60
	}
	retrySecs := int(clampInt64(retryTime, 30, 300))
	deadline := now.Add(time.Duration(retrySecs) * time.Second)
	if cur, exists := m.resend[normalized]; !exists || deadline.After(cur.until) {
		m.resend[normalized] = smsResendEntry{owner: attempt, until: deadline}
	}
	if m.gen != attempt {
		m.mu.Unlock()
		return SMSSendResult{Notice: "登录流程已变更，请重新操作"}
	}
	m.pending = &pendingSMSLogin{
		mobile:    normalized,
		ticket:    ticket,
		loginType: passportSMSLoginType,
		deviceID:  passportBaselineDeviceID,
		expired:   false,
	}
	m.mu.Unlock()

	return SMSSendResult{
		Success:      true,
		MaskedMobile: masked,
		RetrySeconds: retrySecs,
		Notice:       "验证码已发送，请查收短信",
	}
}

func smsSendLimitedResult(remaining int, platform bool) SMSSendResult {
	var code int64
	if platform {
		code = 7
	}
	notice := fmt.Sprintf("请求过于频繁，请 %d 秒后重试", remaining)
	if !platform {
		notice = fmt.Sprintf("请 %d 秒后再重新获取验证码", remaining)
	}
	return SMSSendResult{
		RetrySeconds: remaining,
		ErrorCode:    code,
		Notice:       notice,
	}
}

// VerifyCode validates an SMS verification code and establishes the Fanqie session.
func (m *smsAuthManager) VerifyCode(ctx context.Context, rawCode string) SMSVerifyResult {
	code := strings.TrimSpace(rawCode)
	if len(code) < 4 || len(code) > 8 || !isASCIIDigits(code) {
		return SMSVerifyResult{
			CanRetryCode: true,
			Notice:       "请输入 4~8 位数字验证码",
		}
	}

	now := m.now()
	m.mu.Lock()
	if m.pending == nil {
		m.mu.Unlock()
		return SMSVerifyResult{Notice: "请先获取短信验证码"}
	}
	if m.pending.expired {
		m.mu.Unlock()
		return SMSVerifyResult{
			ErrorCode: 1,
			Notice:    "本次登录会话已失效，请重新获取验证码",
		}
	}
	if rem := remainingSeconds(m.verifyUntil, now); rem > 0 {
		m.mu.Unlock()
		return SMSVerifyResult{
			RetrySeconds: rem,
			ErrorCode:    7,
			Notice:       fmt.Sprintf("请求过于频繁，请 %d 秒后重试", rem),
		}
	}
	pending := *m.pending
	attempt := m.gen
	m.mu.Unlock()

	ticket := pending.ticket
	collected := make(map[string]string)
	var firstSessionNotice string
	var firstSessionCode int64

	type verifyEndpoint struct {
		path string
		form bool
	}
	attempts := []verifyEndpoint{
		{"/passport/mobile/sms_login/", true},
		{"/passport/mobile/sms_login_only/", true},
		{"/passport/mobile/sms_login_continue/", true},
		{"/passport/mobile/validate_code/v1/", false},
		{"/passport/mobile/validate_code/v1/", true},
	}

	for _, ep := range attempts {
		params := [][2]string{
			{"mobile", pending.mobile},
			{"code", code},
			{"type", pending.loginType},
			{"mobile_ticket", ticket},
		}
		reply, setCookies, callErr := m.doPassportRequest(ctx, ep.path, params, pending.deviceID, ep.form)
		if callErr != nil {
			return SMSVerifyResult{
				CanRetryCode: true,
				Notice:       "校验验证码失败，请检查网络后重试",
			}
		}

		m.mu.Lock()
		changed := m.gen != attempt
		m.mu.Unlock()
		if changed {
			return SMSVerifyResult{Notice: "登录流程已变更，请重新操作"}
		}

		absorbAllowedCookies(collected, setCookies)
		data := reply.dataMap()
		errCode, _ := jsonAnyInt64(data, "error_code")

		if errCode == 7 {
			retryTime, ok := jsonAnyInt64(data, "retry_time")
			if !ok {
				retryTime = 60
			}
			now := m.now()
			deadline := now.Add(time.Duration(clampInt64(retryTime, 60, 3600)) * time.Second)
			m.mu.Lock()
			if m.gen != attempt {
				m.mu.Unlock()
				return SMSVerifyResult{Notice: "登录会话已变更"}
			}
			if deadline.After(m.verifyUntil) {
				m.verifyUntil = deadline
			}
			if deadline.After(m.sendUntil) {
				m.sendUntil = deadline
			}
			rem := remainingSeconds(m.verifyUntil, now)
			m.mu.Unlock()
			return SMSVerifyResult{
				RetrySeconds: rem,
				ErrorCode:    7,
				Notice:       fmt.Sprintf("请求过于频繁，请 %d 秒后重试", rem),
			}
		}

		if hasAuthSessionCookie(collected) {
			break
		}

		if freshTicket := jsonAnyString(data, "mobile_ticket"); freshTicket != "" {
			ticket = freshTicket
			m.mu.Lock()
			if m.gen != attempt {
				m.mu.Unlock()
				return SMSVerifyResult{Notice: "登录会话已变更"}
			}
			if m.pending != nil {
				m.pending.ticket = freshTicket
			}
			m.mu.Unlock()
		}

		if _, hasVerify := data["verify_center_decision_conf"]; hasVerify {
			return SMSVerifyResult{
				CaptchaRequired: true,
				ErrorCode:       errCode,
				Notice:          "平台要求先完成滑块验证，请切换「网页登录」完成验证",
			}
		}

		switch errCode {
		case 0, 1:
			if errCode == 1 && firstSessionNotice == "" {
				firstSessionNotice = "会话过期，请重新获取验证码（错误码 1）"
				firstSessionCode = 1
			}
			continue
		case 1203:
			m.mu.Lock()
			if m.gen != attempt {
				m.mu.Unlock()
				return SMSVerifyResult{Notice: "登录会话已变更"}
			}
			if m.pending != nil {
				m.pending.expired = true
				m.pending.ticket = ""
			}
			m.mu.Unlock()
			desc := safePassportMessage(jsonAnyString(data, "description"))
			notice := "错误次数过多或验证码已过期，请重新获取验证码（错误码 1203）"
			if desc != "" {
				notice = fmt.Sprintf("%s（错误码 1203）", desc)
			}
			return SMSVerifyResult{
				ErrorCode: 1203,
				Notice:    notice,
			}
		default:
			desc := safePassportMessage(jsonAnyString(data, "description"))
			notice := fmt.Sprintf("验证码校验失败（错误码 %d）", errCode)
			if desc != "" {
				notice = fmt.Sprintf("%s（错误码 %d）", desc, errCode)
			}
			return SMSVerifyResult{
				CanRetryCode: errCode == 1102,
				ErrorCode:    errCode,
				Notice:       notice,
			}
		}
	}

	if !hasAuthSessionCookie(collected) {
		if firstSessionNotice != "" {
			return SMSVerifyResult{
				ErrorCode: firstSessionCode,
				Notice:    firstSessionNotice,
			}
		}
		return SMSVerifyResult{
			Notice: "登录未成功，平台未下发登录态，请改用网页登录",
		}
	}

	uid, nick, avatar, isVIP, err := m.verifyCandidateSession(ctx, collected)
	if err != nil {
		return SMSVerifyResult{Notice: err.Error()}
	}

	m.mu.Lock()
	if m.gen != attempt {
		m.mu.Unlock()
		return SMSVerifyResult{Notice: "登录流程已变更，请重新操作"}
	}
	m.pending = nil
	m.mu.Unlock()

	st, err := m.auth.setVerifiedCookies(collected, uid, nick, avatar, isVIP)
	if err != nil {
		return SMSVerifyResult{Notice: "保存登录凭证失败：" + safePassportMessage(err.Error())}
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
	uid = firstNonEmpty(env.Data.ID.String(), env.Data.UserID.String(), env.Data.UserIDCam.String(), env.Data.UID.String())
	nick = firstNonEmpty(env.Data.Nickname, env.Data.NickName, env.Data.Name, env.Data.ScreenName)
	avatar = firstNonEmpty(env.Data.AvatarURL, env.Data.AvatarCam, env.Data.Avatar)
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
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxPassportResponseBytes))
	if err != nil {
		return "", "", "", false
	}
	var parsed passportReply
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&parsed) != nil || strings.ToLower(strings.TrimSpace(parsed.Message)) != "success" {
		return "", "", "", false
	}
	data := parsed.dataMap()
	uid = firstNonEmpty(jsonAnyString(data, "user_id_str"), jsonAnyString(data, "user_id"))
	if uid == "" || uid == "0" || !isValidUserID(uid) {
		return "", "", "", false
	}
	nick = firstNonEmpty(jsonAnyString(data, "name"), jsonAnyString(data, "screen_name"), jsonAnyString(data, "username"))
	avatar = firstNonEmpty(jsonAnyString(data, "avatar_url"), jsonAnyString(data, "avatar"))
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
