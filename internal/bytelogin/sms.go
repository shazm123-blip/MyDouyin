// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

// Package bytelogin implements shared ByteDance mobile passport SMS
// authentication primitives (phone normalization, message redaction, signed
// passport requests, cooldown/rate-limit tracking, and multi-endpoint verify
// fallback) parameterized by app-specific config and signer hooks.
package bytelogin

import (
	"bytes"
	"cmp"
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
)

const (
	DefaultPassportOrigin = "https://security.snssdk.com"
	BaselineDeviceID      = "1905892595378490"
	SMSLoginType          = "24"
	RequestTimeout        = 15 * time.Second
	MaxResponseBytes      = 4 << 20
)

const (
	defaultCaptchaNotice    = "平台要求先完成滑块验证，请切换「网页登录」完成验证"
	defaultSendFailedNotice = "验证码发送失败，请稍后重试或改用网页登录"
	defaultNoSessionNotice  = "登录未成功，平台未下发登录态，请改用网页登录"
)

var passportAllowlist = map[string]bool{
	"/passport/mobile/send_code/v1/":       true,
	"/passport/mobile/sms_login/":          true,
	"/passport/mobile/sms_login_only/":     true,
	"/passport/mobile/sms_login_continue/": true,
	"/passport/mobile/validate_code/v1/":   true,
}

type verifyEndpoint struct {
	path string
	form bool
}

var verifyEndpoints = []verifyEndpoint{
	{"/passport/mobile/sms_login/", true},
	{"/passport/mobile/sms_login_only/", true},
	{"/passport/mobile/sms_login_continue/", true},
	{"/passport/mobile/validate_code/v1/", false},
	{"/passport/mobile/validate_code/v1/", true},
}

var (
	urlPattern  = regexp.MustCompile(`https?://[^ \t\r\n"']+`)
	credPattern = regexp.MustCompile(`(?i)(sessionid(?:_ss)?|sid_tt|sid_guard|sid_ucp_v1|ssid_ucp_v1|tt_sessionid|uid_tt(?:_ss)?|passport_csrf_token|d_ticket)=[^; \t\r\n"']+`)
)

// SendResult is returned by SMSClient.SendCode.
type SendResult struct {
	Success         bool   `json:"success"`
	MaskedMobile    string `json:"masked_mobile,omitempty"`
	RetrySeconds    int    `json:"retry_seconds,omitempty"`
	CaptchaRequired bool   `json:"captcha_required,omitempty"`
	ErrorCode       int64  `json:"error_code,omitempty"`
	Notice          string `json:"notice"`
}

// VerifyResult is returned by SMSClient.VerifyCode.
type VerifyResult struct {
	Success         bool
	Cookies         map[string]string
	Token           string
	Attempt         uint64
	CanRetryCode    bool
	CaptchaRequired bool
	RetrySeconds    int
	ErrorCode       int64
	Notice          string
}

// DeviceProfile holds the app/device metadata sent on ByteDance passport queries.
type DeviceProfile struct {
	Channel        string
	AppID          string
	AppName        string
	VersionCode    string
	VersionName    string
	DevicePlatform string
	Model          string
	Brand          string
	OSAPI          string
	OSVersion      string
	Resolution     string
	DPI            string
}

// PassportPairs returns the baseline query parameters for passport endpoints.
// It intentionally omits device_id, iid, cdid, and openudid from the URL query:
// passport endpoints reject fresh/untrusted query device_ids with risk code 2046,
// while x-medusa still signs with the stable baseline device_id.
func (d DeviceProfile) PassportPairs() [][2]string {
	plat := cmp.Or(d.DevicePlatform, "android")
	return [][2]string{
		{"ac", "wifi"},
		{"channel", d.Channel},
		{"aid", d.AppID},
		{"app_name", d.AppName},
		{"version_code", d.VersionCode},
		{"version_name", d.VersionName},
		{"device_platform", plat},
		{"os", "android"},
		{"ssmix", "a"},
		{"device_type", d.Model},
		{"device_brand", d.Brand},
		{"language", "zh"},
		{"os_api", d.OSAPI},
		{"os_version", d.OSVersion},
		{"manifest_version_code", d.VersionCode},
		{"resolution", d.Resolution},
		{"dpi", d.DPI},
		{"update_version_code", d.VersionCode},
		{"host_abi", "arm64-v8a"},
		{"dragon_device_type", "phone"},
		{"pv_player", d.VersionCode},
		{"compliance_status", "0"},
		{"need_personal_recommend", "1"},
		{"player_so_load", "1"},
		{"is_android_pad_screen", "0"},
	}
}

