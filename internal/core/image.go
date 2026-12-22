package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"

	"douyin/internal/assetcache"
	"douyin/internal/httpbody"
	"douyin/internal/netproxy"
)

// imageReferer is the Referer each built-in site's image CDN wants; plugins
// configure theirs via Manifest.Network.ImageReferer.
var imageReferer = map[Mode]string{
	ModeBili:     "https://www.bilibili.com/",
	ModeDouyin:   "https://www.douyin.com/",
	ModeTikTok:   "https://www.tiktok.com/",
	ModeFanqie:   "https://fanqienovel.com/",
	ModeXimalaya: "https://www.ximalaya.com/",
}

const maxImageBytes = 12 << 20

var (
	imageProxy     netproxy.Resolver
	imageProxyMu   sync.Mutex
	imageProxyLast string
)

func syncImageProxy(raw string) {
	imageProxyMu.Lock()
	defer imageProxyMu.Unlock()
	if raw != imageProxyLast && imageProxy.Set(raw) == nil {
		imageProxyLast = raw
		clearImageDNSCache()
	}
}

// imageClient fetches overseas covers through the configured/system proxy.
// The proxy resolves the host, so each hop's address is checked before it.
var imageClient = &http.Client{Timeout: 20 * time.Second, Transport: netproxy.NewTransport(imageProxy.Proxy), CheckRedirect: checkImageRedirect}

// directImageClient fetches domestic covers directly without routing through
// an overseas or system proxy. It dials only the public addresses it checked.
var directImageClient = &http.Client{Timeout: 20 * time.Second, Transport: checkedImageTransport(false), CheckRedirect: checkImageRedirect}

// lanImageClient and proxiedLANImageClient serve TVBox covers that may live on
// LAN/loopback engines while still rejecting metadata, link-local, unspecified
// and non-http(s) targets on every redirect hop and dial.
var lanImageClient = &http.Client{Timeout: 20 * time.Second, Transport: checkedImageTransport(true), CheckRedirect: checkLANImageRedirect}
var proxiedLANImageClient = &http.Client{Timeout: 20 * time.Second, Transport: netproxy.NewTransport(imageProxy.Proxy), CheckRedirect: checkLANImageRedirect}

const maxImageRedirects = 5

var (
	awsIPv6Metadata  = netip.MustParseAddr("fd00:ec2::254")
	cloudIPv4MetaAlt = netip.MustParseAddr("100.100.100.200")
	errImageBlocked  = errBadRequest("图片地址指向本机或内网，已拒绝")
)

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

// imageAddrOK is the address policy of GET /api/v1/image. Covers live on
// public CDNs; lan admits loopback and private ranges, which TVBox needs for
// its local engine and NAS libraries. Link-local (cloud metadata), multicast
// and unspecified addresses are never fetched. Tests swap it to reach
// httptest servers.
var imageAddrOK = func(a netip.Addr, lan bool) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsUnspecified() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsMulticast() || a == awsIPv6Metadata || a == cloudIPv4MetaAlt {
		return false
	}
	return lan || !(a.IsLoopback() || a.IsPrivate() || cgnatPrefix.Contains(a))
}

// imageLookup optionally overrides cover DNS resolution in tests;
// nil uses net.DefaultResolver.LookupNetIP with a short-lived DNS cache.
var imageLookup func(ctx context.Context, network, host string) ([]netip.Addr, error)

