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
mkdir -p resources \
    "$android"/{drawable-xhdpi,drawable-xxxhdpi,mipmap-{m,h,xh,xxh,xxxh}dpi}

# A checkout containing only the maintained clients must be sufficient.
bash scripts/build-ios-icon.sh
[[ ! -e ios ]]
for file in "$apple"/AppIcon-mac-{16,32,64,128,256,512,1024}.png \
    "$android"/mipmap-{m,h,xh,xxh,xxxh}dpi/ic_launcher.png \
    "$android"/drawable-{xxxhdpi/ic_launcher_foreground,xhdpi/tv_banner}.png \
    resources/icon.png; do
    [[ -s "$file" ]] || { echo "Missing icon $file" >&2; exit 1; }
done

echo "Icon export passed"
