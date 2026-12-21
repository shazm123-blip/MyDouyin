package dongpian

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"douyin/internal/atomicfile"
)

const sessionCookieName = "ai_movie_session"

var ignoredCookieAttrs = map[string]bool{
	"path":     true,
	"domain":   true,
	"expires":  true,
	"max-age":  true,
	"samesite": true,
	"httponly": true,
	"secure":   true,
	"priority": true,
}

type persistedCookie struct {
	Name       string    `json:"name"`
	Value      string    `json:"value"`
	Domain     string    `json:"domain,omitempty"`
	HostOnly   bool      `json:"host_only,omitempty"`
	Path       string    `json:"path,omitempty"`
	Expires    time.Time `json:"expires,omitempty"`
	HttpOnly   bool      `json:"http_only,omitempty"`
	Secure     bool      `json:"secure,omitempty"`
	FromImport bool      `json:"from_import,omitempty"`
}

// persistedSessionFile matches internal/plugin's dongpian-session.json schema
// 1-for-1 so saved sessions migrate and sync cleanly with desktop companions.
type persistedSessionFile struct {
	Cookie          string            `json:"cookie,omitempty"`
	AnonymousID     string            `json:"anonymous_id,omitempty"`
	IsAuthenticated bool              `json:"is_authenticated,omitempty"`
	UserID          string            `json:"user_id,omitempty"`
	Nickname        string            `json:"nickname,omitempty"`
	Cookies         []persistedCookie `json:"cookies,omitempty"`
}

type sessionStore struct {
	mu          sync.Mutex
	profileDir  string
	loaded      bool
	data        persistedSessionFile
	onAuthState func(isAuth bool)
}

func newSessionStore(profileDir string, onAuthState func(bool)) *sessionStore {
	return &sessionStore{
		profileDir:  strings.TrimSpace(profileDir),
		onAuthState: onAuthState,
	}
}

func (s *sessionStore) reconfigure(profileDir string) {
	newDir := strings.TrimSpace(profileDir)
	s.mu.Lock()
	if newDir != s.profileDir {
		s.profileDir = newDir
		s.loaded = false
		s.data = persistedSessionFile{}
	}
	s.mu.Unlock()
}

func (s *sessionStore) ensureLoadedLocked(defaultHost string) {
	if s.loaded {
		return
	}
	s.loaded = true
	if s.profileDir == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(s.profileDir, SessionFileName))
	if err != nil {
		return
	}
	var disk persistedSessionFile
	if json.Unmarshal(raw, &disk) != nil {
		return
	}
	disk.Cookie = strings.TrimSpace(disk.Cookie)
	if len(disk.Cookies) == 0 && disk.Cookie != "" {
		if strings.Contains(disk.Cookie, "=") {
			disk.Cookies = append(disk.Cookies, parseRawCookiePairs(disk.Cookie, defaultHost, disk.IsAuthenticated)...)
		} else {
			disk.Cookies = append(disk.Cookies, persistedCookie{
				Name:       sessionCookieName,
				Value:      disk.Cookie,
				Domain:     defaultHost,
				Path:       "/",
				FromImport: disk.IsAuthenticated,
			})
		}
	}
	s.data = disk
	if s.onAuthState != nil {
		s.onAuthState(s.data.IsAuthenticated)
	}
}

func (s *sessionStore) saveLocked() error {
	if s.profileDir == "" {
		return nil
	}
	path := filepath.Join(s.profileDir, SessionFileName)
	if len(s.data.Cookies) == 0 && s.data.Cookie == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	s.data.Cookie = ""
	for _, ck := range s.data.Cookies {
		if ck.Name == sessionCookieName {
			s.data.Cookie = ck.Value
			break
		}
	}
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(path, raw, 0o600)
}

func (s *sessionStore) cookieHeader(u *url.URL, defaultHost string) string {
	if u == nil {
		return ""
	}
	now := time.Now()
	s.mu.Lock()
	s.ensureLoadedLocked(defaultHost)
	var parts []string
	for _, ck := range s.data.Cookies {
		if !ck.Expires.IsZero() && !now.Before(ck.Expires) {
			continue
		}
		if ck.Secure && !strings.EqualFold(u.Scheme, "https") && !isLoopbackHost(u.Hostname()) {
			continue
		}
		if !cookieDomainMatches(ck, u.Hostname(), defaultHost) {
			continue
		}
		if !cookiePathMatches(ck.Path, u.Path) {
			continue
		}
		parts = append(parts, ck.Name+"="+ck.Value)
	}
	s.mu.Unlock()
	return strings.Join(parts, "; ")
}

