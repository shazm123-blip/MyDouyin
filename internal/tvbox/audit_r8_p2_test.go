package tvbox

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestSlowSwitchReaderDerivesOffsetsFromResponseNotRequest(t *testing.T) {
	c := New(Config{})

	// 1. Client sent Range: bytes=1000-2000, but upstream ignored Range and returned 200 OK.
	req, _ := http.NewRequest(http.MethodGet, "https://cdn.example/video.mp4", nil)
	req.Header.Set("Range", "bytes=1000-2000")
	resp200 := &http.Response{
		StatusCode:    http.StatusOK,
		ContentLength: 5000,
		Header:        http.Header{},
		Body:          io.NopCloser(strings.NewReader("abc")),
	}
	r200 := newSlowSwitchReader(c, req, resp200)
	if r200 == nil {
		t.Fatal("expected reader for 200 OK")
	}
	defer r200.Close()
	if r200.origStart != 0 || r200.origEnd != 4999 {
		t.Fatalf("200 OK offsets = (%d, %d), want (0, 4999)", r200.origStart, r200.origEnd)
	}

	// 2. Suffix range bytes=-500 answered with 206 Content-Range: bytes 4500-4999/5000.
	reqSuffix, _ := http.NewRequest(http.MethodGet, "https://cdn.example/video.mp4", nil)
	reqSuffix.Header.Set("Range", "bytes=-500")
	resp206 := &http.Response{
		StatusCode:    http.StatusPartialContent,
		ContentLength: 500,
		Header:        http.Header{"Content-Range": []string{"bytes 4500-4999/5000"}},
		Body:          io.NopCloser(strings.NewReader("xyz")),
	}
	r206 := newSlowSwitchReader(c, reqSuffix, resp206)
	if r206 == nil {
		t.Fatal("expected reader for valid 206")
	}
	defer r206.Close()
	if r206.origStart != 4500 || r206.origEnd != 4999 {
		t.Fatalf("206 suffix offsets = (%d, %d), want (4500, 4999)", r206.origStart, r206.origEnd)
	}

	// 3. 206 without Content-Range must refuse wrapping (returns nil).
	respBad206 := &http.Response{
		StatusCode:    http.StatusPartialContent,
		ContentLength: 500,
		Header:        http.Header{},
		Body:          io.NopCloser(strings.NewReader("xyz")),
	}
	if rBad := newSlowSwitchReader(c, reqSuffix, respBad206); rBad != nil {
		rBad.Close()
		t.Fatal("expected nil for 206 missing Content-Range")
	}
}
