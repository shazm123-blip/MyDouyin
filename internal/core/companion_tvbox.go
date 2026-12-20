//go:build !applecore

package core

import (
	"encoding/json"
	"os"
	"slices"

	"douyin/internal/tvbox"
)

// importTVBoxState writes the synced TVBox state over file, keeping the
// network-drive libraries only this device has (#872). The synced bytes land
// unchanged when there are none.
func importTVBoxState(file string, synced []byte) error {
	var cur, in tvbox.State
	if b, err := os.ReadFile(file); err == nil && json.Unmarshal(b, &cur) == nil && len(cur.Libraries) > 0 &&
		json.Unmarshal(synced, &in) == nil {
		if libs := tvbox.MergeLibraries(cur.Libraries, in.Libraries); !slices.Equal(libs, in.Libraries) {
			in.Libraries = libs
			merged, err := json.MarshalIndent(in, "", "  ")
			if err != nil {
				return err
			}
			synced = merged
		}
	}
	return writeFileAtomic(file, synced)
}
