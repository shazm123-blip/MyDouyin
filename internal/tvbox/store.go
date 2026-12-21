package tvbox

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	stateFile     = "tvbox-state.json"
	historyFile   = "tvbox-history.json"
	favoritesFile = "tvbox-favorites.json"
	maxHistory    = 200
)

// historySaveDelay is the debounce window for coalescing TVBox history saves.
var historySaveDelay = 1500 * time.Millisecond

// Store persists TVBox subscriptions, watch history, and favorites in
// ProfileDir. With an empty dir it keeps everything in memory only.
type Store struct {
	dir       string
	baseDir   string
	mu        sync.RWMutex
	state     State
	history   []HistoryEntry
	favorites []FavoriteEntry

	saveMu         sync.Mutex
	stateDirty     bool
	favoritesDirty bool

	historyWriteMu sync.Mutex
	historyTimer   *time.Timer
	historyGen     uint64
	historyDirty   bool
}

// NewStore loads any existing files from profileDir; missing or corrupt files
// start empty.
func NewStore(profileDir string) *Store {
	s := &Store{dir: profileDir}
	if profileDir != "" {
		s.baseDir = existingAncestorDir(profileDir)
		readJSON(filepath.Join(profileDir, stateFile), &s.state)
		readJSON(filepath.Join(profileDir, historyFile), &s.history)
		readJSON(filepath.Join(profileDir, favoritesFile), &s.favorites)
	}
	return s
}

func existingAncestorDir(dir string) string {
	for cur := filepath.Clean(dir); cur != ""; {
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return ""
}

func (s *Store) LoadState() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneState(s.state)
}

func (s *Store) SaveState(st State) error {
	s.mu.Lock()
	s.state = cloneState(st)
	s.stateDirty = true
	s.mu.Unlock()
	return s.writeState()
}

// SelectSite changes only the active site of the subscription we loaded.
// A concurrent switch to another subscription supersedes this response.
func (s *Store) SelectSite(subID, depot, key string) error {
	s.mu.Lock()
	if s.state.ActiveSubID != subID || s.state.ActiveDepotURL != depot {
		s.mu.Unlock()
		return nil
	}
	s.state.ActiveSiteKey = key
	s.stateDirty = true
	s.mu.Unlock()
	return s.writeState()
}

// AddSubscription adds rawURL (or renames/refreshes it when already present)
// and makes it active when nothing is active yet. Existing UserAgent is kept
// when updating an existing subscription by URL.
func (s *Store) AddSubscription(name, rawURL string) (Subscription, State, error) {
	return s.addSubscription(name, rawURL, "", false)
}

// AddSubscriptionWithUA adds rawURL with an optional custom User-Agent (or
// updates the existing subscription's name and User-Agent when rawURL is
// already present).
func (s *Store) AddSubscriptionWithUA(name, rawURL, userAgent string) (Subscription, State, error) {
	return s.addSubscription(name, rawURL, userAgent, true)
}

func (s *Store) addSubscription(name, rawURL, userAgent string, setUA bool) (Subscription, State, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return Subscription{}, s.LoadState(), ErrEmptySubscription
	}
	name = strings.TrimSpace(name)
	userAgent = strings.TrimSpace(userAgent)
	now := time.Now()
	s.mu.Lock()
	var sub Subscription
	found := false
	for i := range s.state.Subscriptions {
		if s.state.Subscriptions[i].URL == rawURL {
			if name != "" {
				s.state.Subscriptions[i].Name = name
			}
			if setUA {
				s.state.Subscriptions[i].UserAgent = userAgent
			}
			s.state.Subscriptions[i].UpdatedAt = now
			sub, found = s.state.Subscriptions[i], true
			break
		}
	}
	if !found {
		sub = Subscription{
			ID:        newID(),
			Name:      cmp.Or(strings.TrimSpace(name), subscriptionName(rawURL)),
			URL:       rawURL,
			UserAgent: userAgent,
			AddedAt:   now,
		}
		s.state.Subscriptions = append(s.state.Subscriptions, sub)
	}
	if s.state.ActiveSubID == "" {
		s.state.ActiveSubID = sub.ID
	}
	s.stateDirty = true
	st := cloneState(s.state)
	s.mu.Unlock()
	return sub, st, s.writeState()
}

