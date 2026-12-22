package tvbox

import (
	"reflect"
	"testing"
)

func TestParseM3USharesPlaylistDefaultHeadersMap(t *testing.T) {
	raw := `#EXTM3U user-agent="SharedUA/1.0"
#EXTINF:-1 group-title="News",Channel 1
http://example.com/1.m3u8
#EXTINF:-1 group-title="News",Channel 2
http://example.com/2.m3u8
#EXTINF:-1 group-title="News" http-user-agent="CustomUA/2.0",Channel 3
http://example.com/3.m3u8
`
	channels := parseM3U(raw, nil, false)
	if len(channels) != 3 {
		t.Fatalf("unexpected channels: %+v", channels)
	}
	h0 := channels[0].Headers
	h1 := channels[1].Headers
	h2 := channels[2].Headers

	if reflect.ValueOf(h0).Pointer() != reflect.ValueOf(h1).Pointer() {
		t.Fatal("expected channels without overrides to share playlistDefaults header map")
	}
	if h2["User-Agent"] != "CustomUA/2.0" || h0["User-Agent"] != "SharedUA/1.0" {
		t.Fatalf("unexpected headers: h0=%v h2=%v", h0, h2)
	}
}
