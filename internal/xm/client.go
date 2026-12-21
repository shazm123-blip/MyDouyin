package xm

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"douyin/internal/atomicfile"
	"douyin/internal/httpbody"
	"douyin/internal/netproxy"
)

const (
	maxBodyBytes        = 8 << 20
	maxQRJars           = 16
	qrJarTTL            = 5 * time.Minute
	maxRecordDescMap    = 256
	historySaveDebounce = 2 * time.Second
)

var _ Service = (*Client)(nil)

type cookieRule uint8

const (
	cookieDeny cookieRule = iota
	cookieAllowLite
	cookieCustom
)

type retRule uint8

const (
	retMobileZero retRule = iota
	retWeb200OrOmitted
)

type originPolicy struct {
	cookie    cookieRule
	ret       retRule
	userAgent string
	decide    func(method, path string) (allowCookie bool, extraHeaders map[string]string)
}

var originPolicies = map[string]originPolicy{
	HostMobile: {
		cookie:    cookieCustom,
		ret:       retMobileZero,
		userAgent: DefaultLiteUserAgent,
		decide: func(_, path string) (bool, map[string]string) {
			if path == "/mobile/v1/album/info" || strings.HasPrefix(path, "/mobile/redirect/") {
				return false, nil
			}
			return true, nil
		},
	},
	HostMobwsa: {
		cookie:    cookieAllowLite,
		ret:       retMobileZero,
		userAgent: DefaultLiteUserAgent,
	},
	HostMpaywsa: {
		cookie:    cookieAllowLite,
		ret:       retMobileZero,
		userAgent: DefaultLiteUserAgent,
	},
	HostCollector: {
		cookie:    cookieAllowLite,
		ret:       retMobileZero,
		userAgent: DefaultLiteUserAgent,
	},
	HostPassport: {
		cookie:    cookieDeny,
		ret:       retMobileZero,
		userAgent: DefaultWebUserAgent,
	},
	HostPC: {
		cookie:    cookieDeny,
		ret:       retWeb200OrOmitted,
		userAgent: DefaultWebUserAgent,
	},
	HostSearch: {
		cookie:    cookieCustom,
		ret:       retWeb200OrOmitted,
		userAgent: DefaultWebUserAgent,
		decide: func(method, path string) (bool, map[string]string) {
			return method == http.MethodPost && path == "/front-vertical", nil
		},
	},
	HostWWW: {
		cookie:    cookieCustom,
		ret:       retWeb200OrOmitted,
		userAgent: DefaultWebUserAgent,
		decide: func(method, path string) (bool, map[string]string) {
			if method == http.MethodGet && path == "/revision/user/basic" {
				return true, map[string]string{
					"Origin":  DefaultWebOrigin,
					"Referer": DefaultWebReferer,
				}
			}
			return false, nil
		},
	},
	HostM: {
		cookie:    cookieCustom,
		ret:       retMobileZero,
		userAgent: DefaultWebUserAgent,
		decide: func(_, path string) (bool, map[string]string) {
			if strings.HasPrefix(path, "/lite-earn/") {
				// XMPlus sends the welfare endpoints no explicit user agent; an
				// empty value omits the header entirely.
				return true, map[string]string{"User-Agent": ""}
			}
			return !strings.HasPrefix(path, "/m-revision/"), nil
		},
	},
}

type qrAttempt struct {
	jar       http.CookieJar
	createdAt time.Time
}

type Client struct {
	cfg        Config
	http       *http.Client
	mediaHTTP  *http.Client
	profileDir string
	baseURLs   map[string]string

	mu          sync.RWMutex
	session     Session
	subs        []Album
	cloudSubIDs map[string]bool
	history     []HistoryEntry
	histSaveMu  sync.Mutex
	histDirty   bool
	histTimer   *time.Timer
	recordDesc  map[string]bool
	pageCatID   map[int]int
	qrMu        sync.Mutex
	qrSessions  map[string]qrAttempt
	nowFn       func() time.Time

	quotaMu      sync.Mutex
	quotaCached  *Quota
	quotaUID     string
	rewardReqIDs map[string]struct{}

	cloudHistLookup cloudHistLookup
}

