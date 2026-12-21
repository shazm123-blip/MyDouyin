package core

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const (
	remoteEventPingInterval   = 25 * time.Second
	loopbackEventPingInterval = 4 * time.Minute
)

// events is WS /api/v1/events: every connected TV screen gets every event.
// A subscriber that falls 64 events behind loses the oldest.
type events struct {
	onAuth       func()
	onAuthMode   func(Mode)
	pingEvery    time.Duration // optional override for remote connections (tests)
	loopbackPing time.Duration // optional override for loopback connections (tests)
	mu           sync.Mutex
	subs         map[chan Event]struct{}
}

// Emit sends an event of typ to every subscriber.
func (ev *events) Emit(typ string, payload any) {
	if typ == EvAuthUpdated {
		if m, ok := payload.(map[string]any); ok && ev.onAuthMode != nil {
			if mode, ok := m["mode"].(Mode); ok && mode != "" {
				ev.onAuthMode(mode)
			} else if ev.onAuth != nil {
				ev.onAuth()
			}
		} else if ev.onAuth != nil {
			ev.onAuth()
		}
	}
	e := Event{Type: typ, Payload: payload}
	ev.mu.Lock()
	defer ev.mu.Unlock()
	for ch := range ev.subs {
		select {
		case ch <- e:
		default:
			select { // full: drop the oldest for the newest
			case <-ch:
			default:
			}
			select {
			case ch <- e:
			default:
			}
		}
	}
}

func (ev *events) subscribe() (chan Event, func()) {
	ch := make(chan Event, 64)
	ev.mu.Lock()
	if ev.subs == nil {
		ev.subs = map[chan Event]struct{}{}
	}
	ev.subs[ch] = struct{}{}
	ev.mu.Unlock()
	return ch, func() {
		ev.mu.Lock()
		delete(ev.subs, ch)
		ev.mu.Unlock()
	}
}

// isLoopbackConn reports whether the HTTP server accepted this connection on a
// loopback interface (127.0.0.1 / ::1 / localhost), meaning the peer is a local
// in-device client whose disconnects surface immediately via TCP FIN/RST.
func isLoopbackConn(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	addr, ok := ctx.Value(http.LocalAddrContextKey).(net.Addr)
	if !ok || addr == nil {
		return false
	}
	switch a := addr.(type) {
	case *net.TCPAddr:
		return a.IP != nil && a.IP.IsLoopback()
	case *net.UDPAddr:
		return a.IP != nil && a.IP.IsLoopback()
	}
	host := addr.String()
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func (ev *events) pingInterval(ctx context.Context) time.Duration {
	if isLoopbackConn(ctx) {
		if ev.loopbackPing > 0 {
			return ev.loopbackPing
		}
		return loopbackEventPingInterval
	}
	if ev.pingEvery > 0 {
		return ev.pingEvery
	}
	return remoteEventPingInterval
}

// serve writes events to c until it closes. Remote connections ping every 25 s
// so half-open LAN/TV sockets end promptly; loopback connections use a 4 min
// keepalive to avoid unnecessary idle wakeups while CloseRead still detects
// peer disconnects immediately.
func (ev *events) serve(ctx context.Context, c *websocket.Conn) {
	ch, unsub := ev.subscribe()
	defer unsub()
	ctx = c.CloseRead(ctx)
	ping := time.NewTicker(ev.pingInterval(ctx))
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			c.Close(websocket.StatusNormalClosure, "")
			return
		case e := <-ch:
			wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := wsjson.Write(wctx, c, e)
			cancel()
			if err != nil {
				return
			}
		case <-ping.C:
			pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := c.Ping(pctx)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

// Event types (contract §6).
const (
	EvRemoteSearch      = "remote.search"
	EvRemoteOpen        = "remote.open"
	EvRemoteSourceAdded = "remote.source_added"
	EvRemoteProxy       = "remote.proxy_updated"
	EvRemoteKey         = "remote.key"
	EvHandoff           = "companion.handoff"
	EvCompanionStatus   = "companion.status"
	EvAuthUpdated       = "auth.updated"
	EvTVBoxPreview      = "tvbox.preview"
	EvHongguoPreview    = "hongguo.preview"
	EvToast             = "toast"
	// EvDownloadUpdated is sent on every download state change and
	// throttled progress step, with the DownloadItem as its payload.
	EvDownloadUpdated = "download.updated"
)
