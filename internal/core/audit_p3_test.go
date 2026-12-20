package core

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestUsingModesSkipsBodyReadForEmptyGETAndReplaysPOST(t *testing.T) {
	c := &Core{}

	var called bool
	getEP := c.usingModes(func(r *http.Request) (any, error) {
		called = true
		return "ok", nil
	})
	req := httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/modes", nil)
	if res, err := getEP(req); err != nil || res != "ok" || !called {
		t.Fatalf("GET usingModes failed: res=%v err=%v called=%v", res, err, called)
	}

	var gotBody string
	postEP := c.usingModes(func(r *http.Request) (any, error) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		gotBody = string(b)
		return "posted", nil
	})
	postReq := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/play", bytes.NewBufferString(`{"id":"123"}`))
	if res, err := postEP(postReq); err != nil || res != "posted" || gotBody != `{"id":"123"}` {
		t.Fatalf("POST usingModes failed: res=%v err=%v body=%q", res, err, gotBody)
	}
}

func TestSettingsStoreConcurrentAtomicWrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tv-settings.json")
	st := openSettings(path)

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := range 16 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			payload, _ := json.Marshal(map[string]any{"cacheMiB": 512 + idx*64})
			_, _, err := st.Patch(payload)
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent settings write failed: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read persisted settings: %v", err)
	}
	var parsed Settings
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("persisted settings JSON corrupt: %v", err)
	}
	if parsed.CacheMiB < 512 {
		t.Fatalf("unexpected CacheMiB=%d", parsed.CacheMiB)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("leftover temp file after atomic write: %s", e.Name())
		}
	}
}

func TestDownloadClientHasBoundedTimeouts(t *testing.T) {
	tr, ok := downloadClient.Transport.(*http.Transport)
	if !ok || tr == nil {
		t.Fatalf("downloadClient.Transport is not *http.Transport")
	}
	if tr.DialContext == nil {
		t.Fatal("downloadClient.Transport missing DialContext timeout")
	}
	if tr.TLSHandshakeTimeout <= 0 {
		t.Fatalf("downloadClient.Transport missing TLSHandshakeTimeout: %v", tr.TLSHandshakeTimeout)
	}
	if tr.ResponseHeaderTimeout <= 0 {
		t.Fatalf("downloadClient.Transport missing ResponseHeaderTimeout: %v", tr.ResponseHeaderTimeout)
	}
}
