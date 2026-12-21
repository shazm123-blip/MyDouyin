package core

import (
	"context"
	"encoding/binary"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"douyin/internal/bili"
)

type stringAddr string

func (s stringAddr) Network() string { return "tcp" }
func (s stringAddr) String() string  { return string(s) }

func TestEventsPingIntervalLoopbackVsRemote(t *testing.T) {
	ev := &events{}

	cases := []struct {
		name string
		addr net.Addr
		want time.Duration
	}{
		{"ipv4_loopback_tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8111}, loopbackEventPingInterval},
		{"ipv6_loopback_tcp", &net.TCPAddr{IP: net.IPv6loopback, Port: 8111}, loopbackEventPingInterval},
		{"ipv4_mapped_loopback", &net.TCPAddr{IP: net.ParseIP("::ffff:127.0.0.1"), Port: 8111}, loopbackEventPingInterval},
		{"localhost_addr", stringAddr("localhost:8111"), loopbackEventPingInterval},
		{"ipv6_string_loopback", stringAddr("[::1]:8111"), loopbackEventPingInterval},
		{"lan_ipv4_tcp", &net.TCPAddr{IP: net.IPv4(192, 168, 1, 50), Port: 8111}, remoteEventPingInterval},
		{"public_ipv6_tcp", &net.TCPAddr{IP: net.ParseIP("2001:db8::1"), Port: 8111}, remoteEventPingInterval},
		{"nil_local_addr", nil, remoteEventPingInterval},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.addr != nil {
				ctx = context.WithValue(ctx, http.LocalAddrContextKey, tc.addr)
			}
			if got := ev.pingInterval(ctx); got != tc.want {
				t.Fatalf("pingInterval(%v) = %v, want %v", tc.addr, got, tc.want)
			}
		})
	}
	if loopbackEventPingInterval < 4*time.Minute {
		t.Fatalf("loopbackEventPingInterval = %v, expected >= 4m to suppress idle wakeups", loopbackEventPingInterval)
	}
	if remoteEventPingInterval != 25*time.Second {
		t.Fatalf("remoteEventPingInterval = %v, want 25s", remoteEventPingInterval)
	}
}

// pingCountingConn wraps a client TCP connection and parses server-to-client
// unmasked RFC 6455 frames to count WebSocket Ping frames (opcode 0x9) after
// the HTTP 101 upgrade completes.
type pingCountingConn struct {
	net.Conn
	mu       sync.Mutex
	upgraded bool
	buf      []byte
	pings    atomic.Int32
}

func (c *pingCountingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.inspect(p[:n])
	}
	return n, err
}

func (c *pingCountingConn) inspect(chunk []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.buf = append(c.buf, chunk...)
	if !c.upgraded {
		idx := strings.Index(string(c.buf), "\r\n\r\n")
		if idx < 0 {
			return
		}
		c.buf = c.buf[idx+4:]
		c.upgraded = true
	}
	for len(c.buf) >= 2 {
		opcode := c.buf[0] & 0x0f
		payloadLen := uint64(c.buf[1] & 0x7f)
		hdrLen := 2
		switch payloadLen {
		case 126:
			if len(c.buf) < 4 {
				return
			}
			payloadLen = uint64(binary.BigEndian.Uint16(c.buf[2:4]))
			hdrLen = 4
		case 127:
			if len(c.buf) < 10 {
				return
			}
			payloadLen = binary.BigEndian.Uint64(c.buf[2:10])
			hdrLen = 10
		}
		total := uint64(hdrLen) + payloadLen
		if uint64(len(c.buf)) < total {
			return
		}
		if opcode == 0x9 {
			c.pings.Add(1)
		}
		c.buf = c.buf[total:]
	}
}

func waitSubCount(t *testing.T, ev *events, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ev.mu.Lock()
		n := len(ev.subs)
		ev.mu.Unlock()
		if n == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	ev.mu.Lock()
	n := len(ev.subs)
	ev.mu.Unlock()
	t.Fatalf("subscriber count = %d, want %d after %v", n, want, timeout)
}

