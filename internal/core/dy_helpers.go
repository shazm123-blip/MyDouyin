//go:build !applecore && !tvcore

package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"

	"douyin/internal/dy"
)

const douyinLoginsPath = "Douyin/" + dy.LoginsFile

func normalizeDouyinHiddenTabs(tabs []int) ([]int, error) {
	return dy.NormalizeHiddenTabs(tabs)
}

func dyPicksFilter(tabs []dy.Tab) FilterGroup {
	opts := make([]FilterOption, 0, len(tabs))
	for _, t := range tabs {
		v := ""
		if t.ID != 0 {
			v = strconv.Itoa(t.ID)
		}
		opts = append(opts, FilterOption{Value: v, Label: t.Name})
	}
	return FilterGroup{Key: "tab", Label: "分类", Options: opts}
}

func douyinPickTabOptions() []FilterOption {
	return dyPicksFilter(dy.Tabs).Options
}

func mergeDouyinLoginsData(root string, raw []byte) error {
	return mergeDouyinLogins(root, dy.ParseLogins(raw))
}

// mergeDouyinLogins merges the accounts another device keeps into this
// one's: its logins are the newer, and accounts only here stay (#787).
func mergeDouyinLogins(root string, incoming []dy.SavedLogin) error {
	file := filepath.Join(root, filepath.FromSlash(douyinLoginsPath))
	var kept []dy.SavedLogin
	if b, err := os.ReadFile(file); err == nil {
		kept = dy.ParseLogins(b)
	}
	merged := dy.MergeLogins(kept, incoming)
	if len(merged) == 0 {
		return nil
	}
	b, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	return writeFileAtomic(file, b)
}

// keepDouyinLogin keeps the login cookies.json holds among the accounts
// before next, another login's cookies.json, replaces it.
func keepDouyinLogin(root string, next []byte) error {
	b, err := os.ReadFile(filepath.Join(root, "Douyin", "cookies.json"))
	if err != nil {
		return nil
	}
	var cur, incoming []dy.Cookie
	if json.Unmarshal(b, &cur) != nil || !dy.LoggedIn(cur) {
		return nil
	}
	_ = json.Unmarshal(next, &incoming)
	if dy.SessionOf(cur) == dy.SessionOf(incoming) {
		return nil
	}
	return mergeDouyinLogins(root, []dy.SavedLogin{{Cookies: cur}})
}
