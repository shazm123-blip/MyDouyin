// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package hg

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
	"time"

	"douyin/internal/hg/hgsign"
	"douyin/internal/netproxy"
)

const (
	defaultSMSPassportBase   = "https://security.snssdk.com"
	passportBaselineDeviceID = "1905892595378490"
	passportSMSLoginType     = "24"
	smsRequestTimeout        = 15 * time.Second
	smsPassportUA            = appPackage + "/" + appVersionCode + " (Linux; U; Android 16; zh_CN; 25053RT47C; Build/BP2A.250605.031.A3)"
)

var smsPassportAllowlist = map[string]bool{
	"/passport/mobile/send_code/v1/":       true,
	"/passport/mobile/sms_login/":          true,
	"/passport/mobile/sms_login_only/":     true,
	"/passport/mobile/sms_login_continue/": true,
	"/passport/mobile/validate_code/v1/":   true,
}

var (
	smsURLPattern  = regexp.MustCompile(`https?://[^ \t\r\n"']+`)
	smsCredPattern = regexp.MustCompile(`(?i)(sessionid(?:_ss)?|sid_tt|sid_guard|sid_ucp_v1|ssid_ucp_v1|tt_sessionid|uid_tt(?:_ss)?|passport_csrf_token|d_ticket)=[^; \t\r\n"']+`)
)

// SMSSendResult is returned by AccountService.SendSMSCode.
type SMSSendResult struct {
	Success         bool   `json:"success"`
	MaskedMobile    string `json:"masked_mobile,omitempty"`
	RetrySeconds    int    `json:"retry_seconds,omitempty"`
	CaptchaRequired bool   `json:"captcha_required,omitempty"`
	ErrorCode       int64  `json:"error_code,omitempty"`
	Notice          string `json:"notice"`
}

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

type smsAuthState struct {
	gen         uint64
	pending     *pendingSMSLogin
	resend      map[string]smsResendEntry
	sendUntil   time.Time
	verifyUntil time.Time
}

func newSMSAuthState() smsAuthState {
	return smsAuthState{resend: make(map[string]smsResendEntry)}
}

func (st *smsAuthState) reset() {
	st.gen++
	st.pending = nil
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
		return formatSMSPhoneNumber(cc, after[1:])
	}
	return formatSMSPhoneNumber("86", text)
}

