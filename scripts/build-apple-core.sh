#!/usr/bin/env bash
# Build MyDouyinCore.xcframework for Apple Silicon macOS (15+) and iOS/iPadOS (18+)
# from cmd/ioscore (-buildmode=c-archive), with zero WebKit, zero mygo, zero purego,
# and no Intel (amd64) or Mac Catalyst slices.
#
# Usage:
#   ./scripts/build-apple-core.sh [--out DIR] [--slice macos|device|simulator]... [--copy-to DIR]
#
# Slices (all arm64):
#   macos     -> macosx/arm64 (macos-arm64, macOS 15.0+)
#   device    -> iphoneos/arm64 (ios-arm64, iOS/iPadOS 18.0+)
#   simulator -> iphonesimulator/arm64 (ios-arm64-simulator, iOS/iPadOS 18.0+)
#
# Default builds all three slices into build.noindex/apple-core/MyDouyinCore.xcframework.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

SLICES=()
OUT="$ROOT/build.noindex/apple-core"
COPY_TO=""
while [[ $# -gt 0 ]]; do
	case "$1" in
	--slice) SLICES+=("$2"); shift 2 ;;
	--out) OUT="$2"; shift 2 ;;
	--copy-to) COPY_TO="$2"; shift 2 ;;
	-h|--help) sed -n '2,15p' "$0"; exit 0 ;;
	*) echo "unknown option: $1" >&2; exit 2 ;;
	esac
done
[[ ${#SLICES[@]} -gt 0 ]] || SLICES=(macos device simulator)
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"

GO="${GO:-$(command -v go || true)}"
[[ -n "$GO" ]] || GO="$HOME/.local/bin/go"
[[ -x "$GO" ]] || { echo "go not found (set GO=...)" >&2; exit 1; }

MIN_IOS=18.0
MIN_MACOS=15.0
SYMBOLS=(_MyDouyinCoreBeginImage _MyDouyinCoreBeginRequest _MyDouyinCoreCancelImage _MyDouyinCoreCancelRequest _MyDouyinCoreFreeString _MyDouyinCoreImage _MyDouyinCoreRequest _MyDouyinCoreRequestHandle _MyDouyinCoreResume _MyDouyinCoreStart _MyDouyinCoreStop _MyDouyinCoreSuspend _MyDouyinCoreTrim)

check_deps() {
	local target_goos="$1"
	echo "==> dependency graph ($target_goos/arm64)"
	local deps desktop
	deps="$(CGO_ENABLED=1 GOOS="$target_goos" GOARCH=arm64 "$GO" list -tags coreheadless,applecore -deps ./cmd/ioscore)"
	desktop="$(grep -E '^github\.com/(egoist/mygo|ebitengine/purego)(/|$)' <<<"$deps" || true)"
	if [[ -n "$desktop" ]]; then
		echo "cmd/ioscore pulls desktop packages into $target_goos build:" >&2
		echo "$desktop" >&2
		exit 1
	fi
	echo "    $(wc -l <<<"$deps" | tr -d ' ') packages, 0 mygo, 0 purego"
}

NEED_IOS=0
NEED_MACOS=0
for slice in "${SLICES[@]}"; do
	case "$slice" in
	macos) NEED_MACOS=1 ;;
	device|simulator) NEED_IOS=1 ;;
	*) echo "unsupported slice $slice (macos, device or simulator)" >&2; exit 2 ;;
	esac
done
[[ "$NEED_MACOS" -eq 1 ]] && check_deps darwin
[[ "$NEED_IOS" -eq 1 ]] && check_deps ios

HEADERS="$OUT/headers"
rm -rf "$HEADERS"
mkdir -p "$HEADERS"
cat >"$HEADERS/mydouyin_core.h" <<'EOF'
#ifndef MYDOUYIN_CORE_H
#define MYDOUYIN_CORE_H

#ifdef __cplusplus
extern "C" {
#endif

char* MyDouyinCoreStart(const char* dataDir, const char* cacheDir, const char* configJSON);
void MyDouyinCoreStop(void);
void MyDouyinCoreTrim(int level);
void MyDouyinCoreSuspend(void);
char* MyDouyinCoreResume(void);
unsigned long long MyDouyinCoreBeginImage(void);
void MyDouyinCoreCancelImage(unsigned long long id);
char* MyDouyinCoreImage(unsigned long long id, const char* target, const char* auth, int* status, int* length);
unsigned long long MyDouyinCoreBeginRequest(void);
void MyDouyinCoreCancelRequest(unsigned long long id);
char* MyDouyinCoreRequestHandle(unsigned long long id, const char* method, const char* target, const char* auth, const void* body, int size, int* status, int* length);
char* MyDouyinCoreRequest(const char* method, const char* target, const char* auth, const void* body, int size, int* status, int* length);
void MyDouyinCoreFreeString(char* s);

#ifdef __cplusplus
}
#endif

