package tvbox

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"douyin/internal/httpbody"
)

const (
	companionCallTimeout    = 25 * time.Second
	companionInitTimeout    = 90 * time.Second // cold JAR download + dex2jar + unidbg init on homeContent
	companionCancelWait     = 2 * time.Second
	companionHealthWait     = 5 * time.Second
	spiderPendingMaxRetries = 2 // non-home catalog calls
	spiderPendingRetryDelay = 2 * time.Second
)

var _ CompanionService = (*Client)(nil)

// companion owns the TV-side remote T3 companion HTTP forwarding state and the
// optional on-device Android SpiderJar bridge.
type companion struct {
	c *Client

	mu          sync.Mutex
	externalURL string // configured remote companion server URL
	status      CompanionStatus
	extHealthy  bool           // remote server answered /health
	android     *androidSpider // optional fallback over the TV's authenticated native bridge

	httpClient *http.Client
}

type companionHealth struct {
	Status      string     `json:"status"`
	Version     flexString `json:"version"`
	JavaVersion flexString `json:"javaVersion"`
	Port        flexInt    `json:"port"`
}

func (c *Client) companion() *companion {
	c.compOnce.Do(func() {
		tr := &http.Transport{
			// A switched-off desktop drops the SYN. Without a bound a call
			// waits out the OS connect timeout before the TV's own engine
			// can take it (#812).
			DialContext:         (&net.Dialer{Timeout: companionHealthWait, KeepAlive: 30 * time.Second}).DialContext,
			MaxIdleConns:        16,
			MaxIdleConnsPerHost: 16,
			IdleConnTimeout:     60 * time.Second,
		}
		c.comp.Store(&companion{
			c:          c,
			httpClient: &http.Client{Transport: tr},
		})
	})
	return c.comp.Load()
}

// LoopbackRelaySegment is where an external engine on another machine relays
// its loopback URLs: <engine>/_loopback/<port>/<path>. It matches
// companion.LoopbackSegment, the paired desktop's side.
const LoopbackRelaySegment = "_loopback"

// relayURL is where to send a request for u, a loopback http URL, when the
// configured external engine runs on another machine: there a loopback URL
// the engine handed out names that machine, not this one (#298). It is nil
// for any other URL, or with a loopback engine.
func (m *companion) relayURL(u *url.URL) *url.URL {
	port, ok := loopbackPort(u)
	if !ok {
		return nil
	}
	pnum, err := strconv.Atoi(port)
	if err != nil || pnum < 1 || pnum > 65535 {
		return nil
	}
	m.mu.Lock()
	base := m.externalURL
	m.mu.Unlock()
	b, err := url.Parse(base)
	if base == "" || err != nil || isLoopbackHost(b.Hostname()) {
		return nil
	}
	rawPath := u.EscapedPath()
	if strings.Contains(rawPath, "\\") {
		return nil
	}
	for _, seg := range strings.Split(rawPath, "/") {
		if seg == ".." {
			return nil
		}
		if dec, decErr := url.PathUnescape(seg); decErr == nil && (dec == ".." || strings.ContainsAny(dec, "/\\")) {
			return nil
		}
	}
	clean := path.Clean("/" + u.Path)
	if clean == "." || !strings.HasPrefix(clean, "/") {
		clean = "/"
	}
	rel := LoopbackRelaySegment + "/" + strconv.Itoa(pnum) + (&url.URL{Path: clean}).EscapedPath()
	if u.RawQuery != "" {
		rel += "?" + u.RawQuery
	}
	out, err := url.Parse(strings.TrimRight(base, "/") + "/" + rel)
	if err != nil {
		return nil
	}
	return out
}

// LoopbackPort is the port of raw, a loopback http URL: an address a site or
// engine handed out for a service on the machine the engine runs on. ok is
// false for any other URL.
func LoopbackPort(raw string) (port string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	return loopbackPort(u)
}

func loopbackPort(u *url.URL) (string, bool) {
	if u == nil || u.Scheme != "http" || !isLoopbackHost(u.Hostname()) {
		return "", false
	}
	if p := u.Port(); p != "" {
		return p, true
	}
	return "80", true
}

