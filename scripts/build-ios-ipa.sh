#!/usr/bin/env bash
# Build an unsigned arm64-only iOS/iPadOS .ipa ready for
# Free Apple ID / SideStore / AltStore / Sideloadly installation & auto-refresh.
#
# Usage:
#   ./scripts/build-ios-ipa.sh [--version X.Y.Z] [--release-dir DIR | --out PATH]
#       [--no-live-activity] [--rebuild-core | --skip-core] [--config Release|Debug]
#
# Options:
#   --no-live-activity  Omit MyDouyinLiveActivity.appex so only 1 App ID is consumed
#                       (recommended if your free Apple ID 7-day 10-App-ID quota is tight).
#   --rebuild-core      Force rebuild of apple/MyDouyinCore.xcframework before packaging.
#   --skip-core         Require a prebuilt core. Release builds otherwise rebuild it.
#   --config NAME       Xcode build configuration (default: Release).
#   --out PATH          Output .ipa path (default: build.noindex/MyMedia-iOS-arm64.ipa).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

INCLUDE_LIVE_ACTIVITY=1
REBUILD_CORE=0
CONFIG="Release"
SKIP_CORE=0
VERSION="$(<mobile-version.txt)"
RELEASE_DIR=""
OUT_IPA=""

while [[ $# -gt 0 ]]; do
	case "$1" in
	--no-live-activity) INCLUDE_LIVE_ACTIVITY=0; shift ;;
	--rebuild-core) REBUILD_CORE=1; shift ;;
	--skip-core) SKIP_CORE=1; shift ;;
	--version) VERSION="$2"; shift 2 ;;
	--release-dir) RELEASE_DIR="$2"; shift 2 ;;
	--config) CONFIG="$2"; shift 2 ;;
	--out) OUT_IPA="$2"; shift 2 ;;
	-h|--help) sed -n '2,15p' "$0"; exit 0 ;;
	*) echo "unknown option: $1" >&2; exit 2 ;;
	esac
done

die() { echo "$*" >&2; exit 2; }
[[ $VERSION =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "Invalid version: $VERSION"
IFS='.' read -r VER_MAJOR VER_MINOR VER_PATCH <<<"$VERSION"
BUILD_NUMBER=$((10#$VER_MAJOR * 10000 + 10#$VER_MINOR * 100 + 10#$VER_PATCH))
[[ $CONFIG == Release || $CONFIG == Debug ]] || die "Invalid configuration"
[[ $SKIP_CORE == 0 || $REBUILD_CORE == 0 ]] || die "Conflicting core options"
if [[ -n $RELEASE_DIR ]]; then
	[[ -z $OUT_IPA ]] || die "Choose either --release-dir or --out"
	OUT_IPA="$RELEASE_DIR/ios/mydouyin-ios-$VERSION-unsigned.ipa"
	[[ $SKIP_CORE == 1 ]] || REBUILD_CORE=1
fi
OUT_IPA="${OUT_IPA:-$ROOT/build.noindex/MyMedia-iOS-arm64.ipa}"
CORE="$ROOT/apple/MyDouyinCore.xcframework/ios-arm64"
if [[ $REBUILD_CORE == 1 || ! -s "$CORE/libmydouyin_core.a" ]] || ! grep -q MyDouyinCoreBeginImage "$CORE/Headers/mydouyin_core.h" || ! grep -q MyDouyinCoreRequestHandle "$CORE/Headers/mydouyin_core.h"; then
	[[ $SKIP_CORE == 0 ]] || die "Missing or incompatible Apple core"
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
	MARKETING_VERSION="$VERSION" \
	CURRENT_PROJECT_VERSION="$BUILD_NUMBER" \
	ARCHS=arm64 \
	ONLY_ACTIVE_ARCH=NO \
	CODE_SIGNING_ALLOWED=NO \
	CODE_SIGNING_REQUIRED=NO \
	CODE_SIGN_IDENTITY="" \
	build >/dev/null

APP_SRC="$DERIVED/Build/Products/${CONFIG}-iphoneos/MyMedia.app"
[[ -d "$APP_SRC" ]] || { echo "Built app not found at $APP_SRC" >&2; exit 1; }

STAGE="$(mktemp -d "${TMPDIR:-/tmp}/mydouyin-ipa.XXXXXX")"
trap 'rm -rf "$STAGE"' EXIT
mkdir -p "$STAGE/Payload"
cp -R "$APP_SRC" "$STAGE/Payload/MyMedia.app"

APP_DST="$STAGE/Payload/MyMedia.app"
if [[ "$INCLUDE_LIVE_ACTIVITY" -eq 0 ]]; then
	echo "==> --no-live-activity: removing PlugIns/MyDouyinLiveActivity.appex (1 App ID mode)"
	rm -rf "$APP_DST/PlugIns/MyDouyinLiveActivity.appex"
	/usr/libexec/PlistBuddy -c "Set :NSSupportsLiveActivities false" "$APP_DST/Info.plist"
fi

# Clean stray Finder metadata before zipping
find "$APP_DST" -name ".DS_Store" -delete

# The main player uses the system WebKit for WebM and YouTube. Never ship a
# private copy or link WebKit into the lightweight Live Activity extension.
verify_bundle() {
	local bundle="$1" name="$2" links
	[[ $(lipo -archs "$bundle/$name") == arm64 ]] || die "Expected arm64 only: $name"
	[[ $(plutil -extract CFBundleShortVersionString raw "$bundle/Info.plist") == "$VERSION" ]] || die "Version mismatch: $name"
	links="$(otool -L "$bundle/$name")"
	if grep -q 'WebKit.framework/' <<<"$links"; then
		[[ $name == MyMedia ]] || die "Unexpected WebKit dependency: $name"
		if grep 'WebKit.framework/' <<<"$links" | grep -vE '^[[:space:]]*/System/Library/Frameworks/WebKit.framework/WebKit ' >/dev/null; then
			die "Non-system WebKit dependency: $name"
		fi
	fi
}
[[ -z $(find "$APP_DST" -iname WebKit.framework -print) ]] || die "Bundled WebKit is not allowed"
verify_bundle "$APP_DST" MyMedia
if [[ $INCLUDE_LIVE_ACTIVITY == 1 ]]; then
	verify_bundle "$APP_DST/PlugIns/MyDouyinLiveActivity.appex" MyDouyinLiveActivity
fi

mkdir -p "$(dirname "$OUT_IPA")"
OUT_IPA="$(cd "$(dirname "$OUT_IPA")" && pwd)/$(basename "$OUT_IPA")"
(cd "$STAGE" && zip -qr -9 package.ipa Payload)
unzip -tq "$STAGE/package.ipa"
[[ ! -d "$OUT_IPA" ]] || die "Expected a file path for --out"
mv -f "$STAGE/package.ipa" "$OUT_IPA"

SIZE="$(du -h "$OUT_IPA" | cut -f1 | tr -d ' ')"
echo "==> Packaged $OUT_IPA ($SIZE)"
echo "    Ready for SideStore / AltStore / Sideloadly"
