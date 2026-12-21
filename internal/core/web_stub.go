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

// DMConversation is a conversation wire type retained for contract compatibility.
type DMConversation struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Avatar   string `json:"avatar"`
	Group    bool   `json:"group,omitempty"`
	LastText string `json:"lastText"`
	LastAt   int64  `json:"lastAt"`
	Unread   int    `json:"unread"`
}

// DMMessage is a DM message wire type retained for contract compatibility.
type DMMessage struct {
	Kind         string     `json:"kind"`
	Mine         bool       `json:"mine,omitempty"`
	Sender       string     `json:"sender,omitempty"`
	SenderAvatar string     `json:"senderAvatar,omitempty"`
	Text         string     `json:"text"`
	Image        string     `json:"image,omitempty"`
	Share        *MediaCard `json:"share,omitempty"`
	At           int64      `json:"at"`
}

// DMInbox is a DM inbox wire type retained for contract compatibility.
type DMInbox struct {
	Conversations []DMConversation `json:"conversations"`
}

// DMThread is a DM thread wire type retained for contract compatibility.
type DMThread struct {
	Conversation DMConversation `json:"conversation"`
	Messages     []DMMessage    `json:"messages"`
}

// LiveCommentRequest is a live comment request wire type retained for contract compatibility.
type LiveCommentRequest struct {
	Source Mode   `json:"source"`
	ID     string `json:"id"`
	Text   string `json:"text"`
}

// LiveCommentResult is a live comment response wire type retained for contract compatibility.
type LiveCommentResult struct {
	Item DanmakuItem `json:"item"`
}

func (c *Core) liveComment(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本未启用直播评论")
}
