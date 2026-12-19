package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"runtime"
	"strconv"

	"douyin/internal/media"
)

// Only use locally available provider IDs. Display names can collide and
// fetching an account profile here would delay the first frame.
func (c *Core) diskCacheAccount(a adapter) string {
	if runtime.GOOS != "android" && len(c.env.androidVideoLimits) == 0 {
		return ""
	}
	var id string
	switch m := a.(type) {
	case *biliMode:
		svc := m.service()
		if !svc.LoggedIn() {
			return "guest"
		}
		if mid := svc.CurrentAccount().MID; mid > 0 {
			id = strconv.FormatInt(mid, 10)
		}
	case *ytMode:
		if !m.svc.HasSession() {
			return "guest"
		}
		id = m.svc.CurrentAccount().ChannelID
	case *hongguoMode:
		if !m.signedIn() {
			return "guest"
		}
		id = m.acct.CurrentAccount().UserID
	}
	if id == "" {
		return ""
	}
	return "user:" + id
}

func activeQuality(options []Quality) string {
	for _, q := range options {
		if q.Active {
			return q.ID
		}
	}
	return ""
}

// Optional, opaque keys. Never include a raw URL, header or account in the API.
func (s *PlaySession) setDiskCacheKeys(profile, account string, req PlayRequest) {
	s.DiskCacheKey, s.AudioDiskCacheKey = "", ""
	if account == "" || s.IsLive || s.Source == "" || s.ID == "" || (s.StreamType != "progressive" && s.StreamType != "webm-vp9") {
		return
	}
	route := ""
	for _, r := range s.Routes {
		if r.Active {
			route = r.ID
			break
		}
	}
	key := func(kind, rawURL string) string {
		if rawURL == "" {
			return ""
		}
		version := media.ProgressiveCacheVersion(rawURL)
		if version == "" {
			return ""
		}
		data, _ := json.Marshal([]string{
			"vod-v1", profile, account, string(s.Source), s.ID, req.ID, req.RouteID, route,
			strconv.Itoa(s.CurrentEpisodeIndex), strconv.Itoa(req.EpisodeIndex), req.EpisodeID, req.Quality, activeQuality(s.Qualities),
			req.AudioQuality, activeQuality(s.AudioQualities), req.AudioTrack, activeQuality(s.AudioTracks),
			s.VideoCodec, s.StreamType, kind, version,
		})
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	s.DiskCacheKey = key("video", s.StreamURL)
	s.AudioDiskCacheKey = key("audio", s.AudioURL)
}
