//go:build !applecore

package media

import (
	"strings"
	"testing"
)

func TestFilterM3U8Ads(t *testing.T) {
	t.Parallel()
	playlist := strings.Join([]string{
		"#EXTM3U",
		"#EXT-X-VERSION:3",
		"#EXT-X-TARGETDURATION:10",
		"#EXTINF:10.0,",
		"main1.ts",
		"#EXTINF:10.0,",
		"main2.ts",
		"#EXTINF:10.0,",
		"main3.ts",
		"#EXTINF:10.0,",
		"main4.ts",
		"#EXTINF:10.0,",
		"main5.ts",
		"#EXTINF:10.0,",
		"main6.ts",
		"#EXT-X-DISCONTINUITY",
		"#EXTINF:5.0,",
		"ad1.ts",
		"#EXTINF:5.0,",
		"ad2.ts",
		"#EXT-X-DISCONTINUITY",
		"#EXTINF:10.0,",
		"main7.ts",
		"#EXTINF:10.0,",
		"main8.ts",
		"#EXTINF:10.0,",
		"main9.ts",
		"#EXTINF:10.0,",
		"main10.ts",
		"#EXT-X-ENDLIST",
	}, "\n")

	cleaned, dropped := filterM3U8Ads(playlist)
	if dropped != 2 {
		t.Fatalf("dropped = %d, want 2", dropped)
	}
	if strings.Contains(cleaned, "ad1.ts") || strings.Contains(cleaned, "ad2.ts") {
		t.Fatalf("ad segments remained:\n%s", cleaned)
	}
	if !strings.Contains(cleaned, "main1.ts") || !strings.Contains(cleaned, "main10.ts") {
		t.Fatalf("main segments lost:\n%s", cleaned)
	}

	// CUE-OUT / CUE-IN span removal.
	cuePlaylist := strings.Join([]string{
		"#EXTM3U",
		"#EXTINF:10.0,",
		"a.ts",
		"#EXT-X-CUE-OUT:10",
		"#EXTINF:5.0,",
		"cue_ad.ts",
		"#EXT-X-CUE-IN",
		"#EXTINF:10.0,",
		"b.ts",
		"#EXT-X-ENDLIST",
	}, "\n")
	cleaned, dropped = filterM3U8Ads(cuePlaylist)
	if dropped != 1 || strings.Contains(cleaned, "cue_ad.ts") || !strings.Contains(cleaned, "a.ts") || !strings.Contains(cleaned, "b.ts") {
		t.Fatalf("cue filter failed: dropped=%d\n%s", dropped, cleaned)
	}

	// Pre-roll discontinuity ad at segment 0 must not leave an orphaned #EXTINF in head.
	preroll := strings.Join([]string{
		"#EXTM3U",
		"#EXT-X-VERSION:3",
		"#EXT-X-TARGETDURATION:10",
		"#EXTINF:5.0,",
		"preroll_ad.ts",
		"#EXT-X-DISCONTINUITY",
		"#EXTINF:10.0,",
		"m1.ts",
		"#EXTINF:10.0,",
		"m2.ts",
		"#EXTINF:10.0,",
		"m3.ts",
		"#EXT-X-ENDLIST",
	}, "\n")
	cleaned, dropped = filterM3U8Ads(preroll)
	if dropped != 1 || strings.Contains(cleaned, "preroll_ad.ts") || strings.Contains(cleaned, "#EXTINF:5.0") || strings.Count(cleaned, "#EXTINF:") != 3 {
		t.Fatalf("preroll filter failed: dropped=%d\n%s", dropped, cleaned)
	}

	// Master playlist must remain untouched.
	master := "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\nchild.m3u8\n"
	if out, n := filterM3U8Ads(master); n != 0 || out != master {
		t.Fatalf("master modified: n=%d out=%q", n, out)
	}

	// Dropping a pre-roll ad must preserve #EXT-X-MAP / explicit-IV #EXT-X-KEY state tags for subsequent segments.
	stickyMap := strings.Join([]string{
		"#EXTM3U",
		"#EXT-X-VERSION:7",
		"#EXT-X-TARGETDURATION:10",
		`#EXT-X-MAP:URI="init.mp4"`,
		"#EXTINF:5.0,",
		"preroll_ad.m4s",
		"#EXT-X-DISCONTINUITY",
		"#EXTINF:10.0,",
		"m1.m4s",
		"#EXTINF:10.0,",
		"m2.m4s",
		"#EXTINF:10.0,",
		"m3.m4s",
		"#EXT-X-ENDLIST",
	}, "\n")
	if out, n := filterM3U8Ads(stickyMap); n != 1 || !strings.Contains(out, `#EXT-X-MAP:URI="init.mp4"`) {
		t.Fatalf("expected #EXT-X-MAP preserved after preroll drop: n=%d\n%s", n, out)
	}

	// AES-128 without explicit IV= relies on media sequence numbers as IV; must not drop segments.
	aesImplicit := strings.Join([]string{
		"#EXTM3U",
		"#EXT-X-VERSION:3",
		"#EXT-X-TARGETDURATION:10",
		`#EXT-X-KEY:METHOD=AES-128,URI="enc.key"`,
		"#EXTINF:10.0,",
		"main1.ts",
		"#EXTINF:10.0,",
		"main2.ts",
		"#EXTINF:10.0,",
		"main3.ts",
		"#EXT-X-DISCONTINUITY",
		"#EXTINF:5.0,",
		"ad1.ts",
		"#EXT-X-DISCONTINUITY",
		"#EXTINF:10.0,",
		"main4.ts",
		"#EXT-X-ENDLIST",
	}, "\n")
	if out, n := filterM3U8Ads(aesImplicit); n != 0 || out != aesImplicit {
		t.Fatalf("AES-128 implicit-IV playlist should remain untouched: n=%d\n%s", n, out)
	}

	// Multi-chapter VOD playlists with many regular #EXT-X-DISCONTINUITY groups
	// (e.g. rym3u8 30s blocks + short trailing group) must not drop the final
	// chapter or strip legitimate #EXT-X-DISCONTINUITY markers.
	var multiLines []string
	multiLines = append(multiLines, "#EXTM3U", "#EXT-X-VERSION:3", "#EXT-X-TARGETDURATION:6")
	for g := 0; g < 10; g++ {
		multiLines = append(multiLines, "#EXT-X-DISCONTINUITY")
		for s := 0; s < 6; s++ {
			multiLines = append(multiLines, "#EXTINF:5.0,", "g"+string(rune('a'+g))+string(rune('0'+s))+".ts")
		}
	}
	multiLines = append(multiLines, "#EXT-X-DISCONTINUITY", "#EXTINF:4.0,", "tail0.ts", "#EXT-X-ENDLIST")
	multiDiscont := strings.Join(multiLines, "\n")
	if out, n := filterM3U8Ads(multiDiscont); n != 0 || out != multiDiscont {
		t.Fatalf("multi-chapter discontinuity playlist must stay untouched: n=%d", n)
	}
}
