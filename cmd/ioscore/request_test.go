//go:build darwin

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"
)

func TestEmbeddedCancelOnlyDiscardsUndeliveredResponse(t *testing.T) {
	for _, early := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		r := newEmbeddedRecorder()
		discards := 0
		r.OnDiscard(func() { discards++ })
		_, _ = r.Write([]byte(`{"sessionId":"new"}`))
		if early {
			cancel()
		}
		var status, n cInt
		raw := r.response(ctx, &status, &n)
		cancel()
		if raw != nil {
			MyDouyinCoreFreeString(raw)
		}
		if early && (raw != nil || discards != 1) {
			t.Fatalf("canceled before delivery: raw = %p, discards = %d", raw, discards)
		}
		if !early && (raw == nil || discards != 0) {
			t.Fatalf("canceled after delivery: raw = %p, discards = %d", raw, discards)
		}
	}
}

func TestEmbeddedRecorderOwnsWrites(t *testing.T) {
	r := newEmbeddedRecorder()
	p := []byte("first")
	if n, err := r.Write(p); err != nil || n != len(p) {
		t.Fatalf("first write = %d, %v", n, err)
	}
	copy(p, "other")
	if got := string(r.bytes()); got != "first" {
		t.Fatalf("caller reuse changed response to %q", got)
	}
	_, _ = r.Write(nil)
	_, _ = r.Write(p)
	clear(p)
	_, _ = r.WriteImmutable([]byte("last"))
	if got := string(r.bytes()); got != "firstotherlast" {
		t.Fatalf("multi-write response = %q", got)
	}
}

func TestEmbeddedRecorderBorrowsOnlyImmutableImage(t *testing.T) {
	r := newEmbeddedRecorder()
	p := bytes.Repeat([]byte{0xa5}, 2<<20)
	_, _ = r.WriteImmutable(p)
	if got := r.bytes(); len(got) != len(p) || &got[0] != &p[0] {
		t.Fatal("single image incurred an intermediate copy")
	}
	tail := []byte("tail")
	_, _ = r.Write(tail)
	clear(tail)
	got := r.bytes()
	if len(got) != len(p)+4 || !bytes.Equal(got[:len(p)], p) || string(got[len(p):]) != "tail" {
		t.Fatal("ordinary write after an immutable image lost or borrowed bytes")
	}
}

type testBridge struct{ base, auth string }

func startTestBridge(t *testing.T) testBridge {
	t.Helper()
	if info := startCore(t.TempDir(), t.TempDir(), `{"disablePlugins":true}`); running == nil {
		t.Fatalf("start: %s", info)
	}
	t.Cleanup(MyDouyinCoreStop)
	info := running.Info()
	return testBridge{info.APIBaseURL + "/api/v1/", "Bearer " + info.Token}
}

func testCString(s string) *cChar {
	return (*cChar)(unsafe.Pointer(unsafe.SliceData(append([]byte(s), 0))))
}

// Exercise the same pointer/length boundary as the Apple caller. ID zero
// selects the original API without a handle.
func (b testBridge) call(id requestID, method, path, body string) (int, string) {
	m, target, auth := testCString(method), testCString(b.base+path), testCString(b.auth)
	data := unsafe.Pointer(unsafe.StringData(body))
	var status, n cInt
	var raw *cChar
	if id == 0 {
		raw = MyDouyinCoreRequest(m, target, auth, data, cInt(len(body)), &status, &n)
	} else {
		raw = MyDouyinCoreRequestHandle(id, m, target, auth, data, cInt(len(body)), &status, &n)
	}
	if raw == nil {
		return 0, ""
	}
	defer MyDouyinCoreFreeString(raw)
	return int(status), string(unsafe.Slice((*byte)(unsafe.Pointer(raw)), int(n)))
}

