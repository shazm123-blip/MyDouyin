//go:build !applecore && !tvcore

package media

func coreMKVProbe() mkvProbe { return openMKV }
