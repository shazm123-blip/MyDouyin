package main

import (
	"encoding/xml"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestNoBundledFFmpegBinaries ensures no FFmpeg executables or DLLs are
// checked into the repo.
func TestNoBundledFFmpegBinaries(t *testing.T) {
	forbidden := regexp.MustCompile(`^(ffmpeg|ffprobe)(\.exe)?$|^(avcodec|avformat|avutil|avfilter|swresample|swscale).*\.dll$`)
	skipDirs := map[string]bool{
		".git":             true,
		".cindy-worktrees": true,
		"build.noindex":    true,
		".gradle":          true,
		".wrangler":        true,
		"build":            true,
	}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if forbidden.MatchString(strings.ToLower(d.Name())) {
			t.Errorf("forbidden bundled FFmpeg binary/DLL in repo: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}
}

// TestTestsIsolateTempAndCacheDirs checks that Go tests and shell scripts do
// not leak files into ~/Library/Caches or leave uncleaned os.MkdirTemp dirs.
func TestTestsIsolateTempAndCacheDirs(t *testing.T) {
	fset := token.NewFileSet()
	skipDirs := map[string]bool{
		".git":             true,
		".cindy-worktrees": true,
		"build.noindex":    true,
		"tv":               true,
		".wrangler":        true,
		".artideck":        true,
		".alma":            true,
	}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") || filepath.Clean(path) == "repo_invariants_test.go" {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Errorf("parse %s: %v", path, err)
			return nil
		}
		fileIsolatesHome := astHasEnvIsolation(file)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			fnName := fn.Name.Name
			isTestMain := fnName == "TestMain"
			hasRemoveAll := astCallsSelector(fn.Body, "os", "RemoveAll")
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.BasicLit:
					if x.Kind == token.STRING && strings.Contains(x.Value, "Library/Caches") {
						pos := fset.Position(x.Pos())
						t.Errorf("%s:%d: test must not write or reference ~/Library/Caches directly; use t.TempDir()", pos.Filename, pos.Line)
					}
				case *ast.CallExpr:
					sel, ok := x.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					pkg, ok := sel.X.(*ast.Ident)
					if !ok || pkg.Name != "os" {
						return true
					}
					pos := fset.Position(x.Pos())
					switch sel.Sel.Name {
					case "MkdirTemp":
						if !isTestMain || !hasRemoveAll {
							t.Errorf("%s:%d: use t.TempDir() instead of os.MkdirTemp in %s", pos.Filename, pos.Line, fnName)
						}
					case "UserCacheDir":
						if !fileIsolatesHome && !astHasEnvIsolation(fn.Body) {
							t.Errorf("%s:%d: os.UserCacheDir() in test without HOME/XDG_CACHE_HOME isolation", pos.Filename, pos.Line)
						}
					}
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk Go tests: %v", err)
	}

	scripts, err := filepath.Glob(filepath.Join("scripts", "*.sh"))
	if err != nil {
		t.Fatalf("glob scripts: %v", err)
	}
	for _, s := range scripts {
		b, err := os.ReadFile(s)
		if err != nil {
			t.Fatalf("read %s: %v", s, err)
		}
		if strings.Contains(string(b), "Library/Caches") {
			t.Errorf("%s references Library/Caches; use $TMPDIR instead", s)
		}
	}
}

func astCallsSelector(root ast.Node, pkg, fn string) bool {
	found := false
	ast.Inspect(root, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if ok && id.Name == pkg && sel.Sel.Name == fn {
			found = true
			return false
		}
		return true
	})
	return found
}

