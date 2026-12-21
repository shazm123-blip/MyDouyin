//go:build !applecore && !tvcore

package core

import (
	"context"
	"fmt"

	"github.com/MoeForge/moejs"
)

// A function belongs to the runtime that compiled it. Swap them together
// when YouTube changes the player, independent of WebView page reloads.
type ytNPlayer struct {
	url string
	rt  *moejs.Runtime
	fn  moejs.Value
}

func compileYTNPlayer(ctx context.Context, jsURL, source string) (ytNPlayer, error) {
	script, err := moejs.CompileScriptWith("base.js", source, moejs.CompileOptions{Context: ctx})
	if err != nil {
		return ytNPlayer{}, fmt.Errorf("编译 base.js 签名器失败：%w", err)
	}
	// Closure Library installs Symbol.dispose on the player's own builtins.
	rt := moejs.NewRuntime(moejs.Options{MutableIntrinsics: true, MemoryLimit: 32 << 20})
	var fn moejs.Value
	err = rt.RunContext(ctx, func(rt *moejs.Runtime) error {
		var err error
		fn, err = rt.RunScript(script)
		return err
	})
	if err != nil {
		return ytNPlayer{}, fmt.Errorf("初始化 base.js 签名器失败：%w", err)
	}
	return ytNPlayer{url: jsURL, rt: rt, fn: fn}, nil
}

func (p *ytNPlayer) call(ctx context.Context, origN string) (string, error) {
	var solved string
	err := p.rt.RunContext(ctx, func(rt *moejs.Runtime) error {
		n, err := rt.CallFunction(p.fn, moejs.Undefined(), moejs.String(origN))
		if err != nil {
			return err
		}
		if n.IsString() {
			solved = n.AsString().GoString()
		}
		return nil
	})
	if err != nil {
		*p = ytNPlayer{} // an interrupted runtime cannot safely be reused
		return "", fmt.Errorf("求解 n 参数失败：%w", err)
	}
	return solved, nil
}

func (p *ytNPlayer) trim() {
	if p.rt != nil {
		p.rt.ClearInterrupt()
		p.rt.ReleaseCallData()
	}
	*p = ytNPlayer{}
}
