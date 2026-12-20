//go:build applecore && (!darwin || !cgo)

package core

import (
	"context"
	"fmt"
)

// ytNPlayer stub for non-cgo cross-platform checks (e.g. ubuntu-latest
// `CGO_ENABLED=0 GOOS=darwin go vet -tags coreheadless,applecore`).
// Real macOS/iOS builds always enable cgo and compile yt_nplayer_apple.go.
type ytNPlayer struct {
	url string
}

func compileYTNPlayer(context.Context, string, string) (ytNPlayer, error) {
	return ytNPlayer{}, fmt.Errorf("applecore 签名器需要 cgo 与 JavaScriptCore")
}

func (p *ytNPlayer) call(context.Context, string) (string, error) {
	return "", fmt.Errorf("求解 n 参数失败：签名器未就绪")
}

func (p *ytNPlayer) trim() {
	*p = ytNPlayer{}
}
