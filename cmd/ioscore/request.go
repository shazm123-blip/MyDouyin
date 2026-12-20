//go:build darwin

package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// Allocate the cancellation slot before queueing so cancellation cannot race
// registration. A slot is tied to one core lifetime and released by the caller.
type imageSlot struct {
	ctx    context.Context
	cancel context.CancelFunc
}

var imageSlots sync.Map
var nextImageID atomic.Uint64

//export MyDouyinCoreBeginImage
func MyDouyinCoreBeginImage() C.ulonglong {
	mu.RLock()
	defer mu.RUnlock()
	if running == nil {
		return 0
	}
	ctx, cancel := context.WithCancel(requestContext)
	id := nextImageID.Add(1)
	imageSlots.Store(id, imageSlot{ctx, cancel})
	return C.ulonglong(id)
}

//export MyDouyinCoreCancelImage
func MyDouyinCoreCancelImage(id C.ulonglong) {
	if v, ok := imageSlots.LoadAndDelete(uint64(id)); ok {
		v.(imageSlot).cancel()
	}
}

//export MyDouyinCoreImage
func MyDouyinCoreImage(id C.ulonglong, target, auth *C.char, status, length *C.int) *C.char {
	v, ok := imageSlots.Load(uint64(id))
	if !ok {
		return nil
	}
	return serveRequest(v.(imageSlot).ctx, http.MethodGet, target, auth, nil, 0, status, length)
}

// MyDouyinCoreRequest copies all input before returning. The caller frees the
// response with MyDouyinCoreFreeString, using the explicit size for binary data.
//
//export MyDouyinCoreRequest
func MyDouyinCoreRequest(method, target, auth *C.char, body unsafe.Pointer, size C.int, status, length *C.int) *C.char {
	return serveRequest(nil, C.GoString(method), target, auth, body, size, status, length)
}

type embeddedRecorder struct {
	code   int
	header http.Header
	first  []byte
	multi  bool
	body   bytes.Buffer
}

func newEmbeddedRecorder() *embeddedRecorder {
	return &embeddedRecorder{code: http.StatusOK, header: make(http.Header)}
}

func (r *embeddedRecorder) Header() http.Header { return r.header }
func (r *embeddedRecorder) WriteHeader(code int) {
	if code > 0 {
		r.code = code
	}
}
func (r *embeddedRecorder) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if !r.multi && r.first == nil {
		// Fast path for single-write responses (e.g. writeImage): avoid copying
		// a 50 KiB–2 MiB image slice into an intermediate Go bytes.Buffer.
		r.first = p
		return len(p), nil
	}
	if !r.multi {
		r.multi = true
		r.body.Grow(len(r.first) + len(p))
		_, _ = r.body.Write(r.first)
		r.first = nil
	}
	return r.body.Write(p)
}

func (r *embeddedRecorder) bytes() []byte {
	if !r.multi {
		return r.first
	}
	return r.body.Bytes()
}

func serveRequest(imageCtx context.Context, method string, target, auth *C.char, body unsafe.Pointer, size C.int, status, length *C.int) (out *C.char) {
	defer func() {
		if recover() != nil {
			*status = 500
			out = nil
		}
	}()
	// Register under the lifecycle lock. Stop cancels and drains requests
	// before disposing the core; memory pressure need not wait for network I/O.
	mu.RLock()
	c, parent := running, requestContext
	if c != nil {
		requests.Add(1)
	}
	mu.RUnlock()
	if c == nil {
		return nil
	}
	defer requests.Done()
	if imageCtx != nil {
		if imageCtx.Err() != nil {
			return nil
		}
		parent = imageCtx
	}
	if size < 0 || size > 4<<20 {
		return nil
	}
	raw := C.GoString(target)
	if !strings.HasPrefix(raw, c.APIBaseURL()+"/api/v1/") {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, raw, bytes.NewReader(C.GoBytes(body, size)))
	if err != nil {
		return nil
	}
	if imageCtx != nil {
		if req.URL.Path != "/api/v1/image" {
			return nil
		}
		req.Header.Set("Accept", "image/heic, image/heif, image/webp, image/*;q=0.8")
	}
	req.Header.Set("Authorization", C.GoString(auth))
	req.Header.Set("Content-Type", "application/json")
	res := newEmbeddedRecorder()
	c.ServeEmbedded(res, req)
	if imageCtx != nil && imageCtx.Err() != nil {
		return nil
	}
	payload := res.bytes()
	*status, *length = C.int(res.code), C.int(len(payload))
	return (*C.char)(C.CBytes(payload))
}
