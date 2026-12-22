//go:build darwin

package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// Name the ABI types for callers within this package (Go test files cannot
// import C directly).
type (
	requestID = C.ulonglong
	cChar     = C.char
	cInt      = C.int
)

// Allocate the cancellation slot before queueing so cancellation cannot race
// registration. A slot is tied to one core lifetime and released by the caller.
type requestSlot struct {
	ctx    context.Context
	cancel context.CancelFunc
}

// Keep image-only handles separate from general API requests. IDs are unique
// across both registries and are not reused when the core restarts.
type imageSlot = requestSlot

var imageSlots, requestSlots sync.Map
var nextRequestID atomic.Uint64

func beginSlot(slots *sync.Map) requestID {
	mu.RLock()
	defer mu.RUnlock()
	if running == nil {
		return 0
	}
	ctx, cancel := context.WithCancel(requestContext)
	id := nextRequestID.Add(1)
	slots.Store(id, requestSlot{ctx, cancel})
	return C.ulonglong(id)
}

func cancelSlot(slots *sync.Map, id requestID) {
	if v, ok := slots.LoadAndDelete(uint64(id)); ok {
		v.(requestSlot).cancel()
	}
}

//export MyDouyinCoreBeginImage
func MyDouyinCoreBeginImage() C.ulonglong {
	return beginSlot(&imageSlots)
}

//export MyDouyinCoreCancelImage
func MyDouyinCoreCancelImage(id C.ulonglong) {
	cancelSlot(&imageSlots, id)
}

//export MyDouyinCoreImage
func MyDouyinCoreImage(id C.ulonglong, target, auth *C.char, status, length *C.int) *C.char {
	v, ok := imageSlots.Load(uint64(id))
	if !ok {
		return nil
	}
	return serveRequest(v.(imageSlot).ctx, true, http.MethodGet, target, auth, nil, 0, status, length)
}

// MyDouyinCoreBeginRequest reserves a handle before queueing. The caller must
// call MyDouyinCoreCancelRequest on completion, including success.
//
//export MyDouyinCoreBeginRequest
func MyDouyinCoreBeginRequest() C.ulonglong {
	return beginSlot(&requestSlots)
}

//export MyDouyinCoreCancelRequest
func MyDouyinCoreCancelRequest(id C.ulonglong) {
	cancelSlot(&requestSlots, id)
}

//export MyDouyinCoreRequestHandle
func MyDouyinCoreRequestHandle(id C.ulonglong, method, target, auth *C.char, body unsafe.Pointer, size C.int, status, length *C.int) *C.char {
	v, ok := requestSlots.Load(uint64(id))
	if !ok {
		return nil
	}
	return serveRequest(v.(requestSlot).ctx, false, C.GoString(method), target, auth, body, size, status, length)
}

// MyDouyinCoreRequest copies all input before returning. The caller frees the
// response with MyDouyinCoreFreeString, using the explicit size for binary data.
//
//export MyDouyinCoreRequest
func MyDouyinCoreRequest(method, target, auth *C.char, body unsafe.Pointer, size C.int, status, length *C.int) *C.char {
	return serveRequest(nil, false, C.GoString(method), target, auth, body, size, status, length)
}

const maxPooledEmbeddedBuf = 256 << 10

var embeddedBufPool = sync.Pool{
	New: func() any { return new(bytes.Buffer) },
}

type embeddedRecorder struct {
	code      int
	header    http.Header
	immutable []byte
	body      *bytes.Buffer
	discard   func()
}

func newEmbeddedRecorder() *embeddedRecorder {
	buf := embeddedBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	return &embeddedRecorder{code: http.StatusOK, header: make(http.Header), body: buf}
}

func (r *embeddedRecorder) release() {
	if r.body == nil {
		return
	}
	if r.body.Cap() <= maxPooledEmbeddedBuf {
		r.body.Reset()
		embeddedBufPool.Put(r.body)
	}
	r.body = nil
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
	if r.immutable != nil {
		r.body.Grow(len(r.immutable) + len(p))
		_, _ = r.body.Write(r.immutable)
		r.immutable = nil
	}
	// Ordinary writers (notably json.Encoder) may reuse p immediately.
	return r.body.Write(p)
}

// WriteImmutable borrows a single image until C.CBytes copies the response.
func (r *embeddedRecorder) WriteImmutable(p []byte) (int, error) {
	if r.immutable == nil && r.body.Len() == 0 && len(p) > 0 {
		r.immutable = p
		return len(p), nil
	}
	return r.Write(p)
}

// OnDiscard runs only if cancellation prevents handing the response to C.
// The caller also cancels its slot after success, when it owns the session.
func (r *embeddedRecorder) OnDiscard(f func()) { r.discard = f }

func (r *embeddedRecorder) bytes() []byte {
	if r.immutable != nil {
		return r.immutable
	}
	return r.body.Bytes()
}

func (r *embeddedRecorder) response(slotCtx context.Context, status, length *cInt) *cChar {
	if slotCtx != nil && slotCtx.Err() != nil {
		if r.discard != nil {
			r.discard()
		}
		return nil
	}
	payload := r.bytes()
	*status, *length = C.int(r.code), C.int(len(payload))
	return (*C.char)(C.CBytes(payload))
}

func serveRequest(slotCtx context.Context, imageOnly bool, method string, target, auth *cChar, body unsafe.Pointer, size cInt, status, length *cInt) (out *cChar) {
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
	if slotCtx != nil {
		if slotCtx.Err() != nil {
			return nil
		}
		parent = slotCtx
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
	var reqBody io.Reader = http.NoBody
	if size > 0 && body != nil {
		reqBody = bytes.NewReader(C.GoBytes(body, size))
	}
	req, err := http.NewRequestWithContext(ctx, method, raw, reqBody)
	if err != nil {
		return nil
	}
	if imageOnly {
		if req.URL.Path != "/api/v1/image" {
			return nil
		}
		req.Header.Set("Accept", "image/heic, image/heif, image/webp, image/*;q=0.8")
	}
	req.Header.Set("Authorization", C.GoString(auth))
	req.Header.Set("Content-Type", "application/json")
	if ctx.Err() != nil {
		return nil
	}
	res := newEmbeddedRecorder()
	defer res.release()
	c.ServeEmbedded(res, req)
	return res.response(slotCtx, status, length)
}