// SetSubscriptionUserAgent updates (or clears when empty) the custom User-Agent
// stored on subscription id.
func (s *Store) SetSubscriptionUserAgent(id, userAgent string) (Subscription, State, error) {
	userAgent = strings.TrimSpace(userAgent)
	now := time.Now()
	s.mu.Lock()
	for i := range s.state.Subscriptions {
		if s.state.Subscriptions[i].ID == id {
			s.state.Subscriptions[i].UserAgent = userAgent
			s.state.Subscriptions[i].UpdatedAt = now
			sub := s.state.Subscriptions[i]
			s.stateDirty = true
			st := cloneState(s.state)
			s.mu.Unlock()
			return sub, st, s.writeState()
		}
	}
	st := cloneState(s.state)
	s.mu.Unlock()
	return Subscription{}, st, ErrEmptySubscription
}

// RemoveSubscription deletes id; removing the active one activates the first
// remaining subscription and clears depot/site selection.
func (s *Store) RemoveSubscription(id string) (State, error) {
	s.mu.Lock()
	subs := s.state.Subscriptions[:0:0]
	for _, sub := range s.state.Subscriptions {
		if sub.ID != id {
			subs = append(subs, sub)
		}
	}
	s.state.Subscriptions = subs
	if s.state.ActiveSubID == id {
		s.state.ActiveSubID, s.state.ActiveDepotURL, s.state.ActiveSiteKey = "", "", ""
		if len(subs) > 0 {
			s.state.ActiveSubID = subs[0].ID
		}
	}
	s.stateDirty = true
	st := cloneState(s.state)
	s.mu.Unlock()
	return st, s.writeState()
}

// AddLibrary saves lib with a normalized BaseURL and RootPath: it replaces the
// library with the same ID, or appends a new one with a fresh ID.
func (s *Store) AddLibrary(lib RemoteLibrary) (RemoteLibrary, State, error) {
	base, err := normalizeBaseURL(lib.BaseURL)
	if err != nil {
		return lib, s.LoadState(), err
	}
	lib.BaseURL = base
	if lib.Kind != RemoteWebDAV {
		lib.Kind = RemoteOpenList
	}
	lib.Name = cmp.Or(strings.TrimSpace(lib.Name), subscriptionName(base))
	lib.Username, lib.Token = strings.TrimSpace(lib.Username), strings.TrimSpace(lib.Token)
	lib.RootPath = cleanRemotePath(lib.RootPath)
	s.mu.Lock()
	for i, l := range s.state.Libraries {
		if lib.ID != "" && l.ID == lib.ID {
			lib.AddedAt = l.AddedAt
			s.state.Libraries[i] = lib
			s.stateDirty = true
			st := cloneState(s.state)
			s.mu.Unlock()
			return lib, st, s.writeState()
		}
	}
	if lib.ID == "" {
		lib.ID = newID()
	}
	if lib.AddedAt.IsZero() {
		lib.AddedAt = time.Now()
	}
	s.state.Libraries = append(s.state.Libraries, lib)
	s.stateDirty = true
	st := cloneState(s.state)
	s.mu.Unlock()
	return lib, st, s.writeState()
}

func (s *Store) RemoveLibrary(id string) (State, error) {
	s.mu.Lock()
	libs := s.state.Libraries[:0:0]
	for _, l := range s.state.Libraries {
		if l.ID != id {
			libs = append(libs, l)
		}
	}
	s.state.Libraries = libs
	s.stateDirty = true
	st := cloneState(s.state)
	s.mu.Unlock()
	return st, s.writeState()
}

// MergeLibraries is the library list a device keeps when a sync brings over
// synced, another device's list: synced's libraries in order, then those only
// local has. A local library matches a synced one by ID or by address; the
// synced copy wins but keeps the local ID, which this device's history and
// play IDs name. A sync never removes a library: one deleted on the other
// device stays here until it is deleted here too.
func MergeLibraries(local, synced []RemoteLibrary) []RemoteLibrary {
	out := slices.Clone(synced)
	for _, l := range local {
		i := slices.IndexFunc(out, func(s RemoteLibrary) bool {
			return l.ID != "" && s.ID == l.ID || libraryAddress(s) == libraryAddress(l)
		})
		if i < 0 {
			out = append(out, l)
		} else if l.ID != "" {
			out[i].ID = l.ID
		}
	}
	return out
}

