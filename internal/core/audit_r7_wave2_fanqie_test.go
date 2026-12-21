//go:build !tvcore

package core

import (
	"testing"

	"douyin/internal/fq"
)

func TestFanqieModeTrimForwardsToService(t *testing.T) {
	svc, err := fq.NewService(fq.Config{
		Dir:               t.TempDir(),
		DisableOHG:        true,
		DisableAppChannel: true,
	})
	if err != nil {
		t.Fatalf("fq.NewService: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	m := &fanqieMode{
		svc:   svc,
		books: newAdaptCache[fq.BookDetail](4),
		dirs:  newAdaptCache[fq.Directory](4),
	}
	m.books.put("b1", fq.BookDetail{BookID: "b1"})
	m.dirs.put("b1", fq.Directory{BookID: "b1"})

	m.Trim()

	if _, ok := m.books.get("b1"); ok {
		t.Fatal("fanqieMode.Trim did not clear books cache")
	}
	if _, ok := m.dirs.get("b1"); ok {
		t.Fatal("fanqieMode.Trim did not clear dirs cache")
	}
}
