//go:build !tvcore

package core

import (
	"path/filepath"

	"douyin/internal/fq"
)

func (c *Core) importFanqieShelf(shelfPath string, raw []byte) error {
	st, err := fq.NewStore(filepath.Dir(shelfPath), nil)
	if err != nil {
		return err
	}
	_, _, err = st.ImportJSON(raw)
	return err
}
