//go:build tvcore

package core

import "net/http"

type downloads struct{}

func openDownloads(*Core) *downloads { return nil }

func (*downloads) close() {}

func closeDownloadIdleConnections() {}

func (c *Core) listDownloads(*http.Request) (any, error) {
	return DownloadList{Items: []DownloadItem{}}, nil
}

func (c *Core) addDownload(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前 TV 版本不支持离线下载")
}

func (c *Core) cancelDownloadJob(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前 TV 版本不支持离线下载")
}

func (c *Core) retryDownload(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前 TV 版本不支持离线下载")
}

func (c *Core) deleteDownload(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前 TV 版本不支持离线下载")
}

func (c *Core) downloadFile(w http.ResponseWriter, _ *http.Request) {
	writeError(w, ErrUnsupported("当前 TV 版本不支持离线下载"))
}

func (c *Core) downloadHLS(w http.ResponseWriter, _ *http.Request) {
	writeError(w, ErrUnsupported("当前 TV 版本不支持离线下载"))
}
