//go:build !applecore

package core

import (
	"testing"
)

func TestParseOpenXimalayaLinks(t *testing.T) {
	cases := map[string]openTarget{
		"https://www.ximalaya.com/album/12580785":                {Source: ModeXimalaya, ID: "12580785", URL: "https://www.ximalaya.com/album/12580785"},
		"听书分享 https://m.ximalaya.com/album/12580785?from=pc 快来听": {Source: ModeXimalaya, ID: "12580785", URL: "https://m.ximalaya.com/album/12580785?from=pc"},
		"https://www.ximalaya.com/sound/98765432":                {Source: ModeXimalaya, ID: "sound:98765432", URL: "https://www.ximalaya.com/sound/98765432"},
		"https://m.xmly.com/sound/98765432":                      {Source: ModeXimalaya, ID: "sound:98765432", URL: "https://m.xmly.com/sound/98765432"},
		"https://www.ximalaya.com/album/12580785/sound/98765432": {Source: ModeXimalaya, ID: "12580785:98765432", URL: "https://www.ximalaya.com/album/12580785/sound/98765432"},
		"https://www.ximalaya.com/youshengshu/12580785/98765432": {Source: ModeXimalaya, ID: "12580785:98765432", URL: "https://www.ximalaya.com/youshengshu/12580785/98765432"},
		"https://www.ximalaya.com/youshengshu/12580785/":         {Source: ModeXimalaya, ID: "12580785", URL: "https://www.ximalaya.com/youshengshu/12580785/"},
	}
	for in, want := range cases {
		got, ok := parseOpen(in)
		if !ok || got != want {
			t.Errorf("parseOpen(%q) = %+v %v, want %+v", in, got, ok, want)
		}
	}
}