// libraryAddress names the folder and account a library opens.
func libraryAddress(l RemoteLibrary) string {
	kind := l.Kind
	if kind != RemoteWebDAV {
		kind = RemoteOpenList
	}
	base, err := normalizeBaseURL(l.BaseURL)
	if err != nil {
		base = strings.TrimSpace(l.BaseURL)
	}
	return string(kind) + "\n" + base + "\n" + strings.TrimSpace(l.Username) + "\n" + cleanRemotePath(l.RootPath)
}

// SetTMDBKey stores a TMDB v3 API key or v4 read access token (empty clears it).
func (s *Store) SetTMDBKey(key string) (State, error) {
	s.mu.Lock()
	s.state.TMDBKey = strings.TrimSpace(key)
	s.stateDirty = true
	st := cloneState(s.state)
	s.mu.Unlock()
	return st, s.writeState()
}

func (s *Store) SetDanmakuSource(raw string) (State, error) {
	source := strings.TrimSpace(raw)
	if source != "" && !ValidDanmakuSource(source) {
		return State{}, errors.New("弹幕源地址无效")
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	next := cloneState(s.state)
	next.DanmakuSource = source
	s.mu.Unlock()
	if err := s.write(stateFile, next); err != nil {
		return State{}, err
	}
	s.mu.Lock()
	s.state.DanmakuSource = source
	s.stateDirty = false
	st := cloneState(s.state)
	s.mu.Unlock()
	return st, nil
}

// SetPanCookie persists (or deletes when empty) a unified netdisk cookie so
// switching between T3 subscriptions automatically syncs the user's login.
func (s *Store) SetPanCookie(provider, cookie string) (State, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	cookie = strings.TrimSpace(cookie)
	if provider == "" {
		return s.LoadState(), nil
	}
	s.mu.Lock()
	if cookie == "" {
		delete(s.state.PanCookies, provider)
	} else {
		if s.state.PanCookies == nil {
			s.state.PanCookies = map[string]string{}
		}
		s.state.PanCookies[provider] = cookie
	}
	s.stateDirty = true
	st := cloneState(s.state)
	s.mu.Unlock()
	return st, s.writeState()
}

// SetFilterAds stores whether VOD HLS ad segments are filtered.
func (s *Store) SetFilterAds(on bool) (State, error) {
	s.mu.Lock()
	s.state.FilterAds = &on
	s.stateDirty = true
	st := cloneState(s.state)
	s.mu.Unlock()
	return st, s.writeState()
}

// SetCompanionConfig persists the optional custom engine directory, Java
// executable path, and external companion HTTP URL.
func (s *Store) SetCompanionConfig(engineDir, javaPath, externalURL string) (State, error) {
	s.mu.Lock()
	s.state.CompanionDir = strings.TrimSpace(engineDir)
	s.state.CompanionJavaPath = strings.TrimSpace(javaPath)
	s.state.CompanionURL = strings.TrimSpace(externalURL)
	s.stateDirty = true
	st := cloneState(s.state)
	s.mu.Unlock()
	return st, s.writeState()
}

const maxSearchHistory = 30

// AddSearchHistory moves query to the front of State.SearchHistory (max 30).
func (s *Store) AddSearchHistory(query string) (State, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return s.LoadState(), nil
	}
	s.mu.Lock()
	out := make([]string, 0, len(s.state.SearchHistory)+1)
	out = append(out, q)
	for _, old := range s.state.SearchHistory {
		if !strings.EqualFold(old, q) && len(out) < maxSearchHistory {
			out = append(out, old)
		}
	}
	s.state.SearchHistory = out
	s.stateDirty = true
	st := cloneState(s.state)
	s.mu.Unlock()
	return st, s.writeState()
}

// RemoveSearchHistory deletes query from State.SearchHistory.
func (s *Store) RemoveSearchHistory(query string) (State, error) {
	s.mu.Lock()
	out := s.state.SearchHistory[:0:0]
	for _, old := range s.state.SearchHistory {
		if !strings.EqualFold(old, query) {
			out = append(out, old)
		}
	}
	s.state.SearchHistory = out
	s.stateDirty = true
	st := cloneState(s.state)
	s.mu.Unlock()
	return st, s.writeState()
}

