package companion

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/iotest"
)

// A port arriving one byte per read is granted whole, never cut short.
func TestGrantScannerGrantsPortsSplitAcrossReads(t *testing.T) {
	var got []string
	g := &grantScanner{
		ReadCloser: io.NopCloser(iotest.OneByteReader(strings.NewReader(`{"url":"http://127.0.0.1:19979/chunk","sub":"http:\/\/localhost:9978"}`))),
		left:       maxGrantScan,
		grant:      func(p string) { got = append(got, p) },
	}
	if _, err := io.ReadAll(g); err != nil {
		t.Fatal(err)
	}
	for _, p := range got {
		if p != "19979" && p != "9978" {
			t.Fatalf("granted %q (all: %v)", p, got)
		}
	}
	if !strings.Contains(strings.Join(got, ","), "19979") || !strings.Contains(strings.Join(got, ","), "9978") {
		t.Fatalf("granted %v, want 19979 and 9978", got)
	}
}

// A relative redirect from a relayed loopback service comes back absolute on
// that service, so the TV relays it again.
func TestLoopbackRelayMakesRelativeRedirectsAbsolute(t *testing.T) {
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/real.m3u8?t=1", http.StatusFound)
	}))
	defer media.Close()
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"url":"`+media.URL+`/play"}`)
	}))
	defer engine.Close()
	_, c := startPair(t, Handlers{EngineURL: func(context.Context) (string, error) { return engine.URL, nil }})
	resp, err := http.Get(c.EngineURL() + "/spider/call")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	mu, _ := url.Parse(media.URL)
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err = noFollow.Get(c.EngineURL() + "/" + LoopbackSegment + "/" + mu.Port() + "/play")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if want := media.URL + "/real.m3u8?t=1"; resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != want {
		t.Fatalf("relayed redirect = %d %q, want 302 %q", resp.StatusCode, resp.Header.Get("Location"), want)
	}
}

// Local engine and relayed playlist requests ask for identity encoding so
// grantScanner always inspects plain text even when the TV sends Accept-Encoding: gzip.
func TestLoopbackRelayGrantsPortWhenClientAcceptsGzip(t *testing.T) {
	writeMaybeGzip := func(w http.ResponseWriter, r *http.Request, ct, body string) {
		w.Header().Set("Content-Type", ct)
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			io.WriteString(gz, body)
			gz.Close()
			return
		}
		io.WriteString(w, body)
	}

	segment := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))
	defer segment.Close()
	playlist := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeMaybeGzip(w, r, "application/vnd.apple.mpegurl", "#EXTM3U\n"+segment.URL+"/seg.ts\n")
	}))
	defer playlist.Close()
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeMaybeGzip(w, r, "application/json", `{"url":"`+playlist.URL+`/index.m3u8"}`)
	}))
	defer engine.Close()

	_, c := startPair(t, Handlers{EngineURL: func(context.Context) (string, error) { return engine.URL, nil }})
	get := func(raw string) int {
		req, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept-Encoding", "gzip")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := get(c.EngineURL() + "/spider/call"); code != http.StatusOK {
		t.Fatalf("engine status = %d, want 200", code)
	}
	pu, _ := url.Parse(playlist.URL)
	if code := get(c.EngineURL() + "/" + LoopbackSegment + "/" + pu.Port() + "/index.m3u8"); code != http.StatusOK {
		t.Fatalf("playlist relay status = %d, want 200", code)
	}
	su, _ := url.Parse(segment.URL)
	if code := get(c.EngineURL() + "/" + LoopbackSegment + "/" + su.Port() + "/seg.ts"); code != http.StatusOK {
		t.Fatalf("segment relay status = %d, want 200", code)
	}
}

func TestLoopbackRelayDeniesPrivilegedOwnAndDeniedPorts(t *testing.T) {
	admin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "admin-secret")
	}))
	defer admin.Close()
	adminURL, _ := url.Parse(admin.URL)
	var adminPort int
	for _, ch := range adminURL.Port() {
		adminPort = adminPort*10 + int(ch-'0')
	}

	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"admin":"`+admin.URL+`/admin","priv":"http://127.0.0.1:22/"}`)
	}))
	defer engine.Close()

	s, c := startPair(t, Handlers{EngineURL: func(context.Context) (string, error) { return engine.URL, nil }})
	s.DenyLoopbackPort(adminPort)

	// Trigger grant scan through engine call.
	resp, err := http.Get(c.EngineURL() + "/spider/call")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	for _, port := range []string{"22", "80", adminURL.Port(), urlPort(s.Port())} {
		r, err := http.Get(c.EngineURL() + "/" + LoopbackSegment + "/" + port + "/probe")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("relay to denied port %s = %d (%q), want 403", port, r.StatusCode, string(body))
		}
	}

	// Verify per-device grant cap evicts oldest entries.
	for p := 20000; p < 20000+maxLoopbackGrantsPerDevice+10; p++ {
		s.grantPort("dev1", urlPort(p))
	}
	s.mu.Lock()
	got := len(s.grants["dev1"])
	s.mu.Unlock()
	if got > maxLoopbackGrantsPerDevice {
		t.Fatalf("grants len = %d, want <= %d", got, maxLoopbackGrantsPerDevice)
	}
}

func urlPort(port int) string {
	if port == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for port > 0 {
		i--
		buf[i] = byte('0' + port%10)
		port /= 10
	}
	return string(buf[i:])
}
