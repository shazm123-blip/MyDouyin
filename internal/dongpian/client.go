package dongpian

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andybalholm/brotli"

	"douyin/internal/httpbody"
	"douyin/internal/netproxy"
)

const (
	defaultHMACSecret = "8b9a908a05eac640e1ee06f52acaa741bfe4ba9e004eeffdbeb635e532e06666"
	aiModelName       = "yingji/movie-agent"

	headerSiteHost        = "X-AI-Movie-Site-Host"
	headerTimestamp       = "x-ai-movie-timestamp"
	headerNonce           = "x-ai-movie-nonce"
	headerSignature       = "x-ai-movie-signature"
	headerClientName      = "x-ai-movie-client-name"
	headerClientVersion   = "x-ai-movie-client-version"
	headerProtocolVersion = "x-ai-movie-protocol-version"

	defaultClientName      = "movie-search-frontend"
	defaultClientVersion   = "1.0.0"
	defaultProtocolVersion = "2026-07-05.library-v2.playback-v1"

	defaultPageLimit           = 24
	episodeBatchLimit          = 48
	episodeFetchConcurrency    = 4
	maxAllEpisodes             = 2000
	maxOfficialResolveFailures = 3
	deadProviderTTLMs          = 5 * 60 * 1000
	defaultDanmakuColor        = 0xffffff
	maxDanmakuWindows          = 64
	danmakuFetchConcurrency    = 3

	maxAPIResponseBytes = 16 << 20
	maxHTMLBundleBytes  = 8 << 20
)

var (
	demotedAdSpliceProviders = map[string]bool{
		"yyzy1080": true,
	}
	reHexSecret    = regexp.MustCompile(`["']([0-9a-f]{64,68})["']`)
	reRuntimeJSRef = regexp.MustCompile(`(?i)(?:src|href)=["']([^"']*movie-card-runtime-[^"']*\.js[^"']*)["']`)
	reAssetsJSRef  = regexp.MustCompile(`(?i)(?:src|href)=["']([^"']*assets/[^"']+\.js[^"']*)["']`)
	reHex6Color    = regexp.MustCompile(`^[0-9a-fA-F]{6}$`)
	reDecColor     = regexp.MustCompile(`^\d+$`)
)

type dialGuardKey struct{}

type dialGuard struct {
	blockPrivate bool
	viaProxy     atomic.Bool
}

func withPublicDialGuard(ctx context.Context) context.Context {
	return context.WithValue(ctx, dialGuardKey{}, &dialGuard{blockPrivate: true})
}

func dialGuardFrom(ctx context.Context) *dialGuard {
	g, _ := ctx.Value(dialGuardKey{}).(*dialGuard)
	return g
}

var baseDialer = &net.Dialer{
	Timeout:   15 * time.Second,
	KeepAlive: 30 * time.Second,
}

func dialPublicOnly(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if isPrivateOrLocalHost(host) {
		return nil, errors.New("dongpian: blocked private or loopback target")
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return baseDialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("dongpian: no addresses resolved for %s", host)
	}
	for _, ip := range ips {
		if isPrivateOrLocalIP(ip) {
			return nil, errors.New("dongpian: blocked private or loopback target")
		}
	}
	var lastErr error
	for _, ip := range ips {
		conn, err := baseDialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func dongpianDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if g := dialGuardFrom(ctx); g != nil && g.blockPrivate && !g.viaProxy.Load() {
		return dialPublicOnly(ctx, network, addr)
	}
	return baseDialer.DialContext(ctx, network, addr)
}

func mediaCipherSuites() []uint16 {
	base := tls.CipherSuites()
	out := make([]uint16, 0, len(base)+2)
	for _, cs := range base {
		out = append(out, cs.ID)
	}
	out = append(out,
		tls.TLS_RSA_WITH_AES_128_GCM_SHA256,
		tls.TLS_RSA_WITH_AES_256_GCM_SHA384,
	)
	return out
}

func stripSensitiveCrossHostHeaders(next *http.Request, via []*http.Request) {
	if len(via) == 0 {
		return
	}
	prev := via[len(via)-1]
	if next.URL != nil && prev.URL != nil && !strings.EqualFold(next.URL.Hostname(), prev.URL.Hostname()) {
		next.Header.Del("Authorization")
		next.Header.Del("Cookie")
		next.Header.Del("Proxy-Authorization")
	}
}

type brotliReadCloser struct {
	br   *brotli.Reader
	body io.Closer
}

func (b *brotliReadCloser) Read(p []byte) (int, error) { return b.br.Read(p) }
func (b *brotliReadCloser) Close() error               { return b.body.Close() }

// Client is a thread-safe native Go Dongpian client.
type Client struct {
	mu       sync.RWMutex
	cfg      Config
	baseURL  string
	baseHost string
	proxyURL *url.URL

	secretMu sync.Mutex
	kvMu     sync.RWMutex
	kv       map[string]string

	sessions    *sessionStore
	hist        *HistoryStore
	tr          *http.Transport
	mediaTr     *http.Transport
	httpClient  *http.Client
	mediaClient *http.Client
}

// NewClient constructs a Dongpian Client with zero eager disk writes or goroutines.
func NewClient(cfg Config) (*Client, error) {
	histPath := ""
	if dir := strings.TrimSpace(cfg.ProfileDir); dir != "" {
		histPath = filepath.Join(dir, HistoryFileName)
	}
	hist, err := NewHistoryStore(histPath)
	if err != nil {
		hist, _ = NewHistoryStore("")
	}

	c := &Client{
		kv:   map[string]string{},
		hist: hist,
	}
	c.sessions = newSessionStore(cfg.ProfileDir, func(isAuth bool) {
		if isAuth {
			c.kvSet("__session_authenticated", "true")
		} else {
			c.kvDelete("__session_authenticated")
		}
	})
	if err := c.Reconfigure(cfg); err != nil {
		return nil, err
	}

	c.tr = netproxy.NewTransport(c.proxyFor)
	c.tr.DialContext = dongpianDialContext

	c.mediaTr = netproxy.NewTransport(c.proxyFor)
	c.mediaTr.DialContext = dongpianDialContext
	c.mediaTr.ForceAttemptHTTP2 = false
	c.mediaTr.MaxIdleConnsPerHost = 32
	c.mediaTr.MaxConnsPerHost = 32
	c.mediaTr.TLSClientConfig = &tls.Config{
		CipherSuites: mediaCipherSuites(),
	}

	c.httpClient = &http.Client{
		Transport: &apiRoundTripper{c: c},
		Timeout:   2 * time.Minute,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("dongpian: stopped after 10 redirects")
			}
			_, baseHost, _ := c.snapshotConfig()
			if next.URL != nil && !isPrivateOrLocalHost(baseHost) && isPrivateOrLocalHost(next.URL.Hostname()) {
				return errors.New("dongpian: blocked redirect to private or loopback host")
			}
			stripSensitiveCrossHostHeaders(next, via)
			return nil
		},
	}

	c.mediaClient = &http.Client{
		Transport: &mediaRoundTripper{c: c},
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("dongpian: stopped after 10 redirects")
			}
			if next.URL == nil || (next.URL.Scheme != "http" && next.URL.Scheme != "https") {
				return errors.New("dongpian: blocked non-http media redirect")
			}
			if len(via) > 0 && via[0].URL != nil && !isPrivateOrLocalHost(via[0].URL.Hostname()) && isPrivateOrLocalHost(next.URL.Hostname()) {
				return errors.New("dongpian: blocked media redirect to private or loopback host")
			}
			stripSensitiveCrossHostHeaders(next, via)
			return nil
		},
	}
	return c, nil
}

func (c *Client) Reconfigure(cfg Config) error {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	var baseHost string
	if u, err := url.Parse(base); err == nil {
		baseHost = strings.ToLower(u.Hostname())
	}

	var parsedProxy *url.URL
	if !cfg.Direct && strings.TrimSpace(cfg.ProxyURL) != "" {
		u, err := netproxy.Parse(cfg.ProxyURL)
		if err != nil {
			return err
		}
		parsedProxy = u
	}

	c.sessions.reconfigure(cfg.ProfileDir)

	c.mu.Lock()
	c.cfg = cfg
	c.cfg.BaseURL = base
	c.baseURL = base
	c.baseHost = baseHost
	c.proxyURL = parsedProxy
	c.mu.Unlock()

	c.CloseIdleConnections()
	return nil
}

func (c *Client) History() *HistoryStore    { return c.hist }
func (c *Client) MediaClient() *http.Client { return c.mediaClient }

func (c *Client) CloseIdleConnections() {
	if c == nil {
		return
	}
	if c.tr != nil {
		c.tr.CloseIdleConnections()
	}
	if c.mediaTr != nil {
		c.mediaTr.CloseIdleConnections()
	}
}

func (c *Client) Flush() error {
	if c == nil || c.hist == nil {
		return nil
	}
	return c.hist.Flush()
}

func (c *Client) Close() error {
	c.CloseIdleConnections()
	return c.Flush()
}

func (c *Client) snapshotConfig() (baseURL, baseHost string, legacyHEVC bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.baseURL, c.baseHost, c.cfg.LegacyHEVCHost
}

func (c *Client) proxyFor(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	c.mu.RLock()
	direct := c.cfg.Direct
	override := c.proxyURL
	c.mu.RUnlock()

	if direct || isLoopbackHost(req.URL.Hostname()) {
		if g := dialGuardFrom(req.Context()); g != nil {
			g.viaProxy.Store(false)
		}
		return nil, nil
	}
	if override != nil {
		if g := dialGuardFrom(req.Context()); g != nil {
			g.viaProxy.Store(true)
		}
		return override, nil
	}
	envCfg := netproxy.EnvConfig()
	slot := &envCfg.HTTPProxy
	if strings.EqualFold(req.URL.Scheme, "https") {
		slot = &envCfg.HTTPSProxy
	}
	var (
		u   *url.URL
		err error
	)
	if *slot != "" {
		u, err = netproxy.EnvProxy(req.URL)
	} else if sys := netproxy.System(req.URL.Scheme); sys != nil {
		*slot = sys.String()
		u, err = envCfg.ProxyFunc()(req.URL)
	} else {
		u, err = netproxy.EnvProxy(req.URL)
	}
	if g := dialGuardFrom(req.Context()); g != nil {
		g.viaProxy.Store(u != nil)
	}
	return u, err
}

type mediaRoundTripper struct {
	c *Client
}