// ClearSearchHistory removes all saved search history entries.
func (s *Store) ClearSearchHistory() (State, error) {
	s.mu.Lock()
	s.state.SearchHistory = nil
	s.stateDirty = true
	st := cloneState(s.state)
	s.mu.Unlock()
	return st, s.writeState()
}

// GetSkipRule returns the saved intro/outro skip rule for (siteKey, vodID).
func (s *Store) GetSkipRule(siteKey, vodID string) SkipRule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.state.SkipRules == nil {
		return SkipRule{}
	}
	return s.state.SkipRules[skipRuleKey(siteKey, vodID)]
}

// SetSkipRule saves (or deletes when both fields are <= 0) a skip rule.
func (s *Store) SetSkipRule(siteKey, vodID string, rule SkipRule) (State, error) {
	if rule.IntroSec < 0 {
		rule.IntroSec = 0
	}
	if rule.OutroSec < 0 {
		rule.OutroSec = 0
	}
	s.mu.Lock()
	key := skipRuleKey(siteKey, vodID)
	if rule.IntroSec == 0 && rule.OutroSec == 0 {
		delete(s.state.SkipRules, key)
	} else {
		if s.state.SkipRules == nil {
			s.state.SkipRules = map[string]SkipRule{}
		}
		s.state.SkipRules[key] = rule
	}
	s.stateDirty = true
	st := cloneState(s.state)
	s.mu.Unlock()
	return st, s.writeState()
}

func skipRuleKey(siteKey, vodID string) string { return siteKey + ":" + vodID }

// History returns watch history, newest first.
func (s *Store) History() []HistoryEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]HistoryEntry(nil), s.history...)
}

// SaveHistory moves the entry for (SiteKey, VodID) to the front, keeping 200.
// The checkpoint is available immediately. Flush waits for disk persistence.
func (s *Store) SaveHistory(e HistoryEntry) error {
	if e.UpdatedAt.IsZero() {
		e.UpdatedAt = time.Now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.history, func(h HistoryEntry) bool {
		return h.SiteKey == e.SiteKey && h.VodID == e.VodID
	})
	if i < 0 {
		if len(s.history) < maxHistory {
			s.history = append(s.history, HistoryEntry{})
		}
		i = min(len(s.history), maxHistory) - 1
	}
	copy(s.history[1:i+1], s.history[:i])
	s.history[0] = e
	if len(s.history) > maxHistory {
		s.history = slices.Delete(s.history, maxHistory, len(s.history))
	}
	if s.dir != "" {
		s.historyDirty = true
		if s.historyTimer == nil {
			s.historyGen++
			gen := s.historyGen
			s.historyTimer = time.AfterFunc(historySaveDelay, func() { _ = s.writeHistory(gen) })
		}
	}
	return nil
}

func (s *Store) RemoveHistory(siteKey, vodID string) error {
	s.mu.Lock()
	s.history = slices.DeleteFunc(s.history, func(h HistoryEntry) bool {
		return h.SiteKey == siteKey && h.VodID == vodID
	})
	s.historyDirty = true
	s.mu.Unlock()
	return s.writeHistory(0)
}

func (s *Store) ClearHistory() error {
	s.mu.Lock()
	s.history = []HistoryEntry{}
	s.historyDirty = true
	s.mu.Unlock()
	return s.writeHistory(0)
}

func (s *Store) writeHistory(timerGen uint64) error {
	if s.dir == "" {
		return nil
	}
	s.historyWriteMu.Lock()
	defer s.historyWriteMu.Unlock()
	s.mu.Lock()
	if timerGen != 0 && (s.historyTimer == nil || s.historyGen != timerGen) || !s.historyDirty {
		s.mu.Unlock()
		return nil
	}
	if s.historyTimer != nil {
		s.historyTimer.Stop()
		s.historyTimer = nil
	}
	s.historyGen++
	history := slices.Clone(s.history)
	s.historyDirty = false
	baseDir := s.baseDir
	s.mu.Unlock()
	if timerGen != 0 && baseDir != "" {
		if _, err := os.Stat(baseDir); errors.Is(err, os.ErrNotExist) {
			return nil
		}
	}
	if err := s.write(historyFile, history); err != nil {
		s.mu.Lock()
		s.historyDirty = true
		s.mu.Unlock()
		return err
	}
	return nil
}