// companionReady reports whether type-3 sites can run via the on-device
// Android Spider bridge or a configured remote companion server.
func (c *Client) companionReady() bool {
	m := c.companion()
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.android != nil || m.externalURL != ""
}

// CompanionStatus returns the current status of the remote T3 companion.
func (c *Client) CompanionStatus() CompanionStatus {
	m := c.companion()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refreshStatusLocked()
	return m.status
}

// ConfigureCompanion updates the external companion URL. Local desktop engine
// paths (engineDir/javaPath) are accepted for API compatibility and ignored.
func (c *Client) ConfigureCompanion(_, _, externalURL string) CompanionStatus {
	m := c.companion()
	externalURL = strings.TrimRight(strings.TrimSpace(externalURL), "/")
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.externalURL != externalURL {
		m.externalURL = externalURL
		m.extHealthy = false
		m.status = CompanionStatus{}
	}
	m.refreshStatusLocked()
	return m.status
}

// StartCompanion verifies that the configured remote T3 companion is healthy.
func (c *Client) StartCompanion(ctx context.Context) (CompanionStatus, error) {
	m := c.companion()
	_, err := m.acquireExternal(ctx)
	if err != nil {
		return c.CompanionStatus(), err
	}
	return c.CompanionStatus(), nil
}

// StopCompanion marks the remote companion stopped locally; it belongs to the
// remote host and is never shut down from the TV client.
func (c *Client) StopCompanion() error {
	m := c.companion()
	m.mu.Lock()
	m.extHealthy = false
	m.status = CompanionStatus{}
	m.refreshStatusLocked()
	m.mu.Unlock()
	return nil
}

// ResetCompanion resets loaded spiders inside a healthy remote companion.
func (c *Client) ResetCompanion(ctx context.Context) error {
	m := c.companion()
	m.mu.Lock()
	base := ""
	if m.externalURL != "" && m.extHealthy {
		base = m.externalURL
	}
	m.mu.Unlock()
	if base == "" {
		return nil // nothing is loaded
	}
	rctx, cancel := context.WithTimeout(ctx, companionHealthWait)
	defer cancel()
	_, err := c.companionPost(rctx, base+"/spider/reset", []byte("{}"))
	return err
}

// Close releases companion state and pooled idle connections.
func (c *Client) Close() error {
	c.CloseIdleConnections()
	return c.StopCompanion()
}

func (m *companion) refreshStatusLocked() {
	st := CompanionStatus{}
	if m.externalURL != "" {
		st.Installed, st.BaseURL = true, m.externalURL
		if m.extHealthy {
			st.Running = true
			st.Port, st.Version, st.JavaVersion = m.status.Port, m.status.Version, m.status.JavaVersion
		} else {
			st.Err = m.status.Err
		}
	}
	m.status = st
}

// acquireExternal returns the configured remote companion base URL after
// checking /health on first use.
func (m *companion) acquireExternal(ctx context.Context) (string, error) {
	m.mu.Lock()
	base, healthy := m.externalURL, m.extHealthy
	m.mu.Unlock()
	if base == "" {
		return "", ErrUnsupportedType3
	}
	if healthy {
		return base, nil
	}
	h, err := m.c.companionHealth(ctx, base)
	m.mu.Lock()
	if err == nil && m.externalURL == base {
		m.extHealthy = true
		m.status.Port, m.status.Version, m.status.JavaVersion = h.Port.v, string(h.Version), string(h.JavaVersion)
		m.status.Err = ""
		m.refreshStatusLocked()
	} else if err != nil && m.externalURL == base {
		m.extHealthy = false
		m.status.Err = err.Error()
		m.refreshStatusLocked()
	}
	m.mu.Unlock()
	return base, err
}

// ---------------------------------------------------------------- RPC

func (c *Client) companionHTTP() *http.Client { return c.companion().httpClient }

