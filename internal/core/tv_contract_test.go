//go:build !applecore

package core

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestCoreBridgeJNIExportsMatchKotlinAndBuildScript verifies JNI symbol parity
// across cmd/tvcore/main.go, Kotlin CoreBridge.kt, and scripts/build-android-tv-core.sh.
func TestCoreBridgeJNIExportsMatchKotlinAndBuildScript(t *testing.T) {
	goSrc, err := os.ReadFile(filepath.Join("..", "..", "cmd", "tvcore", "main.go"))
	if err != nil {
		t.Fatalf("read cmd/tvcore/main.go: %v", err)
	}
	ktSrc, err := os.ReadFile(filepath.Join("..", "..", "tv", "android", "app", "src", "main", "java", "dev", "margbug", "mydouyin", "tv", "core", "CoreBridge.kt"))
	if err != nil {
		t.Fatalf("read CoreBridge.kt: %v", err)
	}
	shSrc, err := os.ReadFile(filepath.Join("..", "..", "scripts", "build-android-tv-core.sh"))
	if err != nil {
		t.Fatalf("read scripts/build-android-tv-core.sh: %v", err)
	}

	prefix := "Java_dev_margbug_mydouyin_tv_core_CoreBridge_"
	goSyms := extractMatches(string(goSrc), `//export\s+`+prefix+`(\w+)`)
	ktSyms := extractMatches(string(ktSrc), `external\s+fun\s+(\w+)\s*\(`)
	shSyms := extractMatches(string(shSrc), prefix+`(\w+)`)

	if len(goSyms) == 0 {
		t.Fatal("no JNI exports found in cmd/tvcore/main.go")
	}
	if !reflect.DeepEqual(goSyms, ktSyms) {
		t.Errorf("JNI export mismatch: cmd/tvcore=%v vs CoreBridge.kt=%v", goSyms, ktSyms)
	}
	if !reflect.DeepEqual(goSyms, shSyms) {
		t.Errorf("JNI export mismatch: cmd/tvcore=%v vs build-android-tv-core.sh=%v", goSyms, shSyms)
	}
}

// TestCoreRoutesCoverKotlinClientPaths verifies every HTTP method + /api/v1/* path
// called by Kotlin CoreClient.kt is registered in internal/core/server.go.
func TestCoreRoutesCoverKotlinClientPaths(t *testing.T) {
	srvSrc, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatalf("read server.go: %v", err)
	}
	ktSrc, err := os.ReadFile(filepath.Join("..", "..", "tv", "android", "app", "src", "main", "java", "dev", "margbug", "mydouyin", "tv", "core", "CoreClient.kt"))
	if err != nil {
		t.Fatalf("read CoreClient.kt: %v", err)
	}

	routeRe := regexp.MustCompile(`"(GET|POST|PUT|DELETE)\s+(/api/v1/[^"]+)"`)
	paramRe := regexp.MustCompile(`\{[^}]+\}`)
	routes := map[string]bool{}
	for _, m := range routeRe.FindAllStringSubmatch(string(srvSrc), -1) {
		routes[m[1]+" "+paramRe.ReplaceAllString(m[2], "{*}")] = true
	}
	if len(routes) == 0 {
		t.Fatal("no /api/v1 routes parsed from server.go")
	}

	kt := string(ktSrc)
	v1CallRe := regexp.MustCompile(`v1\(([^)]+)\)`)
	locs := v1CallRe.FindAllStringSubmatchIndex(kt, -1)
	if len(locs) == 0 {
		t.Fatal("no v1(...) calls parsed from CoreClient.kt")
	}
	checked := 0
	for _, loc := range locs {
		argsStr := kt[loc[2]:loc[3]]
		if strings.Contains(argsStr, "vararg ") {
			continue // helper declaration `private fun v1(vararg segments: String)`
		}
		rawArgs := strings.Split(argsStr, ",")
		var segs []string
		for _, a := range rawArgs {
			a = strings.TrimSpace(a)
			if strings.HasPrefix(a, `"`) && strings.HasSuffix(a, `"`) {
				segs = append(segs, strings.Trim(a, `"`))
			} else if a != "" {
				segs = append(segs, "{*}")
			}
		}
		if len(segs) == 0 {
			continue
		}
		// Infer HTTP method from the immediately preceding expression in CoreClient.kt.
		prefixStart := max(0, loc[0]-64)
		prefix := kt[prefixStart:loc[0]]
		method := "GET"
		switch {
		case strings.Contains(prefix, `"DELETE"`):
			method = "DELETE"
		case strings.Contains(prefix, `"PUT"`):
			method = "PUT"
		case strings.Contains(prefix, `"POST"`), regexp.MustCompile(`\bpost\s*(<.*>)?\s*\(\s*$`).MatchString(prefix):
			method = "POST"
		case strings.Contains(prefix, "importAuth"):
			method = "POST"
		}
		// Handle `val url = v1("auth", mode.id, "import").build()` followed by `execute[AndDecode]("POST", url, ...)`
		suffixEnd := min(len(kt), loc[1]+120)
		suffix := kt[loc[1]:suffixEnd]
		if m := regexp.MustCompile(`execute(?:AndDecode)?\(\s*"(GET|POST|PUT|DELETE)"`).FindStringSubmatch(suffix); len(m) == 2 {
			method = m[1]
		}
		checked++
		key := method + " /api/v1/" + strings.Join(segs, "/")
		if !routes[key] {
			t.Errorf("CoreClient.kt calls %q (from v1(%s)) which is not registered in internal/core/server.go", key, argsStr)
		}
	}
	if checked == 0 {
		t.Fatal("no v1(...) client calls verified")
	}
}

