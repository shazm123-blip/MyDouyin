#!/usr/bin/env bash
# Check direct Gradle invocation, without relying on the release wrapper.
set -euo pipefail
cd "$(dirname "$0")/../tv/android"
check_version() {
    local expected="$1"
    shift
    ./gradlew --console=plain :app:generateReleaseBuildConfig "$@"
    local config=app/build/generated/source/buildConfig/release/dev/margbug/mydouyin/tv/BuildConfig.java
    grep -Fq "VERSION_NAME = \"$expected-tv\";" "$config" || {
        echo "Expected $expected-tv in Gradle release" >&2
        grep VERSION_NAME "$config" >&2
        exit 1
    }
}
check_version 1.23.45 -PtvVersion=1.23.45
check_version "$(tr -d '\r\n' < ../../mobile-version.txt)"