// Signer supplies the app-specific ByteDance passport request signing hooks.
type Signer struct {
	EncodeForm      func(pairs [][2]string) string
	SignPassportGET func(apiPath string, pairs [][2]string, nowMillis int64, deviceID string) (query string, headers map[string]string)
	SignFormPOST    func(apiPath string, pairs [][2]string, nowMillis int64, deviceID string, body []byte) (query string, headers map[string]string)
}

// Config parameterizes an SMSClient for a specific ByteDance app.
type Config struct {
	Device              DeviceProfile
	UserAgent           string
	ExtraHeaders        map[string]string
	PassportOrigin      func() string
	HTTPClient          func() *http.Client
	BeforeRequest       func(ctx context.Context, host string) error
	Now                 func() time.Time
	MaxResponseBytes    int64
	Signer              Signer
	AllowCookie         func(name, val string) bool
	HasSessionCookie    func(cookies map[string]string) bool
	ValidateHeaderToken func(token string) bool
	CaptchaNotice       string
	SendFailedNotice    string
	NoSessionNotice     string
}

type pendingLogin struct {
	mobile    string
	ticket    string
	loginType string
	deviceID  string
	expired   bool
}

type resendEntry struct {
	owner uint64
	until time.Time
}

// SMSClient manages ByteDance passport SMS code sending, cooldown tracking,
// and multi-endpoint verification fallback.
type SMSClient struct {
	cfg Config

	mu          sync.Mutex
	gen         uint64
	pending     *pendingLogin
	resend      map[string]resendEntry
	sendUntil   time.Time
	verifyUntil time.Time
}

// NewSMSClient constructs a new SMSClient with cfg.
func NewSMSClient(cfg Config) *SMSClient {
	if cfg.MaxResponseBytes <= 0 {
		cfg.MaxResponseBytes = MaxResponseBytes
	}
	if cfg.CaptchaNotice == "" {
		cfg.CaptchaNotice = defaultCaptchaNotice
	}
	if cfg.SendFailedNotice == "" {
		cfg.SendFailedNotice = defaultSendFailedNotice
	}
	if cfg.NoSessionNotice == "" {
		cfg.NoSessionNotice = defaultNoSessionNotice
	}
	return &SMSClient{
		cfg:    cfg,
		resend: make(map[string]resendEntry),
	}
}

func (c *SMSClient) now() time.Time {
	if c.cfg.Now != nil {
		return c.cfg.Now()
	}
	return time.Now()
}

func (c *SMSClient) passportOrigin() string {
	if c.cfg.PassportOrigin != nil {
		if origin := strings.TrimRight(strings.TrimSpace(c.cfg.PassportOrigin()), "/"); origin != "" {
			return origin
		}
	}
	return DefaultPassportOrigin
}

// Reset invalidates any in-flight or pending SMS login session.
func (c *SMSClient) Reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.gen++
	c.pending = nil
	c.mu.Unlock()
}

// FinishAttempt clears the pending login state if no newer attempt or Reset
// occurred since attempt started, reporting whether attempt is still current.
func (c *SMSClient) FinishAttempt(attempt uint64) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != attempt {
		return false
	}
	c.pending = nil
	return true
}

// CooldownSeconds reports remaining seconds before rawMobile (or the client
// globally after rate limiting) may request another SMS code.
func (c *SMSClient) CooldownSeconds(rawMobile string) int {
	if c == nil {
		return 0
	}
	mobile, _ := ParsePhoneNumber(rawMobile)
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sendRemainingLocked(mobile, now)
}

func (c *SMSClient) sendRemainingLocked(mobile string, now time.Time) int {
	if c.resend == nil {
		c.resend = make(map[string]resendEntry)
	}
	for k, entry := range c.resend {
		if !entry.until.After(now) {
			delete(c.resend, k)
		}
	}
	deadline := c.sendUntil
	if mobile != "" {
		if entry, ok := c.resend[mobile]; ok && entry.until.After(deadline) {
			deadline = entry.until
		}
	}
	return RemainingSeconds(deadline, now)
}

