package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestRenamePermanentFailureNotRetried(t *testing.T) {
	for _, code := range []syscall.Errno{syscall.EROFS, syscall.ENOSPC, syscall.EXDEV} {
		calls := 0
		swapRename(t, func(src, dst string) error {
			calls++
			return &os.LinkError{Op: "rename", Old: src, New: dst, Err: code}
		})
		if err := Rename("a", "b"); !errors.Is(err, code) || calls != 1 {
			t.Fatalf("code=%v err=%v attempts=%d", code, err, calls)
		}
	}
}
func TestWriteFuncRejectsIncompleteStream(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "index")
	if err := Write(file, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	err := WriteFunc(file, 0600, func(f *os.File) error {
		if _, err := f.WriteString("partial"); err != nil {
			return err
		}
		return syscall.ENOSPC
	})
	b, _ := os.ReadFile(file)
	if !errors.Is(err, syscall.ENOSPC) || string(b) != "old" || len(leftovers(t, dir, "index")) != 0 {
		t.Fatalf("err=%v body=%s", err, b)
	}
}
