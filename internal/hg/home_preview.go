package hg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"douyin/internal/httpbody"
)

const maxHomeBytes = 512 << 10

var errNoHome = errors.New("hongguo: no public home preview")

// HomePreview reads the public hot shelf without waiting for guest registration.
// Never attach a passport cookie, follow a redirect, or execute page scripts.
func (c *Client) HomePreview(ctx context.Context) ([]Series, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, passportBase+"/", nil)
	if err != nil {
		return nil, err
	}
	base := c.imageClient()
	client := http.Client{
		Timeout: base.Timeout, Transport: base.Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer httpbody.DrainAndClose(resp)
	if resp.StatusCode != http.StatusOK || resp.ContentLength > maxHomeBytes {
		return nil, errNoHome
	}
	raw, err := httpbody.Read(resp, maxHomeBytes)
	if err != nil {
		return nil, err
	}
	return parseHomePreview(raw)
}

func parseHomePreview(raw []byte) ([]Series, error) {
	if len(raw) > maxHomeBytes {
		return nil, errNoHome
	}
	_, data, ok := bytes.Cut(raw, []byte("_ROUTER_DATA = "))
	if !ok {
		return nil, errNoHome
	}
	var doc struct {
		Loader struct {
			Page struct {
				Success  bool `json:"isSuccess"`
				Sections []struct {
					Tab    string `json:"tab_type"`
					Videos []struct {
						ID       string `json:"series_id"`
						Title    string `json:"series_title"`
						Cover    string `json:"series_cover"`
						Episodes int    `json:"episode_cnt"`
						Status   int    `json:"series_status"`
						Pay      int    `json:"pay_type"`
						Label    string `json:"episode_right_text"`
					} `json:"video_list"`
				} `json:"homeSections"`
			} `json:"page"`
		} `json:"loaderData"`
	}
	if json.NewDecoder(bytes.NewReader(data)).Decode(&doc) != nil || !doc.Loader.Page.Success {
		return nil, errNoHome
	}
	var out []Series
	seen := make(map[string]bool)
	for _, section := range doc.Loader.Page.Sections {
		if section.Tab != "all" {
			continue
		}
		for _, v := range section.Videos {
			title := strings.TrimSpace(v.Title)
			if !isValidSeriesID(v.ID) || strings.Trim(v.ID, "0") == "" || seen[v.ID] || title == "" || v.Status != 1 || v.Episodes <= 0 || v.Pay != 0 {
				continue
			}
			u, err := url.Parse(v.Cover)
			if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || !strings.HasSuffix(u.Hostname(), ".byteimg.com") || u.Path == "" {
				continue
			}
			seen[v.ID] = true
			out = append(out, Series{ID: v.ID, Title: title, CoverURL: v.Cover, EpisodeCount: v.Episodes, StatusText: v.Label})
			// Reuse the validated public shelf already in this response.
			if len(out) == 16 {
				return out, nil
			}
		}
	}
	if len(out) == 0 {
		return nil, errNoHome
	}
	return out, nil
}
