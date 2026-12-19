package yt

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestDirectSurroundKeepsHDRAndStereo(t *testing.T) {
	const primary = `{"playabilityStatus":{"status":"OK"},"videoDetails":{"videoId":"ijBkrUO6jw0","lengthSeconds":"160"},"streamingData":{"adaptiveFormats":[
 {"itag":337,"mimeType":"video/webm; codecs=\"vp9.2\"","width":3840,"height":2160,"colorInfo":{"transferCharacteristics":"COLOR_TRANSFER_CHARACTERISTICS_SMPTEST2084"},"url":"https://v.googlevideo.com/hdr"},
 {"itag":140,"mimeType":"audio/mp4; codecs=\"mp4a.40.2\"","audioChannels":2,"bitrate":64000,"audioTrack":{"id":"en.4"},"url":"https://a.googlevideo.com/stereo"}]}}`
	const extra = `{"playabilityStatus":{"status":"OK"},"videoDetails":{"videoId":"ijBkrUO6jw0","lengthSeconds":"160"},"streamingData":{"adaptiveFormats":[
 {"itag":137,"mimeType":"video/mp4; codecs=\"avc1\"","height":1080,"url":"https://v.googlevideo.com/sdr"},
 {"itag":328,"mimeType":"audio/mp4; codecs=\"ec-3\"","audioChannels":6,"audioTrack":{"id":"es.2"},"url":"https://a.googlevideo.com/other-language"},
 {"itag":328,"mimeType":"audio/mp4; codecs=\"ec-3\"","audioChannels":6,"audioTrack":{"id":"en.4"},"url":"https://a.googlevideo.com/plus"},
 {"itag":380,"mimeType":"audio/mp4; codecs=\"ac-3\"","audioChannels":6,"audioTrack":{"id":"en.4"},"url":"https://a.googlevideo.com/dd"}]}}`

	for _, tc := range []struct {
		name                  string
		codecs                []string
		response              string
		reject                string
		wantItag, wantFormats int
	}{
		{"surround", []string{"ec-3", "ac-3"}, extra, "", 328, 4},
		{"dd-only", []string{"ac-3"}, extra, "", 380, 3},
		{"dd-plus-denied", []string{"ec-3", "ac-3"}, extra, "/plus", 380, 3},
		{"no-decoder", nil, extra, "", 140, 2},
		{"late-403", []string{"ec-3", "ac-3"}, extra, "45662-45677", 140, 2},
		{"mid-403", []string{"ec-3", "ac-3"}, extra, "22839-22854", 140, 2},
		{"denied", []string{"ec-3"}, extra, "/plus", 140, 2},
		{"unavailable", []string{"ec-3"}, `{"playabilityStatus":{"status":"UNPLAYABLE"}}`, "", 140, 2},
		{"different-video", []string{"ec-3"}, strings.ReplaceAll(extra, "ijBkrUO6jw0", "Q2rWvdHVcns"), "", 140, 2},
		{"different-edit", []string{"ec-3"}, strings.ReplaceAll(extra, "160", "169"), "", 140, 2},
		{"stereo-only", []string{"ec-3"}, strings.ReplaceAll(extra, `"audioChannels":6`, `"audioChannels":2`), "", 140, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			httpClient := &http.Client{Transport: renewalTransport(func(req *http.Request) (*http.Response, error) {
				code := 200
				h := make(http.Header)
				var body string
				switch req.URL.Path {
				case "/youtubei/v1/visitor_id":
					body = `{}`
				case "/youtubei/v1/player":
					switch req.Header.Get("X-YouTube-Client-Name") {
					case "101":
						body = primary
					case "3":
						if len(tc.codecs) == 0 {
							t.Error("unnecessary surround request")
						}
						body = tc.response
					default:
						t.Errorf("unexpected player %s", req.UserAgent())
					}
				case "/plus", "/dd":
					span := strings.TrimPrefix(req.Header.Get("Range"), "bytes=")
					if (span != "0-15" && span != "45662-45677" && span != "22839-22854") || req.UserAgent() != visionOSUA {
						t.Error("unexpected probe headers")
					}
					code = 206
					h.Set("Content-Range", "bytes "+span+"/45678")
					body = "0000ftypisom0000"
					if req.URL.Path == tc.reject || span == tc.reject {
						code = 403
					}
				default:
					t.Errorf("unexpected request %s", req.URL.Path)
				}
				return &http.Response{StatusCode: code, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			client := New(Config{HTTPClient: httpClient, DirectAudioCodecs: tc.codecs, DirectHeight: func(formats []Format) int { return formats[0].Res() }})
			w, headers, err := client.WatchDirect(t.Context(), "ijBkrUO6jw0")
			if err != nil {
				t.Fatal(err)
			}
			if len(w.Formats) != tc.wantFormats || headers["User-Agent"] != visionOSUA || w.Formats[0].Height != 2160 || !w.Formats[0].IsHDR {
				t.Fatalf("primary changed: %+v", w.Formats)
			}
			got, _ := PickAudioWithQuality(w.Formats, "", "", tc.codecs)
			if got == nil || got.Itag != tc.wantItag {
				t.Fatalf("picked %+v, want itag %d", got, tc.wantItag)
			}
			aac, _ := PickAudioWithQuality(w.Formats, "", "aac", tc.codecs)
			if aac == nil || aac.Itag != 140 {
				t.Fatal("manual stereo choice lost")
			}
		})
	}
}

func TestDirectSurroundPrimarySeek(t *testing.T) {
	for _, tt := range []struct {
		name, deny string
		want       int
	}{
		{"valid", "", 328}, {"mid-403", "bytes=500-515", 140}, {"late-403", "bytes=984-999", 140},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var ranges []string
			httpClient := &http.Client{Transport: renewalTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/youtubei/v1/player" {
					if tt.want == 328 {
						t.Error("unexpected supplemental lookup")
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}"))}, nil
				}
				if r.URL.Path != "/primary" {
					t.Fatalf("unexpected probe %s", r.URL.Path)
				}
				span := r.Header.Get("Range")
				ranges = append(ranges, span)
				status := 206
				if span == tt.deny {
					status = 403
				}
				hdr := http.Header{"Content-Range": {"bytes " + strings.TrimPrefix(span, "bytes=") + "/1000"}}
				return &http.Response{StatusCode: status, Header: hdr, Body: io.NopCloser(strings.NewReader("0000ftypisom0000"))}, nil
			})}
			codecs := []string{"ec-3"}
			c := New(Config{HTTPClient: httpClient, DirectAudioCodecs: codecs})
			w := &WatchSession{VideoID: "ijBkrUO6jw0", Formats: []Format{
				{Itag: 328, IsAudio: true, AudioChannels: 6, Codecs: "ec-3", URL: "https://a.googlevideo.com/primary"},
				{Itag: 140, IsAudio: true, AudioChannels: 2, Codecs: "mp4a.40.2", URL: "https://a.googlevideo.com/stereo"},
			}}
			c.addSurroundAudio(t.Context(), w, visionOSUA)
			got, _ := PickAudioWithQuality(w.Formats, "", "", codecs)
			if got == nil || got.Itag != tt.want || len(ranges) < 2 || ranges[0] != "bytes=0-15" {
				t.Fatalf("picked %+v want %d, probes %v", got, tt.want, ranges)
			}
		})
	}
}
