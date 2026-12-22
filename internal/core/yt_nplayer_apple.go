//go:build !tvcore && darwin && cgo

package core

/*
#cgo LDFLAGS: -framework JavaScriptCore
#include <JavaScriptCore/JavaScriptCore.h>
#include <stdlib.h>

typedef struct {
    JSGlobalContextRef ctx;
    JSObjectRef fn;
} jsc_player;

static char* jsc_copy_string(JSContextRef ctx, JSValueRef val) {
    JSStringRef s = JSValueToStringCopy(ctx, val, NULL);
    if (!s) return NULL;
    size_t cap = JSStringGetMaximumUTF8CStringSize(s);
    char* buf = (char*)malloc(cap);
    if (buf) {
        JSStringGetUTF8CString(s, buf, cap);
    }
    JSStringRelease(s);
    return buf;
}

static jsc_player* jsc_compile_player(const char* source, char** err_out) {
    JSGlobalContextRef ctx = JSGlobalContextCreate(NULL);
    if (!ctx) {
        *err_out = strdup("failed to create JavaScriptCore context");
        return NULL;
    }
    JSStringRef src = JSStringCreateWithUTF8CString(source);
    JSStringRef url = JSStringCreateWithUTF8CString("base.js");
    JSValueRef exc = NULL;
    JSValueRef res = JSEvaluateScript(ctx, src, NULL, url, 1, &exc);
    JSStringRelease(src);
    JSStringRelease(url);
    if (exc != NULL || res == NULL) {
        *err_out = exc ? jsc_copy_string(ctx, exc) : strdup("empty script result");
        JSGlobalContextRelease(ctx);
        return NULL;
    }
    JSObjectRef fn = JSValueToObject(ctx, res, &exc);
    if (exc != NULL || fn == NULL || !JSObjectIsFunction(ctx, fn)) {
        *err_out = exc ? jsc_copy_string(ctx, exc) : strdup("result is not a function");
        JSGlobalContextRelease(ctx);
        return NULL;
    }
    JSValueProtect(ctx, fn);
    jsc_player* p = (jsc_player*)malloc(sizeof(jsc_player));
    if (!p) {
        *err_out = strdup("out of memory allocating JavaScriptCore player");
        JSValueUnprotect(ctx, fn);
        JSGlobalContextRelease(ctx);
        return NULL;
    }
    p->ctx = ctx;
    p->fn = fn;
    return p;
}

static char* jsc_call_player(jsc_player* p, const char* arg_utf8, char** err_out) {
    if (!p || !p->ctx || !p->fn) {
        *err_out = strdup("uninitialized JavaScriptCore player");
        return NULL;
    }
    JSStringRef argStr = JSStringCreateWithUTF8CString(arg_utf8);
    JSValueRef arg = JSValueMakeString(p->ctx, argStr);
    JSStringRelease(argStr);
    JSValueRef exc = NULL;
    JSValueRef res = JSObjectCallAsFunction(p->ctx, p->fn, NULL, 1, &arg, &exc);
    if (exc != NULL || res == NULL) {
        *err_out = exc ? jsc_copy_string(p->ctx, exc) : strdup("function call failed");
        return NULL;
    }
    if (!JSValueIsString(p->ctx, res)) {
        return strdup("");
    }
    return jsc_copy_string(p->ctx, res);
}

static void jsc_free_player(jsc_player* p) {
    if (!p) return;
    if (p->ctx) {
        if (p->fn) {
            JSValueUnprotect(p->ctx, p->fn);
        }
        JSGlobalContextRelease(p->ctx);
    }
    free(p);
}
*/
import "C"

import (
	"context"
	"fmt"
	"unsafe"
)

// ytNPlayer evaluates YouTube's base.js n-parameter solver using Apple's
// built-in JavaScriptCore.framework on iOS/iPadOS/macOS, avoiding bundling
// a multi-megabyte pure-Go JS VM in the Apple binary.
type ytNPlayer struct {
	url string
	jsc *C.jsc_player
}

func compileYTNPlayer(ctx context.Context, jsURL, source string) (ytNPlayer, error) {
	if err := ctx.Err(); err != nil {
		return ytNPlayer{}, err
	}
	csrc := C.CString(source)
	defer C.free(unsafe.Pointer(csrc))
	var cerr *C.char
	p := C.jsc_compile_player(csrc, &cerr)
	if p == nil {
		msg := "unknown JavaScriptCore error"
		if cerr != nil {
			msg = C.GoString(cerr)
			C.free(unsafe.Pointer(cerr))
		}
		return ytNPlayer{}, fmt.Errorf("初始化 base.js 签名器失败：%s", msg)
	}
	return ytNPlayer{url: jsURL, jsc: p}, nil
}

func (p *ytNPlayer) call(ctx context.Context, origN string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if p.jsc == nil {
		return "", fmt.Errorf("求解 n 参数失败：签名器未就绪")
	}
	carg := C.CString(origN)
	defer C.free(unsafe.Pointer(carg))
	var cerr *C.char
	cres := C.jsc_call_player(p.jsc, carg, &cerr)
	if cres == nil {
		msg := "unknown JavaScriptCore error"
		if cerr != nil {
			msg = C.GoString(cerr)
			C.free(unsafe.Pointer(cerr))
		}
		p.trim()
		return "", fmt.Errorf("求解 n 参数失败：%s", msg)
	}
	defer C.free(unsafe.Pointer(cres))
	return C.GoString(cres), nil
}

func (p *ytNPlayer) trim() {
	if p.jsc != nil {
		C.jsc_free_player(p.jsc)
	}
	*p = ytNPlayer{}
}
