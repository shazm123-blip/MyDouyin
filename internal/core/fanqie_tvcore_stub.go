//go:build tvcore

package core

import (
	"context"
	"net/http"
)

func withFanqieBackground(ctx context.Context, _ <-chan struct{}) context.Context { return ctx }

func (s *catalogCache) noteCategory(context.Context, adapter, FeedQuery, FeedPage) {}

func (c *Core) importFanqieShelf(string, []byte) error {
	return ErrUnsupported("当前版本不含番茄小说模式")
}

func (c *Core) warmBookCategory(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本不含番茄小说模式")
}

func (c *Core) fqChapter(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本不含番茄小说模式")
}

func (c *Core) fqBookmarks(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本不含番茄小说模式")
}

func (c *Core) fqProgress(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本不含番茄小说模式")
}

func (c *Core) fqAudioTones(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本不含番茄小说模式")
}

func (c *Core) fqAudioPlay(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本不含番茄小说模式")
}

func (c *Core) fqAudioStream(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本不含番茄小说模式")
}
