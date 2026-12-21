// Package dongpian provides a native Go client for Dongpian (懂片帝),
// faithfully porting internal/plugin/builtin/dongpian/plugin.ts with
// HMAC-SHA256 signing, automatic secret rotation, cookie/session & history
// persistence compatible with <profileDir>/dongpian-{session,history}.json,
// MPEG-TS HEVC audio probing, danmaku windowing, and SSE AI search.
package dongpian

import (
	"strings"
	"time"
)

const (
	DefaultBaseURL   = "https://www.dongpian.ai"
	DefaultSiteHost  = "www.dongpian.ai"
	DefaultUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

	SessionFileName = "dongpian-session.json"
	HistoryFileName = "dongpian-history.json"
)

// Config configures a native Dongpian Client.
type Config struct {
	BaseURL        string // optional override of DefaultBaseURL (e.g. httptest server)
	ProfileDir     string // directory holding dongpian-session.json and dongpian-history.json ("" for in-memory)
	ProxyURL       string // optional outbound HTTP/SOCKS5 proxy URL
	Direct         bool   // true bypasses ProxyURL and system proxy
	LegacyHEVCHost bool   // true enables legacy 4K HEVC-audio TS probing/demotion (false = modern host)
}

type RouteSpec struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ProviderID string `json:"providerId,omitempty"`
}

type FilterOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type FilterGroup struct {
	Key     string         `json:"key"`
	Label   string         `json:"label"`
	Options []FilterOption `json:"options"`
}

type ChannelSpec struct {
	ID      string        `json:"id"`
	Title   string        `json:"title"`
	Kind    string        `json:"kind"` // "shelves", "grid", "short_feed"
	Filters []FilterGroup `json:"filters,omitempty"`
}

type CatalogCard struct {
	ID          string   `json:"id"`
	WorkID      string   `json:"work_id,omitempty"`
	Title       string   `json:"title"`
	ContentKind string   `json:"content_kind,omitempty"`
	Year        int      `json:"year,omitempty"`
	Area        string   `json:"area,omitempty"`
	Language    string   `json:"language,omitempty"`
	Genres      []string `json:"genres,omitempty"`
	Actors      []string `json:"actors,omitempty"`
	Directors   []string `json:"directors,omitempty"`
	PosterURL   string   `json:"poster_url,omitempty"`
	BackdropURL string   `json:"backdrop_url,omitempty"`
	Remarks     string   `json:"remarks,omitempty"`
	Description string   `json:"description,omitempty"`
	HeatValue   float64  `json:"heat_value,omitempty"`
	Score       string   `json:"score,omitempty"`
	Playable    bool     `json:"playable,omitempty"`
}

type FeedSection struct {
	ID       string        `json:"id"`
	Type     string        `json:"type,omitempty"`
	Title    string        `json:"title"`
	Subtitle string        `json:"subtitle,omitempty"`
	Cards    []CatalogCard `json:"cards"`
}

type HomeFeed struct {
	Sections   []FeedSection `json:"sections"`
	NextCursor string        `json:"next_cursor,omitempty"`
	HasMore    bool          `json:"has_more,omitempty"`
}

type BrowseQuery struct {
	Query   string            `json:"query,omitempty"`
	Kind    string            `json:"kind,omitempty"`
	Genre   string            `json:"genre,omitempty"`
	Area    string            `json:"area,omitempty"`
	Year    string            `json:"year,omitempty"`
	Sort    string            `json:"sort,omitempty"`
	Page    int               `json:"page,omitempty"`
	Limit   int               `json:"limit,omitempty"`
	Filters map[string]string `json:"filters,omitempty"`
}

type BrowsePage struct {
	Cards   []CatalogCard `json:"cards"`
	Page    int           `json:"page"`
	HasMore bool          `json:"has_more"`
}

type Suggestion struct {
	Label     string `json:"label"`
	Subtitle  string `json:"subtitle,omitempty"`
	VariantID string `json:"variant_id,omitempty"`
	Playable  bool   `json:"playable,omitempty"`
}

type PlaybackEntry struct {
	EpisodeID       string `json:"episode_id"`
	Token           string `json:"token"`
	DisplayName     string `json:"display_name,omitempty"`
	EpisodeNumber   int    `json:"episode_number,omitempty"`
	ProviderID      string `json:"provider_id,omitempty"`
	PlayFrom        string `json:"play_from,omitempty"`
	ResolveRequired bool   `json:"resolve_required,omitempty"`
}

type ShortDramaItem struct {
	Card  CatalogCard   `json:"card"`
	Entry PlaybackEntry `json:"playback_entry"`
}

type ShortDramaFeed struct {
	Items      []ShortDramaItem `json:"items"`
	NextCursor string           `json:"next_cursor,omitempty"`
	HasMore    bool             `json:"has_more,omitempty"`
}

type CalendarDay struct {
	Day   string        `json:"day"`
	Label string        `json:"label"`
	Cards []CatalogCard `json:"cards"`
}

type SeasonVariant struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Season  string `json:"season,omitempty"`
	Remarks string `json:"remarks,omitempty"`
}

