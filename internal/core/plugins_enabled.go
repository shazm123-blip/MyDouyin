//go:build !applecore && !tvcore

package core

import (
	"slices"
	"strings"

	"douyin/internal/hub"
	"douyin/internal/plugin"
)

type pluginRegistry = plugin.Registry
type pluginManifestInfo = plugin.Manifest
type pluginManifestNetwork = plugin.NetworkPolicy
type pluginMarketItem = plugin.MarketItem

func initCorePlugins(cfg Config, configDir, profileDir string, allowedPlugins []Mode, proxyURL string) (*pluginRegistry, bool, error) {
	reg := cfg.Plugins
	if reg != nil || (cfg.DisablePlugins && len(allowedPlugins) == 0) {
		return reg, false, nil
	}
	pluginsDir := plugin.DefaultPluginsDir(configDir)
	if cfg.DisablePlugins {
		// Load only embedded built-in plugins (e.g. dongpian); skip external disk plugins and market.
		pluginsDir = ""
	}
	reg, err := plugin.NewRegistry(plugin.RegistryOptions{
		PluginsDir: pluginsDir,
		ProfileDir: profileDir,
		ProxyURL:   proxyURL,
	})
	if err != nil {
		return nil, false, err
	}
	return reg, true, nil
}

func (c *Core) closePlugins() {
	if c.plugins != nil {
		_ = c.plugins.Close()
	}
}

func (c *Core) reloadPlugins() {
	if c.plugins != nil {
		_ = c.plugins.Close()
		_ = c.plugins.Reload()
		c.syncPluginModes()
		c.env.settings.updateAllModes(c.allModes())
	}
}

func (c *Core) setPluginsProxy(proxyURL string) {
	if c.plugins != nil {
		_ = c.plugins.SetProxy(proxyURL)
	}
}

func isPluginAdapter(a adapter) bool {
	_, ok := a.(*pluginMode)
	return ok
}

func pluginModeInfo(m pluginManifestInfo) ModeInfo {
	iconURL := ""
	if len(m.PNGBytes) > 0 || len(m.IconBytes) > 0 {
		iconURL = "/api/v1/modes/" + m.ID + "/icon"
	}
	name := strings.TrimSpace(m.Name)
	if name == "" {
		name = strings.TrimSpace(m.Label)
	}
	label := strings.TrimSpace(m.Label)
	if label == "" {
		label = name
	}
	return ModeInfo{
		ID:           Mode(m.ID),
		Name:         name,
		Label:        label,
		Group:        m.EffectiveGroup(),
		AccentColor:  m.EffectiveAccent(),
		IsVertical:   m.IsVertical,
		Capabilities: slices.Clone(m.Capabilities),
		IconURL:      iconURL,
		IsPlugin:     true,
	}
}

// syncPluginModes reconciles c.modes, c.modeList, and hub sources with c.plugins.Manifests().
// It never opens plugin instances so unloaded plugins stay lazy.
func (c *Core) syncPluginModes() {
	if c.plugins == nil {
		return
	}
	gen := c.plugins.Generation()
	if gen != 0 && c.pluginSyncGen.Load() == gen {
		return
	}
	manifests := c.plugins.Manifests()
	var stale []*lazyMode

	c.modesMu.Lock()
	base := c.baseModes
	if len(base) == 0 {
		base = builtinModes
	}
	nextList := make([]Mode, 0, len(base)+len(manifests))
	nextList = append(nextList, base...)
	seen := make(map[Mode]bool, len(manifests))
	for _, m := range manifests {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		mode := Mode(id)
		if constructors[mode] != nil {
			continue
		}
		if c.cfg.DisablePlugins && !slices.Contains(c.allowedPlugins, mode) {
			continue
		}
		seen[mode] = true
		c.pluginModes[mode] = m
		if l, exists := c.modes[mode]; !exists || l == nil {
			pid := id
			c.modes[mode] = &lazyMode{
				mode: mode,
				newFn: func(e *env) (adapter, error) {
					return newPluginMode(e, c.plugins, pid)
				},
			}
		} else if a := l.loaded(); a != nil {
			if pm, ok := a.(*pluginMode); ok {
				if cur := c.plugins.Loaded(id); cur == nil || cur != pm.inst {
					stale = append(stale, l)
				}
			}
		}
		nextList = append(nextList, mode)
		hub.RegisterSource(hub.Source(id), m.Label)
	}
	for oldMode := range c.pluginModes {
		if !seen[oldMode] {
			delete(c.pluginModes, oldMode)
			if l := c.modes[oldMode]; l != nil {
				stale = append(stale, l)
				delete(c.modes, oldMode)
			}
			hub.UnregisterSource(hub.Source(oldMode))
		}
	}
	if len(c.cfg.EnabledModes) > 0 {
		ordered := make([]Mode, 0, len(nextList))
		for _, want := range c.cfg.EnabledModes {
			if slices.Contains(nextList, want) && !slices.Contains(ordered, want) {
				ordered = append(ordered, want)
			}
		}
		for _, m := range nextList {
			if !slices.Contains(ordered, m) {
				ordered = append(ordered, m)
			}
		}
		nextList = ordered
	}
	c.modeList = nextList
	if gen != 0 {
		c.pluginSyncGen.Store(gen)
	}
	c.modesMu.Unlock()

	for _, l := range stale {
		l.reset()
	}
}

func matchPluginOpenText(text string, reg *pluginRegistry) (openTarget, bool) {
	if reg == nil {
		return openTarget{}, false
	}
	if pid, itemID, _, _, ok := reg.MatchOpen(text); ok && itemID != "" {
		return openTarget{Source: Mode(pid), ID: itemID}, true
	}
	return openTarget{}, false
}

func matchPluginOpenURL(hostname, raw string, reg *pluginRegistry) (target openTarget, hostMatched bool) {
	if reg == nil {
		return openTarget{}, false
	}
	for _, m := range reg.Manifests() {
		if m.MatchesHost(hostname) {
			if itemID, _, _, matched := m.MatchOpen(raw); matched && itemID != "" {
				return openTarget{Source: Mode(m.ID), ID: itemID, URL: raw}, true
			}
			return openTarget{}, true
		}
	}
	return openTarget{}, false
}

func matchPluginOpenSearchFallback(hostname, raw, trimmed string, reg *pluginRegistry) (query, mode string, ok bool) {
	if reg == nil {
		return "", "", false
	}
	for _, m := range reg.Manifests() {
		if !m.MatchesHost(hostname) {
			continue
		}
		if _, _, sq, matched := m.MatchOpen(raw); matched && sq != "" {
			return sq, m.ID, true
		}
		if around := strings.TrimSpace(strings.Replace(trimmed, raw, "", 1)); around != "" {
			return around, m.ID, true
		}
	}
	return "", "", false
}
