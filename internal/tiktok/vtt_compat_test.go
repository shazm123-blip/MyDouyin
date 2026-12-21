package tiktok

import (
	"testing"
	"time"

	"douyin/internal/subutil"
)

func TestSharedWebVTTCues(t *testing.T) {
	const raw = "WEBVTT\n\n00:01 --> 00:03\n<c>一</c>\n\n00:02 --> 00:04\n二 &amp; 三"
	var shared []subutil.SubtitleCue = ParseWebVTT(raw)
	var legacy []SubtitleCue = subutil.ParseWebVTT(raw)
	for _, cues := range [][]SubtitleCue{shared, legacy} {
		for sec, want := range []string{"", "一", "一\n二 & 三", "二 & 三", ""} {
			if got := ActiveSubtitle(cues, time.Duration(sec)*time.Second); got != want {
				t.Errorf("at %d got %q, want %q", sec, got, want)
			}
		}
	}
}
