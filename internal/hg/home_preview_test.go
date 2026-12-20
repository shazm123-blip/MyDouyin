package hg

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"douyin/internal/httpbody"
)

const publicRow = `{"series_id":"7717982127119141950","series_title":"甲","series_cover":"https:\u002F\u002Fp6-novel.byteimg.com\u002Fcover","episode_cnt":12,"series_status":1,"pay_type":0}`

func publicHTML(rows ...string) string {
	return `<script>_ROUTER_DATA = {"loaderData":{"page":{"isSuccess":true,"homeSections":[{"tab_type":"all","video_list":[` + strings.Join(rows, ",") + `]}]}}};otherCode()</script>`
}

func TestHomePreviewParser(t *testing.T) {
	row := func(id string) string { return strings.Replace(publicRow, "7717982127119141950", id, 1) }
	items, err := parseHomePreview([]byte(publicHTML(publicRow, publicRow, row("1002"), row("1003"), row("1004"))))
	if err != nil || len(items) != 4 || items[3].ID != "1004" || items[0].ID != "7717982127119141950" || items[0].EpisodeCount != 12 || items[0].CoverURL != "https://p6-novel.byteimg.com/cover" || items[1].ID != "1002" || items[2].ID != "1003" {
		t.Fatal(items, err)
	}
	for _, bad := range []string{
		"", "bad _ROUTER_DATA = {", strings.Repeat("x", maxHomeBytes) + publicHTML(publicRow),
		publicHTML(row("abc"), row("0000")), strings.Replace(publicHTML(publicRow), "true", "false", 1), strings.Replace(publicHTML(publicRow), "all", "comic", 1),
		publicHTML(strings.Replace(publicRow, "byteimg.com", "byteimg.com.invalid", 1)),
		publicHTML(strings.Replace(publicRow, "https", "http", 1)),
		publicHTML(strings.Replace(publicRow, "甲", " ", 1)),
		publicHTML(strings.Replace(publicRow, `"series_status":1`, `"series_status":0`, 1)),
		publicHTML(strings.Replace(publicRow, `"pay_type":0`, `"pay_type":1`, 1)),
	} {
		if _, err := parseHomePreview([]byte(bad)); !errors.Is(err, errNoHome) {
			t.Error("accepted invalid shelf")
		}
	}
}

type homeTransport func(*http.Request) (*http.Response, error)

func (f homeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHomePreviewNoRedirectOrSession(t *testing.T) {
	calls := 0
	tr := homeTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != passportBase+"/" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Fatal("unexpected destination or credentials")
		}
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://example.invalid"}}, Body: http.NoBody}, nil
	})
	c := &Client{clientRuntime: clientRuntime{imgClient: &http.Client{Transport: tr}}}
	if _, err := c.HomePreview(t.Context()); !errors.Is(err, errNoHome) || calls != 1 {
		t.Fatal(err, calls)
	}
}

func TestHomePreviewSkipsRedundantParse(t *testing.T) {
	var called bool
	ctx := WithDiscoverPreview(context.Background(), "推荐", func([]Series) { called = true })
	ctx = SkipDiscoverPreviewWhen(ctx, func() bool { return true })
	captureDiscoverPreview(ctx, "https://example.invalid/reading/bookapi/bookmall/tab/v", []byte(`{"code":0,"data":{"tab_item":[{"tab_type":16,"cell_data":[{"video_data":[{"series_id":1,"title":"a"}]}]}]}}`))
	if called {
		t.Fatal("unexpected second preview")
	}
}

func TestReadSDKBody(t *testing.T) {
	const size = 128 << 10
	for _, tc := range []struct {
		declared int64
		want     error
	}{{size, nil}, {-1, nil}, {size + 1, io.ErrUnexpectedEOF}, {size - 1, http.ErrContentLength}, {maxResponseBytes + 1, httpbody.ErrTooLarge}} {
		payload := bytes.Repeat([]byte("a"), size)
		b, err := readSDKBody(&http.Response{ContentLength: tc.declared, Body: io.NopCloser(bytes.NewReader(payload))})
		if !errors.Is(err, tc.want) || (err == nil && !bytes.Equal(payload, b)) || (err != nil && b != nil) {
			t.Error(tc.declared, len(b), err)
		}
	}
}

func BenchmarkSDKBody(b *testing.B) {
	buf := make([]byte, 3<<20)
	for _, mode := range []string{"before", "after"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				resp := &http.Response{ContentLength: int64(len(buf)), Body: io.NopCloser(bytes.NewReader(buf))}
				if mode == "before" {
					_, _ = io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
				} else {
					_, _ = readSDKBody(resp)
				}
			}
		})
	}
}