func (rt *mediaRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL != nil && !isPrivateOrLocalHost(req.URL.Hostname()) {
		req = req.Clone(withPublicDialGuard(req.Context()))
	}
	return rt.c.mediaTr.RoundTrip(req)
}

type apiRoundTripper struct {
	c *Client
}

func (rt *apiRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	_, baseHost, _ := rt.c.snapshotConfig()
	outReq := req
	if req.Header.Get("Cookie") == "" && req.URL != nil {
		if cookies := rt.c.sessions.cookieHeader(req.URL, baseHost); cookies != "" {
			outReq = req.Clone(req.Context())
			outReq.Header.Set("Cookie", cookies)
		}
	}
	if outReq.Header.Get("Accept-Encoding") == "" && outReq.Method != http.MethodHead && outReq.Header.Get("Range") == "" {
		if outReq == req {
			outReq = req.Clone(req.Context())
		}
		outReq.Header.Set("Accept-Encoding", "gzip, deflate, br")
	}
	if outReq.URL != nil && !isPrivateOrLocalHost(baseHost) && dialGuardFrom(outReq.Context()) == nil {
		outReq = outReq.Clone(withPublicDialGuard(outReq.Context()))
	}

	resp, err := rt.c.tr.RoundTrip(outReq)
	if err != nil {
		return nil, err
	}
	rt.c.sessions.captureResponse(resp, baseHost)

	if req.Method != http.MethodHead && resp.Body != nil &&
		resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified &&
		strings.EqualFold(strings.TrimSpace(resp.Header.Get("Content-Encoding")), "br") {
		origBody := resp.Body
		resp.Body = &brotliReadCloser{
			br:   brotli.NewReader(origBody),
			body: origBody,
		}
		resp.Header.Del("Content-Encoding")
		resp.Header.Del("Content-Length")
		resp.ContentLength = -1
		resp.Uncompressed = true
	}
	return resp, nil
}

func (c *Client) kvGet(key string) string {
	c.kvMu.RLock()
	v := c.kv[key]
	c.kvMu.RUnlock()
	return v
}

func (c *Client) kvSet(key, val string) {
	c.kvMu.Lock()
	c.kv[key] = val
	c.kvMu.Unlock()
}

func (c *Client) kvDelete(key string) {
	c.kvMu.Lock()
	delete(c.kv, key)
	c.kvMu.Unlock()
}

func (c *Client) currentSecret() string {
	if s := strings.TrimSpace(c.kvGet("hmacSecret")); s != "" {
		return s
	}
	return defaultHMACSecret
}

func isAllRepeatHex(s string) bool {
	if s == "" {
		return true
	}
	first := s[0]
	for i := 1; i < len(s); i++ {
		if s[i] != first {
			return false
		}
	}
	return true
}

func extractHMACSecretFromBundle(js string) string {
	if idx := strings.Index(js, headerSignature); idx >= 0 {
		lo := max(0, idx-512)
		hi := min(len(js), idx+1024)
		if m := reHexSecret.FindStringSubmatch(js[lo:hi]); len(m) > 1 && !isAllRepeatHex(m[1]) {
			return m[1]
		}
	}
	for _, m := range reHexSecret.FindAllStringSubmatch(js, -1) {
		if len(m) > 1 && !isAllRepeatHex(m[1]) {
			return m[1]
		}
	}
	return ""
}

func (c *Client) refreshHMACSecret(ctx context.Context, base, failedSecret string) (string, error) {
	c.secretMu.Lock()
	defer c.secretMu.Unlock()

	if cur := c.currentSecret(); cur != "" && cur != failedSecret {
		return cur, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", DefaultUserAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	htmlBytes, readErr := httpbody.Read(resp, maxHTMLBundleBytes)
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("dongpian: bootstrap root HTTP %d", resp.StatusCode)
	}
	if readErr != nil {
		return "", readErr
	}
	html := string(htmlBytes)

	var candidates []string
	seen := map[string]bool{}
	collect := func(re *regexp.Regexp) {
		for _, m := range re.FindAllStringSubmatch(html, -1) {
			if len(m) < 2 {
				continue
			}
			ref := strings.TrimSpace(m[1])
			if ref == "" {
				continue
			}
			resolved := resolveRefURL(base+"/", ref)
			if resolved != "" && !seen[resolved] {
				seen[resolved] = true
				candidates = append(candidates, resolved)
			}
		}
	}
	collect(reRuntimeJSRef)
	collect(reAssetsJSRef)
	if len(candidates) == 0 {
		return "", errors.New("dongpian: no runtime JS bundle found in HTML shell")
	}
	if len(candidates) > 6 {
		candidates = candidates[:6]
	}
	for _, bundleURL := range candidates {
		breq, err := http.NewRequestWithContext(ctx, http.MethodGet, bundleURL, nil)
		if err != nil {
			continue
		}
		breq.Header.Set("User-Agent", DefaultUserAgent)
		bresp, err := c.httpClient.Do(breq)
		if err != nil {
			continue
		}
		jsBytes, rerr := httpbody.Read(bresp, maxHTMLBundleBytes)
		bresp.Body.Close()
		if rerr != nil || bresp.StatusCode < 200 || bresp.StatusCode >= 300 {
			continue
		}
		if secret := extractHMACSecretFromBundle(string(jsBytes)); secret != "" {
			c.kvSet("hmacSecret", secret)
			return secret, nil
		}
	}
	return "", errors.New("dongpian: could not extract HMAC secret from runtime bundle")
}

func isInvalidSignatureResponse(status int, bodyText string) bool {
	if status != http.StatusUnauthorized {
		return false
	}
	if strings.Contains(bodyText, "invalid_request_signature") {
		return true
	}
	var parsed struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(bodyText), &parsed) == nil {
		return parsed.Error.Code == "invalid_request_signature"
	}
	return false
}

func randomHex(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func hmacSHA256Hex(secret, msg string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(msg))
	return hex.EncodeToString(mac.Sum(nil))
}