type WorkDetail struct {
	Card                CatalogCard     `json:"card"`
	Description         string          `json:"description,omitempty"`
	CurrentEpisodeCount int             `json:"current_episode_count,omitempty"`
	TotalEpisodeCount   int             `json:"total_episode_count,omitempty"`
	EpisodeProgressText string          `json:"episode_progress_text,omitempty"`
	Variants            []SeasonVariant `json:"variants,omitempty"`
}

type EpisodeItem struct {
	ID            string `json:"id"`
	Number        int    `json:"number"`
	Track         string `json:"track,omitempty"`
	Key           string `json:"key,omitempty"`
	Title         string `json:"title"`
	Token         string `json:"token"`
	PlaybackCount int    `json:"playback_count,omitempty"`
}

type EpisodePage struct {
	Episodes   []EpisodeItem `json:"episodes"`
	Offset     int           `json:"offset"`
	Limit      int           `json:"limit"`
	TotalCount int           `json:"total_count"`
	HasMore    bool          `json:"has_more"`
}

type LineOption struct {
	ID               string            `json:"id"`
	ProviderID       string            `json:"provider_id"`
	Label            string            `json:"label"`
	URL              string            `json:"url"`
	URLKind          string            `json:"url_kind"`
	ResolveRequired  bool              `json:"resolve_required,omitempty"`
	PreferenceWeight int               `json:"preference_weight,omitempty"`
	Quality          string            `json:"quality,omitempty"`
	Headers          map[string]string `json:"headers,omitempty"`
}

type EpisodeResolve struct {
	EpisodeID        string       `json:"episode_id"`
	EpisodeToken     string       `json:"episode_token"`
	DisplayName      string       `json:"display_name,omitempty"`
	EpisodeNumber    int          `json:"episode_number,omitempty"`
	PrevEpisodeToken string       `json:"prev_episode_token,omitempty"`
	NextEpisodeToken string       `json:"next_episode_token,omitempty"`
	Lines            []LineOption `json:"lines"`
}

type ResolvedStream struct {
	StreamURL           string            `json:"stream_url"`
	URLKind             string            `json:"url_kind"`
	IsLive              bool              `json:"is_live,omitempty"`
	ProviderID          string            `json:"provider_id,omitempty"`
	Label               string            `json:"label,omitempty"`
	Headers             map[string]string `json:"headers,omitempty"`
	SniffContainerMagic bool              `json:"sniff_container_magic,omitempty"`
	EpisodeID           string            `json:"episode_id,omitempty"`
	EpisodeToken        string            `json:"episode_token,omitempty"`
	DisplayName         string            `json:"display_name,omitempty"`
	NextEpisodeToken    string            `json:"next_episode_token,omitempty"`
	Lines               []LineOption      `json:"lines,omitempty"`
}

// IsLiveURLKind reports whether urlKind identifies a continuous live stream.
func IsLiveURLKind(urlKind string) bool {
	switch strings.ToLower(strings.TrimSpace(urlKind)) {
	case "live", "live_audio", "live_hls", "audio_live":
		return true
	default:
		return false
	}
}

func (r ResolvedStream) IsLiveStream() bool {
	return r.IsLive || IsLiveURLKind(r.URLKind)
}

func (l LineOption) IsLiveStream() bool {
	return IsLiveURLKind(l.URLKind)
}

type DanmakuItem struct {
	TimeMs float64 `json:"time_ms"`
	Text   string  `json:"text"`
	Color  uint32  `json:"color"`
	Mode   int     `json:"mode"`
}

type AISearchResult struct {
	Answer string        `json:"answer"`
	Cards  []CatalogCard `json:"cards"`
}

type AuthInfo struct {
	SignedIn  bool   `json:"signed_in"`
	IsGuest   bool   `json:"is_guest,omitempty"`
	UserID    string `json:"user_id,omitempty"`
	Nickname  string `json:"nickname,omitempty"`
	QuotaUsed int64  `json:"quota_used,omitempty"`
	QuotaMax  int64  `json:"quota_max,omitempty"`
}

// HistoryEntry mirrors internal/plugin.HistoryEntry 1-for-1 for seamless
// dongpian-history.json compatibility across upgrades.
type HistoryEntry struct {
	VariantID    string    `json:"variant_id"`
	Title        string    `json:"title"`
	PosterURL    string    `json:"poster_url,omitempty"`
	ContentKind  string    `json:"content_kind,omitempty"`
	Remarks      string    `json:"remarks,omitempty"`
	EpisodeID    string    `json:"episode_id,omitempty"`
	EpisodeToken string    `json:"episode_token,omitempty"`
	EpisodeNum   int       `json:"episode_num,omitempty"`
	EpisodeTitle string    `json:"episode_title,omitempty"`
	ProviderID   string    `json:"provider_id,omitempty"`
	PositionSec  float64   `json:"position_sec"`
	DurationSec  float64   `json:"duration_sec"`
	UpdatedAt    time.Time `json:"updated_at"`
}