func (c *Client) companionHealth(ctx context.Context, base string) (companionHealth, error) {
	hctx, cancel := context.WithTimeout(ctx, companionHealthWait)
	defer cancel()
	var h companionHealth
	req, err := http.NewRequestWithContext(hctx, http.MethodGet, base+"/health", nil)
	if err != nil {
		return h, fmt.Errorf("tvbox: T3 引擎地址无效：%w", err)
	}
	resp, err := c.companionHTTP().Do(req)
	if err != nil {
		return h, fmt.Errorf("tvbox: T3 引擎 %s 无法连接：%w", base, err)
	}
	defer httpbody.DrainAndClose(resp)
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 || json.Unmarshal(data, &h) != nil || h.Status != "ok" {
		return h, fmt.Errorf("tvbox: T3 引擎 %s 健康检查失败（HTTP %d）", base, resp.StatusCode)
	}
	return h, nil
}

func (c *Client) companionPost(ctx context.Context, target string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.companionHTTP().Do(req)
	if err != nil {
		return nil, err
	}
	defer httpbody.DrainAndClose(resp)
	data, err := httpbody.Read(resp, maxAPIBytes)
	if err != nil {
		if errors.Is(err, httpbody.ErrTooLarge) {
			return nil, fmt.Errorf("tvbox: T3 引擎响应超过 %d 字节", maxAPIBytes)
		}
		return nil, err
	}
	if resp.StatusCode >= 400 && !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return nil, newStatusError(resp, req)
	}
	return data, nil
}

type spiderReply struct {
	Code   flexInt         `json:"code"`
	Data   json.RawMessage `json:"data"`
	Error  flexString      `json:"error"`
	Detail flexString      `json:"detail"`
	Stage  flexString      `json:"stage"`
}

// spiderCall runs one spider method via the on-device Android Spider bridge or
// the remote companion and returns the method's JSON payload.
func (c *Client) spiderCall(ctx context.Context, site Site, method string, fields map[string]string) ([]byte, error) {
	if !c.companionReady() {
		return nil, ErrUnsupportedType3
	}
	m := c.companion()
	m.mu.Lock()
	android, external := m.android, m.externalURL
	m.mu.Unlock()
	if android != nil && (external == "" || !android.online()) {
		return android.call(ctx, site, method, fields)
	}
	base, err := m.acquireExternal(ctx)
	if err != nil {
		if android != nil && ctx.Err() == nil {
			return android.call(ctx, site, method, fields)
		}
		return nil, err
	}

	timeout := companionCallTimeout
	if site.Timeout > 0 {
		timeout = time.Duration(site.Timeout) * time.Second
	}
	if method == "homeContent" && timeout < companionInitTimeout {
		// First-load homeContent can download a multi-MB spider JAR, run
		// dex2jar + verification repair, and boot unidbg native helpers.
		timeout = companionInitTimeout
	}
	if (method == "detailContent" || method == "playerContent") && timeout < 45*time.Second {
		// Netdisk spiders (e.g. Quark/UC/Baidu) may wait for user interaction.
		timeout = 45 * time.Second
	}

	deadline := time.Now().Add(timeout)
	delay := spiderPendingRetryDelay
	for attempt := 0; ; attempt++ {
		attemptTimeout := timeout
		if dl, ok := ctx.Deadline(); ok {
			rem := time.Until(dl)
			if rem <= 0 {
				return nil, context.DeadlineExceeded
			}
			if rem < attemptTimeout {
				attemptTimeout = max(rem, time.Second)
			}
		}
		rpcID := newRPCID()
		body := spiderParams(site, method, fields, rpcID, attemptTimeout)
		payload, _ := json.Marshal(body)
		cctx, cancel := context.WithTimeout(ctx, attemptTimeout+5*time.Second)
		data, err := c.companionPost(cctx, base+"/spider/call", payload)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				go c.cancelSpider(base, rpcID)
				return nil, ctx.Err()
			}
			if android != nil && base == external {
				// A desktop can disappear after its cached health check. Only
				// retry transport failures, never a spider's own error reply.
				m.mu.Lock()
				if m.externalURL == base {
					m.extHealthy = false
					m.refreshStatusLocked()
				}
				m.mu.Unlock()
				return android.call(ctx, site, method, fields)
			}
			return nil, fmt.Errorf("tvbox: %s 的 T3 调用失败：%w", site.Name, err)
		}
		var rep spiderReply
		if err := json.Unmarshal(data, &rep); err != nil {
			return nil, fmt.Errorf("tvbox: %s 的 T3 引擎返回了无效 JSON：%w", site.Name, err)
		}
		if rep.Code.v == 0 {
			return rep.payload(site)
		}
		if !isPendingSpiderInit(method, rep) || (method != "homeContent" && attempt >= spiderPendingMaxRetries) {
			return nil, spiderError(site, method, rep)
		}
		if method == "homeContent" && attempt == 0 {
			var stop context.CancelFunc
			ctx, stop = context.WithTimeout(ctx, min(time.Until(deadline), companionCallTimeout))
			defer stop()
		}
		if !waitForSpiderRetry(ctx, delay) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, spiderError(site, method, rep)
		}
		if method == "homeContent" {
			delay = min(delay*2, 8*time.Second)
		}
	}
}

