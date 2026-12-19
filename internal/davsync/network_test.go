package davsync_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"douyin/internal/davsync"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSyncNetworkBoundary(t *testing.T) {
	for _, tc := range []struct {
		start, location string
		want            int
	}{
		{"http://example.invalid/dav", "", 0},
		{"http://user:pass@localhost/dav", "", 0},
		{"http://192.168.2.10/dav", "/next", 2},
		{"http://[fd12::1]/dav", "", 1},
		{"http://127.0.0.1:8080/dav", "http://127.0.0.1:8081/next", 1},
		{"https://example.invalid/dav", "https://other.invalid/file", 1},
		{"https://example.invalid/dav", "http://example.invalid/file", 1},
		{"https://example.invalid/dav", "/next", 2},
	} {
		for _, method := range []string{"GET", "PUT", "PROPFIND"} {
			calls := 0
			client := davsync.Client{Config: davsync.Config{User: "test", Password: "dummy"}, HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != method || r.Header.Get("Authorization") == "" {
					t.Errorf("lost method or auth on %s", method)
				}
				w := httptest.NewRecorder()
				if calls == 1 && tc.location != "" {
					w.Header().Set("Location", tc.location)
					w.WriteHeader(302)
				}
				return w.Result(), nil
			})}}
			u, _ := url.Parse(tc.start)
			res, err := client.Do(t.Context(), method, u, nil, nil)
			if res != nil {
				res.Body.Close()
			}
			blocked := tc.want == 0 || tc.location != "" && tc.want == 1
			if calls != tc.want || (err != nil) != blocked {
				t.Errorf("%s %s -> %s: calls=%d error=%v", method, tc.start, tc.location, calls, err)
			}
		}
	}
}

func TestSyncRejectsDowngradeAfterUpgrade(t *testing.T) {
	calls := 0
	client := davsync.Client{HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		w := httptest.NewRecorder()
		if calls < 3 {
			w.Header().Set("Location", []string{"https://localhost/dav", "http://localhost/again"}[calls-1])
			w.WriteHeader(307)
		}
		return w.Result(), nil
	})}}
	u, _ := url.Parse("http://localhost/dav")
	resp, err := client.Do(t.Context(), "PUT", u, []byte("backup"), nil)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || calls > 2 {
		t.Fatalf("downgrade accepted (%d requests)", calls)
	}
}
