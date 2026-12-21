package bili

import (
	"errors"
	"testing"
	"time"
)

func TestLiveAudioURL(t *testing.T) {
	const path = "/xlive/web-room/v2/index/getRoomPlayInfo"
	const hls = `{"protocol_name":"http_hls","format":[{"format_name":"ts","codec":[{"current_qn":80,"base_url":"/live.m3u8","url_info":[{"host":"https://cdn","extra":"?ptype=1"}]}]}]}`
	const flv = `{"protocol_name":"http_stream","format":[{"format_name":"flv","codec":[{"codec_name":"avc","current_qn":250,"base_url":"/live.flv","url_info":[{"host":"https://video"},{"host":"https://audio","extra":"?ptype=1"}]}]}]}`
	for _, streams := range []string{hls, hls + "," + flv} {
		c, req := pgcTestServer(t, map[string]string{path: `{"code":0,"data":{"live_status":1,"playurl_info":{"playurl":{"stream":[` + streams + `]}}}}`})
		c.liveBaseURL, c.wbiKey, c.wbiAt = c.baseURL, "test", time.Now()
		pb, err := c.LiveAudioURL(t.Context(), 7)
		q := req(path)
		if q.Get("only_audio") != "1" || q.Get("room_id") != "7" || q.Get("format") != "0" || q.Get("w_rid") == "" {
			t.Fatalf("unexpected playinfo request %v", q)
		}
		if streams == hls {
			if !errors.Is(err, errNoCompatibleLiveStream) {
				t.Fatalf("accepted mixed HLS: %v", err)
			}
		} else if err != nil || len(pb.URLs) != 1 || pb.URLs[0] != "https://audio/live.flv?ptype=1" {
			t.Fatalf("audio-only lines %v, %v", pb.URLs, err)
		}
	}
}
