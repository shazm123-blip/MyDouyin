//go:build applecore || tvcore

package core

import (
	"net/http"
	"strings"
)

type pluginRegistry struct{}

type pluginManifestNetwork struct {
	ProxyPolicy  string
	ImageReferer string
}

type pluginManifestInfo struct {
	ID         string
	Name       string
	Label      string
	IsVertical bool
	Network    pluginManifestNetwork
}

func (pluginManifestInfo) SessionFileName() string { return "" }

type pluginMarketItem struct{}

func initCorePlugins(Config, string, string, []Mode, string) (*pluginRegistry, bool, error) {
	return nil, false, nil
}

func (c *Core) closePlugins()                    {}
func (c *Core) reloadPlugins()                   {}
func (c *Core) setPluginsProxy(string)           {}
func (c *Core) syncPluginModes()                 {}
func isPluginAdapter(adapter) bool               { return false }
func pluginModeInfo(pluginManifestInfo) ModeInfo { return ModeInfo{} }

func (c *Core) modeIcon(w http.ResponseWriter, r *http.Request) {
	if Mode(strings.TrimSpace(r.PathValue("mode"))) == ModeDongpian && c.lazyModeOf(ModeDongpian) != nil {
		if serveDongpianIcon(w) {
			return
		}
	}
	writeError(w, errNotFound("图标不存在"))
}

func (c *Core) modeAISearch(r *http.Request) (any, error) {
	m, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	as, ok := a.(aiSearcher)
	if !ok {
		return nil, ErrUnsupported(c.modeMetaOf(m).Label + "不支持 AI 智能找片")
	}
	var body struct {
		Prompt string `json:"prompt"`
		Query  string `json:"query"`
	}
	if err := decodeBody(r, &body); err != nil {
		return nil, err
	}
	prompt := adaptFirst(strings.TrimSpace(body.Prompt), strings.TrimSpace(body.Query))
	if prompt == "" {
		return nil, errBadRequest("缺少 prompt")
	}
	answer, items, err := as.aiSearch(r.Context(), prompt)
	if err != nil {
		return nil, err
	}
	return map[string]any{"answer": answer, "items": items}, nil
}

func (c *Core) listPlugins(*http.Request) (any, error) {
	return map[string]any{"plugins": []any{}}, nil
}

func (c *Core) installPlugin(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前端不支持动态插件")
}

func (c *Core) listPluginMarket(*http.Request) (any, error) {
	return map[string]any{"plugins": []MarketPlugin{}}, nil
}

func (c *Core) installMarketPlugin(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前端不支持动态插件")
}

func (c *Core) removePlugin(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前端不支持动态插件")
}

func (c *Core) verifyPlugin(*http.Request) (any, error) {
	return nil, ErrUnsupported("当前端不支持动态插件")
}
