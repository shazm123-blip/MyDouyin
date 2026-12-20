package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"douyin/internal/atomicfile"
)

// Display-only first screens, scoped to the active account. Never replay a cursor, playback token or loopback URL.
type feedPreview struct {
	// Only a hint to reacquire a cursor, never the credential itself.
	Extended  bool       `json:",omitempty"`
	Complete  bool       `json:",omitempty"`
	Partial   bool       `json:",omitempty"`
	Hero      *MediaCard `json:",omitempty"`
	Scope     string
	Saved     time.Time
	Validated time.Time `json:",omitzero"`
	Items     []MediaCard
	Shelves   []Shelf
	Filters   []FilterGroup `json:",omitempty"`
}

type previewProvider interface {
	previewAccount(channel string) (string, bool)
}

func ytPersonalPage(channel string) bool {
	return channel == "subs" || channel == "library" || (strings.HasPrefix(channel, "author:") && len(channel) > len("author:"))
}

func previewScope(a adapter, channel string) string {
	var account string
	switch v := a.(type) {
	case *hongguoMode:
		if _, ok := hgDiscoverChannel[channel]; !ok && channel != hgChRank {
			return ""
		}
		if v.signedIn() {
			id := v.acct.CurrentAccount()
			if id.UserID == "" && id.BizUserID == "" {
				return ""
			}
			account = id.UserID + "/" + id.BizUserID
		}
	case *fanqieMode:
		switch channel {
		case fqChDiscover, "hot", "publication", "category", "charts", fqChRank:
		default:
			return ""
		}
		if st := v.svc.AuthStatus(); st.Expired {
			return ""
		} else if st.Authenticated {
			account = st.UserID
			if account == "" {
				return ""
			}
		}
	case *biliMode:
		switch channel {
		case biliChHome, biliChHot, biliChPGC:
		default:
			return ""
		}
		svc := v.service()
		if svc.LoggedIn() {
			account = adaptID(svc.CurrentAccount().MID)
			if account == "" || account == "0" {
				return ""
			}
		}
	case *ytMode:
		if !ytPersonalPage(channel) && channel != "home" && ytTopics[channel] == "" {
			return ""
		}
		if v.svc.HasSession() {
			account = v.svc.CurrentAccount().ChannelID
			// Some signed-in profiles have no channel ID. Only an active
			// saved login can identify them. Display names are not unique.
			if accounts, ok := v.svc.(ytAccounts); ok && (account == "" || ytPersonalPage(channel)) {
				for _, login := range accounts.Accounts() {
					if login.Active && login.ID != "" {
						account = "login:" + login.ID
						break
					}
				}
			}
			if account == "" {
				return ""
			}
		} else if ytPersonalPage(channel) {
			return ""
		}
	case *pluginMode:
		if v.mode != ModeDongpian {
			return ""
		}
		switch channel {
		case "home", "movie", "series", "anime", "variety", "calendar":
		default:
			return ""
		}
	case previewProvider:
		var ok bool
		if account, ok = v.previewAccount(channel); !ok {
			return ""
		}
	default:
		return ""
	}
	sum := sha256.Sum256([]byte(account))
	return hex.EncodeToString(sum[:])
}

func previewFile(dir string, m Mode, channel string) string {
	if m == ModeHongguo && channel == hgChRecommend {
		channel = hgChDiscover
	}
	name := string(m)
	if channel != "discover" {
		sum := sha256.Sum256([]byte(channel))
		name += "-" + hex.EncodeToString(sum[:12])
	}
	return filepath.Join(dir, "recommendations", name+".json")
}

