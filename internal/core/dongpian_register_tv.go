//go:build !applecore

package core

import (
	"slices"

	"douyin/internal/hub"
)

func init() {
	constructors[ModeDongpian] = newDongpianMode
	modeMeta[ModeDongpian] = dongpianModeMeta()
	sessionFiles[ModeDongpian] = "Douyin/dongpian-session.json"
	if !slices.Contains(builtinModes, ModeDongpian) {
		builtinModes = append(builtinModes, ModeDongpian)
	}
	hub.RegisterSource(hub.Source(ModeDongpian), "懂片帝")
}

func matchPluginOpenText(string, *pluginRegistry) (openTarget, bool) {
	return openTarget{}, false
}

func matchPluginOpenURL(string, string, *pluginRegistry) (openTarget, bool) {
	return openTarget{}, false
}

func matchPluginOpenSearchFallback(string, string, string, *pluginRegistry) (string, string, bool) {
	return "", "", false
}
