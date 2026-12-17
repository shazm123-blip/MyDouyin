//go:build applecore || tvcore

package core

import (
	"context"
	"net/http"
)

// webCookie mirrors dy.Cookie without pulling internal/dy into slim Apple/TV core builds.
type webCookie struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Domain   string `json:"domain"`
	Path     string `json:"path"`
	Expires  int64  `json:"expires"`
	Secure   bool   `json:"secure"`
	HTTPOnly bool   `json:"httpOnly"`
	LocalWeb bool   `json:"localWeb,omitempty"`
}

func bridgeEval(context.Context, *bridge, string, string, bool, ...webCookie) (WebResult, error) {
	return WebResult{}, ErrUnsupported("当前版本未启用内置 WebView")
}

func (c *Core) dyDMInbox(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本未启用抖音私信")
}

func (c *Core) dyDMThread(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本未启用抖音私信")
}

func (c *Core) liveComment(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本未启用直播评论")
}