func (e *env) recommendationFeed(ctx context.Context, m Mode, a adapter, q FeedQuery, preview string) (FeedPage, error) {
	if preview == "public" {
		f, ok := a.(*fanqieMode)
		if !ok || m != ModeFanqie || q.Channel != fqChDiscover || q.Cursor != "" || len(q.Filter) != 0 {
			return FeedPage{}, errBadRequest("该频道不支持公开推荐")
		}
		ctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
		defer cancel()
		rows, err := f.svc.RecommendationPreview(ctx)
		if err != nil {
			return FeedPage{}, err
		}
		return FeedPage{Items: f.bookCards(rows)}, nil
	}
	if preview != "read" && preview != "save" {
		return a.Feed(ctx, q)
	}
	category := m == ModeFanqie && q.Channel == "category"
	var scope string
	if e.cacheDir != "" && q.Cursor == "" && (category || len(q.Filter) == 0 || e.filteredPreviews != nil) {
		scope = previewScope(a, q.Channel)
	}
	if scope == "" {
		if preview == "read" {
			return FeedPage{}, nil
		}
		return a.Feed(ctx, q)
	}
	account := scope
	path := previewFile(e.cacheDir, m, q.Channel)
	var filterKey string
	if category {
		// Keep category directories separate from book lists. Bound each set to
		// 256 slots and check the full digest so collisions are only cache misses.
		kind := "directory"
		if q.Filter.Get("category") != "" {
			kind = "books"
		}
		key := sha256.Sum256([]byte(scope + "\x00" + q.Filter.Encode()))
		scope = hex.EncodeToString(key[:])
		path = previewFile(e.cacheDir, m, "category-"+kind+"-"+scope[:2])
	} else if len(q.Filter) > 0 {
		// Other filtered previews are memory-only.
		key := sha256.Sum256([]byte(string(m) + "\x00" + q.Channel + "\x00" + scope + "\x00" + q.Filter.Encode()))
		filterKey = hex.EncodeToString(key[:])
		if preview == "read" {
			page, _ := e.filteredPreviews.get(filterKey)
			return e.bindPreview(page), nil
		}
	}
	if preview == "read" {
		var snapshot feedPreview
		data, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(data, &snapshot) != nil || snapshot.Scope != scope {
			return FeedPage{}, nil
		}
		if age := time.Since(snapshot.Saved); age < 0 || age >= 24*time.Hour {
			return FeedPage{}, nil
		}
		return e.bindPreview(FeedPage{Items: snapshot.Items, Shelves: snapshot.Shelves, Filters: snapshot.Filters}), nil
	}
	page, err := a.Feed(ctx, q)
	if err != nil || ctx.Err() != nil || account != previewScope(a, q.Channel) {
		return page, err
	}
	snapshot := feedPreview{Scope: scope, Saved: time.Now(), Items: previewCards(m, page.Items, 16)}
	for _, s := range page.Shelves {
		// TVBox's home shelf belongs to the user's selected subscription.
		if m == ModeTVBox && !strings.HasPrefix(s.ID, "disc-") {
			continue
		}
		if cards := previewCards(m, s.Items, 8); len(cards) > 0 {
			snapshot.Shelves = append(snapshot.Shelves, Shelf{ID: s.ID, Title: s.Title, Aspect: s.Aspect, Items: cards})
		}
		if len(snapshot.Shelves) == 3 {
			break
		}
	}
	if category && q.Filter.Get("category") == "" {
		snapshot.Filters = page.Filters
	}
	if len(snapshot.Items)+len(snapshot.Shelves)+len(snapshot.Filters) == 0 {
		return page, nil
	}
	if filterKey != "" {
		e.filteredPreviews.put(filterKey, FeedPage{Items: snapshot.Items, Shelves: snapshot.Shelves, Filters: page.Filters})
		return page, nil
	}
	if data, err := json.Marshal(snapshot); err == nil && len(data) <= 128<<10 {
		_ = atomicfile.Write(path, data, 0o600)
	}
	return page, nil
}

func previewCards(m Mode, items []MediaCard, limit int) []MediaCard {
	var out []MediaCard
	for _, card := range items {
		if card.Source != m || card.ID == "" || card.IsLive || card.Extra["token"] != nil || strings.Contains(card.ID, "://") {
			continue
		}
		cover, _ := url.Parse(card.Cover)
		card.Cover = ""
		card.Extra = nil
		card.WatchedAt = nil
		card.ProgressSec = 0
		if m == ModeTVBox {
			card.Extra = map[string]any{"query": card.Title}
		}
		if cover != nil {
			values := cover.Query()
			key := values.Get("ck")
			if cover.Scheme == "cached-cover" || cover.Scheme == thumbnailStore {
				key = cover.Opaque
			}
			if publicPosterMode(m) && values.Get("legacy") != "" {
				key = values.Get("legacy")
			}
			if digest, err := hex.DecodeString(key); err == nil && len(digest) == sha256.Size {
				card.Cover = "cached-cover:" + key
				if !publicPosterMode(m) && (values.Get("cache") == thumbnailStore || cover.Scheme == thumbnailStore) {
					card.Cover = thumbnailStore + ":" + key
				}
			}
		}
		out = append(out, card)
		if len(out) == limit {
			break
		}
	}
	return out
}
