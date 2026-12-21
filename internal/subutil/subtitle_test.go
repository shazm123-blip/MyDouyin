package subutil

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestWebVTT(t *testing.T) {
	const ms = time.Millisecond
	for _, tc := range []struct {
		name, raw string
		want      []SubtitleCue
	}{
		{"metadata", "\uFEFFWEBVTT Kind: captions\r\n\r\nNOTE ignored\r\n00:01 --> 00:02\r\nhidden\r\n\r\nSTYLE\r\n::cue {color:red}\r\n\r\nREGION\r\nid:foo\r\n\r\ncue-17\r\n00:01.5 --> 00:03.05 align:start position:25%\r\n<c.blue>你&nbsp; 好</c>\t&amp; <i>you</i>\r\n<b></b>\r\n&lt;原文&gt;  🎵", []SubtitleCue{{1500 * ms, 3050 * ms, "你 好 & you\n<原文> 🎵"}}},
		{"srt", "1\r01:02:03,456 --> 01:02:04,9999\r  First line  \rsecond\r\r", []SubtitleCue{{3723456 * ms, 3724999 * ms, "First line\nsecond"}}},
		{"stable ties", "02:00 --> 02:02\n末\n\n00:00 --> 00:05\n长\n\n00:00 --> 00:03\n甲\n\n00:00 --> 00:03\n乙", []SubtitleCue{{0, 3 * time.Second, "甲"}, {0, 3 * time.Second, "乙"}, {0, 5 * time.Second, "长"}, {120 * time.Second, 122 * time.Second, "末"}}},
		{"invalid then valid", "bad --> 03:00\nignored\n\n00:01 --> 00:01\nempty\n\n00:05 --> 00:03\nreverse\n\n01:02:03:04 --> 02:00:00\nno\n\n00:03.007 --> 00:04.0\tline:1\nOK", []SubtitleCue{{3007 * ms, 4 * time.Second, "OK"}}},
		{"empty", "WEBVTT\n\n00:01 --> 00:03\n<b></b>\n\n00:-1 --> 01:02\nignored", nil},
		{"long line", "00:01 --> 00:02\n" + strings.Repeat("A", 70000), []SubtitleCue{{time.Second, 2 * time.Second, strings.Repeat("A", 70000)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParseWebVTT(tc.raw); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func BenchmarkWebVTT(b *testing.B) {
	for _, kind := range []string{"plain", "markup", "srt"} {
		b.Run(kind, func(b *testing.B) {
			var track strings.Builder
			for i := range 1000 {
				start := fmt.Sprintf("%02d:%02d", i/60, i%60)
				switch kind {
				case "plain":
					fmt.Fprintf(&track, "%s.000 --> %s.999\n第%d句 plain text\n\n", start, start, i)
				case "markup":
					fmt.Fprintf(&track, "%d\n%s.100 --> %s.899 align:center\n<b>第 %d 句</b>\nOne&nbsp; &amp;  two\n\n", i, start, start, i)
				case "srt":
					fmt.Fprintf(&track, "%d\r\n00:%s,100 --> 00:%s,899\r\nFirst\r\nsecond\r\n\r\n", i, start, start)
				}
			}
			raw := track.String()
			b.ReportAllocs()
			b.SetBytes(int64(len(raw)))
			for b.Loop() {
				if len(ParseWebVTT(raw)) != 1000 {
					b.Fatal("lost cues")
				}
			}
		})
	}
}