func (c *Client) newSignedRequest(ctx context.Context, method, fullURL, secret string, bodyBytes []byte, extraHeaders map[string]string) (*http.Request, error) {
	u, err := url.Parse(fullURL)
	if err != nil {
		return nil, err
	}
	pathname := u.EscapedPath()
	if pathname == "" {
		pathname = "/"
	}
	search := ""
	if u.RawQuery != "" {
		search = "?" + u.RawQuery
	}
	ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
	nonce := randomHex(16)
	canonical := strings.ToUpper(method) + "\n" + pathname + search + "\n" + ts + "\n" + nonce
	sig := hmacSHA256Hex(secret, canonical)

	var bodyReader io.Reader
	if bodyBytes != nil {
		bodyReader = bytes.NewReader(bodyBytes)
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", DefaultUserAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set(headerSiteHost, DefaultSiteHost)
	req.Header.Set(headerTimestamp, ts)
	req.Header.Set(headerNonce, nonce)
	req.Header.Set(headerSignature, sig)
	req.Header.Set(headerClientName, defaultClientName)
	req.Header.Set(headerClientVersion, defaultClientVersion)
	req.Header.Set(headerProtocolVersion, defaultProtocolVersion)
	if bodyBytes != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	_, baseHost, _ := c.snapshotConfig()
	if cookieHdr := c.sessions.cookieHeader(u, baseHost); cookieHdr == "" {
		if fallbackGuest := strings.TrimSpace(c.kvGet("guest_session_token")); fallbackGuest != "" {
			req.Header.Set("Cookie", sessionCookieName+"="+fallbackGuest)
		}
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	return req, nil
}

type signedStreamResult struct {
	resp             *http.Response
	preReadErrorBody string
	hasPreReadError  bool
}

func (c *Client) openSignedStream(ctx context.Context, method, pathAndQuery string, bodyBytes []byte, extraHeaders map[string]string) (signedStreamResult, error) {
	base, _, _ := c.snapshotConfig()
	fullURL := base + pathAndQuery
	secret := c.currentSecret()

	send := func(sec string) (*http.Response, error) {
		req, err := c.newSignedRequest(ctx, method, fullURL, sec, bodyBytes, extraHeaders)
		if err != nil {
			return nil, err
		}
		return c.httpClient.Do(req)
	}

	resp, err := send(secret)
	if err != nil {
		return signedStreamResult{}, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		errBytes, _ := httpbody.Read(resp, maxAPIResponseBytes)
		resp.Body.Close()
		errBody := string(errBytes)
		if isInvalidSignatureResponse(http.StatusUnauthorized, errBody) {
			if rotated, rerr := c.refreshHMACSecret(ctx, base, secret); rerr == nil && rotated != "" {
				resp2, err2 := send(rotated)
				if err2 != nil {
					return signedStreamResult{}, err2
				}
				return signedStreamResult{resp: resp2}, nil
			}
		}
		return signedStreamResult{resp: resp, preReadErrorBody: errBody, hasPreReadError: true}, nil
	}
	return signedStreamResult{resp: resp}, nil
}

func parseAPIError(status int, rawText string) error {
	var env map[string]any
	if json.Unmarshal([]byte(rawText), &env) == nil {
		if s, ok := env["error"].(string); ok && strings.TrimSpace(s) != "" {
			return fmt.Errorf("dongpian: HTTP %d: %s", status, strings.TrimSpace(s))
		}
		if eObj, ok := env["error"].(map[string]any); ok {
			msg := firstNonEmpty(asString(eObj["message"]), asString(eObj["code"]))
			if msg != "" {
				return fmt.Errorf("dongpian: HTTP %d: %s", status, msg)
			}
		}
		if m := asString(env["message"]); m != "" {
			return fmt.Errorf("dongpian: HTTP %d: %s", status, m)
		}
	}
	return fmt.Errorf("dongpian: HTTP %d", status)
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func isRetryableGatewayStatus(status int) bool {
	return status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

func (c *Client) doSignedRequestText(ctx context.Context, method, pathAndQuery string, bodyBytes []byte, extraHeaders map[string]string) (int, string, error) {
	canRetryNet := strings.EqualFold(method, http.MethodGet)
	res, err := c.openSignedStream(ctx, method, pathAndQuery, bodyBytes, extraHeaders)
	if err != nil {
		if !canRetryNet || ctx.Err() != nil {
			return 0, "", err
		}
		if serr := sleepContext(ctx, 250*time.Millisecond); serr != nil {
			return 0, "", serr
		}
		res, err = c.openSignedStream(ctx, method, pathAndQuery, bodyBytes, extraHeaders)
		if err != nil {
			return 0, "", err
		}
	}
	var rawText string
	if res.hasPreReadError {
		rawText = res.preReadErrorBody
	} else {
		b, rerr := httpbody.Read(res.resp, maxAPIResponseBytes)
		res.resp.Body.Close()
		if rerr != nil {
			return res.resp.StatusCode, "", rerr
		}
		rawText = string(b)
	}
	status := res.resp.StatusCode
	if isRetryableGatewayStatus(status) && ctx.Err() == nil {
		if serr := sleepContext(ctx, 250*time.Millisecond); serr != nil {
			return 0, "", serr
		}
		retry, rerr := c.openSignedStream(ctx, method, pathAndQuery, bodyBytes, extraHeaders)
		if rerr != nil {
			return 0, "", rerr
		}
		status = retry.resp.StatusCode
		if retry.hasPreReadError {
			rawText = retry.preReadErrorBody
		} else {
			b, berr := httpbody.Read(retry.resp, maxAPIResponseBytes)
			retry.resp.Body.Close()
			if berr != nil {
				return status, "", berr
			}
			rawText = string(b)
		}
	}
	return status, rawText, nil
}

func (c *Client) doSignedJSON(ctx context.Context, method, pathAndQuery string, payload any) (any, error) {
	var bodyBytes []byte
	if payload != nil {
		var err error
		bodyBytes, err = json.Marshal(payload)
		if err != nil {
			return nil, err
		}
	}
	status, rawText, err := c.doSignedRequestText(ctx, method, pathAndQuery, bodyBytes, nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, parseAPIError(status, rawText)
	}
	trimmed := strings.TrimSpace(rawText)
	if trimmed == "" {
		return map[string]any{}, nil
	}
	var out any
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// --- JSON coercion helpers matching plugin.ts ---

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func asString(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func asBool(v any) (bool, bool) {
	b, ok := v.(bool)
	return b, ok
}

func asBoolVal(v any) bool {
	b, _ := v.(bool)
	return b
}

func compactStrings(v any) []string {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	var out []string
	for _, item := range list {
		if s := asString(item); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseFlexibleInt(v any) int {
	switch x := v.(type) {
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			return int(x)
		}
	case int:
		return x
	case int64:
		return int(x)
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		if err == nil {
			return n
		}
	}
	return 0
}

func parseFlexibleFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			return x
		}
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
	}
	return 0
}

func parseFlexibleScore(v any) string {
	switch x := v.(type) {
	case string:
		s := strings.TrimSpace(x)
		if s == "" || s == "0" || s == "0.0" {
			return ""
		}
		return s
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) && x > 0 {
			return fmt.Sprintf("%.1f", x)
		}
	}
	return ""
}

func wireToCatalogCard(raw any) CatalogCard {
	w := asMap(raw)
	if w == nil {
		return CatalogCard{}
	}
	id := firstNonEmpty(
		asString(w["variant_id"]),
		asString(w["selected_variant_id"]),
		asString(w["default_variant_id"]),
		asString(w["id"]),
	)
	heat := parseFlexibleFloat(w["heat_value"])
	if heat == 0 {
		heat = parseFlexibleFloat(w["heat_score"])
	}
	playable := true
	if b, ok := asBool(w["playable"]); ok {
		playable = b
	} else if avail := asMap(w["availability"]); avail != nil {
		if b, ok := asBool(avail["playable"]); ok {
			playable = b && !asBoolVal(avail["disabled"])
		} else if asBoolVal(avail["disabled"]) {
			playable = false
		}
	} else if b, ok := asBool(w["has_playback"]); ok {
		playable = b
	}

	return CatalogCard{
		ID:          id,
		WorkID:      asString(w["work_id"]),
		Title:       asString(w["title"]),
		ContentKind: asString(w["content_kind"]),
		Year:        parseFlexibleInt(w["year"]),
		Area:        asString(w["area"]),
		Language:    asString(w["language"]),
		Genres:      compactStrings(w["genres"]),
		Actors:      compactStrings(w["actors"]),
		Directors:   compactStrings(w["directors"]),
		PosterURL:   asString(w["poster_url"]),
		BackdropURL: firstNonEmpty(asString(w["backdrop_url"]), asString(w["carousel_url"])),
		Remarks:     firstNonEmpty(asString(w["remarks"]), asString(w["episode_progress_text"])),
		Description: firstNonEmpty(asString(w["description"]), asString(w["summary"])),
		HeatValue:   heat,
		Score: firstNonEmpty(
			parseFlexibleScore(w["score"]),
			parseFlexibleScore(w["douban_score"]),
			parseFlexibleScore(w["rating"]),
		),
		Playable: playable,
	}
}

// --- Public API methods ---

func (c *Client) HomeFeed(ctx context.Context, cursor string) (HomeFeed, error) {
	params := url.Values{}
	params.Set("scope", "public")
	params.Set("mode", "preview")
	params.Set("sections", "6")
	params.Set("cards", "12")
	if cur := strings.TrimSpace(cursor); cur != "" {
		params.Set("cursor", cur)
	}
	rawAny, err := c.doSignedJSON(ctx, http.MethodGet, "/v1/feed/home?"+params.Encode(), nil)
	if err != nil {
		return HomeFeed{}, err
	}
	raw := asMap(rawAny)
	var sections []FeedSection
	for _, sItem := range asSlice(raw["sections"]) {
		sec := asMap(sItem)
		if sec == nil {
			continue
		}
		var cards []CatalogCard
		for _, wc := range asSlice(sec["cards"]) {
			card := wireToCatalogCard(wc)
			if card.ID != "" || card.Title != "" {
				cards = append(cards, card)
			}
		}
		sections = append(sections, FeedSection{
			ID:       asString(sec["id"]),
			Type:     asString(sec["type"]),
			Title:    asString(sec["title"]),
			Subtitle: asString(sec["subtitle"]),
			Cards:    cards,
		})
	}
	meta := asMap(raw["meta"])
	next := firstNonEmpty(asString(raw["next_cursor"]), asString(meta["next_cursor"]))
	hasMore := next != ""
	if b, ok := asBool(raw["has_more"]); ok {
		hasMore = b
	}
	return HomeFeed{
		Sections:   sections,
		NextCursor: next,
		HasMore:    hasMore,
	}, nil
}

func normFilterValue(v string) string {
	s := strings.TrimSpace(v)
	if s == "all" {
		return ""
	}
	return s
}

func (c *Client) BrowseCatalog(ctx context.Context, q BrowseQuery) (BrowsePage, error) {
	page := q.Page
	if page <= 0 {
		page = 1
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultPageLimit
	}
	params := url.Values{}
	params.Set("page", strconv.Itoa(page))
	params.Set("limit", strconv.Itoa(limit))

	if kw := strings.TrimSpace(q.Query); kw != "" {
		params.Set("q", kw)
		params.Set("query_mode", "fast_v3")
		params.Set("search_fields", "all")
	}
	if kind := normFilterValue(firstNonEmpty(q.Kind, q.Filters["kind"])); kind != "" {
		params.Set("kind", kind)
	}
	if genre := normFilterValue(firstNonEmpty(q.Genre, q.Filters["genre"])); genre != "" {
		params.Set("genre", genre)
	}
	if area := normFilterValue(firstNonEmpty(q.Area, q.Filters["area"])); area != "" {
		params.Set("area", area)
	}
	if year := normFilterValue(firstNonEmpty(q.Year, q.Filters["year"])); year != "" {
		params.Set("year", year)
	}
	if sortBy := normFilterValue(firstNonEmpty(q.Sort, q.Filters["sort"])); sortBy != "" {
		params.Set("sort", sortBy)
		if sortBy == "trending" {
			params.Set("window", "week")
		}
	}

	rawAny, err := c.doSignedJSON(ctx, http.MethodGet, "/v1/browse/catalog?"+params.Encode(), nil)
	if err != nil {
		return BrowsePage{}, err
	}
	raw := asMap(rawAny)
	var cards []CatalogCard
	for _, wc := range asSlice(raw["cards"]) {
		card := wireToCatalogCard(wc)
		if card.ID != "" || card.Title != "" {
			cards = append(cards, card)
		}
	}
	pg := asMap(raw["pagination"])
	outPage := page
	if p := parseFlexibleInt(pg["page"]); p > 0 {
		outPage = p
	} else if p := parseFlexibleInt(raw["page"]); p > 0 {
		outPage = p
	}
	hasMore := false
	if b, ok := asBool(pg["has_more"]); ok {
		hasMore = b
	} else if b, ok := asBool(raw["has_more"]); ok {
		hasMore = b
	}
	return BrowsePage{
		Cards:   cards,
		Page:    outPage,
		HasMore: hasMore,
	}, nil
}

func (c *Client) Suggest(ctx context.Context, prefix string) ([]Suggestion, error) {
	params := url.Values{}
	params.Set("q", strings.TrimSpace(prefix))
	params.Set("mode", "home")
	params.Set("scope", "public")

	rawAny, err := c.doSignedJSON(ctx, http.MethodGet, "/v1/suggest?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	raw := asMap(rawAny)
	var out []Suggestion
	for _, item := range asSlice(raw["suggestions"]) {
		s := asMap(item)
		if s == nil {
			continue
		}
		target := asMap(s["target"])
		plan := asMap(s["plan"])
		label := firstNonEmpty(asString(s["label"]), asString(target["title"]), asString(s["prompt"]))
		if label == "" {
			continue
		}
		out = append(out, Suggestion{
			Label:     label,
			Subtitle:  asString(s["subtitle"]),
			VariantID: firstNonEmpty(asString(s["variant_id"]), asString(target["variant_id"])),
			Playable:  asBoolVal(s["playable"]) || asBoolVal(target["direct_playable"]) || asBoolVal(plan["playable"]),
		})
	}
	return out, nil
}

func (c *Client) ShortDramaFeed(ctx context.Context, sortBy, cursor string, limit int) (ShortDramaFeed, error) {
	cleanSort := strings.TrimSpace(sortBy)
	if cleanSort == "" {
		cleanSort = "latest"
	}
	if limit <= 0 {
		limit = 12
	}
	params := url.Values{}
	params.Set("sort", cleanSort)
	params.Set("limit", strconv.Itoa(limit))
	if cur := strings.TrimSpace(cursor); cur != "" {
		params.Set("cursor", cur)
	}

	rawAny, err := c.doSignedJSON(ctx, http.MethodGet, "/v1/short-drama/feed?"+params.Encode(), nil)
	if err != nil {
		return ShortDramaFeed{}, err
	}
	raw := asMap(rawAny)
	var items []ShortDramaItem
	for _, rawElem := range asSlice(raw["items"]) {
		elem := asMap(rawElem)
		if elem == nil {
			continue
		}
		var card CatalogCard
		if sub := asMap(elem["card"]); sub != nil && (asString(sub["id"]) != "" || asString(sub["variant_id"]) != "" || asString(sub["title"]) != "") {
			card = wireToCatalogCard(sub)
		} else {
			card = wireToCatalogCard(elem)
		}
		pe := asMap(elem["playback_entry"])
		items = append(items, ShortDramaItem{
			Card: card,
			Entry: PlaybackEntry{
				EpisodeID:       asString(pe["episode_id"]),
				Token:           asString(pe["token"]),
				DisplayName:     asString(pe["display_name"]),
				EpisodeNumber:   parseFlexibleInt(pe["episode_number"]),
				ProviderID:      asString(pe["provider_id"]),
				PlayFrom:        asString(pe["play_from"]),
				ResolveRequired: asBoolVal(pe["resolve_required"]),
			},
		})
	}
	next := asString(raw["next_cursor"])
	hasMore := next != ""
	if b, ok := asBool(raw["has_more"]); ok {
		hasMore = b
	}
	return ShortDramaFeed{
		Items:      items,
		NextCursor: next,
		HasMore:    hasMore,
	}, nil
}

func (c *Client) WatchCalendar(ctx context.Context, kind string) ([]CalendarDay, error) {
	cleanKind := strings.TrimSpace(kind)
	pq := "/v1/watch-calendar"
	if cleanKind != "" && cleanKind != "all" {
		params := url.Values{}
		params.Set("kind", cleanKind)
		pq += "?" + params.Encode()
	}
	rawAny, err := c.doSignedJSON(ctx, http.MethodGet, pq, nil)
	if err != nil {
		return nil, err
	}
	raw := asMap(rawAny)
	groupOrder := []string{"series", "anime", "variety", "movie", "short_drama"}
	var out []CalendarDay

	for _, dRaw := range asSlice(raw["days"]) {
		d := asMap(dRaw)
		if d == nil {
			continue
		}
		weekdayLabel := asString(d["weekday_label"])
		dateStr := asString(d["date"])
		dayKey := firstNonEmpty(weekdayLabel, asString(d["day"]), dateStr)
		label := asString(d["label"])
		if label == "" {
			if weekdayLabel != "" && dateStr != "" {
				label = weekdayLabel + " · " + dateStr
			} else {
				label = dayKey
			}
		}

		var cards []CatalogCard
		seen := map[string]bool{}
		appendWire := func(list any) {
			for _, wc := range asSlice(list) {
				card := wireToCatalogCard(wc)
				if card.ID == "" && card.Title == "" {
					continue
				}
				if cleanKind != "" && cleanKind != "all" && card.ContentKind != "" && card.ContentKind != cleanKind {
					continue
				}
				dedupKey := firstNonEmpty(card.ID, card.Title)
				if seen[dedupKey] {
					continue
				}
				seen[dedupKey] = true
				cards = append(cards, card)
			}
		}

		appendWire(d["cards"])
		appendWire(d["items"])
		if len(cards) == 0 {
			if groups := asMap(d["groups"]); groups != nil {
				var ordered []string
				for _, k := range groupOrder {
					if _, exists := groups[k]; exists {
						ordered = append(ordered, k)
					}
				}
				var extra []string
				for k := range groups {
					if !slices.Contains(ordered, k) {
						extra = append(extra, k)
					}
				}
				sort.Strings(extra)
				ordered = append(ordered, extra...)

				for _, gk := range ordered {
					if cleanKind != "" && cleanKind != "all" && gk != cleanKind {
						continue
					}
					grp := asMap(groups[gk])
					if grp == nil {
						continue
					}
					appendWire(grp["preview"])
					appendWire(grp["cards"])
				}
			}
		}
		out = append(out, CalendarDay{Day: dayKey, Label: label, Cards: cards})
	}
	return out, nil
}

func (c *Client) Detail(ctx context.Context, variantID string) (WorkDetail, error) {
	vid := strings.TrimSpace(variantID)
	if vid == "" {
		return WorkDetail{}, errors.New("dongpian: empty variant id")
	}
	envAny, err := c.doSignedJSON(ctx, http.MethodGet, "/v1/catalog/"+url.PathEscape(vid)+"/detail", nil)
	if err != nil {
		return WorkDetail{}, err
	}
	env := asMap(envAny)
	var card CatalogCard
	if sub := asMap(env["card"]); sub != nil && (asString(sub["id"]) != "" || asString(sub["variant_id"]) != "" || asString(sub["title"]) != "") {
		card = wireToCatalogCard(sub)
	} else {
		card = wireToCatalogCard(env)
	}
	if card.ID == "" {
		card.ID = vid
	}
	desc := firstNonEmpty(asString(env["description"]), card.Description)
	card.Description = desc

	curCount := parseFlexibleInt(env["current_episode_count"])
	if curCount == 0 {
		curCount = parseFlexibleInt(env["available_episode_count"])
	}
	totCount := parseFlexibleInt(env["total_episode_count"])
	if totCount == 0 {
		totCount = parseFlexibleInt(env["episode_count"])
	}
	progressText := firstNonEmpty(asString(env["episode_progress_text"]), asString(env["remarks"]), card.Remarks)

	srcVariants := asSlice(env["variants"])
	if len(srcVariants) == 0 {
		srcVariants = asSlice(env["seasons"])
	}
	var variants []SeasonVariant
	seenVar := map[string]bool{}
	for _, vRaw := range srcVariants {
		v := asMap(vRaw)
		if v == nil {
			continue
		}
		id := firstNonEmpty(asString(v["variant_id"]), asString(v["id"]))
		if id == "" || seenVar[id] {
			continue
		}
		seenVar[id] = true
		remarks := asString(v["remarks"])
		if remarks == "" {
			avail := parseFlexibleInt(v["available_episode_count"])
			total := parseFlexibleInt(v["episode_count"])
			yr := parseFlexibleInt(v["year"])
			if avail > 0 && total > 0 && avail < total {
				remarks = fmt.Sprintf("更新至%d集 / 共%d集", avail, total)
			} else if avail > 0 {
				remarks = fmt.Sprintf("共%d集", avail)
			} else if yr > 0 {
				remarks = strconv.Itoa(yr)
			}
		}
		variants = append(variants, SeasonVariant{
			ID:      id,
			Title:   asString(v["title"]),
			Season:  firstNonEmpty(asString(v["season"]), asString(v["season_label"]), asString(v["title"])),
			Remarks: remarks,
		})
	}
	return WorkDetail{
		Card:                card,
		Description:         desc,
		CurrentEpisodeCount: curCount,
		TotalEpisodeCount:   totCount,
		EpisodeProgressText: progressText,
		Variants:            variants,
	}, nil
}

func (c *Client) Episodes(ctx context.Context, variantID string, offset, limit int) (EpisodePage, error) {
	vid := strings.TrimSpace(variantID)
	if vid == "" {
		return EpisodePage{}, errors.New("dongpian: empty variant id")
	}
	cleanOff := max(offset, 0)
	cleanLim := limit
	if cleanLim <= 0 {
		cleanLim = episodeBatchLimit
	}
	params := url.Values{}
	params.Set("limit", strconv.Itoa(cleanLim))
	params.Set("offset", strconv.Itoa(cleanOff))
	params.Set("fallback", "default")

	rawAny, err := c.doSignedJSON(ctx, http.MethodGet, "/v1/catalog/"+url.PathEscape(vid)+"/episodes?"+params.Encode(), nil)
	if err != nil {
		return EpisodePage{}, err
	}
	raw := asMap(rawAny)
	var eps []EpisodeItem
	for _, epRaw := range asSlice(raw["episodes"]) {
		ep := asMap(epRaw)
		if ep == nil {
			continue
		}
		eps = append(eps, EpisodeItem{
			ID:            asString(ep["id"]),
			Number:        parseFlexibleInt(ep["number"]),
			Track:         firstNonEmpty(asString(ep["track"]), asString(ep["episode_track"])),
			Key:           asString(ep["key"]),
			Title:         asString(ep["title"]),
			Token:         asString(ep["token"]),
			PlaybackCount: parseFlexibleInt(ep["playback_count"]),
		})
	}
	pg := asMap(raw["episode_pagination"])
	outOffset := cleanOff
	if o := parseFlexibleInt(pg["offset"]); o > 0 {
		outOffset = o
	}
	outLimit := cleanLim
	if l := parseFlexibleInt(pg["limit"]); l > 0 {
		outLimit = l
	}
	total := parseFlexibleInt(pg["total_count"])
	if total == 0 {
		total = max(parseFlexibleInt(raw["available_episode_count"]), len(eps))
	}
	hasMore := asBoolVal(pg["has_more"])
	return EpisodePage{
		Episodes:   eps,
		Offset:     outOffset,
		Limit:      outLimit,
		TotalCount: total,
		HasMore:    hasMore,
	}, nil
}

func (c *Client) AllEpisodes(ctx context.Context, variantID string) ([]EpisodeItem, error) {
	var all []EpisodeItem
	seen := map[string]bool{}
	appendUnique := func(list []EpisodeItem) int {
		added := 0
		for _, ep := range list {
			key := firstNonEmpty(ep.ID, ep.Token, ep.Key)
			if key != "" && seen[key] {
				continue
			}
			if key != "" {
				seen[key] = true
			}
			all = append(all, ep)
			added++
			if len(all) >= maxAllEpisodes {
				break
			}
		}
		return added
	}

	firstPage, err := c.Episodes(ctx, variantID, 0, episodeBatchLimit)
	if err != nil {
		return nil, err
	}
	if len(firstPage.Episodes) == 0 {
		return all, nil
	}
	firstAdded := appendUnique(firstPage.Episodes)
	offset := len(firstPage.Episodes)
	if !firstPage.HasMore || firstAdded == 0 || len(all) >= maxAllEpisodes {
		return all, nil
	}

	targetTotal := min(firstPage.TotalCount, maxAllEpisodes)
	if targetTotal > offset {
		var offsets []int
		for off := offset; off < targetTotal; off += episodeBatchLimit {
			offsets = append(offsets, off)
		}
		pages := make([]EpisodePage, len(offsets))
		var (
			nextIdx  atomic.Int32
			firstErr error
			errOnce  sync.Once
			wg       sync.WaitGroup
		)
		workerCount := min(episodeFetchConcurrency, len(offsets))
		for range workerCount {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					idx := int(nextIdx.Add(1) - 1)
					if idx >= len(offsets) {
						return
					}
					pg, perr := c.Episodes(ctx, variantID, offsets[idx], episodeBatchLimit)
					if perr != nil {
						errOnce.Do(func() { firstErr = perr })
						return
					}
					pages[idx] = pg
				}
			}()
		}
		wg.Wait()
		if firstErr != nil {
			return nil, firstErr
		}
		for _, pg := range pages {
			if len(pg.Episodes) > 0 {
				appendUnique(pg.Episodes)
			}
			if len(all) >= maxAllEpisodes {
				break
			}
		}
		return all, nil
	}

	for len(all) < maxAllEpisodes {
		page, err := c.Episodes(ctx, variantID, offset, episodeBatchLimit)
		if err != nil {
			return nil, err
		}
		if len(page.Episodes) == 0 {
			break
		}
		added := appendUnique(page.Episodes)
		offset += len(page.Episodes)
		if !page.HasMore || added == 0 || (page.TotalCount > 0 && offset >= page.TotalCount) {
			break
		}
	}
	return all, nil
}

func normalizeURLKind(rawKind, streamURL string) string {
	k := strings.ToLower(strings.TrimSpace(rawKind))
	if k == "m3u8" || k == "hls" || k == "live_hls" {
		return "m3u8"
	}
	if k == "mp4" {
		return "mp4"
	}
	if strings.Contains(strings.ToLower(streamURL), ".m3u8") {
		return "m3u8"
	}
	return "mp4"
}

func extractStringHeaders(raw any) map[string]string {
	m := asMap(raw)
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		key := strings.TrimSpace(k)
		val := asString(v)
		if key != "" && val != "" {
			out[key] = val
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func wireToLineOption(raw any) LineOption {
	w := asMap(raw)
	if w == nil {
		return LineOption{}
	}
	u := asString(w["url"])
	kind := asString(w["url_kind"])
	resolveReq := asBoolVal(w["resolve_required"]) || strings.HasPrefix(u, "resolve://") || kind == "resolve_ticket"
	if kind == "" {
		if strings.HasPrefix(u, "resolve://") {
			kind = "resolve_ticket"
		} else {
			kind = normalizeURLKind("", u)
		}
	} else if !resolveReq {
		kind = normalizeURLKind(kind, u)
	}
	label := asString(w["label"])
	quality := asString(w["quality"])
	if quality == "" {
		upper := strings.ToUpper(label)
		switch {
		case strings.Contains(upper, "4K"):
			quality = "4K"
		case strings.Contains(upper, "1080"):
			quality = "1080P"
		case strings.Contains(upper, "720"):
			quality = "720P"
		case strings.Contains(label, "高清"):
			quality = "HD"
		}
	}
	hdrRaw := w["headers"]
	if hdrRaw == nil {
		hdrRaw = w["header"]
	}
	return LineOption{
		ID:               asString(w["id"]),
		ProviderID:       asString(w["provider_id"]),
		Label:            label,
		URL:              u,
		URLKind:          kind,
		ResolveRequired:  resolveReq,
		PreferenceWeight: parseFlexibleInt(w["preference_weight"]),
		Quality:          quality,
		Headers:          extractStringHeaders(hdrRaw),
	}
}

func isHTTPStreamURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func isFourKLine(line LineOption) bool {
	if strings.EqualFold(line.Quality, "4K") {
		return true
	}
	prov := strings.ToLower(strings.TrimSpace(line.ProviderID))
	return prov == "bytevod-lv5" || prov == "bytevod-cloudflare-4k" || strings.Contains(strings.ToUpper(line.Label), "4K")
}

func effectiveLineSortWeight(line LineOption) int {
	base := line.PreferenceWeight
	if !line.ResolveRequired && demotedAdSpliceProviders[strings.ToLower(strings.TrimSpace(line.ProviderID))] {
		return min(base, 1) - 500
	}
	return base
}

func (c *Client) ResolveEpisode(ctx context.Context, episodeToken string) (EpisodeResolve, error) {
	tok := strings.TrimSpace(episodeToken)
	if tok == "" {
		return EpisodeResolve{}, errors.New("dongpian: empty episode token")
	}
	rawAny, err := c.doSignedJSON(ctx, http.MethodGet, "/v1/playback/resolve/"+url.PathEscape(tok)+"?view=compact", nil)
	if err != nil {
		return EpisodeResolve{}, err
	}
	raw := asMap(rawAny)
	srcLines := asSlice(raw["line_options"])
	if len(srcLines) == 0 {
		srcLines = asSlice(raw["lines"])
	}
	var lines []LineOption
	for _, wl := range srcLines {
		lo := wireToLineOption(wl)
		if lo.URL != "" {
			lines = append(lines, lo)
		}
	}
	slices.SortStableFunc(lines, func(a, b LineOption) int {
		wa, wb := effectiveLineSortWeight(a), effectiveLineSortWeight(b)
		switch {
		case wb > wa:
			return 1
		case wb < wa:
			return -1
		default:
			return 0
		}
	})
	ce := asMap(raw["current_episode"])
	return EpisodeResolve{
		EpisodeID:        firstNonEmpty(asString(ce["id"]), asString(ce["episode_id"])),
		EpisodeToken:     firstNonEmpty(asString(ce["token"]), asString(raw["token"]), tok),
		DisplayName:      firstNonEmpty(asString(ce["display_name"]), asString(ce["title"])),
		EpisodeNumber:    parseFlexibleInt(ce["episode_number"]),
		PrevEpisodeToken: firstNonEmpty(asString(ce["previous_episode_token"]), asString(ce["source_previous_episode_token"])),
		NextEpisodeToken: firstNonEmpty(asString(ce["next_episode_token"]), asString(ce["source_next_episode_token"])),
		Lines:            lines,
	}, nil
}

func isSessionRequiredResponse(status int, rawText string) bool {
	if status != http.StatusUnauthorized {
		return false
	}
	return strings.Contains(rawText, "playback_user_session_required") ||
		strings.Contains(rawText, "login_required") ||
		strings.Contains(rawText, "User session is required") ||
		strings.Contains(rawText, "登录后播放")
}

func isGlobalOfficialBlockError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, needle := range []string{
		"HTTP 401",
		"HTTP 402",
		"HTTP 429",
		"rate_limit_exceeded",
		"请求过于频繁",
		"token_quota_exceeded",
		"playback_token_insufficient",
		"insufficient_quota",
		"playback_user_session_required",
		"今日可用额度已用完",
		"词元不足",
		"登录后播放",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func (c *Client) resolveLineRaw(ctx context.Context, ticket string) (LineOption, error) {
	clean := strings.TrimSpace(ticket)
	clean = strings.TrimSpace(strings.TrimPrefix(clean, "resolve://"))
	if clean == "" {
		return LineOption{}, errors.New("dongpian: empty resolve ticket")
	}
	bodyBytes, _ := json.Marshal(map[string]string{"ticket": clean})
	status, rawText, err := c.doSignedRequestText(ctx, http.MethodPost, "/v1/playback/resolve-line?view=compact", bodyBytes, nil)
	if err != nil {
		return LineOption{}, err
	}
	if isSessionRequiredResponse(status, rawText) {
		isAuthenticatedUser := c.kvGet("__session_authenticated") == "true"
		if !c.hasActiveSessionCookie() {
			if err := c.ensureSessionCookie(ctx, false); err == nil && c.hasActiveSessionCookie() {
				if st2, rt2, err2 := c.doSignedRequestText(ctx, http.MethodPost, "/v1/playback/resolve-line?view=compact", bodyBytes, nil); err2 == nil {
					status, rawText = st2, rt2
				}
			}
		} else if !isAuthenticatedUser {
			if err := c.ensureSessionCookie(ctx, true); err == nil && c.hasActiveSessionCookie() {
				if st2, rt2, err2 := c.doSignedRequestText(ctx, http.MethodPost, "/v1/playback/resolve-line?view=compact", bodyBytes, nil); err2 == nil {
					status, rawText = st2, rt2
				}
			}
		}
	}
	if status < 200 || status >= 300 {
		return LineOption{}, parseAPIError(status, rawText)
	}
	var raw map[string]any
	if trimmed := strings.TrimSpace(rawText); trimmed != "" {
		if err := json.Unmarshal([]byte(trimmed), &raw); err != nil {
			return LineOption{}, err
		}
	}
	target := raw
	if sub := asMap(raw["line"]); sub != nil {
		target = sub
	}
	lo := wireToLineOption(target)
	if !isHTTPStreamURL(lo.URL) {
		return LineOption{}, errors.New("dongpian: resolved line missing stream URL")
	}
	lo.URLKind = normalizeURLKind(lo.URLKind, lo.URL)
	lo.ResolveRequired = false
	return lo, nil
}

func (c *Client) ResolveLine(ctx context.Context, ticket string) (LineOption, error) {
	lo, err := c.resolveLineRaw(ctx, ticket)
	if err != nil {
		return LineOption{}, err
	}
	_, _, legacyHost := c.snapshotConfig()
	if legacyHost && lo.URLKind == "m3u8" && c.legacyHostDropsHEVCAudio(ctx, lo.URL) {
		return LineOption{}, errors.New("dongpian: 当前客户端版本暂不支持该 4K 切片音轨，已切换备用线路")
	}
	return lo, nil
}

func (c *Client) isProviderRecentlyDead(providerID string) bool {
	prov := strings.ToLower(strings.TrimSpace(providerID))
	if prov == "" {
		return false
	}
	raw := strings.TrimSpace(c.kvGet("dead_prov:" + prov))
	if raw == "" {
		return false
	}
	ts, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return false
	}
	if time.Now().UnixMilli()-ts > deadProviderTTLMs {
		c.kvDelete("dead_prov:" + prov)
		return false
	}
	return true
}

func (c *Client) markProviderDead(providerID string) {
	prov := strings.ToLower(strings.TrimSpace(providerID))
	if prov == "" {
		return
	}
	c.kvSet("dead_prov:"+prov, strconv.FormatInt(time.Now().UnixMilli(), 10))
}

func (c *Client) clearProviderDead(providerID string) {
	prov := strings.ToLower(strings.TrimSpace(providerID))
	if prov == "" {
		return
	}
	c.kvDelete("dead_prov:" + prov)
}

func (c *Client) ResolvePlayable(ctx context.Context, episodeToken, preferredProviderID string) (ResolvedStream, error) {
	ep, err := c.ResolveEpisode(ctx, episodeToken)
	if err != nil {
		return ResolvedStream{}, err
	}
	if len(ep.Lines) == 0 {
		return ResolvedStream{}, errors.New("dongpian: no playback lines available")
	}
	prefLower := strings.ToLower(strings.TrimSpace(preferredProviderID))
	var (
		exactPreferred    []LineOption
		providerPreferred []LineOption
		officialHealthy   []LineOption
		officialDemoted   []LineOption
		direct            []LineOption
	)
	for _, line := range ep.Lines {
		if prefLower != "" && (strings.EqualFold(strings.TrimSpace(line.ID), prefLower) || strings.EqualFold(strings.TrimSpace(line.Label), prefLower)) {
			exactPreferred = append(exactPreferred, line)
			continue
		}
		if prefLower != "" && strings.EqualFold(strings.TrimSpace(line.ProviderID), prefLower) {
			providerPreferred = append(providerPreferred, line)
			continue
		}
		if line.ResolveRequired {
			if c.isProviderRecentlyDead(line.ProviderID) {
				officialDemoted = append(officialDemoted, line)
			} else {
				officialHealthy = append(officialHealthy, line)
			}
		} else {
			direct = append(direct, line)
		}
	}

	_, _, legacyHost := c.snapshotConfig()
	orderedHealthyOfficial := officialHealthy
	if legacyHost && prefLower == "" {
		var non4K, fourK []LineOption
		for _, line := range officialHealthy {
			if isFourKLine(line) {
				fourK = append(fourK, line)
			} else {
				non4K = append(non4K, line)
			}
		}
		orderedHealthyOfficial = append(non4K, fourK...)
	}

	official := append(orderedHealthyOfficial, officialDemoted...)
	preferred := append(exactPreferred, providerPreferred...)
	preferredCount := len(preferred)

	var candidates []LineOption
	if prefLower == "direct" {
		candidates = make([]LineOption, 0, len(preferred)+len(direct)+len(official))
		candidates = append(candidates, preferred...)
		candidates = append(candidates, direct...)
		candidates = append(candidates, official...)
	} else {
		candidates = make([]LineOption, 0, len(preferred)+len(official)+len(direct))
		candidates = append(candidates, preferred...)
		candidates = append(candidates, official...)
		candidates = append(candidates, direct...)
	}

	var (
		lastErr               error
		legacySilentFallback  *ResolvedStream
		skipRemainingOfficial bool
		officialFailures      int
	)
	for idx, cand := range candidates {
		isPreferred := idx < preferredCount
		needsTicketResolve := cand.ResolveRequired || strings.HasPrefix(cand.URL, "resolve://")
		if needsTicketResolve && skipRemainingOfficial {
			continue
		}
		resolved := cand
		if needsTicketResolve {
			line, rerr := c.resolveLineRaw(ctx, cand.URL)
			if rerr != nil {
				lastErr = rerr
				officialFailures++
				msg := rerr.Error()
				if strings.Contains(msg, "HTTP 404") || strings.Contains(msg, "播放资源暂时不可用") {
					c.markProviderDead(cand.ProviderID)
				}
				if isGlobalOfficialBlockError(rerr) || (!isPreferred && officialFailures >= maxOfficialResolveFailures) {
					skipRemainingOfficial = true
				}
				continue
			}
			c.clearProviderDead(cand.ProviderID)
			if line.ProviderID == "" {
				line.ProviderID = cand.ProviderID
			}
			if line.Label == "" {
				line.Label = cand.Label
			}
			if line.Quality == "" {
				line.Quality = cand.Quality
			}
			resolved = line
		}
		if !isHTTPStreamURL(resolved.URL) {
			lastErr = errors.New("dongpian: invalid stream URL")
			continue
		}
		kind := normalizeURLKind(resolved.URLKind, resolved.URL)
		streamHeaders := map[string]string{
			"User-Agent": DefaultUserAgent,
		}
		for k, v := range resolved.Headers {
			streamHeaders[k] = v
		}
		outStream := ResolvedStream{
			StreamURL:           resolved.URL,
			URLKind:             kind,
			ProviderID:          resolved.ProviderID,
			Label:               resolved.Label,
			Headers:             streamHeaders,
			SniffContainerMagic: true,
			EpisodeID:           ep.EpisodeID,
			EpisodeToken:        ep.EpisodeToken,
			DisplayName:         ep.DisplayName,
			NextEpisodeToken:    ep.NextEpisodeToken,
			Lines:               ep.Lines,
		}
		if legacyHost && kind == "m3u8" && (needsTicketResolve || isFourKLine(resolved)) && c.legacyHostDropsHEVCAudio(ctx, resolved.URL) {
			if legacySilentFallback == nil {
				cp := outStream
				legacySilentFallback = &cp
			}
			continue
		}
		return outStream, nil
	}
	if legacySilentFallback != nil {
		return *legacySilentFallback, nil
	}
	if lastErr != nil {
		return ResolvedStream{}, lastErr
	}
	return ResolvedStream{}, errors.New("dongpian: failed to resolve playable stream")
}

// --- Danmaku ---

func normalizeDanmakuMode(m int) int {
	if m == 4 || m == 2 {
		return 4
	}
	if m == 5 {
		return 5
	}
	return 1
}

func parseDanmakuColor(v any) uint32 {
	switch x := v.(type) {
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			n := int64(x)
			if n <= 0 {
				return defaultDanmakuColor
			}
			return uint32(n) & 0xffffff
		}
	case string:
		s := strings.TrimSpace(x)
		s = strings.TrimSpace(strings.TrimPrefix(s, "#"))
		if len(s) >= 2 && strings.EqualFold(s[:2], "0x") {
			s = strings.TrimSpace(s[2:])
		}
		if reHex6Color.MatchString(s) {
			if n, err := strconv.ParseUint(s, 16, 32); err == nil {
				return uint32(n) & 0xffffff
			}
		}
		if reDecColor.MatchString(s) {
			if n, err := strconv.ParseUint(s, 10, 32); err == nil && n > 0 {
				return uint32(n) & 0xffffff
			}
		}
	}
	return defaultDanmakuColor
}

func isPayloadTimebaseMillis(data any, fallbackMillis bool) bool {
	m := asMap(data)
	if m == nil {
		return fallbackMillis
	}
	switch strings.ToLower(asString(m["timebase"])) {
	case "milliseconds", "ms":
		return true
	case "seconds", "sec", "s":
		return false
	}
	sv := strings.ToLower(asString(m["schema_version"]))
	if strings.HasPrefix(sv, "danmuku.") || strings.HasPrefix(sv, "danmaku.") {
		return true
	}
	if _, ok := m["from_ms"].(float64); ok {
		return true
	}
	if _, ok := m["to_ms"].(float64); ok {
		return true
	}
	if _, ok := m["segment_duration_ms"].(float64); ok {
		return true
	}
	return fallbackMillis
}

func parseSingleDanmaku(raw any, timebaseMs bool) (DanmakuItem, bool) {
	if arr := asSlice(raw); arr != nil {
		if len(arr) < 5 {
			return DanmakuItem{}, false
		}
		text := asString(arr[4])
		if text == "" {
			return DanmakuItem{}, false
		}
		rawTime := parseFlexibleFloat(arr[0])
		isMillis := timebaseMs
		if !isMillis && len(arr) >= 6 {
			if idStr, ok := arr[5].(string); ok && strings.HasPrefix(idStr, "dmc_") {
				isMillis = true
			}
		}
		timeMs := rawTime * 1000
		if isMillis {
			timeMs = rawTime
		}
		if timeMs < 0 {
			timeMs = 0
		}
		return DanmakuItem{
			TimeMs: timeMs,
			Text:   text,
			Color:  parseDanmakuColor(arr[2]),
			Mode:   normalizeDanmakuMode(parseFlexibleInt(arr[1])),
		}, true
	}

	obj := asMap(raw)
	if obj == nil {
		return DanmakuItem{}, false
	}
	text := firstNonEmpty(asString(obj["content"]), asString(obj["text"]), asString(obj["m"]))
	if text == "" {
		return DanmakuItem{}, false
	}

	var timeMs float64
	mode := 1
	color := uint32(defaultDanmakuColor)

	if p := asString(obj["p"]); p != "" {
		parts := strings.Split(p, ",")
		if len(parts) >= 1 {
			if pt, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64); err == nil && !math.IsNaN(pt) && !math.IsInf(pt, 0) {
				if timebaseMs {
					timeMs = pt
				} else {
					timeMs = pt * 1000
				}
			}
		}
		if len(parts) >= 2 {
			if pm, err := strconv.Atoi(strings.TrimSpace(parts[1])); err == nil {
				mode = normalizeDanmakuMode(pm)
			}
		}
		if len(parts) >= 4 {
			if pc, err := strconv.ParseInt(strings.TrimSpace(parts[3]), 10, 64); err == nil && pc >= 0 {
				color = uint32(pc) & 0xffffff
			}
		}
	}

	if v, ok := obj["timeMs"].(float64); ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
		timeMs = v
	} else if v, ok := obj["time_ms"].(float64); ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
		timeMs = v
	} else if v, ok := obj["time"].(float64); ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
		if timebaseMs {
			timeMs = v
		} else {
			timeMs = v * 1000
		}
	}

	if v, ok := obj["mode"].(float64); ok {
		mode = normalizeDanmakuMode(int(v))
	} else if v, ok := obj["sourceMode"].(float64); ok {
		mode = normalizeDanmakuMode(int(v))
	} else if v, ok := obj["source_mode"].(float64); ok {
		mode = normalizeDanmakuMode(int(v))
	}

	if col, exists := obj["color"]; exists && col != nil {
		color = parseDanmakuColor(col)
	}
	if timeMs < 0 {
		timeMs = 0
	}
	return DanmakuItem{
		TimeMs: timeMs,
		Text:   text,
		Color:  color,
		Mode:   mode,
	}, true
}