#endif
EOF
cat >"$HEADERS/module.modulemap" <<'EOF'
module MyDouyinCore {
    header "mydouyin_core.h"
    export *
    link "resolv"
    link framework "CoreFoundation"
    link framework "JavaScriptCore"
    link framework "Security"
}
EOF

XCF_ARGS=()
WANT_IDS=()
for slice in "${SLICES[@]}"; do
	case "$slice" in
	macos)
		sdk=macosx
		goos=darwin
		id=macos-arm64
		minver="$MIN_MACOS"
		;;
	device)
		sdk=iphoneos
		goos=ios
		id=ios-arm64
		minver="$MIN_IOS"
		;;
	simulator)
		sdk=iphonesimulator
		goos=ios
		id=ios-arm64-simulator
		minver="$MIN_IOS"
		;;
	esac
	dir="$OUT/$slice"
	lib="$dir/libmydouyin_core.a"
	sysroot="$(xcrun --sdk "$sdk" --show-sdk-path)"
	case "$slice" in
	macos) flags="-arch arm64 -isysroot $sysroot -mmacosx-version-min=$MIN_MACOS" ;;
	device) flags="-arch arm64 -isysroot $sysroot -miphoneos-version-min=$MIN_IOS" ;;
	simulator) flags="-arch arm64 -isysroot $sysroot -mios-simulator-version-min=$MIN_IOS" ;;
	esac
	mkdir -p "$dir"
	echo "==> $slice ($sdk/arm64, min $minver)"
	CGO_ENABLED=1 GOOS="$goos" GOARCH=arm64 \
		CC="$(xcrun --sdk "$sdk" --find clang)" CXX="$(xcrun --sdk "$sdk" --find clang++)" \
		CGO_CFLAGS="$flags" CGO_CXXFLAGS="$flags" CGO_LDFLAGS="$flags" \
		"$GO" build -tags coreheadless,applecore -trimpath -buildmode=c-archive -ldflags "-s -w" -o "$lib" ./cmd/ioscore
	rm -f "$dir/libmydouyin_core.h"

	syms="$(nm -gU "$lib" 2>/dev/null | awk '{print $NF}' | grep '^_MyDouyinCore' | sort -u)"
	want="$(printf '%s\n' "${SYMBOLS[@]}")"
	if [[ "$syms" != "$want" ]]; then
		echo "$lib exports:" >&2; echo "$syms" >&2
		echo "want:" >&2; echo "$want" >&2
		exit 1
	fi
	echo "    $(du -h "$lib" | cut -f1 | tr -d ' ')  ${lib#$ROOT/}  (${#SYMBOLS[@]} symbols)"
	XCF_ARGS+=(-library "$lib" -headers "$HEADERS")
	WANT_IDS+=("$id")
done

XCF="$OUT/MyDouyinCore.xcframework"
rm -rf "$XCF"
xcodebuild -create-xcframework "${XCF_ARGS[@]}" -output "$XCF" >/dev/null
ids="$(plutil -extract AvailableLibraries json -o - "$XCF/Info.plist" | grep -o '"LibraryIdentifier":"[^"]*"' | cut -d'"' -f4 | sort)"
want="$(printf '%s\n' "${WANT_IDS[@]}" | sort)"
[[ "$ids" == "$want" ]] || { echo "$XCF has slices [$ids], want [$want]" >&2; exit 1; }
echo "==> $(du -sh "$XCF" | cut -f1 | tr -d ' ')  ${XCF#$ROOT/}  ($(tr '\n' ' ' <<<"$ids" | sed 's/ $//'))"

if [[ -n "$COPY_TO" ]]; then
	mkdir -p "$COPY_TO"
	rm -rf "$COPY_TO/MyDouyinCore.xcframework"
	cp -R "$XCF" "$COPY_TO/"
	echo "    -> $COPY_TO/MyDouyinCore.xcframework"
fi
