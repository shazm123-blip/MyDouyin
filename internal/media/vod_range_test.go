package media

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVODRangeValidation(t *testing.T) {
	for _, tc := range []struct {
		name, cr, encoding, body string
		status                   int
		valid                    bool
	}{
		{"wrong-start", "bytes 0-3/8", "", "ABCD", 206, false},
		{"wrong-total", "bytes 4-7/9", "", "EFGH", 206, false},
		{"invalid-end", "bytes 4-8/8", "", "EFGHI", 206, false},
		{"trailing-junk", "bytes 4-7/8x", "", "EFGH", 206, false},
		{"encoded", "bytes 4-7/8", "br", "EFGH", 206, false},
		{"truncated", "bytes 4-7/8", "", "EF", 206, false},
		{"short", "bytes 4-5/8", "", "EF", 206, true},
		{"whole", "", "", "ABCDEFGH", 200, true},
		{"changed-whole", "", "", "ABCDEFGHJ", 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Range") == "bytes=6-7" && tc.valid {
					w.Header().Set("Content-Range", "bytes 6-7/8")
					w.WriteHeader(206)
					io.WriteString(w, "GH")
					return
				}
				if tc.cr != "" {
					w.Header().Set("Content-Range", tc.cr)
				}
				if tc.encoding != "" {
					w.Header().Set("Content-Encoding", tc.encoding)
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			for _, warm := range []bool{true, false} {
				c := newVODCachePool(1024, 1024, 16).newRoute(8)
				if warm {
					c.put(0, []byte("ABCD"))
				}
				client := wrapClientWithVODCache(srv.Client(), c)
				req, _ := http.NewRequestWithContext(context.Background(), "GET", srv.URL, nil)
				req.Header.Set("Range", "bytes=4-7")
				if warm {
					req.Header.Set("Range", "bytes=0-7")
				}
				resp, err := client.Do(req)
				var got []byte
				if err == nil {
					got, err = io.ReadAll(resp.Body)
					resp.Body.Close()
				}
				if !tc.valid {
					if err == nil || c.hasAt(4) {
						t.Errorf("warm=%v: accepted invalid response %q err=%v cached=%v", warm, got, err, c.hasAt(4))
					}
				} else if err != nil || warm && string(got) != "ABCDEFGH" || !warm && string(got) != tc.body {
					t.Errorf("warm=%v got=%q err=%v", warm, got, err)
				}
				c.Close()
			}
		})
	}
}

func TestVODRangeChangedETag(t *testing.T) {
	cache := newVODCachePool(1024, 1024, 16).newRoute(8)
	defer cache.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "bytes=0-3" {
			w.Header().Set("ETag", `"v1"`)
			w.Header().Set("Content-Range", "bytes 0-3/8")
			w.WriteHeader(206)
			io.WriteString(w, "ABCD")
		} else {
			w.Header().Set("ETag", `"v2"`)
			w.Header().Set("Content-Range", "bytes 4-7/8")
			w.WriteHeader(206)
			io.WriteString(w, "5678")
		}
	}))
	defer srv.Close()
	client := wrapClientWithVODCache(srv.Client(), cache)
	for _, span := range []string{"bytes=0-3", "bytes=0-7"} {
		req, _ := http.NewRequest("GET", srv.URL, nil)
		req.Header.Set("Range", span)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(got) != "ABCD" || (err == nil) != (span == "bytes=0-3") {
			t.Fatalf("%s: %q, %v", span, got, err)
		}
	}
	if cache.usedBytes() != 0 {
		t.Fatal("stale representation retained")
	}
}

func TestVODRangeRejectsDistantFullResponse(t *testing.T) {
	const pos = 2 << 20
	cache := newVODCachePool(1024, 1024, 16).newRoute(pos + 4)
	defer cache.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "2097156")
		w.WriteHeader(200)
	}))
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL, nil)
	r := &vodHybridReader{ctx: req.Context(), client: srv.Client(), req: req, cache: cache, pos: pos, end: pos + 3}
	defer r.Close()
	if _, err := io.ReadAll(r); err == nil || !strings.Contains(err.Error(), "ignored range") {
		t.Fatalf("unexpected fallback: %v", err)
	}
}

func TestVODRangeRetryAfterWrongOffsetAndCancel(t *testing.T) {
	cache := newVODCachePool(1024, 1024, 16).newRoute(8)
	defer cache.Close()
	cache.put(0, []byte("ABCD"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=4-7" {
			t.Errorf("unexpected request: %s", r.Header.Get("Range"))
		}
		if r.URL.Path == "/wrong" {
			w.Header().Set("Content-Range", "bytes 0-3/8")
			w.WriteHeader(206)
			io.WriteString(w, "ABCD")
			return
		}
		w.Header().Set("Content-Range", "bytes 4-7/8")
		w.WriteHeader(206)
		io.WriteString(w, "EFGH")
	}))
	defer srv.Close()
	client := wrapClientWithVODCache(srv.Client(), cache)
	for _, step := range []string{"wrong", "cancel", "retry"} {
		ctx, cancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/"+step, nil)
		req.Header.Set("Range", "bytes=0-7")
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		if step == "cancel" {
			cancel()
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		cancel()
		if step == "retry" {
			if err != nil || string(data) != "ABCDEFGH" {
				t.Fatalf("retry %q: %v", data, err)
			}
		} else if err == nil || cache.hasAt(4) {
			t.Fatalf("%s: %q, err=%v", step, data, err)
		}
	}
}
