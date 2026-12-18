package tvbox

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"
)

func TestFetchImageDoubanMirrorFallbackOnHTML(t *testing.T) {
	jpegBytes := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}
	var hosts []string
	c := New(Config{})
	c.api = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			hosts = append(hosts, r.URL.Hostname())
			if r.URL.Hostname() == "img9.doubanio.com" {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"text/html; charset=utf-8"}},
					Body:       io.NopCloser(bytes.NewReader([]byte("<html><body>blocked</body></html>"))),
					Request:    r,
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"image/jpeg"}},
				Body:       io.NopCloser(bytes.NewReader(jpegBytes)),
				Request:    r,
			}, nil
		}),
	}
	data, err := c.FetchImage(context.Background(), "https://img9.doubanio.com/view/photo/s_ratio_poster/public/p123.jpg", nil)
	if err != nil {
		t.Fatalf("FetchImage fallback failed: %v", err)
	}
	if !bytes.Equal(data, jpegBytes) {
		t.Fatalf("FetchImage returned %x, want jpeg bytes", data)
	}
	if len(hosts) != 2 || hosts[0] != "img9.doubanio.com" || hosts[1] != "img3.doubanio.com" {
		t.Fatalf("hosts tried = %v, want [img9.doubanio.com img3.doubanio.com]", hosts)
	}
}
