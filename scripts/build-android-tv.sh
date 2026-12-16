#!/usr/bin/env bash
# Build the Android TV APK (tv/android): arm64-v8a pure Android TV (minSdk 28).
# Unless --skip-core is given, first build the Go core (libmydouyin_core.so)
# with scripts/build-android-tv-core.sh, which copies it into
# tv/android/app/src/main/jniLibs/.
#
# Usage:
#   ./scripts/build-android-tv.sh [--abi arm64-v8a|armeabi-v7a]... [--skip-core] [--test] [--release-dir DIR] [debug|release]
#
#   --skip-core    keep whatever .so is already in jniLibs (an APK without one
#                  starts, then shows "内核缺失" instead of the app)
#   --test         run the JVM unit tests (testDebugUnitTest) before assembling
#   --release-dir  copy the signed release APK into DIR/android-tv as
#                  mydouyin-tv-<version>-arm64-v8a.apk, where publish-release.sh
#                  uploads it with the desktop release built into DIR
#
# Environment: JAVA_HOME (default: Homebrew OpenJDK 17 or 21), ANDROID_HOME
# (default: ~/Library/Android/sdk or /opt/homebrew/share/android-commandlinetools).
# A release build is signed when tv/android/keystore.properties names a key, and
# left unsigned otherwise.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
APP="$ROOT/tv/android"

VARIANT=debug
SKIP_CORE=0
RUN_TESTS=0
RELEASE_DIR=""
ABIS=()
while [[ $# -gt 0 ]]; do
	case "$1" in
	--abi) ABIS+=("$2"); shift 2 ;;
	--skip-core) SKIP_CORE=1; shift ;;
	--test) RUN_TESTS=1; shift ;;
	debug|release) VARIANT="$1"; shift ;;
	--release-dir) RELEASE_DIR="$2"; shift 2 ;;
	-h|--help) sed -n '2,20p' "$0"; exit 0 ;;
	*) echo "unknown option: $1" >&2; exit 2 ;;
	esac
done
[[ ${#ABIS[@]} -gt 0 ]] || ABIS=(arm64-v8a)
if [[ -n $RELEASE_DIR && $RELEASE_DIR != /* ]]; then
	RELEASE_DIR="$PWD/$RELEASE_DIR"
fi

if [[ -z "${JAVA_HOME:-}" ]]; then
	for candidate in \
		/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home \
		/opt/homebrew/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home; do
		if [[ -x "$candidate/bin/java" ]]; then
			JAVA_HOME="$candidate"
			break
		fi
	done
fi
export JAVA_HOME="${JAVA_HOME:-/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home}"
if [[ -z "${ANDROID_HOME:-}" ]]; then
	for candidate in "$HOME/Library/Android/sdk" /opt/homebrew/share/android-commandlinetools; do
		if [[ -d "$candidate/platforms" ]]; then
			ANDROID_HOME="$candidate"
			break
		fi
	done
fi
export ANDROID_HOME="${ANDROID_HOME:-/opt/homebrew/share/android-commandlinetools}"
export ANDROID_SDK_ROOT="$ANDROID_HOME"
[[ -x "$JAVA_HOME/bin/java" ]] || { echo "JDK not found at JAVA_HOME=$JAVA_HOME" >&2; exit 1; }
[[ -d "$ANDROID_HOME/platforms" ]] || { echo "Android SDK not found at ANDROID_HOME=$ANDROID_HOME" >&2; exit 1; }

gradle=(./gradlew --console=plain)
app_build="$APP/app/build"
core_libs="$APP/app/src/main/jniLibs"
asset_prefix=mydouyin-tv

if [[ $SKIP_CORE -eq 0 ]]; then
	echo "==> Go core (scripts/build-android-tv-core.sh)"
	core_args=()
	for abi in "${ABIS[@]}"; do core_args+=(--abi "$abi"); done
	"$ROOT/scripts/build-android-tv-core.sh" "${core_args[@]}"
fi

for abi in "${ABIS[@]}"; do
	if [[ ! -f "$core_libs/$abi/libmydouyin_core.so" ]]; then
		echo "warning: no libmydouyin_core.so for $abi — the app will show the missing-core screen" >&2
	fi
done

cd "$APP"
tasks=()
[[ $RUN_TESTS -eq 1 ]] && tasks+=(testDebugUnitTest)
if [[ $VARIANT == release ]]; then tasks+=(assembleRelease); else tasks+=(assembleDebug); fi
abi_prop=$(IFS=,; echo "${ABIS[*]}")
echo "==> gradle -PtvAbis=$abi_prop ${tasks[*]}"
"${gradle[@]}" "-PtvAbis=$abi_prop" "${tasks[@]}"

out="$app_build/outputs/apk/$VARIANT"
echo "==> APKs ($VARIANT)"
found=0
for apk in "$out"/*.apk; do
	[[ -f "$apk" ]] || continue
	found=1
	printf '  %6s MB  %s\n' "$(du -m "$apk" | cut -f1)" "${apk#"$ROOT"/}"
done
[[ $found -eq 1 ]] || { echo "no APK produced in $out" >&2; exit 1; }
if [[ $VARIANT == release ]] && ls "$out"/*-unsigned.apk >/dev/null 2>&1; then
	echo "note: release APKs are unsigned (no tv/android/keystore.properties)"
fi

if [[ -n $RELEASE_DIR ]]; then
	[[ $VARIANT == release ]] || { echo "--release-dir takes a release build" >&2; exit 2; }
	[[ -d $RELEASE_DIR ]] || { echo "no release directory $RELEASE_DIR" >&2; exit 1; }
	if ls "$out"/*-unsigned.apk >/dev/null 2>&1; then
		echo "refusing to publish unsigned APKs: a TV cannot install them" >&2
		exit 1
	fi
	version=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["version"])' "$ROOT/mygo.json")
	mkdir -p "$RELEASE_DIR/android-tv"
	for abi in "${ABIS[@]}"; do
		apk="$out/app-$abi-release.apk"
		[[ -f $apk ]] || { echo "missing $apk" >&2; exit 1; }
		name="$asset_prefix-$version-$abi.apk"
		cp "$apk" "$RELEASE_DIR/android-tv/$name"
		# TV owners check the APK against SHA256SUMS before sideloading it (#93).
		if [[ -f $RELEASE_DIR/SHA256SUMS ]]; then
			grep -v "  $name\$" "$RELEASE_DIR/SHA256SUMS" > "$RELEASE_DIR/SHA256SUMS.tmp" || true
			echo "$(shasum -a 256 "$apk" | cut -d' ' -f1)  $name" >> "$RELEASE_DIR/SHA256SUMS.tmp"
			mv "$RELEASE_DIR/SHA256SUMS.tmp" "$RELEASE_DIR/SHA256SUMS"
		fi
	done
	echo "==> copied into ${RELEASE_DIR#"$ROOT"/}/android-tv"
fi