type cloudHistLookup struct {
	uid     string
	albumID string
	entry   HistoryEntry
	found   bool
	at      time.Time
}

func New(cfg Config) *Client {
	hc := cfg.Client
	var mediaHC *http.Client
	if hc == nil {
		var proxyFn func(*http.Request) (*url.URL, error)
		if !cfg.Direct {
			proxyFn = http.ProxyFromEnvironment
		}
		tr := netproxy.NewTransport(proxyFn)
		tr.DialContext = (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext
		tr.ResponseHeaderTimeout = 15 * time.Second
		hc = &http.Client{
			Transport: tr,
			Timeout:   20 * time.Second,
		}
		mediaHC = &http.Client{Transport: tr}
	} else {
		cp := *hc
		cp.Timeout = 0
		mediaHC = &cp
	}

	bases := make(map[string]string, len(cfg.BaseURLs))
	for host, base := range cfg.BaseURLs {
		h := strings.ToLower(strings.TrimSpace(host))
		b := strings.TrimRight(strings.TrimSpace(base), "/")
		if h != "" && b != "" {
			bases[h] = b
		}
	}

	c := &Client{
		cfg:         cfg,
		http:        hc,
		mediaHTTP:   mediaHC,
		profileDir:  strings.TrimSpace(cfg.ProfileDir),
		baseURLs:    bases,
		cloudSubIDs: map[string]bool{},
		recordDesc:  map[string]bool{},
		pageCatID:   map[int]int{},
		qrSessions:  map[string]qrAttempt{},
		nowFn:       time.Now,
	}
	c.loadState()
	return c
}

func (c *Client) sessionPath() string {
	if c.profileDir == "" {
		return ""
	}
	return filepath.Join(c.profileDir, "ximalaya-session.json")
}

func (c *Client) subsPath() string {
	if c.profileDir == "" {
		return ""
	}
	return filepath.Join(c.profileDir, "ximalaya-subs.json")
}

func (c *Client) historyPath() string {
	if c.profileDir == "" {
		return ""
	}
	return filepath.Join(c.profileDir, "ximalaya-history.json")
}

func writeAtomic0600(path string, data []byte) error {
	if path == "" {
		return nil
	}
	return atomicfile.Write(path, data, 0o600)
}

func (c *Client) loadState() {
	if sp := c.sessionPath(); sp != "" {
		if raw, err := os.ReadFile(sp); err == nil {
			var s Session
			if json.Unmarshal(raw, &s) == nil {
				s.DeviceID = strings.TrimSpace(s.DeviceID)
				if uid, tok, ok := NormalizeToken(s.Token); ok {
					s.UID, s.Token = uid, tok
				} else {
					s.UID, s.Token = "", ""
				}
				c.session = s
			}
		}
	}
	if c.session.DeviceID == "" {
		c.session.DeviceID = newUUIDv4()
		_ = c.saveSessionLocked()
	}
	if subP := c.subsPath(); subP != "" {
		if raw, err := os.ReadFile(subP); err == nil {
			var list []Album
			if json.Unmarshal(raw, &list) == nil {
				c.subs = sanitizeAlbums(list)
			}
		}
	}
	if hp := c.historyPath(); hp != "" {
		if raw, err := os.ReadFile(hp); err == nil {
			var list []HistoryEntry
			if json.Unmarshal(raw, &list) == nil {
				c.history = list
			}
		}
	}
}

func (c *Client) saveSessionLocked() error {
	sp := c.sessionPath()
	if sp == "" {
		return nil
	}
	raw, err := json.MarshalIndent(c.session, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic0600(sp, raw)
}

func (c *Client) saveSubsLocked() error {
	subP := c.subsPath()
	if subP == "" {
		return nil
	}
	raw, err := json.MarshalIndent(c.subs, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic0600(subP, raw)
}

func (c *Client) scheduleHistorySaveLocked() {
	c.histDirty = true
	if c.historyPath() == "" {
		return
	}
	if c.histTimer != nil {
		c.histTimer.Reset(historySaveDebounce)
		return
	}
	c.histTimer = time.AfterFunc(historySaveDebounce, func() {
		_ = c.Flush()
	})
}

// Flush writes any pending debounced local history changes to disk synchronously.
func (c *Client) Flush() error {
	if c == nil {
		return nil
	}
	hp := c.historyPath()
	if hp == "" {
		return nil
	}
	c.histSaveMu.Lock()
	defer c.histSaveMu.Unlock()

	c.mu.Lock()
	if c.histTimer != nil {
		c.histTimer.Stop()
		c.histTimer = nil
	}
	if !c.histDirty {
		c.mu.Unlock()
		return nil
	}
	snap := make([]HistoryEntry, len(c.history))
	copy(snap, c.history)
	c.histDirty = false
	c.mu.Unlock()

	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		c.mu.Lock()
		c.histDirty = true
		c.mu.Unlock()
		return err
	}
	if err := writeAtomic0600(hp, raw); err != nil {
		c.mu.Lock()
		c.histDirty = true
		c.mu.Unlock()
		return err
	}
	return nil
}

func (c *Client) now() time.Time {
	if c.nowFn != nil {
		return c.nowFn()
	}
	return time.Now()
}

func (c *Client) MediaClient() *http.Client { return c.mediaHTTP }

func (c *Client) Trim() {
	c.mu.Lock()
	clear(c.recordDesc)
	clear(c.pageCatID)
	c.cloudHistLookup = cloudHistLookup{}
	c.mu.Unlock()

	c.qrMu.Lock()
	clear(c.qrSessions)
	c.qrMu.Unlock()
}

func (c *Client) CloseIdleConnections() {
	if c == nil {
		return
	}
	if c.http != nil {
		c.http.CloseIdleConnections()
	}
	if c.mediaHTTP != nil && c.mediaHTTP != c.http {
		c.mediaHTTP.CloseIdleConnections()
	}
}

func (c *Client) Close() error {
	err := c.Flush()
	c.Trim()
	c.CloseIdleConnections()
	return err
}

func (c *Client) LoggedIn() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.session.LoggedIn()
}

func (c *Client) CurrentSession() Session {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.session
}

func (c *Client) putRecordDesc(albumID string, desc bool) {
	if albumID == "" {
		return
	}
	c.mu.Lock()
	if len(c.recordDesc) >= maxRecordDescMap {
		clear(c.recordDesc)
	}
	c.recordDesc[albumID] = desc
	c.mu.Unlock()
}

func (c *Client) getRecordDesc(albumID string) (bool, bool) {
	c.mu.RLock()
	v, ok := c.recordDesc[albumID]
	c.mu.RUnlock()
	return v, ok
}

var (
	reBareImagePath = regexp.MustCompile(`^/?(?:group\d+|storages)/`)
	reHTMLTag       = regexp.MustCompile(`<[^>]+>`)
	reHighlightTag  = regexp.MustCompile(`(?i)</?em\b[^>]*>`)
	reAlbumURLID    = regexp.MustCompile(`/album/(\d+)`)
)

func NormalizeImageURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "//") {
		return "https:" + s
	}
	if reBareImagePath.MatchString(s) {
		return "https://imagev2.xmcdn.com/" + strings.TrimPrefix(s, "/")
	}
	return upgradeCDNHTTPS(s)
}

