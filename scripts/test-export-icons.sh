#!/usr/bin/env bash
# Exercise the public icon command without altering any checked-in artwork.
set -euo pipefail
cd "$(dirname "$0")/.."
work="$(mktemp -d "${TMPDIR:-/tmp}/icon-test.XXXXXX")"
trap 'rm -rf "$work"' EXIT
apple=apple/MyDouyinApp/Resources/Assets.xcassets/AppIcon.appiconset
android=tv/android/app/src/main/res
mkdir -p "$work/scripts" "$work/$apple"
cp scripts/{build-ios-icon.sh,export-icons.swift} "$work/scripts/"
cp "$apple/AppIcon-iOS.png" "$work/$apple/"
cd "$work"
mkdir -p "$android"/{drawable-xhdpi,drawable-xxxhdpi}

# A checkout containing only the maintained clients must be sufficient.
bash scripts/build-ios-icon.sh
[[ ! -e ios ]]
[[ ! -e resources/icon.png ]]
for file in "$apple"/AppIcon-mac-{16,32,64,128,256,512,1024}.png \
    "$android"/drawable-{xxxhdpi/ic_launcher_foreground,xhdpi/tv_banner}.webp; do
    [[ -s "$file" ]] || { echo "Missing icon $file" >&2; exit 1; }
done
for webp in "$android"/drawable-{xxxhdpi/ic_launcher_foreground,xhdpi/tv_banner}.webp; do
    [[ "$(od -An -tx1 -N4 "$webp" | tr -d ' \n')" == "52494646" && \
       "$(od -An -tx1 -j8 -N4 "$webp" | tr -d ' \n')" == "57454250" ]] || {
        echo "Invalid WebP header in $webp" >&2
        exit 1
    }
done
for forbidden in "$android"/drawable-{xxxhdpi/ic_launcher_foreground,xhdpi/tv_banner}.png \
    "$android"/mipmap-{m,h,xh,xxh,xxxh}dpi/ic_launcher.{png,webp}; do
    [[ ! -e "$forbidden" ]] || { echo "Unexpected obsolete icon $forbidden" >&2; exit 1; }
done

echo "Icon export passed"
