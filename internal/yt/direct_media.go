package yt

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DirectMediaClient scopes signed URL renewal to one VOD. Only the selected
// tracks (and any 302 redirects or renewed URLs issued for them) can be
// renewed: manifests and unrelated requests pass through.
func DirectMediaClient(base *http.Client, watcher DirectWatcher, id string, video, audio *Format) *http.Client {
	if base == nil || watcher == nil {
		return base
	}
	client := *base
	t := &directTransport{
		base:           base.Transport,
		watcher:        watcher,
		id:             id,
		tracks:         make(map[string]directTrack),
		aliases:        make(map[string]string),
		redirectParent: make(map[string]string),
	}
	if t.base == nil {
		t.base = http.DefaultTransport
	}
	for _, f := range []*Format{video, audio} {
		if f != nil && f.LastModified != 0 && f.URL != "" {
			t.tracks[f.URL] = directTrack{Format: *f}
		}
	}
	client.Transport = t
	return &client
}

type directTrack struct {
	Format
	userAgent string
}

type directTransport struct {
	base                   http.RoundTripper
	watcher                DirectWatcher
	id                     string
	mu                     sync.Mutex
	tracks                 map[string]directTrack // canonical original URL -> current version of the same representation
	aliases                map[string]string      // redirected or renewed URL -> canonical original URL
	redirectParent         map[string]string      // redirected edge URL -> active track.URL that redirected to it
	candidates             map[string]directTrack // other track from the same renewal, used only if it also fails
	pending                chan struct{}
	nextRefresh            time.Time
	lastRefresh            time.Time
	hadSuccessSinceRefresh bool
}

func (t *directTransport) CloseIdleConnections() {
	if ci, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		ci.CloseIdleConnections()
	}
}

func isTrustedGoogleVideoURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Hostname() != "" &&
		strings.HasSuffix(strings.ToLower(u.Hostname()), ".googlevideo.com") &&
		(u.Port() == "" || u.Port() == "443")
}

// DirectVideoDenied samples two later byte ranges before choosing between
// Android renditions. Only an explicit rejection rules a track out. A slow
// probe, missing length or redirect leaves the normal playback path in charge.
func DirectVideoDenied(ctx context.Context, client *http.Client, raw, ua string) bool {
	if client == nil || !isTrustedGoogleVideoURL(raw) {
		return false
	}
	u, _ := url.Parse(raw)
	size, err := strconv.ParseInt(u.Query().Get("clen"), 10, 64)
	if err != nil || size < 64 {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	probe := *client
	probe.Jar = nil
	probe.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for _, start := range []int64{size / 2, size - 16} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return false
		}
		req.Header.Set("User-Agent", ua)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+15))
		resp, err := probe.Do(req)
		if err != nil {
			return false
		}
		if resp.StatusCode == http.StatusPartialContent {
			_, _ = io.CopyN(io.Discard, resp.Body, 16)
		}
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusForbidden, http.StatusNotFound, http.StatusGone:
			return true
		case http.StatusPartialContent:
			continue
		default:
			return false
		}
	}
	return false
}

func (t *directTransport) recordAliasLocked(alias, canonical, parent string) {
	if alias == "" || alias == canonical || !isTrustedGoogleVideoURL(alias) {
		return
	}
	if len(t.aliases) >= 64 {
		// Keep alias table bounded while preserving current active track URLs.
		clear(t.aliases)
		clear(t.redirectParent)
		for orig, tr := range t.tracks {
			if tr.URL != "" && tr.URL != orig {
				t.aliases[tr.URL] = orig
			}
		}
	}
	t.aliases[alias] = canonical
	if parent != "" {
		t.redirectParent[alias] = parent
	} else {
		delete(t.redirectParent, alias)
	}
}

func (t *directTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet || req.Body != nil || req.Header.Get("Range") == "" || req.URL.Scheme != "https" || req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
		return t.base.RoundTrip(req)
	}
	reqURL := req.URL.String()
	t.mu.Lock()
	key := reqURL
	if canonical, aliased := t.aliases[reqURL]; aliased {
		key = canonical
	}
	track, ok := t.tracks[key]
	parent := t.redirectParent[reqURL]
	t.mu.Unlock()
	if !ok {
		return t.base.RoundTrip(req)
	}
	get := func(f directTrack, allowRedirectURL bool) (*http.Response, error) {
		targetURL := f.URL
		if allowRedirectURL && parent != "" && parent == f.URL {
			targetURL = reqURL
		}
		var (
			res *http.Response
			err error
		)
		if targetURL == reqURL && f.userAgent == "" {
			res, err = t.base.RoundTrip(req)
		} else {
			clone := req.Clone(req.Context())
			clone.URL, _ = url.Parse(targetURL) // validated before publishing
			clone.Host = ""
			if f.userAgent != "" {
				clone.Header.Set("User-Agent", f.userAgent)
			}
			res, err = t.base.RoundTrip(clone)
		}
		if err == nil && res != nil {
			if res.StatusCode >= 300 && res.StatusCode < 400 {
				if loc := res.Header.Get("Location"); loc != "" {
					if baseU, berr := url.Parse(targetURL); berr == nil {
						if targetU, terr := baseU.Parse(loc); terr == nil {
							t.mu.Lock()
							t.recordAliasLocked(targetU.String(), key, f.URL)
							t.mu.Unlock()
						}
					}
				}
			} else if res.StatusCode >= 200 && res.StatusCode < 300 {
				t.mu.Lock()
				t.hadSuccessSinceRefresh = true
				t.mu.Unlock()
			}
		}
		return res, err
	}
	res, err := get(track, true)
	if err != nil || res.StatusCode != http.StatusForbidden {
		return res, err
	}
	fresh := t.renew(req.Context(), key, track.URL)
	if fresh == "" || fresh == track.URL {
		return res, nil
	}
	res.Body.Close()
	t.mu.Lock()
	current := t.tracks[key]
	t.mu.Unlock()
	return get(current, false)
}