func TestEventsServeLoopbackVsRemotePingAndCleanup(t *testing.T) {
	ev := &events{
		pingEvery:    30 * time.Millisecond,
		loopbackPing: 10 * time.Second,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		ctx := r.Context()
		if r.URL.Path == "/remote" {
			ctx = context.WithValue(ctx, http.LocalAddrContextKey, &net.TCPAddr{IP: net.IPv4(192, 168, 1, 50), Port: 8111})
		}
		ev.serve(ctx, conn)
	}))
	defer srv.Close()

	dial := func(path string) (*websocket.Conn, *pingCountingConn) {
		var pc *pingCountingConn
		hc := &http.Client{
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
					raw, err := (&net.Dialer{}).DialContext(ctx, network, addr)
					if err != nil {
						return nil, err
					}
					pc = &pingCountingConn{Conn: raw}
					return pc, nil
				},
			},
		}
		t.Cleanup(hc.CloseIdleConnections)
		wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + path
		conn, _, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPClient: hc})
		if err != nil {
			t.Fatalf("websocket.Dial(%s): %v", path, err)
		}
		return conn, pc
	}

	// 1. Loopback connection: emits work, no 30ms remote pings fire, and peer
	// close cleans up ev.subs immediately without waiting for the 10s loopback ticker.
	loopConn, loopWire := dial("/loopback")
	waitSubCount(t, ev, 1, time.Second)

	ev.Emit(EvToast, map[string]any{"msg": "hello"})
	var got Event
	rctx, rcancel := context.WithTimeout(t.Context(), time.Second)
	err := wsjson.Read(rctx, loopConn, &got)
	rcancel()
	if err != nil || got.Type != EvToast {
		t.Fatalf("loopback read = (%+v, %v), want %s", got, err, EvToast)
	}

	// Keep reading briefly in background so any server ping would be read.
	idleCtx, idleCancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
	_, _, _ = loopConn.Read(idleCtx)
	idleCancel()
	if pings := loopWire.pings.Load(); pings != 0 {
		t.Fatalf("loopback connection received %d pings within 120ms, want 0", pings)
	}

	_ = loopConn.Close(websocket.StatusNormalClosure, "bye")
	waitSubCount(t, ev, 0, time.Second)

	// 2. Remote connection: pings promptly at the shorter remote interval.
	remConn, remWire := dial("/remote")
	defer remConn.CloseNow()
	waitSubCount(t, ev, 1, time.Second)

	readCtx, readCancel := context.WithTimeout(t.Context(), 160*time.Millisecond)
	_, _, _ = remConn.Read(readCtx)
	readCancel()
	if pings := remWire.pings.Load(); pings < 2 {
		t.Fatalf("remote connection received %d pings in 160ms, want >= 2", pings)
	}
	_ = remConn.Close(websocket.StatusNormalClosure, "done")
	waitSubCount(t, ev, 0, time.Second)
}

type trimSpyBili struct {
	fakeBili
	trimmed atomic.Int32
}

func (s *trimSpyBili) Trim() { s.trimmed.Add(1) }

func TestBiliModeTrimForwardsToService(t *testing.T) {
	spy := &trimSpyBili{}
	m := &biliMode{
		e:           &env{},
		svc:         spy,
		refs:        map[int64]biliRef{1: {aid: 1, cid: 2}},
		details:     newAdaptCache[bili.VideoDetail](4),
		seasons:     newAdaptCache[bili.PGCSeason](4),
		collections: newAdaptCache[Detail](4),
		danmaku:     newAdaptCache[[]bili.Danmaku](4),
		shots:       newAdaptCache[*SeekPreview](4),
		lastReport:  map[int64]time.Time{1: time.Now()},
	}

	m.Trim()

	if spy.trimmed.Load() != 1 {
		t.Fatalf("biliMode.Trim forwarded %d times, want 1", spy.trimmed.Load())
	}
	if len(m.refs) != 0 || len(m.lastReport) != 0 {
		t.Fatalf("biliMode.Trim left refs=%d lastReport=%d", len(m.refs), len(m.lastReport))
	}
}