func upgradeCDNHTTPS(raw string) string {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(s), "http://") {
		return s
	}
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	h := strings.ToLower(u.Hostname())
	if h == "xmcdn.com" || strings.HasSuffix(h, ".xmcdn.com") {
		u.Scheme = "https"
		return u.String()
	}
	return s
}

func stripHighlight(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return strings.TrimSpace(html.UnescapeString(reHighlightTag.ReplaceAllString(s, "")))
}

func cleanHTMLText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	r := strings.NewReplacer(
		"<br>", "\n", "<br/>", "\n", "<br />", "\n",
		"</p>", "\n", "</div>", "\n", "</li>", "\n",
	)
	s = r.Replace(s)
	s = reHTMLTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// unwrapJSON unquotes one level when mobile responses double-encode an inner
// JSON object or array as a JSON string.
func unwrapJSON(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var inner string
		if json.Unmarshal(trimmed, &inner) == nil {
			innerTrim := strings.TrimSpace(inner)
			if len(innerTrim) > 0 && (innerTrim[0] == '{' || innerTrim[0] == '[') {
				return json.RawMessage(innerTrim)
			}
		}
	}
	return trimmed
}

type flexString string

func (s *flexString) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		*s = ""
		return nil
	}
	if data[0] == '"' {
		var v string
		if err := json.Unmarshal(data, &v); err != nil {
			return err
		}
		*s = flexString(strings.TrimSpace(v))
		return nil
	}
	*s = flexString(strings.TrimSpace(string(data)))
	return nil
}

