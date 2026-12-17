//go:build !applecore && !tvcore

package core

import (
	"errors"
	"os"

	"douyin/internal/live"
)

// importLiveFollows merges desktop live subscriptions additively into the TV's
// live-follows.json so TV-local follows, remarks and custom groups are kept.
func (c *Core) importLiveFollows(followsPath string, raw []byte) error {
	if l := c.lazyModeOf(ModeLive); l != nil {
		if a := l.loaded(); a != nil {
			if lm, ok := a.(*liveMode); ok && lm.hub != nil && lm.hub.Follows() != nil {
				_, err := lm.hub.Follows().ImportBackup(raw)
				return err
			}
		}
	}
	st, err := live.NewFollowStore(followsPath)
	if err != nil {
		return err
	}
	if _, err := st.ImportBackup(raw); err != nil {
		return err
	}
	if _, statErr := os.Stat(followsPath); errors.Is(statErr, os.ErrNotExist) {
		return st.Save()
	}
	return nil
}
