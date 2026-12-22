package core

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseValidPNGRejectsOverflowChunkLength(t *testing.T) {
	// Valid PNG signature + 13-byte IHDR + second chunk with 0x7FFFFFF0 length
	// (would overflow int32 pos+12+chunkLen negative on 32-bit ARMv7).
	var buf bytes.Buffer
	buf.WriteString("\x89PNG\r\n\x1a\n")
	// IHDR chunk (length 13, 1x1)
	_ = binary.Write(&buf, binary.BigEndian, uint32(13))
	buf.WriteString("IHDR")
	_ = binary.Write(&buf, binary.BigEndian, uint32(1))
	_ = binary.Write(&buf, binary.BigEndian, uint32(1))
	buf.Write([]byte{8, 2, 0, 0, 0})
	_ = binary.Write(&buf, binary.BigEndian, uint32(0)) // CRC
	// Malicious second chunk: length = 0x7FFFFFF0
	_ = binary.Write(&buf, binary.BigEndian, uint32(0x7FFFFFF0))
	buf.WriteString("IDAT")
	_ = binary.Write(&buf, binary.BigEndian, uint32(0))

	if _, _, ok := parseValidPNG(buf.Bytes()); ok {
		t.Fatal("expected parseValidPNG to reject overflow chunk length")
	}
}

func TestImageAdapterRedirectsAndUnproxiedDNSRebindingBlocked(t *testing.T) {
	t.Cleanup(func() {
		syncImageProxy("")
		closeIdleImageConnections()
	})
	c := startCore(t, Config{})

	var secretHits atomic.Int32
	secretSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secretHits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nsecret"))
	}))
	t.Cleanup(secretSrv.Close)

	public := netip.MustParseAddr("127.0.0.1")
	swap(t, &imageAddrOK, func(a netip.Addr, lan bool) bool {
		return a == public
	})
	swap(t, &imageLookup, func(_ context.Context, _, host string) ([]netip.Addr, error) {
		if host == "cdn.example" {
			return []netip.Addr{public}, nil
		}
		return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
	})

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	t.Cleanup(origin.Close)
	originPort := origin.URL[strings.LastIndexByte(origin.URL, ':'):]

	// Real adapters (hongguo, youtube, and on non-applecore renren/tvbox)
	// must reject redirects to metadata endpoints.
	modes := []Mode{ModeHongguo, ModeYouTube}
	if !testingAppleCore {
		modes = append(modes, ModeRenren, ModeTVBox)
	}
	for _, m := range modes {
		code, body := imageStatus(t, c, m, "http://cdn.example"+originPort+"/cover.jpg")
		if code != http.StatusBadRequest {
			t.Fatalf("mode %s redirect to metadata: got HTTP %d %q, want 400", m, code, body)
		}
	}

	// Unproxied overseas mode (YouTube with no proxy configured) AND Bilibili
	// must pin checked DNS at dial time and reject DNS rebinding.
	swap(t, &imageAddrOK, func(a netip.Addr, lan bool) bool {
		return a == netip.MustParseAddr("203.0.113.9")
	})
	secretPort := secretSrv.URL[strings.LastIndexByte(secretSrv.URL, ':'):]
	for _, m := range []Mode{ModeYouTube, ModeBili} {
		fakeImageDNS(t, "203.0.113.9", "127.0.0.1")
		code, body := imageStatus(t, c, m, "http://rebind-"+string(m)+".example"+secretPort+"/cover.jpg")
		if code != http.StatusBadRequest {
			t.Fatalf("mode %s DNS rebinding: got HTTP %d %q, want 400", m, code, body)
		}
	}
	if secretHits.Load() != 0 {
		t.Fatalf("secret server was fetched %d times", secretHits.Load())
	}
}
