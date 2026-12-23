//go:build applecore

package core

import (
	"bytes"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"douyin/internal/davsync"
)

type companionState struct{}

func newCompanionState(*Core) *companionState { return &companionState{} }

func (s *companionState) setSuspended(bool)     {}
func (s *companionState) closeIdleConnections() {}

func (s *companionState) close() {}

func (s *companionState) built(Mode, adapter) {}

func (s *companionState) historyChanged() {}

func lanIP() string { return "127.0.0.1" }

func (c *Core) compDiscover(*http.Request) (any, error) {
	return map[string]any{"peers": []any{}}, nil
}

func (c *Core) compPair(*http.Request) (any, error) {
	return nil, ErrUnsupported("Apple 端暂不支持客厅伴侣配对")
}

func (c *Core) compUnpair(*http.Request) (any, error) {
	return map[string]any{"ok": true}, nil
}

func (c *Core) compStatus(*http.Request) (any, error) {
	return map[string]any{
		"paired":       false,
		"online":       false,
		"peerId":       "",
		"peerName":     "",
		"host":         "",
		"port":         0,
		"capabilities": []string{},
		"lastSyncAt":   "",
		"saved":        []any{},
	}, nil
}

func (c *Core) compSync(*http.Request) (any, error) {
	return nil, ErrUnsupported("Apple 端暂不支持客厅伴侣同步")
}

func (c *Core) compActivate(*http.Request) (any, error) {
	return nil, ErrUnsupported("Apple 端暂不支持客厅伴侣切换")
}

func (c *Core) compRemoveSaved(*http.Request) (any, error) {
	return map[string]any{"ok": true}, nil
}

func importPath(p string) (string, bool) {
	clean := path.Clean(p)
	if clean != p || path.IsAbs(clean) || strings.HasPrefix(clean, "../") || clean == ".." {
		return "", false
	}
	if !strings.HasPrefix(clean, "Douyin/") && !strings.HasPrefix(clean, "TikTok/") {
		return "", false
	}
	return clean, true
}

func (c *Core) importFiles(files []davsync.File) (int, error) {
	n, _, err := c.importFilesCheckUnchanged(files)
	return n, err
}

func (c *Core) importFilesCheckUnchanged(files []davsync.File) (int, bool, error) {
	root := filepath.Dir(c.env.profileDir)
	valid := make([]davsync.File, 0, len(files))
	for _, f := range files {
		if rel, ok := importPath(f.Path); ok {
			valid = append(valid, davsync.File{Path: rel, Data: f.Data})
		}
	}
	if len(valid) == 0 {
		return 0, false, nil
	}
	c.profileMu.Lock()
	allMatch := true
	for _, f := range valid {
		existing, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.Path)))
		if err != nil || !bytes.Equal(existing, f.Data) {
			allMatch = false
			break
		}
	}
	if allMatch {
		c.profileMu.Unlock()
		return len(valid), true, nil
	}
	defer func() {
		c.reloadPlugins()
		c.profileMu.Unlock()
	}()
	c.resetModes()
	n := 0
	for _, f := range valid {
		dest := filepath.Join(root, filepath.FromSlash(f.Path))
		if existing, err := os.ReadFile(dest); err == nil && bytes.Equal(existing, f.Data) {
			n++
			continue
		}
		if f.Path == douyinLoginsPath {
			if err := mergeDouyinLoginsData(root, f.Data); err != nil {
				return n, false, err
			}
			n++
			continue
		}
		if f.Path == "Douyin/cookies.json" {
			if err := keepDouyinLogin(root, f.Data); err != nil {
				return n, false, err
			}
		}
		if err := writeFileAtomic(dest, f.Data); err != nil {
			return n, false, err
		}
		n++
	}
	return n, false, nil
}
