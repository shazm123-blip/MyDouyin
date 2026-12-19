#!/usr/bin/env bash
# Run the shared Go fixtures and the two shipping clients' contract suites on macOS.
set -euo pipefail
cd "$(dirname "$0")/.."

go test -short -count=1 ./internal/core \
    -run '^Test(ContractFixtures|CoreBridgeJNIExports|CoreRoutesCoverKotlin|CoreEventsMatchKotlin)'

if [[ ! -d apple/MyDouyinCore.xcframework ]]; then
    ./scripts/build-apple-core.sh --copy-to apple
fi
swift test --package-path apple/MyDouyinKit --filter CoreContractTests

version="$(cat mobile-version.txt)"
cd tv/android
./gradlew --console=plain -PtvVersion="$version" testDebugUnitTest \
    --tests 'dev.margbug.mydouyin.tv.core.ContractJsonTest'
