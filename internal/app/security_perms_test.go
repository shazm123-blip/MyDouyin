package app

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSettingsAndLogFilesAreOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file mode bits are not enforced on Windows")
	}
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	s := defaultSettings
	if err := writeSettings(settingsPath, &s); err != nil {
		t.Fatalf("writeSettings: %v", err)
	}
	for _, p := range []string{settingsPath, settingsBackupPath(settingsPath)} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat %s: %v", p, err)
		}
		if got := fi.Mode().Perm(); got != 0o600 {
			t.Errorf("%s mode = %04o, want 0600", p, got)
		}
	}

	logDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		t.Fatal(err)
	}
	lf := &logFile{path: filepath.Join(logDir, "app.log")}
	if err := lf.open(); err != nil {
		t.Fatalf("logFile.open: %v", err)
	}
	_ = lf.f.Close()
	fi, err := os.Stat(lf.path)
	if err != nil {
		t.Fatalf("stat app.log: %v", err)
	}
	if got := fi.Mode().Perm(); got != 0o600 {
		t.Errorf("app.log mode = %04o, want 0600", got)
	}
}
