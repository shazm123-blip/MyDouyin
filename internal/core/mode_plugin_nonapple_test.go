//go:build !applecore && !tvcore

package core

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestParseOpenAndRemotePluginLinks(t *testing.T) {
	c := startCore(t, Config{EnableRemoteWeb: true})
	registerFakeDongpian(t, c, "")

	cases := map[string]openTarget{
		"https://www.dongpian.ai/player/av_Rc6xUdcbw0rx-EQBfp6FDpIgOdJrTqYt": {
			Source: ModeDongpian,
			ID:     "av_Rc6xUdcbw0rx-EQBfp6FDpIgOdJrTqYt",
			URL:    "https://www.dongpian.ai/player/av_Rc6xUdcbw0rx-EQBfp6FDpIgOdJrTqYt",
		},
		"分享好片 https://dongpian.ai/short-drama/av_TwPoHBin-TkAiZz60?from=share 快看": {
			Source: ModeDongpian,
			ID:     "av_TwPoHBin-TkAiZz60",
			URL:    "https://dongpian.ai/short-drama/av_TwPoHBin-TkAiZz60?from=share",
		},
		"https://www.dongpian.ai/player?id=av_QueryVariant12345": {
			Source: ModeDongpian,
			ID:     "av_QueryVariant12345",
			URL:    "https://www.dongpian.ai/player?id=av_QueryVariant12345",
		},
		"av_DirectTokenPaste1234": {
			Source: ModeDongpian,
			ID:     "av_DirectTokenPaste1234",
		},
	}
	for in, want := range cases {
		got, ok := c.parseOpen(in)
		if !ok || got != want {
			t.Errorf("c.parseOpen(%q) = %+v %v, want %+v", in, got, ok, want)
		}
	}

	events := dialWS(t, c, "/api/v1/events")
	base, key, _ := strings.Cut(c.Info().RemoteWebURL, "/remote?k=")

	postRemote := func(path string, payload any) int {
		t.Helper()
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest("POST", base+"/remote/api/"+path, bytes.NewReader(b))
		req.Header.Set("X-Remote-Key", key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}

	if st := postRemote("open", map[string]string{"text": "https://www.dongpian.ai/?q=凡人修仙传"}); st != http.StatusOK {
		t.Fatalf("remote open search link status = %d", st)
	}
	if ev := readEvent(t, events, EvRemoteSearch); ev["query"] != "凡人修仙传" || ev["mode"] != "dongpian" {
		t.Fatalf("remote search fallback event = %+v", ev)
	}

	if st := postRemote("cookie", map[string]any{
		"mode": "dongpian",
		"data": `[{"name":"ai_movie_session","value":"phone_cookie_tok"}]`,
	}); st != http.StatusOK {
		t.Fatalf("remote cookie import status = %d", st)
	}
	if ev := readEvent(t, events, EvAuthUpdated); ev["mode"] != "dongpian" || ev["signedIn"] != true {
		t.Fatalf("remote auth updated event = %+v", ev)
	}
}