func formatSMSPhoneNumber(cc, rawDigits string) (string, error) {
	if len(cc) == 0 || len(cc) > 4 || !isSMSDigits(cc) {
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

func isSMSDigits(s string) bool {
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

func maskSMSPhone(normalized string) string {
	runes := []rune(normalized)
	if len(runes) <= 5 {
		return "****"
	}
	return string(runes[:3]) + "******" + string(runes[len(runes)-2:])
}

func safeSMSMessage(text string) string {
	s := strings.TrimSpace(text)
	s = smsURLPattern.ReplaceAllString(s, "[url]")
	s = smsCredPattern.ReplaceAllString(s, "${1}=[redacted]")
	runes := []rune(s)
	if len(runes) > 200 {
		return string(runes[:200])
	}
	return s
}

func upsertSMSPair(pairs *[][2]string, key, value string) {
	for i := range *pairs {
		if (*pairs)[i][0] == key {
			(*pairs)[i][1] = value
			return
		}
	}
	*pairs = append(*pairs, [2]string{key, value})
}

func smsRemainingSeconds(deadline, now time.Time) int {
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

func clampSMSInt64(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func smsPassportDevicePairs() [][2]string {
	// Intentionally omit device_id, iid, cdid, and openudid from the URL query:
	// passport endpoints reject fresh/untrusted query device_ids with risk code 2046,
	// while x-medusa still signs with the stable baseline device_id.
	return [][2]string{
		{"ac", "wifi"},
		{"channel", "update_64"},
		{"aid", appAID},
		{"app_name", appName},
		{"version_code", appVersionCode},
		{"version_name", appVersionName},
		{"device_platform", "android"},
		{"os", "android"},
		{"ssmix", "a"},
		{"device_type", "25053RT47C"},
		{"device_brand", "Redmi"},
		{"language", "zh"},
		{"os_api", "36"},
		{"os_version", "16"},
		{"manifest_version_code", appVersionCode},
		{"resolution", "1280*2772"},
		{"dpi", "520"},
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

func (s *AccountService) smsPassportOrigin() string {
	origin := strings.TrimRight(strings.TrimSpace(s.smsPassport), "/")
	if origin == "" {
		return defaultSMSPassportBase
	}
	return origin
}

func (s *AccountService) signSMSPassportRequest(apiPath string, params [][2]string, deviceID string, form bool) (string, map[string]string, []byte, error) {
	if !smsPassportAllowlist[apiPath] {
		return "", nil, nil, errors.New("不支持的短信登录接口")
	}
	if !isSMSDigits(deviceID) {
		return "", nil, nil, errors.New("短信登录设备身份无效")
	}

	passportPairs := [][2]string{
		{"aid", appAID},
		{"app_name", appName},
		{"device_platform", "android"},
	}
	for _, kv := range params {
		if strings.TrimSpace(kv[1]) != "" {
			upsertSMSPair(&passportPairs, kv[0], kv[1])
		}
	}

	var body []byte
	if form {
		body = []byte(hgsign.EncodeForm(passportPairs))
	}

	basePairs := smsPassportDevicePairs()
	if !form {
		for _, kv := range passportPairs {
			upsertSMSPair(&basePairs, kv[0], kv[1])
		}
	}

	nowMillis := s.now().UnixMilli()
	var query string
	var signedHeaders map[string]string
	if form {
		query, signedHeaders = hgsign.SignFormPOST(apiPath, basePairs, nowMillis, deviceID, appVersionName, body, nil)
	} else {
		query, signedHeaders = hgsign.SignPassportGET(apiPath, basePairs, nowMillis, deviceID, appVersionName, nil)
	}

	headers := make(map[string]string, len(signedHeaders)+3)
	for k, v := range signedHeaders {
		headers[k] = v
	}
	headers["User-Agent"] = smsPassportUA
	headers["Accept-Encoding"] = "gzip"

	endpoint := s.smsPassportOrigin() + apiPath + "?" + query
	return endpoint, headers, body, nil
}

type smsPassportReply struct {
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

func (p smsPassportReply) dataMap() map[string]any {
	if p.Data != nil {
		return p.Data
	}
	return map[string]any{}
}

func smsJSONString(m map[string]any, key string) string {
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

func smsJSONInt64(m map[string]any, key string) (int64, bool) {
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

func (s *AccountService) doSMSPassportRequest(ctx context.Context, apiPath string, params [][2]string, deviceID string, form bool) (smsPassportReply, []*http.Cookie, string, error) {
	endpoint, headers, body, err := s.signSMSPassportRequest(apiPath, params, deviceID, form)
	if err != nil {
		return smsPassportReply{}, nil, "", err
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
		return smsPassportReply{}, nil, "", err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := netproxy.AccountClient(s.httpClient()).Do(req)
	if err != nil {
		return smsPassportReply{}, nil, "", err
	}
	defer resp.Body.Close()

	token := ""
	if t := resp.Header.Get("x-tt-token"); validHeaderToken(t) {
		token = t
	}

	var reader io.Reader = io.LimitReader(resp.Body, maxAccountBodyBytes)
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		zr, zerr := gzip.NewReader(resp.Body)
		if zerr != nil {
			return smsPassportReply{}, resp.Cookies(), token, zerr
		}
		defer zr.Close()
		reader = io.LimitReader(zr, maxAccountBodyBytes)
	}
	raw, err := io.ReadAll(reader)
	if err != nil {
		return smsPassportReply{}, resp.Cookies(), token, err
	}

	var parsed smsPassportReply
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err != nil {
		return smsPassportReply{
			Message: "error",
			Data: map[string]any{
				"description": fmt.Sprintf("短信登录接口返回非 JSON 内容 (HTTP %d)", resp.StatusCode),
			},
		}, resp.Cookies(), token, nil
	}
	return parsed, resp.Cookies(), token, nil
}

func absorbHGAuthCookies(dst map[string]string, cookies []*http.Cookie) {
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
		if authCookieNames[name] && validHeaderToken(val) {
			dst[name] = val
		}
	}
}

func hasHGSessionCookie(cookies map[string]string) bool {
	for name, val := range cookies {
		if IsSessionCookie(name) && val != "" {
			return true
		}
	}
	return false
}

func (s *AccountService) smsSendRemainingLocked(mobile string, now time.Time) int {
	if s.sms.resend == nil {
		s.sms.resend = make(map[string]smsResendEntry)
	}
	for k, entry := range s.sms.resend {
		if !entry.until.After(now) {
			delete(s.sms.resend, k)
		}
	}
	deadline := s.sms.sendUntil
	if mobile != "" {
		if entry, ok := s.sms.resend[mobile]; ok && entry.until.After(deadline) {
			deadline = entry.until
		}
	}
	return smsRemainingSeconds(deadline, now)
}

func (s *AccountService) applySMSSendLimitLocked(seconds int64, now time.Time) int {
	clamped := clampSMSInt64(seconds, 60, 3600)
	deadline := now.Add(time.Duration(clamped) * time.Second)
	if deadline.After(s.sms.sendUntil) {
		s.sms.sendUntil = deadline
	}
	return smsRemainingSeconds(s.sms.sendUntil, now)
}

// SMSCooldownSeconds reports remaining seconds before the given mobile number
// (or the client globally after rate limiting) may request another SMS code.
func (s *AccountService) SMSCooldownSeconds(rawMobile string) int {
	mobile, _ := ParsePhoneNumber(rawMobile)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.smsSendRemainingLocked(mobile, s.now())
}

// SendSMSCode sends a mobile SMS verification code via ByteDance's passport
// service for Hongguo account login.
func (s *AccountService) SendSMSCode(ctx context.Context, rawMobile string) SMSSendResult {
	if s.sessionPath == "" {
		return SMSSendResult{Notice: ErrNoProfileDir.Error()}
	}
	normalized, err := ParsePhoneNumber(rawMobile)
	if err != nil {
		return SMSSendResult{Notice: err.Error()}
	}

	now := s.now()
	s.mu.Lock()
	remaining := s.smsSendRemainingLocked(normalized, now)
	if remaining > 0 {
		platformLimited := smsRemainingSeconds(s.sms.sendUntil, now) > 0
		s.mu.Unlock()
		return hgSMSSendLimitedResult(remaining, platformLimited)
	}
	s.sms.gen++
	attempt := s.sms.gen
	s.sms.resend[normalized] = smsResendEntry{
		owner: attempt,
		until: now.Add(smsRequestTimeout),
	}
	s.mu.Unlock()

	params := [][2]string{
		{"mobile", normalized},
		{"type", passportSMSLoginType},
	}
	reply, _, _, callErr := s.doSMSPassportRequest(ctx, "/passport/mobile/send_code/v1/", params, passportBaselineDeviceID, false)

	now = s.now()
	s.mu.Lock()
	if cur, ok := s.sms.resend[normalized]; ok && cur.owner == attempt {
		delete(s.sms.resend, normalized)
	}
	if callErr != nil {
		s.mu.Unlock()
		return SMSSendResult{Notice: "发送验证码失败，请检查网络后重试"}
	}

	data := reply.dataMap()
	errCode, _ := smsJSONInt64(data, "error_code")
	if errCode == 7 {
		retryTime, ok := smsJSONInt64(data, "retry_time")
		if !ok {
			retryTime = 60
		}
		rem := s.applySMSSendLimitLocked(retryTime, now)
		replaced := s.sms.gen != attempt
		s.mu.Unlock()
		if replaced {
			return SMSSendResult{Notice: "登录流程已变更，请重新操作"}
		}
		return hgSMSSendLimitedResult(rem, true)
	}
	if _, hasVerify := data["verify_center_decision_conf"]; hasVerify {
		s.mu.Unlock()
		return SMSSendResult{
			CaptchaRequired: true,
			ErrorCode:       errCode,
			Notice:          "平台要求先完成滑块验证，请切换「网页登录」或「扫码登录」完成验证",
		}
	}
	if strings.ToLower(strings.TrimSpace(reply.Message)) != "success" {
		s.mu.Unlock()
		desc := safeSMSMessage(smsJSONString(data, "description"))
		notice := "验证码发送失败，请稍后重试或改用扫码/网页登录"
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

	ticket := smsJSONString(data, "mobile_ticket")
	masked := firstNonEmpty(smsJSONString(data, "mobile"), maskSMSPhone(normalized))
	retryTime, ok := smsJSONInt64(data, "retry_time")
	if !ok {
		retryTime = 60
	}
	retrySecs := int(clampSMSInt64(retryTime, 30, 300))
	deadline := now.Add(time.Duration(retrySecs) * time.Second)
	if cur, exists := s.sms.resend[normalized]; !exists || deadline.After(cur.until) {
		s.sms.resend[normalized] = smsResendEntry{owner: attempt, until: deadline}
	}
	if s.sms.gen != attempt {
		s.mu.Unlock()
		return SMSSendResult{Notice: "登录流程已变更，请重新操作"}
	}
	s.sms.pending = &pendingSMSLogin{
		mobile:    normalized,
		ticket:    ticket,
		loginType: passportSMSLoginType,
		deviceID:  passportBaselineDeviceID,
		expired:   false,
	}
	s.mu.Unlock()

	return SMSSendResult{
		Success:      true,
		MaskedMobile: masked,
		RetrySeconds: retrySecs,
		Notice:       "验证码已发送，请查收短信",
	}
}

func hgSMSSendLimitedResult(remaining int, platform bool) SMSSendResult {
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

// VerifySMSCode validates an SMS verification code and saves the verified
// Hongguo account session.
func (s *AccountService) VerifySMSCode(ctx context.Context, rawCode string) SMSVerifyResult {
	if s.sessionPath == "" {
		return SMSVerifyResult{Notice: ErrNoProfileDir.Error()}
	}
	code := strings.TrimSpace(rawCode)
	if len(code) < 4 || len(code) > 8 || !isSMSDigits(code) {
		return SMSVerifyResult{
			CanRetryCode: true,
			Notice:       "请输入 4~8 位数字验证码",
		}
	}

	now := s.now()
	s.mu.Lock()
	if s.sms.pending == nil {
		s.mu.Unlock()
		return SMSVerifyResult{Notice: "请先获取短信验证码"}
	}
	if s.sms.pending.expired {
		s.mu.Unlock()
		return SMSVerifyResult{
			ErrorCode: 1,
			Notice:    "本次登录会话已失效，请重新获取验证码",
		}
	}
	if rem := smsRemainingSeconds(s.sms.verifyUntil, now); rem > 0 {
		s.mu.Unlock()
		return SMSVerifyResult{
			RetrySeconds: rem,
			ErrorCode:    7,
			Notice:       fmt.Sprintf("请求过于频繁，请 %d 秒后重试", rem),
		}
	}
	pending := *s.sms.pending
	attempt := s.sms.gen
	acctGen := s.gen
	s.mu.Unlock()

	ticket := pending.ticket
	collected := make(map[string]string)
	token := ""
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
		reply, setCookies, hdrToken, callErr := s.doSMSPassportRequest(ctx, ep.path, params, pending.deviceID, ep.form)
		if callErr != nil {
			return SMSVerifyResult{
				CanRetryCode: true,
				Notice:       "校验验证码失败，请检查网络后重试",
			}
		}

		s.mu.Lock()
		changed := s.sms.gen != attempt
		s.mu.Unlock()
		if changed {
			return SMSVerifyResult{Notice: "登录流程已变更，请重新操作"}
		}

		absorbHGAuthCookies(collected, setCookies)
		if hdrToken != "" {
			token = hdrToken
		}
		data := reply.dataMap()
		errCode, _ := smsJSONInt64(data, "error_code")

		if errCode == 7 {
			retryTime, ok := smsJSONInt64(data, "retry_time")
			if !ok {
				retryTime = 60
			}
			now := s.now()
			deadline := now.Add(time.Duration(clampSMSInt64(retryTime, 60, 3600)) * time.Second)
			s.mu.Lock()
			if s.sms.gen != attempt {
				s.mu.Unlock()
				return SMSVerifyResult{Notice: "登录会话已变更"}
			}
			if deadline.After(s.sms.verifyUntil) {
				s.sms.verifyUntil = deadline
			}
			if deadline.After(s.sms.sendUntil) {
				s.sms.sendUntil = deadline
			}
			rem := smsRemainingSeconds(s.sms.verifyUntil, now)
			s.mu.Unlock()
			return SMSVerifyResult{
				RetrySeconds: rem,
				ErrorCode:    7,
				Notice:       fmt.Sprintf("请求过于频繁，请 %d 秒后重试", rem),
			}
		}

		if hasHGSessionCookie(collected) || token != "" {
			break
		}

		if freshTicket := smsJSONString(data, "mobile_ticket"); freshTicket != "" {
			ticket = freshTicket
			s.mu.Lock()
			if s.sms.gen != attempt {
				s.mu.Unlock()
				return SMSVerifyResult{Notice: "登录会话已变更"}
			}
			if s.sms.pending != nil {
				s.sms.pending.ticket = freshTicket
			}
			s.mu.Unlock()
		}

		if _, hasVerify := data["verify_center_decision_conf"]; hasVerify {
			return SMSVerifyResult{
				CaptchaRequired: true,
				ErrorCode:       errCode,
				Notice:          "平台要求先完成滑块验证，请切换「网页登录」或「扫码登录」完成验证",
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
			s.mu.Lock()
			if s.sms.gen != attempt {
				s.mu.Unlock()
				return SMSVerifyResult{Notice: "登录会话已变更"}
			}
			if s.sms.pending != nil {
				s.sms.pending.expired = true
				s.sms.pending.ticket = ""
			}
			s.mu.Unlock()
			desc := safeSMSMessage(smsJSONString(data, "description"))
			notice := "错误次数过多或验证码已过期，请重新获取验证码（错误码 1203）"
			if desc != "" {
				notice = fmt.Sprintf("%s（错误码 1203）", desc)
			}
			return SMSVerifyResult{
				ErrorCode: 1203,
				Notice:    notice,
			}
		default:
			desc := safeSMSMessage(smsJSONString(data, "description"))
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

	cand, err := buildCookieSession(collected, token)
	if err != nil {
		if firstSessionNotice != "" {
			return SMSVerifyResult{
				ErrorCode: firstSessionCode,
				Notice:    firstSessionNotice,
			}
		}
		return SMSVerifyResult{
			Notice: "登录未成功，平台未下发登录态，请改用扫码或网页登录",
		}
	}

	acc, err := s.verifyAndSaveLogin(ctx, cand, acctGen)
	if err != nil {
		return SMSVerifyResult{Notice: safeSMSMessage(err.Error())}
	}

	s.mu.Lock()
	if s.sms.gen == attempt {
		s.sms.pending = nil
	}
	s.mu.Unlock()

	return SMSVerifyResult{
		Success: true,
		Account: acc,
		Notice:  "登录成功",
	}
}
