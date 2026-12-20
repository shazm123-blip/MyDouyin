//go:build tvcore

package plugin

import "embed"

// Android TV's 6-mode profile only enables dongpian; exclude xhs, weread,
// radio, and cctv embedded bundles (-444 KiB per ABI).
//
//go:embed builtin/dongpian/*
var builtinFS embed.FS
