package bili

import (
	"math"
	"strconv"
	"strings"
	"time"
)

type flexFloat64 float64

func (f *flexFloat64) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" || s == `""` {
		*f = 0
		return nil
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		u, err := strconv.Unquote(s)
		if err != nil {
			*f = 0
			return nil
		}
		s = strings.TrimSpace(u)
		if s == "" {
			*f = 0
			return nil
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		*f = 0
		return nil
	}
	*f = flexFloat64(v)
	return nil
}

type biliSuperChatPayload struct {
	ID                    flexString  `json:"id"`
	Message               string      `json:"message"`
	Price                 flexFloat64 `json:"price"`
	Time                  flexInt64   `json:"time"`
	StartTime             flexInt64   `json:"start_time"`
	EndTime               flexInt64   `json:"end_time"`
	BackgroundBottomColor string      `json:"background_bottom_color"`
	BackgroundPriceColor  string      `json:"background_price_color"`
	UserInfo              struct {
		UName string `json:"uname"`
	} `json:"user_info"`
}

func parseBiliHexRGB(raw string) uint32 {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if len(s) == 3 {
		r, er := strconv.ParseUint(s[0:1], 16, 8)
		g, eg := strconv.ParseUint(s[1:2], 16, 8)
		b, eb := strconv.ParseUint(s[2:3], 16, 8)
		if er != nil || eg != nil || eb != nil {
			return 0
		}
		return uint32((r*17)<<16 | (g*17)<<8 | (b * 17))
	}
	if len(s) != 6 {
		return 0
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0
	}
	return uint32(v) & 0x00ffffff
}

func parseBiliEpoch(raw int64) time.Time {
	if raw <= 0 {
		return time.Time{}
	}
	if raw < 10_000_000_000 {
		return time.Unix(raw, 0)
	}
	return time.UnixMilli(raw)
}

func (d biliSuperChatPayload) toLiveEvent(now time.Time) (LiveEvent, bool) {
	msg := strings.TrimSpace(d.Message)
	if msg == "" {
		return LiveEvent{}, false
	}
	startAt := parseBiliEpoch(int64(d.StartTime))
	if startAt.IsZero() {
		startAt = now
	}
	endAt := parseBiliEpoch(int64(d.EndTime))
	durSec := int(d.Time)
	if durSec <= 0 {
		if !endAt.IsZero() && endAt.After(startAt) {
			durSec = max(1, int(math.Round(endAt.Sub(startAt).Seconds())))
		} else {
			durSec = 60
		}
	}
	if endAt.IsZero() {
		endAt = startAt.Add(time.Duration(durSec) * time.Second)
	}
	var id string
	if clean := strings.TrimSpace(string(d.ID)); clean != "" {
		id = "bili:" + clean
	}
	headerColor := parseBiliHexRGB(d.BackgroundBottomColor)
	if headerColor == 0 {
		headerColor = parseBiliHexRGB(d.BackgroundPriceColor)
	}
	return LiveEvent{
		Kind:        LiveEventSuperChat,
		ID:          id,
		User:        strings.TrimSpace(d.UserInfo.UName),
		Text:        msg,
		PriceCNY:    float64(d.Price),
		DurationSec: durSec,
		StartAt:     startAt,
		ExpiresAt:   endAt,
		HeaderColor: headerColor,
	}, true
}
