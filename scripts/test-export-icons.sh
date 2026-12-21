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
for file in "$apple"/AppIcon-iOS-{120,152,167,180}.jpg \
    "$apple"/AppIcon-mac-{16,32,64,128,256,512,1024}.png \
    "$android"/drawable-{xxxhdpi/ic_launcher_foreground,xhdpi/tv_banner}.webp; do
    [[ -s "$file" ]] || { echo "Missing icon $file" >&2; exit 1; }
done
for size in 120 152 167 180; do
    jpg="$apple/AppIcon-iOS-${size}.jpg"
    [[ "$(od -An -tx1 -N3 "$jpg" | tr -d ' \n')" == "ffd8ff" ]] || {
        echo "Invalid JPEG header in $jpg" >&2
        exit 1
    }
    props="$(sips -g pixelWidth -g pixelHeight -g hasAlpha -g format "$jpg")"
    grep -q "pixelWidth: ${size}$" <<<"$props" || { echo "Unexpected width in $jpg: $props" >&2; exit 1; }
    grep -q "pixelHeight: ${size}$" <<<"$props" || { echo "Unexpected height in $jpg: $props" >&2; exit 1; }
    grep -q "hasAlpha: no$" <<<"$props" || { echo "Unexpected alpha channel in $jpg: $props" >&2; exit 1; }
    grep -q "format: jpeg$" <<<"$props" || { echo "Unexpected format in $jpg: $props" >&2; exit 1; }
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
