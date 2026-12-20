//go:build !tvcore

package plugin

import "embed"

//go:embed builtin/*
var builtinFS embed.FS