func resolveImageHost(ctx context.Context, host string) ([]netip.Addr, error) {
	if imageLookup != nil {
		return imageLookup(ctx, "ip", host)
	}
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

const (
	imageDNSCacheTTL = 30 * time.Second
	imageDNSCacheMax = 128
)

type imageDNSEntry struct {
	addrs []netip.Addr
	until time.Time
}

var imageDNSCache = struct {
	mu      sync.Mutex
	entries map[string]imageDNSEntry
	now     func() time.Time
}{
	entries: make(map[string]imageDNSEntry),
	now:     time.Now,
}

func clearImageDNSCache() {
	imageDNSCache.mu.Lock()
	clear(imageDNSCache.entries)
	imageDNSCache.mu.Unlock()
}

func putImageDNSCacheLocked(key string, stored []netip.Addr, now time.Time) {
	if _, exists := imageDNSCache.entries[key]; !exists && len(imageDNSCache.entries) >= imageDNSCacheMax {
		var earliestKey string
		var earliestUntil time.Time
		for k, v := range imageDNSCache.entries {
			if !now.Before(v.until) {
				delete(imageDNSCache.entries, k)
				continue
			}
			if earliestKey == "" || v.until.Before(earliestUntil) {
				earliestKey, earliestUntil = k, v.until
			}
		}
		if len(imageDNSCache.entries) >= imageDNSCacheMax && earliestKey != "" {
			delete(imageDNSCache.entries, earliestKey)
		}
	}
	imageDNSCache.entries[key] = imageDNSEntry{addrs: stored, until: now.Add(imageDNSCacheTTL)}
}

func lookupImageHostCached(ctx context.Context, host string) ([]netip.Addr, error) {
	// Bypass cache whenever tests swap imageLookup so DNS rebinding tests
	// observe fresh per-call answers.
	if imageLookup != nil {
		return imageLookup(ctx, "ip", host)
	}
	key := strings.ToLower(host)
	now := imageDNSCache.now()
	imageDNSCache.mu.Lock()
	if e, ok := imageDNSCache.entries[key]; ok && now.Before(e.until) {
		addrs := e.addrs
		imageDNSCache.mu.Unlock()
		return addrs, nil
	}
	imageDNSCache.mu.Unlock()

	addrs, err := resolveImageHost(ctx, host)
	if err != nil || len(addrs) == 0 {
		return addrs, err
	}
	stored := append([]netip.Addr(nil), addrs...)
	imageDNSCache.mu.Lock()
	putImageDNSCacheLocked(key, stored, now)
	imageDNSCache.mu.Unlock()
	return stored, nil
}

// imageHostAddrs resolves host and returns its addresses only if every one
// passes imageAddrOK, so a name cannot mix a public and a private answer.
func imageHostAddrs(ctx context.Context, host string, lan bool) ([]netip.Addr, error) {
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{a}
	} else if lan {
		if addrs, err = resolveImageHost(ctx, host); err != nil {
			return nil, err
		}
	} else if addrs, err = lookupImageHostCached(ctx, host); err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, errImageBlocked
	}
	for _, a := range addrs {
		if !imageAddrOK(a, lan) {
			return nil, errImageBlocked
		}
	}
	return addrs, nil
}

// checkImageURL admits an http(s) URL whose host resolves only to addresses
// imageAddrOK allows.
func checkImageURL(ctx context.Context, u *url.URL, lan bool) error {
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return errBadRequest("图片地址无效")
	}
	_, err := imageHostAddrs(ctx, u.Hostname(), lan)
	return err
}

func checkImageRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxImageRedirects {
		return errBadRequest("图片地址跳转次数过多")
	}
	return checkImageURL(req.Context(), req.URL, false)
}

func checkLANImageRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxImageRedirects {
		return errBadRequest("图片地址跳转次数过多")
	}
	return checkImageURL(req.Context(), req.URL, true)
}

// checkedImageTransport dials only the addresses its own lookup checked, so a
// name that rebinds after the route's check still cannot reach a blocked one.
func checkedImageTransport(lan bool) *http.Transport {
	tr := netproxy.NewTransport(nil)
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		addrs, err := imageHostAddrs(ctx, host, lan)
		if err != nil {
			return nil, err
		}
		var last error
		for _, a := range addrs {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(a.String(), port))
			if err == nil {
				return conn, nil
			}
			last = err
		}
		return nil, last
	}
	return tr
}

func closeIdleImageConnections() {
	imageClient.CloseIdleConnections()
	directImageClient.CloseIdleConnections()
	lanImageClient.CloseIdleConnections()
	proxiedLANImageClient.CloseIdleConnections()
}

// modeNeedsProxy reports whether m requires the overseas proxy for image
// fetches: TikTok, YouTube, TVBox when TVBoxUseProxy is enabled, or plugins
// whose manifest requests ProxyPolicy "proxy". All domestic modes go direct.
func (c *Core) modeNeedsProxy(m Mode) bool {
	switch m {
	case ModeTikTok, ModeYouTube:
		return true
	case ModeTVBox:
		return c.env != nil && c.env.settings != nil && c.env.settings.Get().TVBoxUseProxy
	default:
		if pm, ok := c.pluginManifest(m); ok {
			return strings.EqualFold(strings.TrimSpace(pm.Network.ProxyPolicy), "proxy")
		}
		return false
	}
}

