//go:build !applecore && !tvcore

package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTVDouyinLoginReflectsCookieReplacement(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cookies.json")
	m := &dyMode{e: &env{profileDir: dir}}
	write := func(raw string) {
		t.Helper()
		if err := os.WriteFile(path+".new", []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path+".new", time.Unix(1, 0), time.Unix(1, 0)); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".new", path); err != nil {
			t.Fatal(err)
		}
	}
	write(`[{"name":"sessionid","value":"fixture"}]`)
	if !m.Info(t.Context()).SignedIn || !m.Auth(t.Context()).SignedIn {
		t.Fatal("login cookie was not detected")
	}
	write(`[{"name":"something","value":"fixture"}]`)
	if m.Info(t.Context()).SignedIn {
		t.Fatal("same-size replacement did not clear login")
	}
	write(`[{"name":"sessionid","value":"fixture"}]`)
	if !m.Info(t.Context()).SignedIn {
		t.Fatal("replacement did not restore login")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if m.Info(t.Context()).SignedIn {
		t.Fatal("deleting the cookie file did not clear login")
	}
}

func BenchmarkTVDouyinSignedIn(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "cookies.json")
	var cookies strings.Builder
	cookies.WriteString(`[{"name":"sessionid","value":"fixture"}`)
	for i := range 180 {
		fmt.Fprintf(&cookies, `,{"name":"sample%d","value":%q,"domain":".example.test","path":"/","secure":true}`, i, strings.Repeat("x", 120))
	}
	cookies.WriteByte(']')
	if err := os.WriteFile(path, []byte(cookies.String()), 0600); err != nil {
		b.Fatal(err)
	}
	m := &dyMode{e: &env{profileDir: dir}}
	if !m.Info(b.Context()).SignedIn {
		b.Fatal("fixture did not log in")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if !m.Info(b.Context()).SignedIn {
			b.Fatal("lost login")
		}
	}
}
