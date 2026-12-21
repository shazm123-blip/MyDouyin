//go:build applecore

package bili

import (
	"context"
	"errors"
)

// LiveConnect is disabled in applecore builds to avoid linking brotli/live WS code.
func (c *Client) LiveConnect(context.Context, int64, func(LiveEvent)) (func(), error) {
	return nil, errors.New("bili: live danmaku websocket unavailable in applecore")
}