// image is GET /api/v1/image: the mode fetches a cover it guards, else a
// plain GET with its site's Referer. Both paths negotiate HEIC before caching.
func (c *Core) image(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	raw, id := q.Get("url"), q.Get("cover")
	if q.Get("prefetch") == "1" {
		r = r.WithContext(assetcache.Speculative(r.Context()))
	}
	w.Header().Add("Vary", "Accept")
	m, _ := c.parseMode(q.Get("source"))
	if publicPosterMode(m) && q.Get("cache") == thumbnailStore {
		c.publicPoster(w, r, m, id)
		return
	}
	if q.Get("repair") == "1" && assetcache.IsSpeculative(r.Context()) && q.Get("cache") != thumbnailStore {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	repairedPair := ""
	if q.Get("cache") == thumbnailStore && q.Get("preview") == "1" {
		w.Header().Set("Cache-Control", "no-store")
		if c.thumbnailPreview(w, r, q.Get("ck")) {
			return
		}
		if q.Get("repair") != "1" || assetcache.IsSpeculative(r.Context()) || (m != ModeBili && m != ModeYouTube) || id == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		// Resolve through the provider, never through a supplied repair URL.
		// The normal thumbnail path below recomputes the variant key, joins
		// current loads and stores the validated bytes for the next visit.
		if len(id) > 128 || r.Context().Err() != nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		repairedPair = "repair:" + string(m) + "\x00" + id
		if c.env.posterURLs != nil {
			if repairedKey, ok := c.env.posterURLs.get(repairedPair); ok && repairedKey != "" && c.thumbnailPreview(w, r, repairedKey) {
				return
			}
		}
		a, _ := c.mode(m)
		refresh, ok := a.(coverRefresher)
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		raw = normalizeArtwork(m, id, refresh.freshCover(ctx, id, ""))
		if raw == "" || expiredCover(raw) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		r = r.WithContext(ctx)
	}
	if q.Get("cache") == thumbnailStore {
		w.Header().Set("Cache-Control", "no-store")
		// Recompute identity from the upstream resource. Never trust a supplied
		// digest on a write, or start a site adapter on a warm disk hit.
		key := thumbnailKey(m, id, raw)
		if key == "" || c.env.thumbnails == nil {
			writeError(w, asError(errBadRequest("缩略图地址无效")))
			return
		}
		warm := assetcache.IsSpeculative(r.Context()) && q.Get("warm") == "1"
		if warm {
			if q.Get("ck") != key {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if c.env.thumbnails.FreshFile(key) {
				_, _ = w.Write([]byte("ok"))
				return
			}
			if !c.env.thumbnails.CanPrefetch(key, 0) {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte("quota"))
				return
			}
		}
		start := time.Now()
		data, hit, err := c.env.thumbnails.GetHit(assetcache.WithRefreshSource(r.Context(), string(m)), key, func(work context.Context) ([]byte, bool, error) {
			return c.fetchThumbnail(work, m, id, raw)
		})
		if err != nil {
			writeError(w, asError(err))
			return
		}
		if warm {
			c.writeWarmReceipt(w, key, len(data), hit, true)
			return
		}
		if repairedPair != "" && c.env.posterURLs != nil && c.env.thumbnails.Contains(key) {
			c.env.posterURLs.put(repairedPair, key)
		}
		if !assetcache.IsSpeculative(r.Context()) {
			c.env.cacheAccess(false, time.Since(start), hit)
		}
		data, ct := c.maybeTranscodeCachedHEIC(r, key, "", data)
		writeImage(w, ct, data)
		return
	}
	if assetcache.IsSpeculative(r.Context()) {
		release, err := c.env.warmSlot(r.Context(), m)
		if err != nil {
			writeError(w, asError(err))
			return
		}
		defer release()
	}
	var a adapter
	if m != "" {
		a, _ = c.mode(m)
	}
	data, ct, _, err := c.fetchMediaCover(r.Context(), a, m, id, raw)
	if err != nil {
		writeError(w, asError(err))
		return
	}
	data, ct = maybeTranscodeHEIC(r, ct, data)
	writeImage(w, ct, data)
}

// Share the same retry, address checks and provider metadata repair on
// both the uncached route and the single-flight public poster path.
func (c *Core) fetchMediaCover(parent context.Context, a adapter, m Mode, id, raw string) ([]byte, string, string, error) {
	chosen := raw
	refresh, canRefresh := a.(coverRefresher)
	canRefresh = canRefresh && id != "" && len(id) <= 128
	timeout := 20 * time.Second
	if canRefresh {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	var data []byte
	var ct string
	var err error
	if canRefresh && (raw == "" || expiredCover(raw)) {
		err = errors.New("封面地址已失效")
	} else {
		first := ctx
		if canRefresh {
			var stop context.CancelFunc
			first, stop = context.WithTimeout(ctx, 5*time.Second)
			defer stop()
		}
		data, ct, err = c.fetchImage(first, a, m, raw)
	}
	// Renew only media covers. Never retry policy failures or cancelled cells.
	retryable := func() bool {
		return canRefresh && err != nil && ctx.Err() == nil && asError(err).Status >= 500
	}
	if retryable() {
		candidate := refresh.freshCover(ctx, id, raw)
		if candidate != "" && candidate != raw && !expiredCover(candidate) && ctx.Err() == nil {
			chosen = candidate
			data, ct, err = c.fetchImage(ctx, a, m, candidate)
		}
		if f, ok := a.(interface {
			detailCover(context.Context, string, string) string
			rememberBookCover(string, string, string)
		}); ok {
			// A batched URL can itself be stale. Try the detail source
			// once without opening the reader or loading a chapter list.
			fresh := candidate
			if retryable() {
				fresh = f.detailCover(ctx, id, raw)
				if fresh != "" && fresh != candidate && fresh != raw && !expiredCover(fresh) && ctx.Err() == nil {
					chosen = fresh
					data, ct, err = c.fetchImage(ctx, a, m, fresh)
				}
			}
			if err == nil && ctx.Err() == nil {
				c.profileMu.RLock()
				f.rememberBookCover(id, raw, fresh)
				if candidate != "" && candidate != raw && candidate != fresh {
					f.rememberBookCover(id, candidate, fresh)
				}
				c.profileMu.RUnlock()
			}
		}
	}
	return data, ct, chosen, err
}

func (c *Core) fetchImage(ctx context.Context, a adapter, m Mode, raw string) ([]byte, string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, "", errBadRequest("图片地址无效")
	}
	allowLAN := m == ModeTVBox && a != nil
	if err := checkImageURL(ctx, u, allowLAN); err != nil {
		return nil, "", err
	}
	if a != nil {
		data, ct, ok, err := a.Image(ctx, raw)
		if err != nil {
			return nil, "", err
		}
		if ok {
			return checkedImage(data, ct)
		}
	}
	headers := map[string]string{}
	ref := imageReferer[m]
	if pm, ok := c.pluginManifest(m); ok {
		ref = strings.TrimSpace(pm.Network.ImageReferer)
	}
	if ref != "" {
		headers["Referer"] = ref
	}
	var proxyURL string
	if c.env != nil && c.env.settings != nil {
		proxyURL = c.env.settings.Get().ProxyURL
	}
	return fetchCheckedImage(ctx, raw, headers, allowLAN, c.modeNeedsProxy(m), proxyURL)
}

func fetchCheckedImage(ctx context.Context, raw string, headers map[string]string, lan, useProxy bool, proxyURL string) ([]byte, string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, "", errBadRequest("图片地址无效")
	}
	if err := checkImageURL(ctx, u, lan); err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", errBadRequest("图片地址无效")
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 12) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	for k, v := range headers {
		if strings.TrimSpace(k) != "" && v != "" {
			req.Header.Set(k, v)
		}
	}
	client := directImageClient
	if lan {
		client = lanImageClient
	}
	if useProxy {
		syncImageProxy(proxyURL)
		if pu, _ := imageProxy.Proxy(req); pu != nil {
			if lan {
				client = proxiedLANImageClient
			} else {
				client = imageClient
			}
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer httpbody.DrainAndClose(resp)
	if resp.StatusCode != http.StatusOK {
		return nil, "", errors.New("图片加载失败：" + resp.Status)
	}
	data, err := httpbody.Read(resp, maxImageBytes)
	if err != nil {
		return nil, "", err
	}
	return checkedImage(data, resp.Header.Get("Content-Type"))
}

func checkedImage(data []byte, ct string) ([]byte, string, error) {
	if len(data) == 0 || isHTMLImageError(ct, data) {
		return nil, "", errors.New("图片返回了网页内容或空数据")
	}
	return data, ct, nil
}

func isHTMLImageError(ct string, data []byte) bool {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(ct)), "text/html") {
		return true
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return false
	}
	return strings.HasPrefix(strings.ToLower(http.DetectContentType(trimmed)), "text/html")
}

