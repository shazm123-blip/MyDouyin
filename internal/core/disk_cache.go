package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"runtime"
	"strconv"

	"douyin/internal/media"
)

type diskCacheAccounter interface {
	diskCacheAccount() string
}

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
		if id == "" {
			if accounts, ok := m.svc.(ytAccounts); ok {
				for _, login := range accounts.Accounts() {
					if login.Active && login.ID != "" {
						id = "login:" + login.ID
						break
					}
				}
			}
		}
	case *hongguoMode:
		if !m.signedIn() {
			return "guest"
		}
		acct := m.acct.CurrentAccount()
		if acct.UserID != "" || acct.BizUserID != "" {
			id = acct.UserID + "/" + acct.BizUserID
		}
	default:
		if acc, ok := a.(diskCacheAccounter); ok {
			return acc.diskCacheAccount()
		}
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
	eff := func(resolved, requested string) string {
		if resolved != "" {
			return resolved
		}
		return requested
	}
	effRoute := eff(route, req.RouteID)
	effQuality := eff(activeQuality(s.Qualities), req.Quality)
	effAudioQuality := eff(activeQuality(s.AudioQualities), req.AudioQuality)
	effAudioTrack := eff(activeQuality(s.AudioTracks), req.AudioTrack)
	effEpisode := s.CurrentEpisodeIndex
	if effEpisode == 0 {
		effEpisode = req.EpisodeIndex
	}
	splitTracks := s.StreamURL != "" && s.AudioURL != ""
	key := func(kind, rawURL string) string {
		if rawURL == "" {
			return ""
		}
		version := media.ProgressiveCacheVersion(rawURL)
		if version == "" {
			return ""
		}
		videoQ, videoCodec := effQuality, s.VideoCodec
		audioQ, audioTrack := effAudioQuality, effAudioTrack
		if splitTracks {
			if kind == "video" {
				audioQ, audioTrack = "", ""
			} else {
				videoQ, videoCodec = "", ""
			}
		}
		data, _ := json.Marshal([]string{
			"vod-v1", profile, account, string(s.Source), s.ID, effRoute,
			strconv.Itoa(effEpisode), req.EpisodeID, videoQ,
			audioQ, audioTrack,
			videoCodec, s.StreamType, kind, version,
		})
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	s.DiskCacheKey = key("video", s.StreamURL)
	s.AudioDiskCacheKey = key("audio", s.AudioURL)
}
