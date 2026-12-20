//go:build applecore || tvcore

package core

const douyinLoginsPath = "Douyin/logins.json"

func normalizeDouyinHiddenTabs(tabs []int) ([]int, error) {
	return tabs, nil
}

func douyinPickTabOptions() []FilterOption {
	return nil
}

func mergeDouyinLoginsData(string, []byte) error { return nil }

func keepDouyinLogin(string, []byte) error { return nil }
