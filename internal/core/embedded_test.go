package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmbeddedRequestsWithoutListener(t *testing.T) {
	c := startCore(t, Config{})
	// A suspended phone may lose the listener. App reads must still work.
	if err := c.api.Close(); err != nil {
		t.Fatal(err)
	}
	channelsStatus, channelsBody := 200, `"channels"`
	chapterStatus, chapterBody := 400, "book"
	if testingTVCore {
		channelsStatus, channelsBody = 501, "unsupported"
		chapterStatus, chapterBody = 501, "unsupported"
	}
	for _, tc := range []struct {
		path     string
		auth     bool
		status   int
		contains string
	}{
		{"/api/v1/health", false, 401, "unauthorized"},
		{"/api/v1/health", true, 200, `"ok":true`},
		{"/api/v1/hub/history?limit=40", true, 200, `"items"`},
		{"/api/v1/modes/fanqie/channels", true, channelsStatus, channelsBody},
		{"/api/v1/fanqie/chapter", true, chapterStatus, chapterBody},
	} {
		req := httptest.NewRequest(http.MethodGet, c.Info().APIBaseURL+tc.path, nil)
		if tc.auth {
			req.Header.Set("Authorization", "Bearer "+c.Info().Token)
		}
		w := httptest.NewRecorder()
		c.ServeEmbedded(w, req)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) {
			t.Errorf("%s: got %d, %s", tc.path, w.Code, w.Body.String())
		}
	}
}
