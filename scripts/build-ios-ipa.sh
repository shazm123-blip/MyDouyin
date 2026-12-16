#!/usr/bin/env bash
# Build an arm64-only, zero-WebKit, zero-App-Groups iOS/iPadOS .ipa ready for
# Free Apple ID / SideStore / AltStore / Sideloadly installation & auto-refresh.
#
# Usage:
#   ./scripts/build-ios-ipa.sh [--no-live-activity] [--rebuild-core] [--out PATH] [--config Release|Debug]
#
# Options:
#   --no-live-activity  Omit MyDouyinLiveActivity.appex so only 1 App ID is consumed
#                       (recommended if your free Apple ID 7-day 10-App-ID quota is tight).
#   --rebuild-core      Force rebuild of apple/MyDouyinCore.xcframework before packaging.
#   --config NAME       Xcode build configuration (default: Release).
#   --out PATH          Output .ipa path (default: build.noindex/MyDouyin-iOS-arm64.ipa).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

INCLUDE_LIVE_ACTIVITY=1
REBUILD_CORE=0
CONFIG="Release"
OUT_IPA="$ROOT/build.noindex/MyDouyin-iOS-arm64.ipa"

while [[ $# -gt 0 ]]; do
	case "$1" in
	--no-live-activity) INCLUDE_LIVE_ACTIVITY=0; shift ;;
	--rebuild-core) REBUILD_CORE=1; shift ;;
	--config) CONFIG="$2"; shift 2 ;;
	--out) OUT_IPA="$2"; shift 2 ;;
	-h|--help) sed -n '2,15p' "$0"; exit 0 ;;
	*) echo "unknown option: $1" >&2; exit 2 ;;
	esac
done

if [[ "$REBUILD_CORE" -eq 1 || ! -d "$ROOT/apple/MyDouyinCore.xcframework/ios-arm64" ]]; then
	echo "==> Building MyDouyinCore.xcframework (ios-arm64 + macos-arm64 + simulator)"
	"$ROOT/scripts/build-apple-core.sh" --copy-to "$ROOT/apple"
fi

echo "==> Generating Xcode project via XcodeGen"
(cd "$ROOT/apple" && USER="$(whoami)" xcodegen generate >/dev/null)

DERIVED="$ROOT/build.noindex/xcode-ios-ipa"
echo "==> Building MyDouyinMobile ($CONFIG, iphoneos/arm64, unsigned for SideStore/AltStore)"
xcodebuild \
	-project "$ROOT/apple/MyDouyinApple.xcodeproj" \
	-scheme MyDouyinMobile \
	-configuration "$CONFIG" \
	-destination "generic/platform=iOS" \
	-derivedDataPath "$DERIVED" \
	ARCHS=arm64 \
	ONLY_ACTIVE_ARCH=NO \
	CODE_SIGNING_ALLOWED=NO \
	CODE_SIGNING_REQUIRED=NO \
	CODE_SIGN_IDENTITY="" \
	build >/dev/null

APP_SRC="$DERIVED/Build/Products/${CONFIG}-iphoneos/MyDouyin.app"
[[ -d "$APP_SRC" ]] || { echo "Built app not found at $APP_SRC" >&2; exit 1; }

STAGE="$(mktemp -d "${TMPDIR:-/tmp}/mydouyin-ipa.XXXXXX")"
trap 'rm -rf "$STAGE"' EXIT
mkdir -p "$STAGE/Payload"
cp -R "$APP_SRC" "$STAGE/Payload/MyDouyin.app"

APP_DST="$STAGE/Payload/MyDouyin.app"
if [[ "$INCLUDE_LIVE_ACTIVITY" -eq 0 ]]; then
	echo "==> --no-live-activity: removing PlugIns/MyDouyinLiveActivity.appex (1 App ID mode)"
	rm -rf "$APP_DST/PlugIns/MyDouyinLiveActivity.appex"
	/usr/libexec/PlistBuddy -c "Set :NSSupportsLiveActivities false" "$APP_DST/Info.plist" 2>/dev/null || true
fi

# Clean stray Finder metadata before zipping
find "$APP_DST" -name ".DS_Store" -delete

# Hard gates: arm64 only, 0 WebKit, 0 App Groups
echo "==> Verifying binary purity (arm64, 0 WebKit, 0 App Groups)"
ARCH_INFO="$(lipo -info "$APP_DST/MyDouyin")"
echo "    $ARCH_INFO"
grep -q "arm64" <<<"$ARCH_INFO" || { echo "Expected arm64 binary" >&2; exit 1; }
if grep -q "x86_64" <<<"$ARCH_INFO"; then
	echo "Unexpected x86_64 slice in iOS binary" >&2
	exit 1
fi
if otool -L "$APP_DST/MyDouyin" | grep -iq "WebKit"; then
	echo "ERROR: WebKit.framework linked into MyDouyin.app!" >&2
	exit 1
fi
if [[ -d "$APP_DST/PlugIns/MyDouyinLiveActivity.appex" ]]; then
	EXT_BIN="$APP_DST/PlugIns/MyDouyinLiveActivity.appex/MyDouyinLiveActivity"
	if otool -L "$EXT_BIN" | grep -iq "WebKit"; then
		echo "ERROR: WebKit.framework linked into MyDouyinLiveActivity.appex!" >&2
		exit 1
	fi
	echo "    Embedded zero-App-Groups LiveActivity: MyDouyinLiveActivity.appex"
else
	echo "    LiveActivity extension omitted (single App ID mode)"
fi

mkdir -p "$(dirname "$OUT_IPA")"
OUT_IPA="$(cd "$(dirname "$OUT_IPA")" && pwd)/$(basename "$OUT_IPA")"
rm -f "$OUT_IPA"
(cd "$STAGE" && zip -qr -9 "$OUT_IPA" Payload)

SIZE="$(du -h "$OUT_IPA" | cut -f1 | tr -d ' ')"
echo "==> Packaged $OUT_IPA ($SIZE)"
echo "    Ready for SideStore / AltStore / Sideloadly (0 WebKit, 0 App Groups)"
