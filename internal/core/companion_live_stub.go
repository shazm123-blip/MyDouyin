//go:build applecore || tvcore

package core

func (c *Core) importLiveFollows(string, []byte) error { return nil }

func hasLiveCookieFiles(string) bool { return false }