func astHasEnvIsolation(root ast.Node) bool {
	found := false
	ast.Inspect(root, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || (sel.Sel.Name != "Setenv") {
			return true
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if ok && lit.Kind == token.STRING {
			v := strings.Trim(lit.Value, `"`)
			if v == "HOME" || v == "XDG_CACHE_HOME" || v == "LOCALAPPDATA" {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

// TestPRTemplateMatchesCI ensures every required section and checklist item
// enforced by .github/workflows/pr-check.yml exists in .github/pull_request_template.md.
func TestPRTemplateMatchesCI(t *testing.T) {
	ciRaw, err := os.ReadFile(filepath.Join(".github", "workflows", "pr-check.yml"))
	if err != nil {
		t.Fatalf("read pr-check.yml: %v", err)
	}
	tplRaw, err := os.ReadFile(filepath.Join(".github", "pull_request_template.md"))
	if err != nil {
		t.Fatalf("read pull_request_template.md: %v", err)
	}
	ci := string(ciRaw)
	tpl := string(tplRaw)
	tplLower := strings.ToLower(tpl)

	secBlock := regexp.MustCompile(`(?s)required\s*=\s*\[(.*?)\]`).FindStringSubmatch(ci)
	if len(secBlock) < 2 {
		t.Fatal("could not locate required sections list in .github/workflows/pr-check.yml")
	}
	secRe := regexp.MustCompile(`\(\s*"([^"]+)"\s*,\s*\d+\s*\)`)
	secMatches := secRe.FindAllStringSubmatch(secBlock[1], -1)
	if len(secMatches) == 0 {
		t.Fatal("no required section entries parsed from pr-check.yml")
	}
	for _, m := range secMatches {
		header := "## " + m[1]
		if !strings.Contains(tpl, header) {
			t.Errorf("pull_request_template.md missing section %q required by pr-check.yml", header)
		}
	}

	chkBlock := regexp.MustCompile(`(?s)mandatory_checks\s*=\s*\[(.*?)\]`).FindStringSubmatch(ci)
	if len(chkBlock) < 2 {
		t.Fatal("could not locate mandatory_checks list in .github/workflows/pr-check.yml")
	}
	chkRe := regexp.MustCompile(`\(\s*"([^"]+)"\s*,\s*"([^"]+)"\s*\)`)
	chkMatches := chkRe.FindAllStringSubmatch(chkBlock[1], -1)
	if len(chkMatches) == 0 {
		t.Fatal("no mandatory_checks entries parsed from pr-check.yml")
	}
	for _, m := range chkMatches {
		needle := strings.ToLower(m[1])
		if !strings.Contains(tplLower, needle) {
			t.Errorf("pull_request_template.md missing checklist item matching %q (%s) required by pr-check.yml", m[1], m[2])
		}
	}
}

// TestPRCheckMatchesAndroidSDK ensures pr-check.yml runs Android JVM unit
// tests and installs the exact compileSdk platform declared in build.gradle.kts.
func TestPRCheckMatchesAndroidSDK(t *testing.T) {
	ciRaw, err := os.ReadFile(filepath.Join(".github", "workflows", "pr-check.yml"))
	if err != nil {
		t.Fatalf("read pr-check.yml: %v", err)
	}
	gradleRaw, err := os.ReadFile(filepath.Join("tv", "android", "app", "build.gradle.kts"))
	if err != nil {
		t.Fatalf("read tv/android/app/build.gradle.kts: %v", err)
	}
	ci := string(ciRaw)
	if !strings.Contains(ci, "testDebugUnitTest") {
		t.Error("pr-check.yml missing Android JVM unit test command `testDebugUnitTest`")
	}
	m := regexp.MustCompile(`version\s*=\s*release\((\d+)\)\s*\{\s*minorApiLevel\s*=\s*(\d+)\s*\}`).FindStringSubmatch(string(gradleRaw))
	if len(m) != 3 {
		t.Fatal("could not parse compileSdk release/minorApiLevel from tv/android/app/build.gradle.kts")
	}
	wantPlatform := "platforms;android-" + m[1] + "." + m[2]
	if !strings.Contains(ci, wantPlatform) {
		t.Errorf("pr-check.yml missing Android SDK platform %q matching build.gradle.kts", wantPlatform)
	}
}

func TestNoCommittedAgentSkillTooling(t *testing.T) {
	forbiddenPaths := []string{
		"skills-lock.json",
		filepath.Join(".agents", "skills"),
		filepath.Join(".claude", "skills"),
		filepath.Join(".cursor", "rules"),
	}
	for _, p := range forbiddenPaths {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("forbidden local agent tooling artifact in repo: %s", p)
		}
	}
}

func TestApplePrivacyManifestValid(t *testing.T) {
	path := filepath.Join("apple", "MyDouyinApp", "Resources", "PrivacyInfo.xcprivacy")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc any
	if err := xml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("invalid XML in %s: %v", path, err)
	}
	text := string(raw)
	for _, want := range []string{
		"NSPrivacyTracking",
		"<false/>",
		"NSPrivacyAccessedAPITypes",
		"CA92.1",
		"C617.1",
		"E174.1",
		"35F9.1",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("%s missing required privacy manifest entry %q", path, want)
		}
	}
}

func TestNoUntimeoutDefaultHTTPClient(t *testing.T) {
	fset := token.NewFileSet()
	err := filepath.WalkDir("internal", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Errorf("parse %s: %v", p, err)
			return nil
		}
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "DefaultClient" {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if ok && id.Name == "http" {
				pos := fset.Position(sel.Pos())
				t.Errorf("%s:%d: use netproxy.DefaultClient() or netproxy.StreamClient() instead of http.DefaultClient", pos.Filename, pos.Line)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk internal/: %v", err)
	}
}

// TestVersionSourcesMatch ensures Apple target versions and Info.plist entries
// stay aligned with mobile-version.txt (which Android TV and release scripts read).
func TestVersionSourcesMatch(t *testing.T) {
	rawVer, err := os.ReadFile("mobile-version.txt")
	if err != nil {
		t.Fatalf("read mobile-version.txt: %v", err)
	}
	want := strings.TrimSpace(string(rawVer))
	var major, minor, patch int
	if _, err := fmt.Sscanf(want, "%d.%d.%d", &major, &minor, &patch); err != nil || !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(want) {
		t.Fatalf("invalid version in mobile-version.txt: %q", want)
	}
	wantBuild := fmt.Sprintf("%d", major*10000+minor*100+patch)

	ymlPath := filepath.Join("apple", "project.yml")
	ymlRaw, err := os.ReadFile(ymlPath)
	if err != nil {
		t.Fatalf("read %s: %v", ymlPath, err)
	}
	yml := string(ymlRaw)
	mvMatches := regexp.MustCompile(`MARKETING_VERSION:\s*"([^"]+)"`).FindAllStringSubmatch(yml, -1)
	if len(mvMatches) != 3 {
		t.Fatalf("%s: expected 3 MARKETING_VERSION entries, got %d", ymlPath, len(mvMatches))
	}
	for _, m := range mvMatches {
		if m[1] != want {
			t.Errorf("%s: MARKETING_VERSION %q != mobile-version.txt %q", ymlPath, m[1], want)
		}
	}
	cpvMatches := regexp.MustCompile(`CURRENT_PROJECT_VERSION:\s*"([^"]+)"`).FindAllStringSubmatch(yml, -1)
	if len(cpvMatches) != 3 {
		t.Fatalf("%s: expected 3 CURRENT_PROJECT_VERSION entries, got %d", ymlPath, len(cpvMatches))
	}
	for _, m := range cpvMatches {
		if m[1] != wantBuild {
			t.Errorf("%s: CURRENT_PROJECT_VERSION %q != expected build number %q", ymlPath, m[1], wantBuild)
		}
	}
	shortMatches := regexp.MustCompile(`CFBundleShortVersionString:\s*"([^"]+)"`).FindAllStringSubmatch(yml, -1)
	if len(shortMatches) != 3 {
		t.Fatalf("%s: expected 3 CFBundleShortVersionString entries, got %d", ymlPath, len(shortMatches))
	}
	for _, m := range shortMatches {
		if m[1] != "$(MARKETING_VERSION)" {
			t.Errorf("%s: CFBundleShortVersionString %q must be \"$(MARKETING_VERSION)\"", ymlPath, m[1])
		}
	}

	// Verify XcodeGen outputs only when present locally; they are gitignored and
	// absent on clean CI checkouts.
	pbxPath := filepath.Join("apple", "MyDouyinApple.xcodeproj", "project.pbxproj")
	if pbxRaw, err := os.ReadFile(pbxPath); err == nil {
		pbxMatches := regexp.MustCompile(`MARKETING_VERSION = ([^;]+);`).FindAllStringSubmatch(string(pbxRaw), -1)
		if len(pbxMatches) != 6 {
			t.Fatalf("%s: expected 6 MARKETING_VERSION entries, got %d", pbxPath, len(pbxMatches))
		}
		for _, m := range pbxMatches {
			got := strings.Trim(strings.TrimSpace(m[1]), `"`)
			if got != want {
				t.Errorf("%s: MARKETING_VERSION %q != mobile-version.txt %q", pbxPath, got, want)
			}
		}
		pbxCpvMatches := regexp.MustCompile(`CURRENT_PROJECT_VERSION = ([^;]+);`).FindAllStringSubmatch(string(pbxRaw), -1)
		if len(pbxCpvMatches) != 6 {
			t.Fatalf("%s: expected 6 CURRENT_PROJECT_VERSION entries, got %d", pbxPath, len(pbxCpvMatches))
		}
		for _, m := range pbxCpvMatches {
			got := strings.Trim(strings.TrimSpace(m[1]), `"`)
			if got != wantBuild {
				t.Errorf("%s: CURRENT_PROJECT_VERSION %q != expected build number %q", pbxPath, got, wantBuild)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read %s: %v", pbxPath, err)
	}

	wantShortPlist := regexp.MustCompile(`<key>CFBundleShortVersionString</key>\s*<string>\$\(MARKETING_VERSION\)</string>`)
	for _, plist := range []string{
		filepath.Join("apple", "MyDouyinApp", "App", "Info-macOS.plist"),
		filepath.Join("apple", "MyDouyinApp", "App", "Info-iOS.plist"),
		filepath.Join("apple", "MyDouyinLiveActivity", "Info.plist"),
	} {
		raw, err := os.ReadFile(plist)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatalf("read %s: %v", plist, err)
		}
		if !wantShortPlist.Match(raw) {
			t.Errorf("%s: CFBundleShortVersionString must reference $(MARKETING_VERSION)", plist)
		}
	}
}
