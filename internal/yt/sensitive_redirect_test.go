package yt

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestSensitiveRequestsDoNotFollowRedirects(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		calls := 0
		hc := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Path == "/redirected" {
					t.Fatalf("status %d: sensitive request followed redirect", status)
				}
				return &http.Response{
					StatusCode: status,
					Header:     http.Header{"Location": {"/redirected"}},
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    r,
				}, nil
			}),
		}
		c := New(Config{ProfileDir: t.TempDir(), HTTPClient: hc, BaseURL: "https://www.youtube.com"})
		c.session.OAuth = &oauthToken{
			RefreshToken: "refresh-token",
			AccessToken:  "expired",
			ExpiresAt:    time.Now().Add(-time.Minute),
			ClientID:     "cid",
			ClientSecret: "csec",
		}
		if _, err := c.ensureAccessToken(t.Context(), true); err == nil {
			t.Fatalf("status %d: accepted redirected OAuth refresh", status)
		}
		if _, err := c.fetchPageAs(t.Context(), "/watch", "SID=1"); err == nil {
			t.Fatalf("status %d: accepted redirected signed-in page", status)
		}
		if _, err := c.postInnerTube(t.Context(), "next", map[string]any{}); err == nil {
			t.Fatalf("status %d: accepted redirected InnerTube request", status)
		}
		if calls != 3 {
			t.Fatalf("status %d: calls = %d, want 3", status, calls)
		}
	}
}