func parseDanmakuList(list any, timebaseMs bool) []DanmakuItem {
	elems := asSlice(list)
	if len(elems) == 0 {
		return nil
	}
	out := make([]DanmakuItem, 0, len(elems))
	for _, elem := range elems {
		if item, ok := parseSingleDanmaku(elem, timebaseMs); ok {
			out = append(out, item)
		}
	}
	return out
}

func parseDanmakuPayload(data any, baseURL string, fallbackMillis bool) (items []DanmakuItem, windowURLs []string, timebaseMs bool) {
	timebaseMs = isPayloadTimebaseMillis(data, fallbackMillis)
	if arr := asSlice(data); arr != nil {
		return parseDanmakuList(arr, timebaseMs), nil, timebaseMs
	}
	m := asMap(data)
	if m == nil {
		return nil, nil, timebaseMs
	}
	for _, key := range []string{"items", "danmaku", "danmuku", "comments", "data"} {
		if list := asSlice(m[key]); len(list) > 0 {
			items = append(items, parseDanmakuList(list, timebaseMs)...)
		}
	}
	for _, wKey := range []string{"windows", "segments", "chunks"} {
		for _, wRaw := range asSlice(m[wKey]) {
			w := asMap(wRaw)
			if w == nil {
				continue
			}
			if wItems := asSlice(w["items"]); len(wItems) > 0 {
				wMillis := isPayloadTimebaseMillis(w, timebaseMs)
				items = append(items, parseDanmakuList(wItems, wMillis)...)
			} else if rawU := asString(w["url"]); rawU != "" {
				resolved := resolveRefURL(baseURL, rawU)
				if resolved == "" {
					resolved = rawU
				}
				windowURLs = append(windowURLs, resolved)
			}
		}
	}
	return items, windowURLs, timebaseMs
}

