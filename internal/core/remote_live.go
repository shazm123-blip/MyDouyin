//go:build !applecore && !tvcore

package core

import (
	"context"
	"net/http"
	"strings"
	"time"

	"douyin/internal/live"
)

func parseLiveOpenText(text string) (openTarget, bool) {
	if parsed := live.ParseInput(text, ""); isPlayableParsedLive(parsed) {
		return openTarget{Source: ModeLive, ID: encodeLiveRoomID(parsed.Platform, parsed.RoomID)}, true
	}
	return openTarget{}, false
}

func parseLiveOpenURL(raw string) (openTarget, bool) {
	parsed := live.ParseInput(raw, "")
	if isPlayableParsedLive(parsed) {
		return openTarget{Source: ModeLive, ID: encodeLiveRoomID(parsed.Platform, parsed.RoomID), URL: raw}, true
	}
	if parsed.NeedsShortResolve {
		return openTarget{Source: ModeLive, URL: raw}, true
	}
	return openTarget{}, false
}

func (c *Core) remoteLive(r *http.Request) (any, error) {
	var body struct {
		Text   string `json:"text"`
		Action string `json:"action"` // "play", "follow", or "both" (default "play")
		Name   string `json:"name"`
		Group  string `json:"group"`
	}
	if err := decodeBody(r, &body); err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(body.Text)
	if raw == "" {
		return nil, errBadRequest("请先粘贴直播间链接、分享口令或房间号")
	}
	action := strings.ToLower(strings.TrimSpace(body.Action))
	if action == "" {
		action = "play"
	}
	if action != "play" && action != "follow" && action != "both" {
		return nil, errBadRequest("未知操作：" + body.Action)
	}

	a, err := c.modeLocked(ModeLive)
	if err != nil {
		return nil, err
	}
	lm := a.(*liveMode)

	var (
		platform      live.Platform
		roomID        string
		suggestedName string
		suggestedCat  string
	)
	if p, rid, perr := parseLiveRoomID(raw); perr == nil {
		platform, roomID = p, rid
	} else {
		parsed, rerr := lm.hub.ResolveInput(r.Context(), raw, "")
		if rerr != nil || !isPlayableParsedLive(parsed) {
			msg := parsed.Reason
			if msg == "" {
				msg = "未能识别虎牙 / 斗鱼 / B站 / 抖音直播间"
			}
			return nil, errBadRequest(msg)
		}
		platform, roomID = parsed.Platform, parsed.RoomID
		suggestedName, suggestedCat = parsed.SuggestedName, parsed.SuggestedCategory
	}

	sctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	st, serr := lm.hub.CheckStatus(sctx, platform, roomID)
	cancel()
	if serr != nil {
		st = live.RoomStatus{
			Platform: platform,
			RoomID:   roomID,
			Title:    suggestedName,
			Anchor:   suggestedName,
			Category: suggestedCat,
			State:    live.StateUnknown,
		}
	}

	name := firstNonEmptyString(
		strings.TrimSpace(body.Name),
		st.Anchor,
		suggestedName,
		st.Title,
		livePlatformLabel(platform)+" "+roomID,
	)
	group := strings.TrimSpace(body.Group)
	var savedCh *live.Channel
	added := false

	if action == "follow" || action == "both" {
		fs := lm.hub.Follows()
		if fs == nil {
			return nil, ErrUnsupported("关注存储未初始化")
		}
		if group == "" {
			groups := fs.Groups()
			group = live.MatchGroup(firstNonEmptyString(st.Category, suggestedCat), st.Title, name, groups)
			if group == "" {
				group = live.FallbackGroup(groups)
			}
		}
		ch, wasAdded, aerr := fs.Add(live.Channel{
			Platform:     platform,
			RoomID:       roomID,
			Name:         name,
			Group:        group,
			URL:          live.CanonicalURL(platform, roomID),
			RemarkLocked: strings.TrimSpace(body.Name) != "",
			GroupLocked:  strings.TrimSpace(body.Group) != "",
		})
		if aerr != nil {
			return nil, aerr
		}
		savedCh = &ch
		added = wasAdded
		name, group = ch.Name, ch.Group
		if action == "follow" {
			toastMsg := "已添加直播关注：" + ch.Name
			if !wasAdded {
				toastMsg = "直播间已在关注列表：" + ch.Name
			}
			c.env.events.Emit(EvToast, map[string]string{"message": toastMsg, "level": "info"})
		}
	} else {
		_, savedCh = lm.findFollowed(platform, roomID)
	}

	playNow := action == "play" || action == "both"
	card := lm.statusCard(platform, roomID, st, savedCh)
	if strings.TrimSpace(body.Name) != "" {
		card.Author = strings.TrimSpace(body.Name)
		if st.Title == "" {
			card.Title = card.Author
		}
	}
	if playNow {
		c.env.events.Emit(EvHandoff, map[string]any{
			"card":        card,
			"positionSec": 0,
			"episode":     0,
		})
	}

	return map[string]any{
		"ok":       true,
		"id":       card.ID,
		"platform": platform,
		"roomId":   roomID,
		"name":     name,
		"group":    group,
		"added":    added,
		"playing":  playNow,
	}, nil
}
