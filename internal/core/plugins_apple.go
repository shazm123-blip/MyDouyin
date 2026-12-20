//go:build applecore

package core

import "net/http"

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
	http.NotFound(w, r)
}

func (c *Core) modeAISearch(*http.Request) (any, error) {
	return nil, ErrUnsupported("Apple 端不支持插件")
}

func (c *Core) listPlugins(*http.Request) (any, error) { return []any{}, nil }
func (c *Core) installPlugin(*http.Request) (any, error) {
	return nil, ErrUnsupported("Apple 端不支持插件")
}
func (c *Core) listPluginMarket(*http.Request) (any, error) { return []any{}, nil }
func (c *Core) installMarketPlugin(*http.Request) (any, error) {
	return nil, ErrUnsupported("Apple 端不支持插件")
}
func (c *Core) removePlugin(*http.Request) (any, error) {
	return nil, ErrUnsupported("Apple 端不支持插件")
}
func (c *Core) verifyPlugin(*http.Request) (any, error) {
	return nil, ErrUnsupported("Apple 端不支持插件")
}
