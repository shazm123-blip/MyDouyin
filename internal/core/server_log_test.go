package core

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// #864: a refused comment or login has to reach the core's log, which the
// Android diagnostics copy, without the comment it carried.
func TestRefusedWriteIsLoggedWithoutItsBody(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	c := &Core{}
	refuse := c.handle(func(*http.Request) (any, error) {
		return nil, ErrNeedLogin("抖音说没登录：请重新导入 Cookie")
	})
	post := httptest.NewRequest(http.MethodPost, "/api/v1/douyin/comment?token=secret-token", strings.NewReader(`{"text":"私密评论正文"}`))
	refuse(httptest.NewRecorder(), post)
	got := buf.String()
	if !strings.Contains(got, "/api/v1/douyin/comment") || !strings.Contains(got, "抖音说没登录") {
		t.Fatalf("refused POST not logged: %q", got)
	}
	if strings.Contains(got, "私密评论正文") || strings.Contains(got, "secret-token") {
		t.Fatalf("log leaked the request: %q", got)
	}

	buf.Reset()
	refuse(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/douyin/auth", nil))
	if buf.Len() != 0 {
		t.Fatalf("a refused GET was logged: %q", buf.String())
	}
}

func TestLogUsesRouteInsteadOfWatchingID(t *testing.T) {
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(old)
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v1/play/{id}", (&Core{}).handle(func(*http.Request) (any, error) {
		return nil, ErrNeedLogin("HTTP 403 https://host/private-episode?X-Amz-Signature=private-sig token=private-key")
	}))
	mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("DELETE", "/api/v1/play/private-session", nil))
	if strings.Contains(buf.String(), "private-") || !strings.Contains(buf.String(), "HTTP 403") {
		t.Fatal("expected safe route and status in log")
	}
}