func (s flexString) String() string { return string(s) }

type flexInt64 int64

func (n *flexInt64) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		*n = 0
		return nil
	}
	if data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*n = 0
			return nil
		}
		if v, err := strconv.ParseInt(s, 10, 64); err == nil {
			*n = flexInt64(v)
			return nil
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			*n = flexInt64(int64(f))
			return nil
		}
		*n = 0
		return nil
	}
	var v int64
	if err := json.Unmarshal(data, &v); err == nil {
		*n = flexInt64(v)
		return nil
	}
	var f float64
	if err := json.Unmarshal(data, &f); err == nil {
		*n = flexInt64(int64(f))
		return nil
	}
	*n = 0
	return nil
}

type flexFloat64 float64

func (f *flexFloat64) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		*f = 0
		return nil
	}
	if data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
		*f = flexFloat64(v)
		return nil
	}
	var v float64
	if err := json.Unmarshal(data, &v); err == nil {
		*f = flexFloat64(v)
	}
	return nil
}

type flexBool bool

func (b *flexBool) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		*b = false
		return nil
	}
	switch string(data) {
	case "true", "1", `"true"`, `"1"`:
		*b = true
	default:
		*b = false
	}
	return nil
}

// parseIsFinished handles Ximalaya's dual conventions: integer enum 2 == 已完结
// (while 0/1 == 连载) on album/category endpoints, and boolean true on Solr search.
func parseIsFinished(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return false
	}
	switch strings.ToLower(strings.Trim(string(raw), `"`)) {
	case "true", "2":
		return true
	default:
		return false
	}
}

type requestSpec struct {
	Host        string
	Method      string
	Path        string
	Query       url.Values
	Body        []byte
	ContentType string
	Headers     map[string]string
	SkipCookie  bool
	Session     *Session
	Jar         http.CookieJar
	WriteOp     bool
}

type apiError struct {
	Host       string
	Path       string
	StatusCode int
	Ret        int
	Msg        string
}

func (e *apiError) Error() string {
	if e.Msg != "" {
		return fmt.Sprintf("xm: %s%s (status=%d ret=%d): %s", e.Host, e.Path, e.StatusCode, e.Ret, e.Msg)
	}
	return fmt.Sprintf("xm: %s%s failed (status=%d ret=%d)", e.Host, e.Path, e.StatusCode, e.Ret)
}

