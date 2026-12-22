// Package netproxy resolves the proxy used by overseas platforms (TikTok and
// YouTube): an explicit setting if configured, otherwise the OS system proxy
// (macOS scutil, Windows Internet Settings), otherwise HTTP(S)_PROXY env vars.
package netproxy

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Parse validates an optional proxy setting: "" clears the override; otherwise
// an http, https, socks5, or socks5h URL with a host is required.
func Parse(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("代理地址 %q 无效", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
		return u, nil
	}
	return nil, fmt.Errorf("不支持 %s 代理，请用 http:// 或 socks5://", u.Scheme)
}

// Resolver supplies an http.Transport.Proxy function backed by an atomic
// user override that falls back to system and environment proxies.
type Resolver struct {
	override atomic.Pointer[url.URL]
}

// Set updates the explicit proxy override; "" reverts to auto-detection.
func (r *Resolver) Set(raw string) error {
	u, err := Parse(raw)
	if err != nil {
		return err
	}
	r.override.Store(u)
	return nil
}

// Proxy returns the proxy URL for req. An explicit override set via Set()
// always applies; ambient system and environment proxies always bypass
// localhost/loopback and NO_PROXY rules.
func (r *Resolver) Proxy(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	if r != nil {
		if u := r.override.Load(); u != nil {
			return u, nil
		}
	}
	rules := currentEnvProxyCache().noProxyRules
	if !useProxyForHost(req.URL, rules) {
		return nil, nil
	}
	if u := System(req.URL.Scheme); u != nil {
		return u, nil
	}
	return EnvProxy(req.URL)
}

// ProxyConfig mirrors the subset of proxy environment settings needed by the
// core without pulling golang.org/x/net/http/httpproxy (and its idna/norm/bidi
// tables) into embedded Apple/Android binaries.
type ProxyConfig struct {
	HTTPProxy  string
	HTTPSProxy string
	NoProxy    string
	CGI        bool
}

// ProxyFunc compiles c into a URL-to-proxy lookup function.
func (c ProxyConfig) ProxyFunc() func(*url.URL) (*url.URL, error) {
	httpURL, httpErr := parseProxyAddr(c.HTTPProxy)
	httpsURL, httpsErr := parseProxyAddr(c.HTTPSProxy)
	matchers := parseNoProxyRules(c.NoProxy)
	return func(reqURL *url.URL) (*url.URL, error) {
		if reqURL == nil {
			return nil, nil
		}
		if !useProxyForHost(reqURL, matchers) {
			return nil, nil
		}
		switch strings.ToLower(reqURL.Scheme) {
		case "https":
			if httpsErr != nil {
				return nil, httpsErr
			}
			if httpsURL != nil {
				return httpsURL, nil
			}
			if httpErr != nil {
				return nil, httpErr
			}
			return httpURL, nil
		case "http":
			if c.CGI {
				return nil, nil
			}
			if httpErr != nil {
				return nil, httpErr
			}
			return httpURL, nil
		default:
			if httpErr != nil {
				return nil, httpErr
			}
			return httpURL, nil
		}
	}
}

func parseProxyAddr(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		if u2, err2 := url.Parse("http://" + raw); err2 == nil && u2.Host != "" {
			return u2, nil
		}
		if err != nil {
			return nil, fmt.Errorf("invalid proxy address %q: %w", raw, err)
		}
		return nil, fmt.Errorf("invalid proxy address %q", raw)
	}
	return u, nil
}

type noProxyRule struct {
	all    bool
	prefix netip.Prefix
	ip     netip.Addr
	domain string
	port   string
}

func parseNoProxyRules(raw string) []noProxyRule {
	var rules []noProxyRule
	for _, part := range strings.Split(raw, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p == "" {
			continue
		}
		if p == "*" {
			return []noProxyRule{{all: true}}
		}
		if pref, err := netip.ParsePrefix(p); err == nil {
			rules = append(rules, noProxyRule{prefix: pref})
			continue
		}
		host, port := p, ""
		if h, pt, err := net.SplitHostPort(p); err == nil {
			host, port = h, pt
		} else {
			host = strings.TrimPrefix(strings.TrimSuffix(p, "]"), "[")
		}
		if addr, err := netip.ParseAddr(host); err == nil {
			rules = append(rules, noProxyRule{ip: addr.Unmap(), port: port})
			continue
		}
		host = strings.TrimPrefix(host, ".")
		if host != "" {
			rules = append(rules, noProxyRule{domain: host, port: port})
		}
	}
	return rules
}

