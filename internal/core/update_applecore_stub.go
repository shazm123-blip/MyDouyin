//go:build applecore

package core

import "net/http"

var updateClient = &http.Client{}

type tvUpdater struct{}

func (u *tvUpdater) cancel() {}

// DiagnosticsSnapshot is retained as an empty type on Apple builds so Core's
// struct layout stays identical without embedding Android TV diagnostics HTML.
type DiagnosticsSnapshot struct {
	Report    string `json:"report"`
	Version   string `json:"version,omitempty"`
	Platform  string `json:"platform,omitempty"`
	OSDetail  string `json:"osDetail,omitempty"`
	Mode      string `json:"mode,omitempty"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
}

func (c *Core) checkUpdate(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本不支持自更新检查")
}

func (c *Core) downloadStatus(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本不支持自更新下载")
}

func (c *Core) startDownload(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本不支持自更新下载")
}

func (c *Core) cancelDownload(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本不支持自更新下载")
}

func (c *Core) putDiagnosticsSnapshot(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前版本不支持远程诊断快照")
}

func (c *Core) remoteDiagnostics(*http.Request) (any, error) {
	return DiagnosticsSnapshot{}, ErrUnsupported("当前版本不支持远程诊断快照")
}

func (c *Core) serveRemoteDiagnosticsHTML(w http.ResponseWriter, _ *http.Request) {
	http.NotFound(w, nil)
}
