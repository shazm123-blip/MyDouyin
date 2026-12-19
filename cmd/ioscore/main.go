//go:build darwin

// The CA store an app may read on iOS varies by sandbox: Go's HTTPS clients
// verify against the bundled roots when the system ones fail.
//go:debug x509usefallbackroots=1

// Command ioscore is libmydouyin_core.a, the Apple apps' (iOS, iPadOS and
// Apple Silicon macOS) Go core: C functions start, stop and trim
// internal/core in the app's process. Build it with scripts/build-apple-core.sh
// (-buildmode=c-archive), which wraps it in MyDouyinCore.xcframework with the
// header mydouyin_core.h.
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"unsafe"

	"douyin/internal/core"
	"douyin/internal/privacy"

	_ "golang.org/x/crypto/x509roots/fallback" // Registers the CA bundle used by Go HTTPS clients.
)

func init() {
	log.SetOutput(privacy.LogWriter{Out: os.Stderr})
}

var (
	mu             sync.RWMutex
	running        *core.Core
	requests       sync.WaitGroup
	requestContext context.Context
	stopRequests   context.CancelFunc
)

func infoJSON(info core.Info) string {
	b, _ := json.Marshal(info)
	return string(b)
}

// MyDouyinCoreStart starts the core once and returns its core.Info as JSON,
// in a C string the caller frees with MyDouyinCoreFreeString.
//
//export MyDouyinCoreStart
func MyDouyinCoreStart(dataDir, cacheDir, configJSON *C.char) *C.char {
	return C.CString(startCore(C.GoString(dataDir), C.GoString(cacheDir), C.GoString(configJSON)))
}

func startCore(dataDir, cacheDir, configJSON string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = infoJSON(core.Info{Error: fmt.Sprint("core panic: ", r)})
		}
	}()
	mu.Lock()
	defer mu.Unlock()
	if running != nil {
		return infoJSON(running.Info())
	}
	// A panic in any goroutine or a fatal signal kills the app's process,
	// past the recover above: the app can show this file on its next start.
	if err := os.MkdirAll(dataDir, 0o700); err == nil {
		if f, err := os.OpenFile(filepath.Join(dataDir, "crash.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err == nil {
			_ = debug.SetCrashOutput(f, debug.CrashOptions{})
			f.Close() // SetCrashOutput keeps its own descriptor
			debug.SetTraceback("all")
		}
	}
	var cfg core.Config
	if strings.TrimSpace(configJSON) != "" {
		if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
			return infoJSON(core.Info{Error: "configJson: " + err.Error()})
		}
	}
	// Never overwrite the host Apple app's HOME / XDG_* environment variables.
	cfg.PreserveEnv = true
	// Let SetMemoryLimit throttle GC dynamically under pressure instead of running
	// aggressive mark-sweep cycles at low RSS.
	debug.SetGCPercent(100)
	if runtime.GOOS == "ios" {
		debug.SetMemoryLimit(96 << 20)
	} else {
		debug.SetMemoryLimit(192 << 20)
	}
	c, err := core.Start(dataDir, cacheDir, cfg)
	if err != nil {
		return infoJSON(core.Info{Error: err.Error()})
	}
	requestContext, stopRequests = context.WithCancel(context.Background())
	running = c
	return infoJSON(c.Info())
}

//export MyDouyinCoreStop
func MyDouyinCoreStop() {
	mu.Lock()
	defer mu.Unlock()
	if running != nil {
		stopRequests()
		// Invalidate queued image handles even if their Swift owner hasn't
		// resumed yet. BeginImage cannot register a new handle under this lock.
		imageSlots.Clear()
		requests.Wait()
		running.Stop()
		running = nil
	}
}

//export MyDouyinCoreTrim
func MyDouyinCoreTrim(level C.int) {
	mu.RLock()
	defer mu.RUnlock()
	c := running
	if c != nil {
		c.Trim(int(level))
	} else {
		debug.FreeOSMemory()
	}
}

//export MyDouyinCoreSuspend
func MyDouyinCoreSuspend() {
	mu.RLock()
	defer mu.RUnlock()
	c := running
	if c != nil {
		c.Suspend()
	}
}

// MyDouyinCoreResume recovers the running core after iOS background suspension
// and returns its updated core.Info as JSON, in a C string the caller frees
// with MyDouyinCoreFreeString.
//
//export MyDouyinCoreResume
func MyDouyinCoreResume() *C.char {
	return C.CString(resumeCore())
}

func resumeCore() (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = infoJSON(core.Info{Error: fmt.Sprint("core panic: ", r)})
		}
	}()
	mu.RLock()
	defer mu.RUnlock()
	c := running
	if c == nil {
		return infoJSON(core.Info{Error: "core not running"})
	}
	return infoJSON(c.Resume())
}

//export MyDouyinCoreFreeString
func MyDouyinCoreFreeString(s *C.char) {
	C.free(unsafe.Pointer(s))
}

func main() {}