func (c *Client) fetchDanmakuJSON(ctx context.Context, rawURL string) (any, string, error) {
	base, _, _ := c.snapshotConfig()
	baseU, err := url.Parse(base)
	if err != nil {
		return nil, "", err
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, "", err
	}
	resolved := baseU.ResolveReference(u)
	if strings.EqualFold(resolved.Host, baseU.Host) && strings.HasPrefix(resolved.Path, "/v1/") {
		pq := resolved.EscapedPath()
		if resolved.RawQuery != "" {
			pq += "?" + resolved.RawQuery
		}
		data, err := c.doSignedJSON(ctx, http.MethodGet, pq, nil)
		return data, resolved.String(), err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, resolved.String(), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", DefaultUserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	b, rerr := httpbody.Read(resp, maxAPIResponseBytes)
	resp.Body.Close()
	if rerr != nil {
		return nil, "", rerr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", parseAPIError(resp.StatusCode, string(b))
	}
	finalURL := resolved.String()
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	trimmed := strings.TrimSpace(string(b))
	if trimmed == "" {
		return nil, finalURL, nil
	}
	var data any
	if err := json.Unmarshal([]byte(trimmed), &data); err != nil {
		return nil, "", err
	}
	return data, finalURL, nil
}

func sortDanmakuItems(items []DanmakuItem) {
	slices.SortStableFunc(items, func(a, b DanmakuItem) int {
		switch {
		case a.TimeMs < b.TimeMs:
			return -1
		case a.TimeMs > b.TimeMs:
			return 1
		default:
			return 0
		}
	})
}

func (c *Client) Danmaku(ctx context.Context, episodeID string) ([]DanmakuItem, error) {
	return c.DanmakuStream(ctx, episodeID, nil)
}

func (c *Client) DanmakuStream(ctx context.Context, episodeID string, onBatch func([]DanmakuItem)) ([]DanmakuItem, error) {
	epID := strings.TrimSpace(episodeID)
	if epID == "" {
		return nil, errors.New("dongpian: empty episode id")
	}
	srcAny, err := c.doSignedJSON(ctx, http.MethodGet, "/v1/danmuku/episodes/"+url.PathEscape(epID)+"/source", nil)
	if err != nil {
		return nil, err
	}
	src := asMap(srcAny)
	manifestURL := firstNonEmpty(asString(src["manifestUrl"]), asString(src["manifest_url"]))
	if !strings.EqualFold(asString(src["status"]), "ready") || manifestURL == "" {
		return []DanmakuItem{}, nil
	}
	data, resolvedURL, err := c.fetchDanmakuJSON(ctx, manifestURL)
	if err != nil {
		return nil, err
	}
	items, windowURLs, manifestMillis := parseDanmakuPayload(data, resolvedURL, false)

	if len(items) == 0 && len(windowURLs) > 0 {
		if len(windowURLs) > maxDanmakuWindows {
			windowURLs = windowURLs[:maxDanmakuWindows]
		}
		perWindow := make([][]DanmakuItem, len(windowURLs))
		var emitMu sync.Mutex
		emit := func(batch []DanmakuItem) {
			if onBatch == nil || len(batch) == 0 {
				return
			}
			emitMu.Lock()
			onBatch(batch)
			emitMu.Unlock()
		}

		startIdx := 0
		if onBatch != nil {
			if w0Data, w0URL, werr := c.fetchDanmakuJSON(ctx, windowURLs[0]); werr == nil {
				w0Items, _, _ := parseDanmakuPayload(w0Data, w0URL, manifestMillis)
				perWindow[0] = w0Items
				emit(w0Items)
			}
			startIdx = 1
		}

		if startIdx < len(windowURLs) {
			var nextIdx atomic.Int32
			nextIdx.Store(int32(startIdx))
			workerCount := min(danmakuFetchConcurrency, len(windowURLs)-startIdx)
			var wg sync.WaitGroup
			for range workerCount {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for {
						idx := int(nextIdx.Add(1) - 1)
						if idx >= len(windowURLs) {
							return
						}
						wData, wURL, werr := c.fetchDanmakuJSON(ctx, windowURLs[idx])
						if werr != nil {
							continue
						}
						wItems, _, _ := parseDanmakuPayload(wData, wURL, manifestMillis)
						perWindow[idx] = wItems
						emit(wItems)
					}
				}()
			}
			wg.Wait()
		}

		total := 0
		for _, w := range perWindow {
			total += len(w)
		}
		items = make([]DanmakuItem, 0, total)
		for _, w := range perWindow {
			items = append(items, w...)
		}
	} else if onBatch != nil && len(items) > 0 {
		onBatch(items)
	}

	sortDanmakuItems(items)
	if items == nil {
		return []DanmakuItem{}, nil
	}
	return items, nil
}