func (s *sessionStore) captureResponse(resp *http.Response, defaultHost string) {
	if resp == nil {
		return
	}
	setCookies := resp.Cookies()
	if len(setCookies) == 0 {
		return
	}
	reqHost := defaultHost
	reqPath := "/"
	if resp.Request != nil && resp.Request.URL != nil {
		if h := strings.ToLower(resp.Request.URL.Hostname()); h != "" {
			reqHost = h
		}
		if p := resp.Request.URL.Path; p != "" {
			reqPath = p
		}
	}
	now := time.Now()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked(defaultHost)
	changed := false

	for _, sc := range setCookies {
		name := strings.TrimSpace(sc.Name)
		if name == "" {
			continue
		}
		domain := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(sc.Domain), "."))
		hostOnly := domain == ""
		if domain == "" {
			domain = reqHost
		}
		cpath := strings.TrimSpace(sc.Path)
		if cpath == "" {
			cpath = defaultCookiePath(reqPath)
		}
		val := strings.TrimSpace(sc.Value)
		expired := sc.MaxAge < 0 || (!sc.Expires.IsZero() && !now.Before(sc.Expires)) || val == ""
		var exp time.Time
		if sc.MaxAge > 0 {
			exp = now.Add(time.Duration(sc.MaxAge) * time.Second)
		} else if !sc.Expires.IsZero() {
			exp = sc.Expires
		}

		idx := slices.IndexFunc(s.data.Cookies, func(c persistedCookie) bool {
			return c.Name == name && c.Domain == domain && c.Path == cpath
		})
		if expired {
			if idx >= 0 {
				s.data.Cookies = slices.Delete(s.data.Cookies, idx, idx+1)
				changed = true
			}
			continue
		}
		next := persistedCookie{
			Name:     name,
			Value:    val,
			Domain:   domain,
			HostOnly: hostOnly,
			Path:     cpath,
			Expires:  exp,
			HttpOnly: sc.HttpOnly,
			Secure:   sc.Secure,
		}
		if idx >= 0 {
			if s.data.Cookies[idx].Value != next.Value || !s.data.Cookies[idx].Expires.Equal(next.Expires) {
				next.FromImport = s.data.Cookies[idx].FromImport
				s.data.Cookies[idx] = next
				changed = true
			}
		} else {
			s.data.Cookies = append(s.data.Cookies, next)
			changed = true
		}
	}
	if changed {
		_ = s.saveLocked()
	}
}

func parseSessionCookieToken(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if len(s) >= len("cookie:") && strings.EqualFold(s[:len("cookie:")], "cookie:") {
		s = strings.TrimSpace(s[len("cookie:"):])
	}
	if s == "" || strings.ContainsAny(s, "\r\n") {
		return "", errors.New("dongpian: invalid cookie value")
	}
	if !strings.Contains(s, "=") {
		tok := strings.Trim(s, "\"' \t")
		if tok == "" || strings.Contains(tok, ";") {
			return "", errors.New("dongpian: invalid session token")
		}
		return tok, nil
	}
	for _, part := range strings.Split(s, ";") {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"`)
		if ignoredCookieAttrs[strings.ToLower(k)] {
			continue
		}
		if k == sessionCookieName && v != "" {
			return v, nil
		}
	}
	return "", errors.New("dongpian: cookie missing ai_movie_session")
}

func (s *sessionStore) importCookie(rawCookie, targetHost, defaultHost string) error {
	tok, err := parseSessionCookieToken(rawCookie)
	if err != nil {
		return err
	}
	host := strings.ToLower(strings.TrimSpace(targetHost))
	if host == "" {
		host = defaultHost
	}
	ck := persistedCookie{
		Name:       sessionCookieName,
		Value:      tok,
		Domain:     host,
		Path:       "/",
		FromImport: true,
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked(defaultHost)
	s.data.Cookies = slices.DeleteFunc(s.data.Cookies, func(existing persistedCookie) bool {
		return existing.Name == ck.Name && (existing.Domain == "" || existing.Domain == host || existing.Domain == defaultHost)
	})
	s.data.Cookies = append(s.data.Cookies, ck)
	s.data.IsAuthenticated = true
	s.data.UserID = ""
	s.data.Nickname = ""
	if s.onAuthState != nil {
		s.onAuthState(true)
	}
	return s.saveLocked()
}

func (s *sessionStore) clear() error {
	s.mu.Lock()
	dir := s.profileDir
	s.data = persistedSessionFile{}
	s.loaded = true
	onAuth := s.onAuthState
	s.mu.Unlock()

	if onAuth != nil {
		onAuth(false)
	}
	if dir != "" {
		if err := os.Remove(filepath.Join(dir, SessionFileName)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func parseRawCookiePairs(raw, domain string, fromImport bool) []persistedCookie {
	var out []persistedCookie
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"`)
		if k == "" || v == "" || ignoredCookieAttrs[strings.ToLower(k)] {
			continue
		}
		out = append(out, persistedCookie{
			Name:       k,
			Value:      v,
			Domain:     domain,
			Path:       "/",
			FromImport: fromImport,
		})
	}
	return out
}

func cookieDomainMatches(ck persistedCookie, reqHost, defaultHost string) bool {
	reqHost = strings.ToLower(strings.TrimSpace(reqHost))
	dom := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ck.Domain), "."))
	if dom == "" {
		return defaultHost == "" || reqHost == defaultHost
	}
	if reqHost == dom {
		return true
	}
	if !ck.HostOnly && strings.HasSuffix(reqHost, "."+dom) {
		return true
	}
	if ck.FromImport && reqHost == defaultHost {
		return true
	}
	return false
}

func cookiePathMatches(cookiePath, reqPath string) bool {
	if cookiePath == "" || cookiePath == "/" {
		return true
	}
	if reqPath == "" {
		reqPath = "/"
	}
	if reqPath == cookiePath {
		return true
	}
	if strings.HasPrefix(reqPath, cookiePath) {
		if strings.HasSuffix(cookiePath, "/") || reqPath[len(cookiePath)] == '/' {
			return true
		}
	}
	return false
}

func defaultCookiePath(reqPath string) string {
	if reqPath == "" || reqPath[0] != '/' {
		return "/"
	}
	idx := strings.LastIndexByte(reqPath, '/')
	if idx <= 0 {
		return "/"
	}
	return reqPath[:idx]
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		return ip.Unmap().IsLoopback()
	}
	return false
}

func isPrivateOrLocalIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

func isPrivateOrLocalHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return true
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(h)
	if err != nil {
		return false
	}
	return isPrivateOrLocalIP(ip)
}