func (c *Client) buildURL(host, path string, query url.Values) string {
	base, ok := c.baseURLs[strings.ToLower(host)]
	if !ok {
		base = "https://" + host
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	return u
}

func policyFor(host, method, path string) (originPolicy, bool, map[string]string) {
	h := strings.ToLower(strings.TrimSpace(host))
	pol, ok := originPolicies[h]
	if !ok {
		return originPolicy{cookie: cookieDeny, ret: retWeb200OrOmitted, userAgent: DefaultWebUserAgent}, false, nil
	}
	switch pol.cookie {
	case cookieAllowLite:
		return pol, true, nil
	case cookieCustom:
		if pol.decide != nil {
			allow, extra := pol.decide(method, path)
			return pol, allow, extra
		}
	}
	return pol, false, nil
}

type rawEnvelope struct {
	Ret      *flexInt64      `json:"ret"`
	Code     *flexInt64      `json:"code"`
	Msg      string          `json:"msg"`
	Message  string          `json:"message"`
	Data     json.RawMessage `json:"data"`
	Response json.RawMessage `json:"response"`
	Full     json.RawMessage `json:"-"`
}

func (c *Client) doRaw(ctx context.Context, spec requestSpec) ([]byte, *http.Response, error) {
	method := spec.Method
	if method == "" {
		method = http.MethodGet
	}
	pol, allowCookie, extraHeaders := policyFor(spec.Host, method, spec.Path)
	fullURL := c.buildURL(spec.Host, spec.Path, spec.Query)

	var bodyReader io.Reader
	if len(spec.Body) > 0 {
		bodyReader = bytes.NewReader(spec.Body)
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, nil, err
	}
	if pol.userAgent != "" {
		req.Header.Set("User-Agent", pol.userAgent)
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if spec.ContentType != "" {
		req.Header.Set("Content-Type", spec.ContentType)
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	for k, v := range spec.Headers {
		req.Header.Set(k, v)
	}
	if allowCookie && !spec.SkipCookie {
		var sess Session
		if spec.Session != nil {
			sess = *spec.Session
		} else {
			sess = c.CurrentSession()
		}
		if ck := sess.LiteCookie(); ck != "" {
			req.Header.Set("Cookie", ck)
		}
	} else {
		req.Header.Del("Cookie")
	}

	hc := c.http
	if spec.Jar != nil {
		cp := *c.http
		cp.Jar = spec.Jar
		hc = &cp
	}
	resp, err := netproxy.AccountClient(hc).Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := httpbody.Read(resp, maxBodyBytes)
	if err != nil {
		return nil, resp, err
	}
	return body, resp, nil
}

func isIdempotentWriteRet(ret int) bool {
	return ret == 0 || ret == 111 || ret == -1 || ret == 791
}

func (c *Client) doJSON(ctx context.Context, spec requestSpec) (rawEnvelope, *http.Response, error) {
	body, resp, err := c.doRaw(ctx, spec)
	if err != nil {
		return rawEnvelope{}, resp, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return rawEnvelope{}, resp, &apiError{Host: spec.Host, Path: spec.Path, StatusCode: resp.StatusCode, Msg: resp.Status}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return rawEnvelope{}, resp, &apiError{Host: spec.Host, Path: spec.Path, StatusCode: resp.StatusCode, Msg: resp.Status}
	}

	var env rawEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return rawEnvelope{}, resp, fmt.Errorf("xm: decode %s%s JSON: %w", spec.Host, spec.Path, err)
	}
	env.Full = body
	env.Data = unwrapJSON(env.Data)

	pol, _, _ := policyFor(spec.Host, spec.Method, spec.Path)
	msg := strings.TrimSpace(cmp.Or(strings.TrimSpace(env.Msg), strings.TrimSpace(env.Message)))

	switch pol.ret {
	case retMobileZero:
		ret := 0
		if env.Ret != nil {
			ret = int(*env.Ret)
		}
		ok := ret == 0 || (spec.WriteOp && isIdempotentWriteRet(ret))
		if !ok {
			return env, resp, &apiError{Host: spec.Host, Path: spec.Path, StatusCode: resp.StatusCode, Ret: ret, Msg: msg}
		}
	case retWeb200OrOmitted:
		if env.Ret != nil {
			ret := int(*env.Ret)
			if ret != 200 && ret != 0 {
				return env, resp, &apiError{Host: spec.Host, Path: spec.Path, StatusCode: resp.StatusCode, Ret: ret, Msg: msg}
			}
		}
	}
	return env, resp, nil
}

func (c *Client) finalizePlayURL(ctx context.Context, rawURL string) (string, error) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return "", ErrNoPlayURL
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(parsed.Path, "/mobile/redirect/") {
		targetURL := u
		if strings.EqualFold(parsed.Hostname(), HostMobile) {
			if base, ok := c.baseURLs[HostMobile]; ok {
				targetURL = base + parsed.RequestURI()
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", DefaultLiteUserAgent)
		req.Header.Set("Range", "bytes=0-0")
		req.Header.Del("Cookie")

		noRedir := *c.http
		noRedir.Jar = nil
		noRedir.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
		resp, err := noRedir.Do(req)
		if err != nil {
			return "", err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		resp.Body.Close()

		if loc := strings.TrimSpace(resp.Header.Get("Location")); loc != "" {
			if resolved, rerr := req.URL.Parse(loc); rerr == nil {
				u = resolved.String()
			} else {
				u = loc
			}
		}
	}
	return upgradeCDNHTTPS(u), nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