func matchesNoProxyRules(u *url.URL, rules []noProxyRule) bool {
	if u == nil || len(rules) == 0 {
		return false
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	addr, isIP := netip.ParseAddr(host)
	if isIP == nil {
		addr = addr.Unmap()
	}
	for _, r := range rules {
		if r.all {
			return true
		}
		if r.port != "" && r.port != port {
			continue
		}
		if r.prefix.IsValid() && isIP == nil && r.prefix.Contains(addr) {
			return true
		}
		if r.ip.IsValid() && isIP == nil && r.ip == addr {
			return true
		}
		if r.domain != "" && (host == r.domain || strings.HasSuffix(host, "."+r.domain)) {
			return true
		}
	}
	return false
}

func useProxyForHost(u *url.URL, rules []noProxyRule) bool {
	host := strings.ToLower(u.Hostname())
	if host == "" || host == "localhost" {
		return false
	}
	if addr, isIP := netip.ParseAddr(host); isIP == nil && addr.Unmap().IsLoopback() {
		return false
	}
	return !matchesNoProxyRules(u, rules)
}

type envProxyKey struct {
	httpProxy  string
	httpsProxy string
	noProxy    string
}

type envProxyCache struct {
	key          envProxyKey
	cfg          ProxyConfig
	noProxyRules []noProxyRule
	fn           func(*url.URL) (*url.URL, error)
}

var cachedEnvProxy atomic.Pointer[envProxyCache]

func currentEnvProxyCache() *envProxyCache {
	key := envProxyKey{
		httpProxy:  firstEnv("HTTP_PROXY", "http_proxy"),
		httpsProxy: firstEnv("HTTPS_PROXY", "https_proxy"),
		noProxy:    firstEnv("NO_PROXY", "no_proxy"),
	}
	if cur := cachedEnvProxy.Load(); cur != nil && cur.key == key {
		return cur
	}
	cfg := ProxyConfig{
		HTTPProxy:  key.httpProxy,
		HTTPSProxy: key.httpsProxy,
		NoProxy:    key.noProxy,
		CGI:        os.Getenv("REQUEST_METHOD") != "",
	}
	next := &envProxyCache{
		key:          key,
		cfg:          cfg,
		noProxyRules: parseNoProxyRules(key.noProxy),
		fn:           cfg.ProxyFunc(),
	}
	cachedEnvProxy.Store(next)
	return next
}

func firstEnv(a, b string) string {
	if v := os.Getenv(a); v != "" {
		return v
	}
	return os.Getenv(b)
}

// EnvProxy resolves the environment proxy for u using a cached proxy matcher
// invalidated automatically if proxy env vars change.
func EnvProxy(u *url.URL) (*url.URL, error) {
	return currentEnvProxyCache().fn(u)
}

// EnvProxyFunc adapts EnvProxy to http.Transport.Proxy so transports observe
// runtime HTTP(S)_PROXY / NO_PROXY changes instead of freezing the environment
// once via http.ProxyFromEnvironment.
func EnvProxyFunc(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	return EnvProxy(req.URL)
}

// EnvConfig returns a copy of the cached environment proxy config.
func EnvConfig() ProxyConfig {
	return currentEnvProxyCache().cfg
}

// NewTransport builds an http.Transport tuned for API and media traffic over r.
func NewTransport(proxyFn func(*http.Request) (*url.URL, error)) *http.Transport {
	return &http.Transport{
		Proxy: proxyFn,
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       60 * time.Second,
	}
}

var (
	sharedClientsOnce sync.Once
	streamClient      atomic.Pointer[http.Client]
	defaultClient     atomic.Pointer[http.Client]
)

func initSharedClients() {
	sharedClientsOnce.Do(func() {
		tr := NewTransport(EnvProxyFunc)
		defaultClient.Store(&http.Client{
			Timeout:   30 * time.Second,
			Transport: tr,
		})
		streamClient.Store(&http.Client{Transport: tr})
	})
}

// StreamClient returns a shared HTTP client with bounded dial, TLS, header, and
// idle timeouts and no total request timeout, safe for streaming and downloads.
func StreamClient() *http.Client {
	initSharedClients()
	return streamClient.Load()
}

// DefaultClient returns a shared HTTP client with a 30s total timeout backed by
// StreamClient's transport.
func DefaultClient() *http.Client {
	initSharedClients()
	return defaultClient.Load()
}

// ClientWithTimeout returns an HTTP client with total timeout d sharing
// StreamClient's transport.
func ClientWithTimeout(d time.Duration) *http.Client {
	return &http.Client{
		Timeout:   d,
		Transport: StreamClient().Transport,
	}
}

// CloseIdleConnections releases idle sockets held by the shared netproxy transport.
func CloseIdleConnections() {
	if c := streamClient.Load(); c != nil {
		c.CloseIdleConnections()
	}
}

type systemProxies struct {
	http, https, socks *url.URL
}

func (s systemProxies) pick(scheme string) *url.URL {
	if scheme == "https" && s.https != nil {
		return s.https
	}
	if scheme == "http" && s.http != nil {
		return s.http
	}
	return s.socks
}

const systemProxyTTL = 30 * time.Second

var sysProxy struct {
	sync.Mutex
	at         time.Time
	s          systemProxies
	loaded     bool
	refreshing bool
	initDone   chan struct{}
}

// runtimeSystem is the system proxy a host process reports at run time
// (Android's ConnectivityManager), which no OS command here can read.
var runtimeSystem atomic.Pointer[url.URL]

// SetRuntimeSystemProxy sets the system proxy the host reports; "" clears
// it, falling back to the OS settings. It wins over the OS settings but not
// over a Resolver's explicit override.
func SetRuntimeSystemProxy(raw string) error {
	u, err := Parse(raw)
	if err != nil {
		return err
	}
	runtimeSystem.Store(u)
	return nil
}

// System returns the OS-configured proxy for scheme ("http" or "https"), cached
// for 30 seconds. Both the initial probe and stale refreshes execute off-lock so
// concurrent callers never stall on sysProxy.Mutex while scutil runs.
func System(scheme string) *url.URL {
	if u := runtimeSystem.Load(); u != nil {
		return u
	}
	sysProxy.Lock()
	if !sysProxy.loaded {
		done := sysProxy.initDone
		if done == nil {
			done = make(chan struct{})
			sysProxy.initDone = done
			sysProxy.Unlock()
			s := readSystemProxies()
			sysProxy.Lock()
			sysProxy.s, sysProxy.at, sysProxy.loaded = s, time.Now(), true
			sysProxy.initDone = nil
			sysProxy.Unlock()
			close(done)
			return s.pick(scheme)
		}
		sysProxy.Unlock()
		<-done
		sysProxy.Lock()
		s := sysProxy.s
		sysProxy.Unlock()
		return s.pick(scheme)
	}
	s := sysProxy.s
	if time.Since(sysProxy.at) > systemProxyTTL && !sysProxy.refreshing {
		sysProxy.refreshing = true
		go func() {
			fresh := readSystemProxies()
			sysProxy.Lock()
			sysProxy.s, sysProxy.at, sysProxy.refreshing = fresh, time.Now(), false
			sysProxy.Unlock()
		}()
	}
	sysProxy.Unlock()
	return s.pick(scheme)
}

// ParseScutil parses `scutil --proxy` output on macOS.
func ParseScutil(out string) systemProxies {
	kv := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), " : ")
		if ok {
			kv[k] = strings.TrimSpace(v)
		}
	}
	at := func(kind, scheme string) *url.URL {
		host, port := kv[kind+"Proxy"], kv[kind+"Port"]
		if kv[kind+"Enable"] != "1" || host == "" || port == "" {
			return nil
		}
		return &url.URL{Scheme: scheme, Host: net.JoinHostPort(host, port)}
	}
	return systemProxies{http: at("HTTP", "http"), https: at("HTTPS", "http"), socks: at("SOCKS", "socks5")}
}

// ParseWinServer parses Windows Internet Settings ProxyServer strings.
func ParseWinServer(server string) systemProxies {
	var s systemProxies
	at := func(scheme, addr string) *url.URL {
		addr = strings.TrimSpace(addr)
		if i := strings.Index(addr, "://"); i >= 0 {
			addr = addr[i+3:]
		}
		if addr == "" {
			return nil
		}
		return &url.URL{Scheme: scheme, Host: addr}
	}
	if !strings.Contains(server, "=") {
		u := at("http", server)
		return systemProxies{http: u, https: u}
	}
	for _, part := range strings.Split(server, ";") {
		k, v, _ := strings.Cut(part, "=")
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "http":
			s.http = at("http", v)
		case "https":
			s.https = at("http", v)
		case "socks":
			s.socks = at("socks5", v)
		}
	}
	return s
}