func (c *SMSClient) applySendLimitLocked(seconds int64, now time.Time) int {
	clamped := ClampInt64(seconds, 60, 3600)
	deadline := now.Add(time.Duration(clamped) * time.Second)
	if deadline.After(c.sendUntil) {
		c.sendUntil = deadline
	}
	return RemainingSeconds(c.sendUntil, now)
}

func (c *SMSClient) signPassportRequest(apiPath string, params [][2]string, deviceID string, form bool) (string, map[string]string, []byte, error) {
	if !passportAllowlist[apiPath] {
		return "", nil, nil, errors.New("不支持的短信登录接口")
	}
	if !IsASCIIDigits(deviceID) {
		return "", nil, nil, errors.New("短信登录设备身份无效")
	}

	plat := cmp.Or(c.cfg.Device.DevicePlatform, "android")
	passportPairs := [][2]string{
		{"aid", c.cfg.Device.AppID},
		{"app_name", c.cfg.Device.AppName},
		{"device_platform", plat},
	}
	for _, kv := range params {
		if strings.TrimSpace(kv[1]) != "" {
			UpsertPair(&passportPairs, kv[0], kv[1])
		}
	}

	var body []byte
	if form {
		body = []byte(c.cfg.Signer.EncodeForm(passportPairs))
	}

	basePairs := c.cfg.Device.PassportPairs()
	if !form {
		for _, kv := range passportPairs {
			UpsertPair(&basePairs, kv[0], kv[1])
		}
	}

	nowMillis := c.now().UnixMilli()
	var query string
	var signedHeaders map[string]string
	if form {
		query, signedHeaders = c.cfg.Signer.SignFormPOST(apiPath, basePairs, nowMillis, deviceID, body)
	} else {
		query, signedHeaders = c.cfg.Signer.SignPassportGET(apiPath, basePairs, nowMillis, deviceID)
	}

	headers := make(map[string]string, len(signedHeaders)+len(c.cfg.ExtraHeaders)+2)
	for k, v := range signedHeaders {
		headers[k] = v
	}
	for k, v := range c.cfg.ExtraHeaders {
		headers[k] = v
	}
	headers["User-Agent"] = c.cfg.UserAgent
	headers["Accept-Encoding"] = "gzip"

	endpoint := c.passportOrigin() + apiPath + "?" + query
	return endpoint, headers, body, nil
}

func (c *SMSClient) doPassportRequest(ctx context.Context, apiPath string, params [][2]string, deviceID string, form bool) (PassportReply, []*http.Cookie, string, error) {
	var hc *http.Client
	if c.cfg.HTTPClient != nil {
		hc = c.cfg.HTTPClient()
	}
	if hc == nil {
		return PassportReply{}, nil, "", errors.New("HTTP 客户端未就绪")
	}
	endpoint, headers, body, err := c.signPassportRequest(apiPath, params, deviceID, form)
	if err != nil {
		return PassportReply{}, nil, "", err
	}
	method := http.MethodGet
	if form {
		method = http.MethodPost
	}
	reqCtx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()

	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, endpoint, bodyReader)
	if err != nil {
		return PassportReply{}, nil, "", err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if c.cfg.BeforeRequest != nil {
		if err := c.cfg.BeforeRequest(reqCtx, req.URL.Hostname()); err != nil {
			return PassportReply{}, nil, "", err
		}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return PassportReply{}, nil, "", err
	}
	defer resp.Body.Close()

	token := ""
	if c.cfg.ValidateHeaderToken != nil {
		if t := resp.Header.Get("x-tt-token"); c.cfg.ValidateHeaderToken(t) {
			token = t
		}
	}

	maxBytes := c.cfg.MaxResponseBytes
	var reader io.Reader = io.LimitReader(resp.Body, maxBytes)
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		zr, zerr := gzip.NewReader(resp.Body)
		if zerr != nil {
			return PassportReply{}, resp.Cookies(), token, zerr
		}
		defer zr.Close()
		reader = io.LimitReader(zr, maxBytes)
	}
	raw, err := io.ReadAll(reader)
	if err != nil {
		return PassportReply{}, resp.Cookies(), token, err
	}

	var parsed PassportReply
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err != nil {
		return PassportReply{
			Message: "error",
			Data: map[string]any{
				"description": fmt.Sprintf("短信登录接口返回非 JSON 内容 (HTTP %d)", resp.StatusCode),
			},
		}, resp.Cookies(), token, nil
	}
	return parsed, resp.Cookies(), token, nil
}

