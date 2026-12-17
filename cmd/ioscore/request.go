//go:build darwin && coreheadless

package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"
	"unsafe"
)

// MyDouyinCoreRequest copies all input before returning. The caller frees the
// response with MyDouyinCoreFreeString, using the explicit size for binary data.
//
//export MyDouyinCoreRequest
func MyDouyinCoreRequest(method, target, auth *C.char, body unsafe.Pointer, size C.int, status, length *C.int) (out *C.char) {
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
	if size < 0 || size > 4<<20 {
		return nil
	}
	raw := C.GoString(target)
	if !strings.HasPrefix(raw, c.Info().APIBaseURL+"/api/v1/") {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, C.GoString(method), raw, bytes.NewReader(C.GoBytes(body, size)))
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", C.GoString(auth))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	c.ServeEmbedded(res, req)
	*status, *length = C.int(res.Code), C.int(res.Body.Len())
	return (*C.char)(C.CBytes(res.Body.Bytes()))
}