// --- Session & Auth ---

func (c *Client) hasActiveSessionCookie() bool {
	base, baseHost, _ := c.snapshotConfig()
	if u, err := url.Parse(base + "/v1/"); err == nil {
		if hdr := c.sessions.cookieHeader(u, baseHost); strings.Contains(hdr, sessionCookieName+"=") {
			return true
		}
	}
	return strings.TrimSpace(c.kvGet("guest_session_token")) != ""
}

func (c *Client) ensureSessionCookie(ctx context.Context, forceRefresh bool) error {
	if forceRefresh {
		c.kvDelete("guest_session_token")
		_ = c.sessions.clear()
	} else if c.hasActiveSessionCookie() {
		return nil
	}
	anonID := strings.TrimSpace(c.kvGet("anonymous_id"))
	if anonID == "" {
		anonID = "web_" + randomHex(16)
		c.kvSet("anonymous_id", anonID)
	}
	payloadAny, err := c.doSignedJSON(ctx, http.MethodPost, "/v1/users/anonymous", map[string]string{
		"anonymous_id": anonID,
	})
	if err != nil {
		return err
	}
	payload := asMap(payloadAny)
	if tok := asString(payload["session_token"]); tok != "" && !c.hasActiveSessionCookie() {
		c.kvSet("guest_session_token", tok)
	}
	if c.kvGet("__session_authenticated") != "true" {
		user := asMap(payload["user"])
		if uid := asString(user["id"]); uid != "" {
			c.kvSet("guest_user_id", uid)
		}
		if nick := asString(user["display_name"]); nick != "" {
			c.kvSet("guest_nickname", nick)
		}
	}
	return nil
}

