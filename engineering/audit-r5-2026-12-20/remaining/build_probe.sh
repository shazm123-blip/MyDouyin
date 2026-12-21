#!/bin/bash
# Run at the repository root. The app runs in its own simulator sandbox.
set -eu
here="$(cd "$(dirname "$0")" && pwd)"
out="$PWD/build.noindex/remaining-r5"
app="$out/CoverProbe.app"
mkdir -p "$app"
cp "$here/cover_probe.swift.txt" "$out/CoverProbe.swift"
xcrun --sdk iphonesimulator swiftc -parse-as-library -swift-version 6 \
  -target arm64-apple-ios18.0-simulator -sdk "$(xcrun --sdk iphonesimulator --show-sdk-path)" \
  apple/MyDouyinKit/Sources/MyDouyinKit/Cache/CoverResponseCache.swift "$out/CoverProbe.swift" -o "$app/CoverProbe"
python3 - "$app/Info.plist" <<'PY'
import sys, plistlib
with open(sys.argv[1], "wb") as out:
    plistlib.dump(dict(CFBundleExecutable="CoverProbe", CFBundleIdentifier="dev.margbug.mydouyin.probe.covers",
                       CFBundleName="CoverProbe", CFBundlePackageType="APPL", CFBundleVersion="1",
                       CFBundleShortVersionString="1.0", MinimumOSVersion="18.0",
                       CFBundleSupportedPlatforms=["iPhoneSimulator"], UIDeviceFamily=[1, 2], UILaunchScreen={}), out)
PY
codesign --force --sign - "$app"