// Keep a working track on its current URL when only its counterpart failed.
// Caller holds mu.
func (t *directTransport) replacement(key string) string {
	if next, ok := t.candidates[key]; ok {
		t.tracks[key] = next
		t.recordAliasLocked(next.URL, key, "")
		delete(t.candidates, key)
	}
	return t.tracks[key].URL
}

func directFormatMatches(f, old Format) bool {
	return f.Itag == old.Itag &&
		f.LastModified == old.LastModified &&
		f.Xtags == old.Xtags &&
		f.AudioTrackID == old.AudioTrackID &&
		f.IndexRange == old.IndexRange &&
		f.InitRange == old.InitRange &&
		strings.EqualFold(strings.TrimSpace(f.Codecs), strings.TrimSpace(old.Codecs))
}

func (t *directTransport) matchCandidatesLocked(session *WatchSession, headers map[string]string) map[string]directTrack {
	matched := make(map[string]directTrack)
	if session == nil || session.VideoID != t.id || session.PlayabilityErr != "" || session.IsLive {
		return matched
	}
	for original, old := range t.tracks {
		for _, f := range session.Formats {
			if !directFormatMatches(f, old.Format) {
				continue
			}
			if isTrustedGoogleVideoURL(f.URL) {
				matched[original] = directTrack{Format: f, userAgent: headers["User-Agent"]}
				break
			}
		}
	}
	return matched
}

func (t *directTransport) renew(ctx context.Context, key, failed string) string {
	t.mu.Lock()
	if current := t.replacement(key); current != failed {
		t.mu.Unlock()
		return current
	}
	if pending := t.pending; pending != nil {
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			return ""
		case <-pending:
		}
		t.mu.Lock()
		defer t.mu.Unlock()
		return t.replacement(key)
	}
	if time.Now().Before(t.nextRefresh) || ctx.Err() != nil {
		t.mu.Unlock()
		return ""
	}
	t.pending = make(chan struct{})
	oldTrack := t.tracks[key]
	t.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var (
		session *WatchSession
		headers map[string]string
		err     error
	)
	if c, ok := t.watcher.(*Client); ok {
		u, _ := url.Parse(failed)
		avoidClient := ""
		if u != nil {
			avoidClient = u.Query().Get("c")
		}
		session, headers, err = c.watchDirect(ctx, t.id, avoidClient)
		// If alternate clients returned formats that do not include the exact
		// playing representation, retry with default priority (including same client).
		hasTarget := false
		if err == nil && session != nil && session.VideoID == t.id && session.PlayabilityErr == "" && !session.IsLive {
			for _, f := range session.Formats {
				if directFormatMatches(f, oldTrack.Format) && isTrustedGoogleVideoURL(f.URL) {
					hasTarget = true
					break
				}
			}
		}
		if !hasTarget && avoidClient != "" && ctx.Err() == nil {
			if s2, h2, e2 := c.watchDirect(ctx, t.id, ""); e2 == nil && s2 != nil {
				session, headers, err = s2, h2, nil
			}
		}
	} else {
		session, headers, err = t.watcher.WatchDirect(ctx, t.id)
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	close(t.pending)
	t.pending = nil
	if ctx.Err() == context.Canceled {
		return ""
	}
	now := time.Now()
	hadSuccess := t.hadSuccessSinceRefresh
	t.hadSuccessSinceRefresh = false
	// Coalesce burst retries after a working renewal, and back off for a minute
	// only when consecutive denials happen without any intervening 2xx success.
	if hadSuccess {
		t.nextRefresh = now.Add(3 * time.Second)
	} else if !t.lastRefresh.IsZero() && now.Sub(t.lastRefresh) < time.Minute {
		t.nextRefresh = now.Add(time.Minute)
	} else {
		t.nextRefresh = now.Add(8 * time.Second)
	}
	t.lastRefresh = now
	if err != nil {
		t.nextRefresh = now.Add(time.Minute)
		return ""
	}
	matched := t.matchCandidatesLocked(session, headers)
	if len(matched) == 0 {
		t.nextRefresh = now.Add(time.Minute)
		return ""
	}
	t.candidates = matched
	return t.replacement(key)
}