// --- AI Search ---

func extractEmbeddedCards(raw any) []CatalogCard {
	blob := asMap(raw)
	if blob == nil {
		return nil
	}
	var out []CatalogCard
	if cardObj := asMap(blob["card"]); cardObj != nil {
		out = append(out, wireToCatalogCard(cardObj))
	}
	for _, key := range []string{"cards", "items", "results"} {
		for _, wc := range asSlice(blob[key]) {
			out = append(out, wireToCatalogCard(wc))
		}
	}
	for _, gKey := range []string{"resultGroups", "result_groups"} {
		for _, grpRaw := range asSlice(blob[gKey]) {
			grp := asMap(grpRaw)
			if grp == nil {
				continue
			}
			for _, wc := range asSlice(grp["items"]) {
				out = append(out, wireToCatalogCard(wc))
			}
			for _, wc := range asSlice(grp["cards"]) {
				out = append(out, wireToCatalogCard(wc))
			}
		}
	}
	if resObj := asMap(blob["result"]); resObj != nil {
		out = append(out, extractEmbeddedCards(resObj)...)
	}
	return out
}

func parseCompletedAIObject(raw any) AISearchResult {
	env := asMap(raw)
	if env == nil {
		return AISearchResult{}
	}
	if respObj := asMap(env["response"]); respObj != nil &&
		asString(env["output_text"]) == "" &&
		env["movie"] == nil &&
		len(asSlice(env["cards"])) == 0 {
		return parseCompletedAIObject(respObj)
	}
	answer := firstNonEmpty(asString(env["output_text"]), asString(env["answer"]), asString(env["summary"]))
	if answer == "" {
		var buf strings.Builder
		for _, itemRaw := range asSlice(env["output"]) {
			item := asMap(itemRaw)
			for _, partRaw := range asSlice(item["content"]) {
				if part := asMap(partRaw); part != nil {
					if t, ok := part["text"].(string); ok {
						buf.WriteString(t)
					}
				}
			}
		}
		answer = buf.String()
	}

	var cards []CatalogCard
	seen := map[string]bool{}
	add := func(list []CatalogCard) {
		for _, card := range list {
			k := firstNonEmpty(card.ID, card.Title)
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			cards = append(cards, card)
		}
	}
	for _, wc := range asSlice(env["cards"]) {
		add([]CatalogCard{wireToCatalogCard(wc)})
	}
	for _, wc := range asSlice(env["results"]) {
		add([]CatalogCard{wireToCatalogCard(wc)})
	}
	if env["movie"] != nil {
		add(extractEmbeddedCards(env["movie"]))
	}
	return AISearchResult{Answer: answer, Cards: cards}
}