func TestEmbeddedConcurrentJSONRequests(t *testing.T) {
	b := startTestBridge(t)
	// Unknown mode IDs are echoed by the real JSON error endpoint, without
	// contacting a provider. Mix legacy and cancellable calls.
	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Go(func() {
			for i := range 64 {
				name := fmt.Sprintf("missing-%02d-%04d", worker, i)
				var id requestID
				if worker%2 != 0 {
					id = MyDouyinCoreBeginRequest()
					if id == 0 {
						t.Error("missing handle")
						return
					}
				}
				status, raw := b.call(id, http.MethodGet, "modes/"+name+"/channels", "")
				MyDouyinCoreCancelRequest(id)
				var response struct{ Error struct{ Message string } }
				if status != http.StatusNotFound || json.Unmarshal([]byte(raw), &response) != nil || !strings.HasSuffix(response.Error.Message, name) {
					t.Errorf("request %s: HTTP %d, %q", name, status, raw)
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestEmbeddedQueuedRequestCancelAndStop(t *testing.T) {
	b := startTestBridge(t)
	queued, other, img := MyDouyinCoreBeginRequest(), MyDouyinCoreBeginRequest(), MyDouyinCoreBeginImage()
	if queued == 0 || other == 0 || img == 0 || queued == other || queued == img || other == img {
		t.Fatal("invalid handle identities")
	}
	MyDouyinCoreCancelRequest(queued)
	MyDouyinCoreCancelRequest(queued)
	if status, _ := b.call(queued, http.MethodPut, "webdav", `{"user":"canceled"}`); status != 0 {
		t.Fatalf("queued call returned HTTP %d after cancellation", status)
	}
	if status, body := b.call(other, http.MethodGet, "webdav", ""); status != http.StatusOK || strings.Contains(body, "canceled") {
		t.Fatalf("unexpected sibling response: HTTP %d, %q", status, body)
	}
	if status, _ := b.call(img, http.MethodGet, "health", ""); status != 0 {
		t.Fatalf("image handle accepted by general API: HTTP %d", status)
	}
	pending := MyDouyinCoreBeginRequest()
	slot, ok := requestSlots.Load(uint64(pending))
	if !ok {
		t.Fatal("missing queued request")
	}
	MyDouyinCoreStop()
	if slot.(requestSlot).ctx.Err() == nil || MyDouyinCoreBeginRequest() != 0 {
		t.Fatal("stopped core retained an active request context or accepted a new handle")
	}
	requestSlots.Range(func(_, _ any) bool {
		t.Error("stopped core retained a request handle")
		return false
	})
	b = startTestBridge(t)
	if status, _ := b.call(pending, http.MethodGet, "health", ""); status != 0 {
		t.Fatalf("old handle crossed a restart: HTTP %d", status)
	}
}

func TestEmbeddedCancelInFlightRequest(t *testing.T) {
	b := startTestBridge(t)
	started, canceled, unblock := make(chan struct{}), make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		select {
		case <-r.Context().Done():
			close(canceled)
		case <-unblock:
		}
	}))
	defer upstream.Close()
	defer close(unblock)
	if status, msg := b.call(0, http.MethodPut, "webdav", fmt.Sprintf(`{"url":%q}`, upstream.URL)); status != http.StatusOK {
		t.Fatalf("configure local upstream: HTTP %d, %s", status, msg)
	}
	id := MyDouyinCoreBeginRequest()
	if id == 0 {
		t.Fatal("missing request handle")
	}
	defer MyDouyinCoreCancelRequest(id)
	done := make(chan int, 1)
	go func() {
		status, _ := b.call(id, http.MethodPost, "webdav/test", "{}")
		done <- status
	}()
	select {
	case <-started:
	case status := <-done:
		t.Fatalf("call returned HTTP %d before contacting upstream", status)
	case <-time.After(5 * time.Second):
		t.Fatal("call did not reach upstream")
	}
	MyDouyinCoreCancelRequest(id)
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream request outlived cancellation")
	}
	select {
	case status := <-done:
		if status != 0 {
			t.Fatalf("canceled call returned HTTP %d", status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled bridge call did not return")
	}
}
