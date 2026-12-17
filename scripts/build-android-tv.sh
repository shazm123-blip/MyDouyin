#!/usr/bin/env bash
# One Android TV APK for arm64-v8a and armeabi-v7a (Android 9+).
# Usage: scripts/build-android-tv.sh [--skip-core] [--test] [--version X.Y.Z]
#        [--local-sign | --release-dir DIR] [debug|release]
# --local-sign signs a local release with the Android debug key. Never publish it.
# --release-dir requires the release keystore in tv/android/keystore.properties.
# --skip-core reuses BOTH previously built libraries.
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
LOCAL_SIGN=0
VERSION=""
ABIS=(arm64-v8a armeabi-v7a)
while [[ $# -gt 0 ]]; do
	case "$1" in
	--version) VERSION=$2; shift 2 ;;
	--local-sign) LOCAL_SIGN=1; shift ;;
	--abi) echo "APK builds always include both ARM ABIs. Use build-android-tv-core.sh --abi for native diagnostics." >&2; exit 2 ;;
	--skip-core) SKIP_CORE=1; shift ;;
	--test) RUN_TESTS=1; shift ;;
	debug|release) VARIANT="$1"; shift ;;
	--release-dir) RELEASE_DIR="$2"; shift 2 ;;
	-h|--help) sed -n '2,11p' "$0"; exit 0 ;;
	*) echo "unknown option: $1" >&2; exit 2 ;;
	esac
done
if [[ $LOCAL_SIGN == 1 && ( $VARIANT != release || -n $RELEASE_DIR ) ]]; then
	echo "--local-sign is for local release builds only" >&2; exit 2
fi
if [[ -n $RELEASE_DIR && ( $VARIANT != release || ! -d $RELEASE_DIR ) ]]; then
	echo "--release-dir requires a release build and an existing directory" >&2; exit 2
fi
[[ -n $VERSION ]] || VERSION=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["version"])' "$ROOT/mygo.json")
[[ $VERSION =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "invalid version: $VERSION" >&2; exit 2; }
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
	"$ROOT/scripts/build-android-tv-core.sh"
fi

for abi in "${ABIS[@]}"; do
	[[ -s "$core_libs/$abi/libmydouyin_core.so" ]] || {
		echo "Missing $abi core. Rebuild without --skip-core." >&2; exit 1
	}
done

cd "$APP"
tasks=()
[[ $RUN_TESTS -eq 1 ]] && tasks+=(testDebugUnitTest)
if [[ $VARIANT == release ]]; then tasks+=(assembleRelease); else tasks+=(assembleDebug); fi
echo "==> Android TV universal $VERSION ${tasks[*]}"
"${gradle[@]}" "-PtvVersion=$VERSION" "-PtvLocalSigning=$LOCAL_SIGN" "${tasks[@]}"

out="$app_build/outputs/apk/$VARIANT"
apk=$(python3 - "$out" "$VERSION" <<'PYAPK'
import json, pathlib, sys, zipfile
out = pathlib.Path(sys.argv[1])
meta = json.loads((out / 'output-metadata.json').read_text())
[item] = meta['elements']
if item['filters'] or item['versionName'] != sys.argv[2] + '-tv':
    sys.exit('Unexpected split APK or version')
apk = out / item['outputFile']
with zipfile.ZipFile(apk) as package:
    for abi, bits, machine in [('armeabi-v7a', 1, 40), ('arm64-v8a', 2, 183)]:
        with package.open(f'lib/{abi}/libmydouyin_core.so') as lib:
            hdr = lib.read(20)
        if hdr[:4] != bytes.fromhex('7f454c46') or hdr[4:6] != bytes([bits, 1]) or int.from_bytes(hdr[18:20], 'little') != machine:
            sys.exit(f'Invalid native library for {abi}')
print(apk)
PYAPK
)
echo "==> $apk (armeabi-v7a + arm64-v8a)"
if [[ $apk == *-unsigned.apk ]]; then
	[[ -z $RELEASE_DIR && $LOCAL_SIGN == 0 ]] || { echo "Refusing unsigned release" >&2; exit 1; }
	echo "Unsigned release. Configure keystore.properties or use --local-sign for local installation."
elif [[ -n $RELEASE_DIR || $LOCAL_SIGN == 1 ]]; then
	dest=${RELEASE_DIR:-"$ROOT/build.noindex"}/android-tv
	mkdir -p "$dest"
	name="$asset_prefix-$VERSION-universal.apk"
	cp "$apk" "$dest/$name"
	echo "==> $dest/$name"
	if [[ -n $RELEASE_DIR && -f $RELEASE_DIR/SHA256SUMS ]]; then
		sums="$RELEASE_DIR/SHA256SUMS"
		awk -v file="$name" '$2 != file' "$sums" > "$sums.tmp"
		echo "$(shasum -a 256 "$apk" | cut -d' ' -f1)  $name" >> "$sums.tmp"
		mv "$sums.tmp" "$sums"
	fi
fi