func (c *Client) aiFallbackBrowse(ctx context.Context, prompt, partialAnswer string, onDelta func(string), cause error) (AISearchResult, error) {
	page, berr := c.BrowseCatalog(ctx, BrowseQuery{Query: prompt, Page: 1, Limit: 12})
	if berr != nil {
		if cause != nil {
			return AISearchResult{}, cause
		}
		return AISearchResult{}, berr
	}
	answer := strings.TrimSpace(partialAnswer)
	if answer == "" {
		if len(page.Cards) > 0 {
			answer = "AI 智能找片暂不可用，已切换快速检索结果。"
		} else {
			answer = "未找到匹配的影视作品。"
		}
		if onDelta != nil {
			onDelta(answer)
		}
	}
	return AISearchResult{Answer: answer, Cards: page.Cards}, nil
}

func (c *Client) AISearch(ctx context.Context, prompt string, onDelta func(text string)) (AISearchResult, error) {
	cleanPrompt := strings.TrimSpace(prompt)
	if cleanPrompt == "" {
		return AISearchResult{}, errors.New("dongpian: empty search prompt")
	}
	if err := c.ensureSessionCookie(ctx, false); err != nil {
		return c.aiFallbackBrowse(ctx, cleanPrompt, "", onDelta, err)
	}

	bodyBytes, _ := json.Marshal(map[string]any{
		"model":    aiModelName,
		"input":    cleanPrompt,
		"stream":   true,
		"metadata": map[string]string{"search_mode": "thinking"},
	})
	opened, err := c.openSignedStream(ctx, http.MethodPost, "/v1/responses", bodyBytes, map[string]string{
		"Accept": "text/event-stream",
	})
	if err != nil {
		return c.aiFallbackBrowse(ctx, cleanPrompt, "", onDelta, err)
	}
	resp := opened.resp
	if !opened.hasPreReadError {
		defer resp.Body.Close()
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errText := opened.preReadErrorBody
		if !opened.hasPreReadError {
			b, _ := httpbody.Read(resp, maxAPIResponseBytes)
			errText = string(b)
		}
		return c.aiFallbackBrowse(ctx, cleanPrompt, "", onDelta, parseAPIError(resp.StatusCode, errText))
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/json") && !strings.Contains(ct, "event-stream") {
		b, rerr := httpbody.Read(resp, maxAPIResponseBytes)
		if rerr != nil {
			return c.aiFallbackBrowse(ctx, cleanPrompt, "", onDelta, rerr)
		}
		var obj any
		if uerr := json.Unmarshal(b, &obj); uerr != nil {
			return c.aiFallbackBrowse(ctx, cleanPrompt, "", onDelta, uerr)
		}
		res := parseCompletedAIObject(obj)
		if res.Answer != "" && onDelta != nil {
			onDelta(res.Answer)
		}
		return res, nil
	}

	var (
		answer    string
		cards     []CatalogCard
		seenCards = map[string]bool{}
		eventName string
		dataLines []string
		streamErr error
	)
	addCards := func(list []CatalogCard) {
		for _, card := range list {
			k := firstNonEmpty(card.ID, card.Title)
			if k == "" || seenCards[k] {
				continue
			}
			seenCards[k] = true
			cards = append(cards, card)
		}
	}

	flushFrame := func() bool {
		if len(dataLines) == 0 {
			eventName = ""
			return false
		}
		payload := strings.Join(dataLines, "\n")
		ev := eventName
		eventName = ""
		dataLines = dataLines[:0]

		if strings.TrimSpace(payload) == "[DONE]" {
			return true
		}
		var env map[string]any
		if json.Unmarshal([]byte(payload), &env) != nil {
			return false
		}
		kind := firstNonEmpty(ev, asString(env["type"]))
		switch kind {
		case "response.output_text.delta":
			if delta, ok := env["delta"].(string); ok && delta != "" {
				answer += delta
				if onDelta != nil {
					onDelta(delta)
				}
			}
		case "response.failed", "error":
			errObj := asMap(env["error"])
			respErrObj := asMap(asMap(env["response"])["error"])
			msg := firstNonEmpty(
				asString(errObj["message"]),
				asString(errObj["code"]),
				asString(respErrObj["message"]),
				asString(respErrObj["code"]),
				asString(env["message"]),
			)
			if msg == "" {
				msg = "dongpian: AI response failed"
			}
			streamErr = errors.New(msg)
			return true
		case "response.completed":
			if respObj := env["response"]; respObj != nil {
				completed := parseCompletedAIObject(respObj)
				if answer == "" && completed.Answer != "" {
					answer = completed.Answer
					if onDelta != nil {
						onDelta(completed.Answer)
					}
				}
				addCards(completed.Cards)
			}
		}

		for _, wc := range asSlice(env["cards"]) {
			addCards([]CatalogCard{wireToCatalogCard(wc)})
		}
		for _, wc := range asSlice(env["results"]) {
			addCards([]CatalogCard{wireToCatalogCard(wc)})
		}
		for _, key := range []string{"preview", "item", "tool"} {
			if env[key] != nil {
				addCards(extractEmbeddedCards(env[key]))
			}
		}
		return false
	}

	processLine := func(rawLine string) bool {
		line := strings.TrimSuffix(rawLine, "\r")
		if line == "" {
			return flushFrame()
		}
		if strings.HasPrefix(line, "event:") {
			eventName = strings.TrimSpace(line[len("event:"):])
			return false
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimLeft(line[len("data:"):], " "))
		}
		return false
	}

	reader := bufio.NewReaderSize(resp.Body, 16*1024)
	for {
		line, rerr := reader.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimSuffix(line, "\n")
			if processLine(line) {
				break
			}
		}
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) {
				streamErr = rerr
			} else if len(dataLines) > 0 {
				flushFrame()
			}
			break
		}
	}

	if streamErr != nil {
		if len(cards) > 0 && answer != "" {
			return AISearchResult{Answer: answer, Cards: cards}, nil
		}
		return c.aiFallbackBrowse(ctx, cleanPrompt, answer, onDelta, streamErr)
	}
	if len(cards) == 0 && strings.TrimSpace(answer) == "" {
		return c.aiFallbackBrowse(ctx, cleanPrompt, "", onDelta, nil)
	}
	return AISearchResult{Answer: answer, Cards: cards}, nil
}

// --- AuthStatus / ImportCookie / Logout ---

func pickQuota(q map[string]any) (used, limit int64, ok bool) {
	if q == nil {
		return 0, 0, false
	}
	for _, k := range []string{"used_tokens", "usedTokens", "quota_used"} {
		if v, exists := q[k].(float64); exists && !math.IsNaN(v) && !math.IsInf(v, 0) {
			used = int64(v)
			ok = true
			break
		}
	}
	for _, k := range []string{"limit_tokens", "limitTokens", "quota_max"} {
		if v, exists := q[k].(float64); exists && !math.IsNaN(v) && !math.IsInf(v, 0) {
			limit = int64(v)
			ok = true
			break
		}
	}
	return used, limit, ok
}

func parseQuotaSummary(rawText string) (used, limit int64) {
	var env map[string]any
	if json.Unmarshal([]byte(rawText), &env) != nil {
		return 0, 0
	}
	for _, cand := range []map[string]any{env, asMap(env["quota"]), asMap(env["quota_snapshot"])} {
		if u, l, ok := pickQuota(cand); ok {
			return u, l
		}
	}
	return 0, 0
}

func (c *Client) AuthStatus(ctx context.Context) (AuthInfo, error) {
	if !c.hasActiveSessionCookie() {
		return AuthInfo{SignedIn: false, IsGuest: false}, nil
	}
	isImportedAuth := c.kvGet("__session_authenticated") == "true"
	info := AuthInfo{
		SignedIn: isImportedAuth,
		IsGuest:  !isImportedAuth,
	}
	if !isImportedAuth {
		info.UserID = strings.TrimSpace(c.kvGet("guest_user_id"))
		info.Nickname = strings.TrimSpace(c.kvGet("guest_nickname"))
	}

	status, rawText, err := c.doSignedRequestText(ctx, http.MethodGet, "/v1/users/me", nil, nil)
	if err != nil {
		return info, err
	}
	if status == http.StatusUnauthorized {
		return AuthInfo{SignedIn: false, IsGuest: false}, nil
	}
	if status >= 200 && status < 300 {
		var me map[string]any
		if json.Unmarshal([]byte(rawText), &me) == nil {
			user := asMap(me["user"])
			uid := firstNonEmpty(asString(me["id"]), asString(user["id"]))
			nick := firstNonEmpty(
				asString(me["display_name"]),
				asString(me["nickname"]),
				asString(user["display_name"]),
				asString(user["nickname"]),
			)
			role := strings.ToLower(firstNonEmpty(asString(me["role"]), asString(user["role"])))
			authBool, hasAuthBool := asBool(me["authenticated"])
			if !hasAuthBool && user != nil {
				authBool, hasAuthBool = asBool(user["authenticated"])
			}
			if uid != "" {
				info.UserID = uid
			}
			if nick != "" {
				info.Nickname = nick
			}
			if (hasAuthBool && authBool) || isImportedAuth {
				info.SignedIn = true
				info.IsGuest = false
			} else if role == "guest" || (hasAuthBool && !authBool) {
				info.SignedIn = false
				info.IsGuest = true
			}
		}
	}

	if qStatus, qText, qErr := c.doSignedRequestText(ctx, http.MethodGet, "/v1/users/me/quota?view=summary", nil, nil); qErr == nil && qStatus >= 200 && qStatus < 300 {
		info.QuotaUsed, info.QuotaMax = parseQuotaSummary(qText)
	}
	return info, nil
}

func (c *Client) ImportCookie(raw string) error {
	c.kvDelete("guest_session_token")
	_, baseHost, _ := c.snapshotConfig()
	return c.sessions.importCookie(raw, baseHost, baseHost)
}

func (c *Client) Logout(_ context.Context) error {
	c.kvDelete("guest_session_token")
	c.kvDelete("guest_user_id")
	c.kvDelete("guest_nickname")
	return c.sessions.clear()
}
