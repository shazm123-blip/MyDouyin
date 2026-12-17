package yt

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DirectMediaClient scopes signed URL renewal to one VOD. Only the selected
// tracks can be renewed: manifests, redirects and other requests pass through.
func DirectMediaClient(base *http.Client, watcher DirectWatcher, id string, video, audio *Format) *http.Client {
	if base == nil || watcher == nil {
		return base
	}
	client := *base
	t := &directTransport{base: base.Transport, watcher: watcher, id: id, tracks: make(map[string]directTrack)}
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
	base        http.RoundTripper
	watcher     DirectWatcher
	id          string
	mu          sync.Mutex
	tracks      map[string]directTrack // original URL -> current version of the same representation
	candidates  map[string]directTrack // other track from the same renewal, used only if it also fails
	pending     chan struct{}
	nextRefresh time.Time
	lastRefresh time.Time
}

func (t *directTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet || req.Body != nil || req.Header.Get("Range") == "" || req.URL.Scheme != "https" || req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
		return t.base.RoundTrip(req)
	}
	key := req.URL.String()
	t.mu.Lock()
	track, ok := t.tracks[key]
	t.mu.Unlock()
	if !ok {
		return t.base.RoundTrip(req)
	}
	get := func(f directTrack) (*http.Response, error) {
		if f.URL == key && f.userAgent == "" {
			return t.base.RoundTrip(req)
		}
		clone := req.Clone(req.Context())
		clone.URL, _ = url.Parse(f.URL) // validated before publishing
		clone.Host = ""
		if f.userAgent != "" {
			clone.Header.Set("User-Agent", f.userAgent)
		}
		return t.base.RoundTrip(clone)
	}
	res, err := get(track)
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
	return get(current)
}

// Keep a working track on its current URL when only its counterpart failed.
// Caller holds mu.
func (t *directTransport) replacement(key string) string {
	if next, ok := t.candidates[key]; ok {
		t.tracks[key] = next
		delete(t.candidates, key)
	}
	return t.tracks[key].URL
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
	t.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	watch := t.watcher.WatchDirect
	if c, ok := t.watcher.(*Client); ok {
		u, _ := url.Parse(failed)
		if u != nil && u.Query().Get("c") == "IOS" {
			watch = func(ctx context.Context, id string) (*WatchSession, map[string]string, error) {
				return c.watchDirect(ctx, id, true)
			}
		}
	}
	session, headers, err := watch(ctx, t.id)
	t.mu.Lock()
	defer t.mu.Unlock()
	close(t.pending)
	t.pending = nil
	if ctx.Err() == context.Canceled {
		return ""
	}
	// A second independently requested range may need another address.
	// Coalesce the burst, then back off for a minute on repeated denials.
	now := time.Now()
	t.nextRefresh = now.Add(8 * time.Second)
	if now.Sub(t.lastRefresh) < time.Minute {
		t.nextRefresh = now.Add(time.Minute)
	}
	t.lastRefresh = now
	if err != nil || session == nil || session.VideoID != t.id || session.PlayabilityErr != "" || session.IsLive {
		t.nextRefresh = now.Add(time.Minute)
		return ""
	}
	t.candidates = make(map[string]directTrack)
	// Cached sidx offsets are only valid for the same file revision and audio track.
	for original, old := range t.tracks {
		for _, f := range session.Formats {
			if f.Itag != old.Itag || f.LastModified != old.LastModified || f.Xtags != old.Xtags ||
				f.AudioTrackID != old.AudioTrackID || f.IndexRange != old.IndexRange || f.InitRange != old.InitRange || f.Codecs != old.Codecs {
				continue
			}
			u, e := url.Parse(f.URL)
			if e == nil && u.Scheme == "https" && u.User == nil && u.Hostname() != "" && strings.HasSuffix(strings.ToLower(u.Hostname()), ".googlevideo.com") && (u.Port() == "" || u.Port() == "443") {
				t.candidates[original] = directTrack{Format: f, userAgent: headers["User-Agent"]}
				break
			}
		}
	}
	return t.replacement(key)
}