// SendCode sends a mobile SMS verification code via ByteDance passport.
func (c *SMSClient) SendCode(ctx context.Context, rawMobile string) SendResult {
	normalized, err := ParsePhoneNumber(rawMobile)
	if err != nil {
		return SendResult{Notice: err.Error()}
	}

	now := c.now()
	c.mu.Lock()
	remaining := c.sendRemainingLocked(normalized, now)
	if remaining > 0 {
		platformLimited := RemainingSeconds(c.sendUntil, now) > 0
		c.mu.Unlock()
		return sendLimitedResult(remaining, platformLimited)
	}
	c.gen++
	attempt := c.gen
	c.resend[normalized] = resendEntry{
		owner: attempt,
		until: now.Add(RequestTimeout),
	}
	c.mu.Unlock()

	params := [][2]string{
		{"mobile", normalized},
		{"type", SMSLoginType},
	}
	reply, _, _, callErr := c.doPassportRequest(ctx, "/passport/mobile/send_code/v1/", params, BaselineDeviceID, false)

	now = c.now()
	c.mu.Lock()
	if cur, ok := c.resend[normalized]; ok && cur.owner == attempt {
		delete(c.resend, normalized)
	}
	if callErr != nil {
		c.mu.Unlock()
		return SendResult{Notice: "发送验证码失败，请检查网络后重试"}
	}

	data := reply.DataMap()
	errCode, _ := JSONInt64(data, "error_code")
	if errCode == 7 {
		retryTime, ok := JSONInt64(data, "retry_time")
		if !ok {
			retryTime = 60
		}
		rem := c.applySendLimitLocked(retryTime, now)
		replaced := c.gen != attempt
		c.mu.Unlock()
		if replaced {
			return SendResult{Notice: "登录流程已变更，请重新操作"}
		}
		return sendLimitedResult(rem, true)
	}
	if _, hasVerify := data["verify_center_decision_conf"]; hasVerify {
		c.mu.Unlock()
		return SendResult{
			CaptchaRequired: true,
			ErrorCode:       errCode,
			Notice:          c.cfg.CaptchaNotice,
		}
	}
	if strings.ToLower(strings.TrimSpace(reply.Message)) != "success" {
		c.mu.Unlock()
		desc := SafeMessage(JSONString(data, "description"))
		notice := c.cfg.SendFailedNotice
		if desc != "" {
			if errCode != 0 {
				notice = fmt.Sprintf("%s（错误码 %d）", desc, errCode)
			} else {
				notice = desc
			}
		}
		return SendResult{
			ErrorCode: errCode,
			Notice:    notice,
		}
	}

	ticket := JSONString(data, "mobile_ticket")
	masked := cmp.Or(JSONString(data, "mobile"), MaskPhoneNumber(normalized))
	retryTime, ok := JSONInt64(data, "retry_time")
	if !ok {
		retryTime = 60
	}
	retrySecs := int(ClampInt64(retryTime, 30, 300))
	deadline := now.Add(time.Duration(retrySecs) * time.Second)
	if cur, exists := c.resend[normalized]; !exists || deadline.After(cur.until) {
		c.resend[normalized] = resendEntry{owner: attempt, until: deadline}
	}
	if c.gen != attempt {
		c.mu.Unlock()
		return SendResult{Notice: "登录流程已变更，请重新操作"}
	}
	c.pending = &pendingLogin{
		mobile:    normalized,
		ticket:    ticket,
		loginType: SMSLoginType,
		deviceID:  BaselineDeviceID,
		expired:   false,
	}
	c.mu.Unlock()

	return SendResult{
		Success:      true,
		MaskedMobile: masked,
		RetrySeconds: retrySecs,
		Notice:       "验证码已发送，请查收短信",
	}
}