func spiderParams(site Site, method string, fields map[string]string, rpcID string, timeout time.Duration) map[string]string {
	body := map[string]string{
		"siteKey": site.Key, "api": site.API, "ext": site.Ext, "jar": site.Jar,
		"method": method, "rpcId": rpcID, "timeoutMs": strconv.FormatInt(timeout.Milliseconds(), 10),
	}
	for k, v := range fields {
		body[k] = v
	}
	return body
}

func (rep spiderReply) payload(site Site) ([]byte, error) {
	out := bytes.TrimSpace(rep.Data)
	if len(out) > 0 && out[0] == '"' {
		var s string
		if err := json.Unmarshal(out, &s); err != nil {
			return nil, fmt.Errorf("tvbox: %s 的 T3 数据无法解码：%w", site.Name, err)
		}
		out = bytes.TrimSpace([]byte(s))
	}
	if len(out) == 0 || string(out) == "null" {
		out = []byte("{}")
	}
	return out, nil
}

func isPendingSpiderInit(method string, rep spiderReply) bool {
	switch method {
	case "homeContent", "homeVideoContent", "categoryContent", "searchContent":
	default:
		return false
	}
	return strings.EqualFold(strings.TrimSpace(string(rep.Stage)), "init") &&
		strings.Contains(string(rep.Detail), "尚未就绪")
}

// waitForSpiderRetry pauses delay before retrying a pending-init spider call,
// returning false without sleeping when the caller's deadline cannot fit both
// the pause and another call.
func waitForSpiderRetry(ctx context.Context, delay time.Duration) bool {
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= delay+time.Second {
		return false
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

func spiderError(site Site, method string, rep spiderReply) error {
	msg := cmp.Or(strings.TrimSpace(string(rep.Error)), "未知错误")
	if d := strings.TrimSpace(string(rep.Detail)); d != "" && d != msg {
		msg += "（" + d + "）"
	}
	if rep.Stage == "interaction" {
		return interactionError{fmt.Errorf("tvbox: %s 需要先完成交互操作（如扫码登录或网页验证）：%s", site.Name, msg)}
	}
	return fmt.Errorf("tvbox: %s 的 T3 爬虫 %s 失败：%s", site.Name, method, msg)
}

// interactionError is a spider that gave up waiting for the user: a QR code
// to scan or a page to verify.
type interactionError struct{ error }

func (interactionError) Is(target error) bool { return target == ErrNeedInteraction }

func (c *Client) cancelSpider(base, rpcID string) {
	ctx, cancel := context.WithTimeout(context.Background(), companionCancelWait)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"rpcId": rpcID})
	_, _ = c.companionPost(ctx, base+"/spider/cancel", body)
}

func newRPCID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// spiderResult calls a list-returning spider method and parses it like T4.
func (c *Client) spiderResult(ctx context.Context, site Site, method string, fields map[string]string) (*result, error) {
	data, err := c.spiderCall(ctx, site, method, fields)
	if err != nil {
		return nil, err
	}
	return parseJSONResult(site, data)
}
