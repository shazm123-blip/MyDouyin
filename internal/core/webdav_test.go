package core

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"douyin/internal/davsync/davtest"
)

// A phone uploads its logins to the WebDAV folder; another device restores
// them with one tap (#779). GET never answers the password or passphrase.
func TestWebDAVLoginsBetweenDevices(t *testing.T) {
	srv := httptest.NewServer(davtest.New("/dav/"))
	defer srv.Close()
	cfg := map[string]string{"url": srv.URL + "/dav/", "dir": "home", "user": davtest.User, "password": davtest.Password, "passphrase": "correct horse"}

	phone := startCore(t, Config{})
	root := filepath.Dir(phone.env.profileDir)
	for rel, data := range map[string]string{
		"Douyin/bilibili-session.json":      "bili-phone",
		"Douyin/fanqie/fanqie-session.json": `{"fanqie-auth":"x"}`,
		"Douyin/settings.json":              `{"proxyUrl":"socks5://phone"}`,
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var view WebDAVView
	if code := call(t, phone, "PUT", "/api/v1/webdav", cfg, &view); code != http.StatusOK || !view.PasswordSet || !view.PassphraseSet || view.URL != cfg["url"] {
		t.Fatalf("PUT webdav: %d %+v", code, view)
	}
	raw := map[string]any{}
	call(t, phone, "GET", "/api/v1/webdav", nil, &raw)
	if raw["password"] != nil || raw["passphrase"] != nil || raw["passphraseSet"] != true {
		t.Fatalf("GET webdav told a secret: %v", raw)
	}
	if code := call(t, phone, "POST", "/api/v1/webdav/test", map[string]string{}, nil); code != http.StatusOK {
		t.Fatalf("test: %d", code)
	}
	var res WebDAVResult
	if code := call(t, phone, "POST", "/api/v1/webdav/upload", map[string]string{}, &res); code != http.StatusOK || res.Logins != 2 {
		t.Fatalf("upload: %d %+v", code, res)
	}

	tv := startCore(t, Config{})
	tvRoot := filepath.Dir(tv.env.profileDir)
	wrong := map[string]string{"url": cfg["url"], "dir": "home", "user": davtest.User, "password": davtest.Password, "passphrase": "wrong horse"}
	call(t, tv, "PUT", "/api/v1/webdav", wrong, nil)
	if code := call(t, tv, "POST", "/api/v1/webdav/restore", map[string]string{}, nil); code == http.StatusOK {
		t.Fatal("a wrong passphrase restored")
	}
	call(t, tv, "PUT", "/api/v1/webdav", map[string]string{"passphrase": "correct horse"}, nil)
	if code := call(t, tv, "POST", "/api/v1/webdav/restore", map[string]string{}, &res); code != http.StatusOK || res.Logins != 2 {
		t.Fatalf("restore: %d %+v", code, res)
	}
	if b, _ := os.ReadFile(filepath.Join(tvRoot, "Douyin", "bilibili-session.json")); string(b) != "bili-phone" {
		t.Fatalf("bilibili session %q", b)
	}
	if _, err := os.Stat(filepath.Join(tvRoot, "Douyin", "settings.json")); err == nil {
		if b, _ := os.ReadFile(filepath.Join(tvRoot, "Douyin", "settings.json")); strings.Contains(string(b), "socks5://phone") {
			t.Fatal("the phone's settings came along with its logins")
		}
	}
}

func TestWebDAVRestoreUnchangedSkipsRewriteAndReload(t *testing.T) {
	srv := httptest.NewServer(davtest.New("/dav/"))
	defer srv.Close()
	cfg := map[string]string{
		"url":        srv.URL + "/dav/",
		"dir":        "home",
		"user":       davtest.User,
		"password":   davtest.Password,
		"passphrase": "correct horse",
	}

	phone := startCore(t, Config{})
	phoneRoot := filepath.Dir(phone.env.profileDir)
	for rel, data := range map[string]string{
		"Douyin/bilibili-session.json":      "bili-v1",
		"Douyin/fanqie/fanqie-session.json": `{"fanqie-auth":"v1"}`,
	} {
		p := filepath.Join(phoneRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	call(t, phone, "PUT", "/api/v1/webdav", cfg, nil)
	var up WebDAVResult
	if code := call(t, phone, "POST", "/api/v1/webdav/upload", map[string]string{}, &up); code != http.StatusOK || up.Logins != 2 {
		t.Fatalf("upload: %d %+v", code, up)
	}

	tv := startCore(t, Config{})
	tvRoot := filepath.Dir(tv.env.profileDir)
	call(t, tv, "PUT", "/api/v1/webdav", cfg, nil)

	// First restore writes files and returns Unchanged=false.
	var res1 WebDAVResult
	if code := call(t, tv, "POST", "/api/v1/webdav/restore", map[string]string{}, &res1); code != http.StatusOK || res1.Logins != 2 || res1.Unchanged {
		t.Fatalf("first restore: %d %+v", code, res1)
	}

	// Stamp a past mtime on restored files and load a mode to detect reloads.
	oldTime := time.Now().Add(-time.Hour).Truncate(time.Second)
	biliPath := filepath.Join(tvRoot, "Douyin", "bilibili-session.json")
	fqPath := filepath.Join(tvRoot, "Douyin", "fanqie", "fanqie-session.json")
	for _, p := range []string{biliPath, fqPath} {
		if err := os.Chtimes(p, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tv.mode(ModeBili); err != nil {
		t.Fatal(err)
	}
	loadedBefore := tv.lazyModeOf(ModeBili).loaded()
	if loadedBefore == nil {
		t.Fatal("expected bilibili mode to be loaded")
	}

	// Second identical restore returns Unchanged=true and skips both file rewrites and mode reset.
	var res2 WebDAVResult
	if code := call(t, tv, "POST", "/api/v1/webdav/restore", map[string]string{}, &res2); code != http.StatusOK || res2.Logins != 2 || !res2.Unchanged {
		t.Fatalf("second identical restore: %d %+v", code, res2)
	}
	for _, p := range []string{biliPath, fqPath} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if !fi.ModTime().Equal(oldTime) {
			t.Fatalf("%s was rewritten on identical restore: mtime=%v want=%v", p, fi.ModTime(), oldTime)
		}
	}
	if got := tv.lazyModeOf(ModeBili).loaded(); got != loadedBefore {
		t.Fatalf("mode was unexpectedly reset/reloaded on unchanged restore")
	}

	// Modifying one account and re-uploading makes restore apply the change (Unchanged=false).
	if err := os.WriteFile(filepath.Join(phoneRoot, "Douyin", "bilibili-session.json"), []byte("bili-v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := call(t, phone, "POST", "/api/v1/webdav/upload", map[string]string{}, &up); code != http.StatusOK || up.Logins != 2 {
		t.Fatalf("second upload: %d %+v", code, up)
	}
	var res3 WebDAVResult
	if code := call(t, tv, "POST", "/api/v1/webdav/restore", map[string]string{}, &res3); code != http.StatusOK || res3.Logins != 2 || res3.Unchanged {
		t.Fatalf("changed restore: %d %+v", code, res3)
	}
	if b, _ := os.ReadFile(biliPath); string(b) != "bili-v2" {
		t.Fatalf("bilibili session after updated restore = %q, want bili-v2", b)
	}
	if got := tv.lazyModeOf(ModeBili).loaded(); got != nil {
		t.Fatalf("expected bilibili mode reset on changed restore, still loaded")
	}
}