// TestContractFixturesCoverCoreClientModels ensures any new @Serializable wire
// model introduced in Models.kt and referenced by CoreClient.kt is also covered
// by ContractJsonTest.kt (preventing silent Go/Kotlin contract drift).
func TestContractFixturesCoverCoreClientModels(t *testing.T) {
	modelsSrc, err := os.ReadFile(filepath.Join("..", "..", "tv", "android", "app", "src", "main", "java", "dev", "margbug", "mydouyin", "tv", "core", "Models.kt"))
	if err != nil {
		t.Fatalf("read Models.kt: %v", err)
	}
	clientSrc, err := os.ReadFile(filepath.Join("..", "..", "tv", "android", "app", "src", "main", "java", "dev", "margbug", "mydouyin", "tv", "core", "CoreClient.kt"))
	if err != nil {
		t.Fatalf("read CoreClient.kt: %v", err)
	}
	testSrc, err := os.ReadFile(filepath.Join("..", "..", "tv", "android", "app", "src", "test", "java", "dev", "margbug", "mydouyin", "tv", "core", "ContractJsonTest.kt"))
	if err != nil {
		t.Fatalf("read ContractJsonTest.kt: %v", err)
	}

	modelRe := regexp.MustCompile(`@Serializable\s+data\s+class\s+(\w+)`)
	models := modelRe.FindAllStringSubmatch(string(modelsSrc), -1)
	if len(models) == 0 {
		t.Fatal("no @Serializable data classes found in Models.kt")
	}
	clientText := string(clientSrc)
	testText := string(testSrc)
	for _, m := range models {
		name := m[1]
		wordRe := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`)
		if !wordRe.MatchString(clientText) {
			continue
		}
		if !wordRe.MatchString(testText) {
			t.Errorf("CoreClient.kt uses @Serializable model %q, but ContractJsonTest.kt does not test it (keep Go contract_fixtures.json and ContractJsonTest.kt in sync)", name)
		}
	}
}

// TestCoreEventsMatchKotlinParser ensures every WS /api/v1/events type emitted
// by Go internal/core/events.go is handled by Kotlin Events.kt and vice versa.
func TestCoreEventsMatchKotlinParser(t *testing.T) {
	goSrc, err := os.ReadFile("events.go")
	if err != nil {
		t.Fatalf("read events.go: %v", err)
	}
	ktSrc, err := os.ReadFile(filepath.Join("..", "..", "tv", "android", "app", "src", "main", "java", "dev", "margbug", "mydouyin", "tv", "core", "Events.kt"))
	if err != nil {
		t.Fatalf("read Events.kt: %v", err)
	}

	goEvs := extractMatches(string(goSrc), `Ev\w+\s*=\s*"([^"]+)"`)
	ktEvs := extractMatches(string(ktSrc), `"([^"]+)"\s*->\s*CoreJson\.decodeFromJsonElement`)

	if len(goEvs) == 0 {
		t.Fatal("no Ev* constants found in events.go")
	}
	if !reflect.DeepEqual(goEvs, ktEvs) {
		t.Errorf("WS event type mismatch: Go events.go=%v vs Kotlin Events.kt=%v", goEvs, ktEvs)
	}
}

func extractMatches(src, pattern string) []string {
	re := regexp.MustCompile(pattern)
	seen := map[string]bool{}
	var out []string
	for _, m := range re.FindAllStringSubmatch(src, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	slices.Sort(out)
	return out
}
