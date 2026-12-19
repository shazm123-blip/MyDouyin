package plugin

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginAllowedHostsRejectsWildcardAndPrivateHosts(t *testing.T) {
	m := Manifest{
		ID: "sec-test",
		Network: NetworkPolicy{
			BaseURL:      "https://api.example.com",
			AllowedHosts: []string{"*", "127.0.0.1", "localhost", "169.254.169.254", "cdn.example.com"},
		},
	}
	h, err := newPluginNetHost(m, RuntimeConfig{Direct: true}, nil)
	if err != nil {
		t.Fatalf("newPluginNetHost: %v", err)
	}
	defer h.close()

	for _, raw := range []string{
		"https://evil.example.org/data",
		"http://127.0.0.1:43221/admin",
		"http://localhost:8080/",
		"http://169.254.169.254/latest/meta-data/",
	} {
		req, _ := http.NewRequest(http.MethodGet, raw, nil)
		if err := h.allowRequest(req); err == nil {
			t.Errorf("expected allowRequest to reject %s", raw)
		}
	}
	for _, raw := range []string{
		"https://api.example.com/v1/feed",
		"https://cdn.example.com/img.jpg",
	} {
		req, _ := http.NewRequest(http.MethodGet, raw, nil)
		if err := h.allowRequest(req); err != nil {
			t.Errorf("expected allowRequest to accept %s: %v", raw, err)
		}
	}

	// All disallowed hosts with empty base URL must fail closed.
	m2 := Manifest{
		ID:      "sec-test-closed",
		Network: NetworkPolicy{AllowedHosts: []string{"*", "127.0.0.1"}},
	}
	h2, err := newPluginNetHost(m2, RuntimeConfig{Direct: true}, nil)
	if err != nil {
		t.Fatalf("newPluginNetHost fail-closed: %v", err)
	}
	defer h2.close()
	req, _ := http.NewRequest(http.MethodGet, "https://example.com/", nil)
	if err := h2.allowRequest(req); err == nil {
		t.Fatal("expected fail-closed allowRequest when all declared hosts were rejected")
	}
}

func TestPluginMediaClientBlocksRedirectToLoopback(t *testing.T) {
	priv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("secret"))
	}))
	defer priv.Close()

	m := Manifest{
		ID:      "media-redir",
		Network: NetworkPolicy{BaseURL: "https://cdn.example.com"},
	}
	h, err := newPluginNetHost(m, RuntimeConfig{Direct: true}, nil)
	if err != nil {
		t.Fatalf("newPluginNetHost: %v", err)
	}
	defer h.close()

	prev, _ := http.NewRequest(http.MethodGet, "https://cdn.example.com/video.mp4", nil)
	next, _ := http.NewRequest(http.MethodGet, priv.URL+"/secret", nil)
	if err := h.mediaClient.CheckRedirect(next, []*http.Request{prev}); err == nil {
		t.Fatal("expected mediaClient.CheckRedirect to block loopback redirect")
	}
	if err := h.client.CheckRedirect(next, []*http.Request{prev}); err == nil {
		t.Fatal("expected client.CheckRedirect to block loopback redirect")
	}
}

func TestPluginKVSetEnforcesBounds(t *testing.T) {
	s := &scriptInstance{kv: map[string]string{}}
	if err := s.kvSet("big", strings.Repeat("x", maxPluginKVValueBytes+1)); err == nil {
		t.Fatal("expected error for oversized KV value")
	}
	for i := 0; i < maxPluginKVKeys; i++ {
		if err := s.kvSet(fmt.Sprintf("k%d", i), "v"); err != nil {
			t.Fatalf("unexpected error at key %d: %v", i, err)
		}
	}
	if err := s.kvSet("overflow", "v"); err == nil {
		t.Fatal("expected error exceeding maxPluginKVKeys")
	}
	// Updating an existing key remains allowed while under total byte cap.
	if err := s.kvSet("k0", "v2"); err != nil {
		t.Fatalf("updating existing key failed: %v", err)
	}

	s2 := &scriptInstance{kv: map[string]string{}}
	chunk := strings.Repeat("a", maxPluginKVValueBytes)
	limit := maxPluginKVTotalBytes / maxPluginKVValueBytes
	for i := 0; i < limit; i++ {
		if err := s2.kvSet(fmt.Sprintf("b%d", i), chunk); err != nil && i < limit-1 {
			t.Fatalf("unexpected total cap error at %d: %v", i, err)
		}
	}
	if err := s2.kvSet("extra", chunk); err == nil {
		t.Fatal("expected error exceeding maxPluginKVTotalBytes")
	}
}

func TestBundleRejectsZipBombFileCountAndSymlinks(t *testing.T) {
	// 1. Zip exceeding cumulative total decompressed bytes.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("manifest.json")
	_, _ = w.Write([]byte(`{"id":"bomb"}`))
	zero := bytes.Repeat([]byte("0"), maxBundleFileBytes)
	for i := 0; i < (maxBundleTotalBytes/maxBundleFileBytes)+1; i++ {
		fw, err := zw.Create(fmt.Sprintf("blob_%d.bin", i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(zero); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := BundleFromZipBytes(buf.Bytes()); err == nil {
		t.Fatal("expected zip bomb exceeding maxBundleTotalBytes to be rejected")
	}

	// 2. Zip exceeding maxBundleFiles.
	buf.Reset()
	zw = zip.NewWriter(&buf)
	w, _ = zw.Create("manifest.json")
	_, _ = w.Write([]byte(`{"id":"many"}`))
	for i := 0; i <= maxBundleFiles; i++ {
		fw, _ := zw.Create(fmt.Sprintf("f_%d.txt", i))
		_, _ = fw.Write([]byte("x"))
	}
	_ = zw.Close()
	if _, err := BundleFromZipBytes(buf.Bytes()); err == nil {
		t.Fatal("expected zip exceeding maxBundleFiles to be rejected")
	}

	// 3. Directory containing symlink.
	dir := t.TempDir()
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"id":"symtest"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "leak.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := bundleFromDir(dir); err == nil {
		t.Fatal("expected bundleFromDir to reject symlink")
	}
}