func (s *Store) LookupHistory(siteKey, vodID string) (HistoryEntry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	key := itemKey(siteKey, vodID)
	for _, h := range s.history {
		if itemKey(h.SiteKey, h.VodID) == key {
			return h, true
		}
	}
	return HistoryEntry{}, false
}

// Favorites returns favorites, newest first.
func (s *Store) Favorites() []FavoriteEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]FavoriteEntry(nil), s.favorites...)
}

// ToggleFavorite removes e when present, otherwise adds it to the front. It
// reports whether e is a favorite afterwards.
func (s *Store) ToggleFavorite(e FavoriteEntry) (bool, error) {
	s.mu.Lock()
	key := itemKey(e.SiteKey, e.VodID)
	out := s.favorites[:0:0]
	removed := false
	for _, f := range s.favorites {
		if itemKey(f.SiteKey, f.VodID) == key {
			removed = true
			continue
		}
		out = append(out, f)
	}
	if !removed {
		if e.AddedAt.IsZero() {
			e.AddedAt = time.Now()
		}
		out = append([]FavoriteEntry{e}, out...)
	}
	s.favorites = out
	s.favoritesDirty = true
	s.mu.Unlock()
	return !removed, s.writeFavorites()
}

func (s *Store) IsFavorite(siteKey, vodID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	key := itemKey(siteKey, vodID)
	for _, f := range s.favorites {
		if itemKey(f.SiteKey, f.VodID) == key {
			return true
		}
	}
	return false
}

func (s *Store) writeState() error {
	if s.dir == "" {
		return nil
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	if !s.stateDirty {
		s.mu.Unlock()
		return nil
	}
	snap := cloneState(s.state)
	s.stateDirty = false
	s.mu.Unlock()
	if err := s.write(stateFile, snap); err != nil {
		s.mu.Lock()
		s.stateDirty = true
		s.mu.Unlock()
		return err
	}
	return nil
}

func (s *Store) writeFavorites() error {
	if s.dir == "" {
		return nil
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	if !s.favoritesDirty {
		s.mu.Unlock()
		return nil
	}
	snap := slices.Clone(s.favorites)
	s.favoritesDirty = false
	s.mu.Unlock()
	if err := s.write(favoritesFile, snap); err != nil {
		s.mu.Lock()
		s.favoritesDirty = true
		s.mu.Unlock()
		return err
	}
	return nil
}

// Flush writes pending history and any dirty state or favorites to disk.
func (s *Store) Flush() error {
	return errors.Join(s.writeState(), s.writeFavorites(), s.writeHistory(0))
}

// write atomically replaces name in the profile dir. Callers serialize writes to name.
func (s *Store) write(name string, v any) error {
	if s.dir == "" {
		return nil
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, name+".*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(s.dir, name)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

func readJSON(path string, v any) {
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, v)
	}
}

func cloneState(st State) State {
	st.Subscriptions = append([]Subscription(nil), st.Subscriptions...)
	st.Libraries = append([]RemoteLibrary(nil), st.Libraries...)
	st.SearchHistory = append([]string(nil), st.SearchHistory...)
	if st.SkipRules != nil {
		m := make(map[string]SkipRule, len(st.SkipRules))
		for k, v := range st.SkipRules {
			m[k] = v
		}
		st.SkipRules = m
	}
	if st.PanCookies != nil {
		m := make(map[string]string, len(st.PanCookies))
		for k, v := range st.PanCookies {
			m[k] = v
		}
		st.PanCookies = m
	}
	if st.FilterAds != nil {
		on := *st.FilterAds
		st.FilterAds = &on
	}
	return st
}

func itemKey(siteKey, vodID string) string { return siteKey + "\x00" + vodID }

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func subscriptionName(rawURL string) string {
	if isHTTP(rawURL) {
		if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
			return u.Host
		}
	}
	return cmp.Or(pathBase(localPath(rawURL)), strings.TrimSpace(rawURL))
}
