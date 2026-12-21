//go:build tvcore

package core

import "context"

// ytNPlayer stub for zero-WebView Android TV (tvcore). On Android TV,
// ytSigner.canSign() already requires a paired desktop/Apple companion which
// executes solveN remotely via o.YTPrepare, avoiding bundling moejs.
type ytNPlayer struct {
	url string
}

func compileYTNPlayer(context.Context, string, string) (ytNPlayer, error) {
	return ytNPlayer{}, errNoYTSigner()
}

func (p *ytNPlayer) call(context.Context, string) (string, error) {
	return "", errNoYTSigner()
}

func (p *ytNPlayer) trim() {
	*p = ytNPlayer{}
}
