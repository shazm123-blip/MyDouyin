package core

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// bridge is WS /api/v1/native/bridge: the Android app connects, and the core
// asks it for what only Android has (its WebView or local TVBox spider), each
// request answered by the reply of the same id. One app connects at a time; a
// new connection replaces the old.
type bridgePending struct {
	conn *websocket.Conn
	ch   chan bridgeReply
}

type bridge struct {
	disableWebView bool
	mu             sync.Mutex
	conn           *websocket.Conn
	pending        map[string]bridgePending
	seq            atomic.Int64
}

var errNoBridge = errors.New("电视端原生能力未连接")

// Connected tells whether the app's bridge is up.
func (b *bridge) Connected() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.conn != nil
}

// WebViewConnected tells whether the bridge is up and permitted to evaluate WebView requests.
func (b *bridge) WebViewConnected() bool {
	if b == nil || b.disableWebView {
		return false
	}
	return b.Connected()
}

// serve runs one connection until it closes.
func (b *bridge) serve(ctx context.Context, c *websocket.Conn) {
	c.SetReadLimit(16 << 20)
	b.mu.Lock()
	old := b.conn
	b.conn = c
	if b.pending == nil {
		b.pending = map[string]bridgePending{}
	}
	if old != nil {
		for id, p := range b.pending {
			if p.conn == old {
				p.ch <- bridgeReply{ID: id, Error: errNoBridge.Error()}
				delete(b.pending, id)
			}
		}
	}
	b.mu.Unlock()
	if old != nil {
		old.Close(websocket.StatusGoingAway, "replaced")
	}
	defer func() {
		b.mu.Lock()
		if b.conn == c {
			b.conn = nil
		}
		for id, p := range b.pending {
			if p.conn == c {
				p.ch <- bridgeReply{ID: id, Error: errNoBridge.Error()}
				delete(b.pending, id)
			}
		}
		b.mu.Unlock()
		c.Close(websocket.StatusNormalClosure, "")
	}()
	for {
		var r bridgeReply
		if err := wsjson.Read(ctx, c, &r); err != nil {
			return
		}
		b.mu.Lock()
		p, ok := b.pending[r.ID]
		if ok {
			delete(b.pending, r.ID)
		}
		b.mu.Unlock()
		if ok {
			p.ch <- r
		}
	}
}

// Call sends method with params and waits for its reply's result.
func (b *bridge) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if b == nil {
		return nil, errNoBridge
	}
	if b.disableWebView && strings.HasPrefix(method, "webview.") {
		return nil, ErrUnsupported("当前运行模式已禁用 WebView")
	}
	id := "req-" + strconv.FormatInt(b.seq.Add(1), 10)
	ch := make(chan bridgeReply, 1)
	b.mu.Lock()
	c := b.conn
	if c == nil {
		b.mu.Unlock()
		return nil, errNoBridge
	}
	b.pending[id] = bridgePending{conn: c, ch: ch}
	b.mu.Unlock()
	drop := func() {
		b.mu.Lock()
		delete(b.pending, id)
		b.mu.Unlock()
	}
	if err := wsjson.Write(ctx, c, bridgeRequest{ID: id, Method: method, Params: params}); err != nil {
		drop()
		return nil, err
	}
	select {
	case r := <-ch:
		if r.Error != "" {
			return nil, errors.New(r.Error)
		}
		return r.Result, nil
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	}
}
