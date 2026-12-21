//go:build !applecore

package core

import "net/http"

func parseLiveOpenText(string) (openTarget, bool) { return openTarget{}, false }
func parseLiveOpenURL(string) (openTarget, bool)  { return openTarget{}, false }

func (c *Core) remoteLive(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前 TV 版本未启用聚合直播")
}
