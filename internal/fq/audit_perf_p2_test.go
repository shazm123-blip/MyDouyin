package fq

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiskCacheClearRemovesDirectoryOffLockAndResetsStats(t *testing.T) {
	dir := t.TempDir()
	cacheRoot := filepath.Join(dir, cacheSubdirName, "chapters")
	if err := os.MkdirAll(cacheRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	sample := filepath.Join(cacheRoot, "c1.json")
	if err := os.WriteFile(sample, []byte(`{"id":"1"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	c, err := NewDiskCache(dir, 1<<20, DefaultDirectoryTTL, nil)
	if err != nil {
		t.Fatal(err)
	}
	st := c.Stats()
	if st.Files != 1 || st.Bytes == 0 {
		t.Fatalf("expected 1 cached file, got %+v", st)
	}

	if err := c.Clear(); err != nil {
		t.Fatal(err)
	}
	if st2 := c.Stats(); st2.Files != 0 || st2.Bytes != 0 {
		t.Fatalf("expected empty stats after Clear(), got %+v", st2)
	}
	if _, err := os.Stat(sample); !os.IsNotExist(err) {
		t.Fatalf("expected cleared file to be removed, stat err = %v", err)
	}
}