func sendLimitedResult(remaining int, platform bool) SendResult {
	var code int64
	notice := fmt.Sprintf("请 %d 秒后再重新获取验证码", remaining)
	if platform {
		code = 7
		notice = fmt.Sprintf("请求过于频繁，请 %d 秒后重试", remaining)
	}
	return SendResult{
		RetrySeconds: remaining,
		ErrorCode:    code,
		Notice:       notice,
	}
}

// VerifyCode validates an SMS code across the ByteDance passport verify
// endpoints and returns the collected auth cookies (and optional header token).
// When Success is true, the caller must validate/persist the session and then
// call FinishAttempt(res.Attempt).
func (c *SMSClient) VerifyCode(ctx context.Context, rawCode string) VerifyResult {
	code := strings.TrimSpace(rawCode)
	if len(code) < 4 || len(code) > 8 || !IsASCIIDigits(code) {
		return VerifyResult{
			CanRetryCode: true,
			Notice:       "请输入 4~8 位数字验证码",
		}
	}

	now := c.now()
	c.mu.Lock()
	if c.pending == nil {
		c.mu.Unlock()
		return VerifyResult{Notice: "请先获取短信验证码"}
	}
	if c.pending.expired {
		c.mu.Unlock()
		return VerifyResult{
			ErrorCode: 1,
			Notice:    "本次登录会话已失效，请重新获取验证码",
		}
	}
	if rem := RemainingSeconds(c.verifyUntil, now); rem > 0 {
		c.mu.Unlock()
		return VerifyResult{
			RetrySeconds: rem,
			ErrorCode:    7,
			Notice:       fmt.Sprintf("请求过于频繁，请 %d 秒后重试", rem),
		}
	}
	pending := *c.pending
	attempt := c.gen
	c.mu.Unlock()

	ticket := pending.ticket
	collected := make(map[string]string)
	token := ""
	var firstSessionNotice string
	var firstSessionCode int64

	hasSession := func() bool {
		if c.cfg.HasSessionCookie != nil && c.cfg.HasSessionCookie(collected) {
			return true
		}
		return c.cfg.ValidateHeaderToken != nil && token != ""
	}

	for _, ep := range verifyEndpoints {
		params := [][2]string{
			{"mobile", pending.mobile},
			{"code", code},
			{"type", pending.loginType},
			{"mobile_ticket", ticket},
		}
		reply, setCookies, hdrToken, callErr := c.doPassportRequest(ctx, ep.path, params, pending.deviceID, ep.form)
		if callErr != nil {
			return VerifyResult{
				CanRetryCode: true,
				Notice:       "校验验证码失败，请检查网络后重试",
			}
		}

		c.mu.Lock()
		changed := c.gen != attempt
		c.mu.Unlock()
		if changed {
			return VerifyResult{Notice: "登录流程已变更，请重新操作"}
		}

		AbsorbCookies(collected, setCookies, c.cfg.AllowCookie)
		if hdrToken != "" {
			token = hdrToken
		}
		data := reply.DataMap()
		errCode, _ := JSONInt64(data, "error_code")

		if errCode == 7 {
			retryTime, ok := JSONInt64(data, "retry_time")
			if !ok {
				retryTime = 60
			}
			now := c.now()
			deadline := now.Add(time.Duration(ClampInt64(retryTime, 60, 3600)) * time.Second)
			c.mu.Lock()
			if c.gen != attempt {
				c.mu.Unlock()
				return VerifyResult{Notice: "登录会话已变更"}
			}
			if deadline.After(c.verifyUntil) {
				c.verifyUntil = deadline
			}
			if deadline.After(c.sendUntil) {
				c.sendUntil = deadline
			}
			rem := RemainingSeconds(c.verifyUntil, now)
			c.mu.Unlock()
			return VerifyResult{
				RetrySeconds: rem,
				ErrorCode:    7,
				Notice:       fmt.Sprintf("请求过于频繁，请 %d 秒后重试", rem),
			}
		}

		if hasSession() {
			break
		}

		if freshTicket := JSONString(data, "mobile_ticket"); freshTicket != "" {
			ticket = freshTicket
			c.mu.Lock()
			if c.gen != attempt {
				c.mu.Unlock()
				return VerifyResult{Notice: "登录会话已变更"}
			}
			if c.pending != nil {
				c.pending.ticket = freshTicket
			}
			c.mu.Unlock()
		}

		if _, hasVerify := data["verify_center_decision_conf"]; hasVerify {
			return VerifyResult{
				CaptchaRequired: true,
				ErrorCode:       errCode,
				Notice:          c.cfg.CaptchaNotice,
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
			c.mu.Lock()
			if c.gen != attempt {
				c.mu.Unlock()
				return VerifyResult{Notice: "登录会话已变更"}
			}
			if c.pending != nil {
				c.pending.expired = true
				c.pending.ticket = ""
			}
			c.mu.Unlock()
			desc := SafeMessage(JSONString(data, "description"))
			notice := "错误次数过多或验证码已过期，请重新获取验证码（错误码 1203）"
			if desc != "" {
				notice = fmt.Sprintf("%s（错误码 1203）", desc)
			}
			return VerifyResult{
				ErrorCode: 1203,
				Notice:    notice,
			}
		default:
			desc := SafeMessage(JSONString(data, "description"))
			notice := fmt.Sprintf("验证码校验失败（错误码 %d）", errCode)
			if desc != "" {
				notice = fmt.Sprintf("%s（错误码 %d）", desc, errCode)
			}
			return VerifyResult{
				CanRetryCode: errCode == 1102,
				ErrorCode:    errCode,
				Notice:       notice,
			}
		}
	}

	if !hasSession() {
		if firstSessionNotice != "" {
			return VerifyResult{
				ErrorCode: firstSessionCode,
				Notice:    firstSessionNotice,
			}
		}
		return VerifyResult{Notice: c.cfg.NoSessionNotice}
	}

	return VerifyResult{
		Success: true,
		Cookies: collected,
		Token:   token,
		Attempt: attempt,
	}
}

// PassportReply is the standard ByteDance passport JSON envelope.
type PassportReply struct {
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

// DataMap returns p.Data, or an empty non-nil map when p.Data is nil.
func (p PassportReply) DataMap() map[string]any {
	if p.Data != nil {
		return p.Data
	}
	return map[string]any{}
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
	if len(cc) == 0 || len(cc) > 4 || !IsASCIIDigits(cc) {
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

// IsASCIIDigits reports whether s is non-empty and contains only ASCII digits.
func IsASCIIDigits(s string) bool {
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

// MaskPhoneNumber obscures the middle of a normalized phone number.
func MaskPhoneNumber(normalized string) string {
	runes := []rune(normalized)
	if len(runes) <= 5 {
		return "****"
	}
	return string(runes[:3]) + "******" + string(runes[len(runes)-2:])
}

// SafeMessage redacts URLs and ByteDance auth credentials from an upstream
// message and truncates it to 200 runes.
func SafeMessage(text string) string {
	s := strings.TrimSpace(text)
	s = urlPattern.ReplaceAllString(s, "[url]")
	s = credPattern.ReplaceAllString(s, "${1}=[redacted]")
	runes := []rune(s)
	if len(runes) > 200 {
		return string(runes[:200])
	}
	return s
}

// UpsertPair updates key in pairs if present, or appends a new pair.
func UpsertPair(pairs *[][2]string, key, value string) {
	for i := range *pairs {
		if (*pairs)[i][0] == key {
			(*pairs)[i][1] = value
			return
		}
	}
	*pairs = append(*pairs, [2]string{key, value})
}

// RemainingSeconds returns the ceiling number of seconds until deadline.
func RemainingSeconds(deadline, now time.Time) int {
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

// ClampInt64 clamps v into [lo, hi].
func ClampInt64(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// JSONString extracts a string representation of m[key], trimmed.
func JSONString(m map[string]any, key string) string {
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

// JSONInt64 extracts an int64 from m[key] across json.Number, float64, and string.
func JSONInt64(m map[string]any, key string) (int64, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	switch x := v.(type) {
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n, true
		}
		if f, err := x.Float64(); err == nil {
			return int64(f), true
		}
	case float64:
		return int64(x), true
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}

// AbsorbCookies merges allowed Set-Cookie entries into dst, deleting cookies
// with negative MaxAge or empty values.
func AbsorbCookies(dst map[string]string, cookies []*http.Cookie, allow func(name, val string) bool) {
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
		if allow == nil || allow(name, val) {
			dst[name] = val
		}
	}
}