func writeImage(w http.ResponseWriter, ct string, data []byte) {
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	w.Header().Set("Content-Type", ct)
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "private, max-age=86400")
	}
	// These image bytes are never modified or returned to a pool. An embedded
	// response can retain them without a second Go-side copy.
	if dst, ok := w.(interface{ WriteImmutable([]byte) (int, error) }); ok {
		_, _ = dst.WriteImmutable(data)
		return
	}
	_, _ = w.Write(data)
}

var heicTranscodeSm = func() chan struct{} {
	if runtime.GOARCH == "arm" {
		return make(chan struct{}, 1)
	}
	return make(chan struct{}, 2)
}()

func transcodeHEIC(ctx context.Context, data []byte) []byte {
	select {
	case <-ctx.Done():
		return nil
	case heicTranscodeSm <- struct{}{}:
		defer func() { <-heicTranscodeSm }()
	}
	if ctx.Err() != nil {
		return nil
	}
	return heicToJPEG(data)
}

// A poster's stable ID may acquire different bytes after a stale refresh.
func heicJPEGKey(baseKey string, data []byte) string {
	version := sha256.Sum256(data)
	return catalogKey(thumbnailStore, "heic-jpeg", baseKey, hex.EncodeToString(version[:]))
}

func (c *Core) maybeTranscodeCachedHEIC(r *http.Request, key, ct string, data []byte) ([]byte, string) {
	if !strings.EqualFold(ct, "image/heic") && !strings.EqualFold(ct, "image/heif") && hgImageType(data) != "image/heic" {
		return data, ct
	}
	ct = "image/heic"
	if acceptsHEIF(r) {
		return data, ct
	}
	if c.env != nil && c.env.thumbnails != nil && key != "" {
		jpgKey := heicJPEGKey(key, data)
		if jpg, err := c.env.thumbnails.Get(r.Context(), jpgKey, func(ctx context.Context) ([]byte, bool, error) {
			out := transcodeHEIC(ctx, data)
			if out == nil {
				return nil, false, assetcache.ErrMiss
			}
			return out, true, nil
		}); err == nil && len(jpg) > 0 {
			return jpg, "image/jpeg"
		}
		// A joiner, cancellation or decode failure must not start a second decode.
		return data, ct
	}
	if jpg := transcodeHEIC(r.Context(), data); jpg != nil {
		return jpg, "image/jpeg"
	}
	return data, ct
}

func maybeTranscodeHEIC(r *http.Request, ct string, data []byte) ([]byte, string) {
	if strings.EqualFold(ct, "image/heic") || strings.EqualFold(ct, "image/heif") || hgImageType(data) == "image/heic" {
		ct = "image/heic"
		if !acceptsHEIF(r) {
			if jpg := transcodeHEIC(r.Context(), data); jpg != nil {
				return jpg, "image/jpeg"
			}
		}
	}
	return data, ct
}

// An explicit retry overrides Accept. Legacy clients without Accept keep the original.
func acceptsHEIF(r *http.Request) bool {
	format := strings.TrimSpace(r.URL.Query().Get("format"))
	if strings.EqualFold(format, "jpeg") || strings.EqualFold(format, "jpg") {
		return false
	}
	accept := strings.ToLower(r.Header.Get("Accept"))
	return accept == "" || strings.Contains(accept, "image/heic") || strings.Contains(accept, "image/heif")
}
