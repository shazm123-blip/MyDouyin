# MyMedia

**Open-source native client for video, short dramas, novels, and audiobooks (Go shared core + Apple Silicon SwiftUI + Android TV)**

[简体中文](README.md) · **English**

[![Apache-2.0](https://img.shields.io/badge/License-Apache%202.0-2563eb?style=flat-square)](LICENSE)

[Platforms & Architecture](#platforms-and-architecture) · [Built-in Modes](#built-in-modes) · [Build & Test](#build-from-source-and-test) · [Performance](PERFORMANCE.md) · [Changelog](CHANGELOG.md) · [Contributing](CONTRIBUTING.md)

MyMedia drives native Apple SwiftUI and Android TV clients from a single Go shared core, integrating eight modes: **bilibili, YouTube, Hongguo Short Dramas, Renren Video, Dongpian, MyTV (TVBox), Fanqie Novel, and Ximalaya**. Video decodes through native OS hardware pipelines without Electron, FFmpeg, or Node / Deno / yt-dlp, with domestic direct traffic isolated from overseas proxies.

> [!IMPORTANT]
> MyMedia is an independent open-source project unaffiliated with any content platform listed above. All data stays local with zero telemetry. Use only with your own accounts and follow each platform's terms of service.
>
> MyTV ships with no built-in content or recommended sources. MyFanqie reads free chapters directly and never bypasses paid authentication. Custom book sources, subscriptions, and third-party plugins are user-supplied; verify that you have the right to use them.

---

## Platforms and architecture

| Platform / Module | Requirements | Implementation | Details |
| --- | --- | --- | --- |
| **Go Shared Core** | Go `1.27.3+` | `internal/core`, `cmd/ioscore`, `cmd/tvcore` | Protocol clients, chunked proxy cache, streaming CENC/MKV/TS/FLV demuxing, and `CoreSuspend/CoreResume` lifecycle |
| **macOS** | macOS 15.0+ (`arm64` Apple Silicon) | Native SwiftUI (Swift 6.0) + AVFoundation hardware decode | [XcodeGen spec](apple/project.yml) · [Build Apple Core](scripts/build-apple-core.sh) |
| **iOS / iPadOS** | iOS 18.0+ (`arm64`) | Native SwiftUI (Swift 6.0) + AVFoundation + Live Activity extension | [Build unsigned IPA](scripts/build-ios-ipa.sh) |
| **Android TV** | Android 9+ (API 28+, `arm64-v8a` / `armeabi-v7a` / `universal`) | Kotlin + Jetpack Compose for TV + Media3 (0 WebView) | [ABI build guide](tv/android/README.md) |

---

## Built-in modes

| Mode | Core module | Summary |
| --- | --- | --- |
| **bilibili (`MyBili`)** | [mode_bili.go](internal/core/mode_bili.go) | App/Web feeds, multi-CDN DASH acceleration, segmented danmaku, and login |
| **YouTube (`MyYouTube`)** | [mode_youtube.go](internal/core/mode_youtube.go) | Pure-Go SABR playback, multi-audio/bilingual subtitles, chapters, and OAuth2 login |
| **Hongguo (`MyHongguo`)** | [mode_hongguo.go](internal/core/mode_hongguo.go) | Login-free short & animated dramas, streaming CENC decryption, and continuous play |
| **Renren Video (`MyRenren`)** | [mode_renren.go](internal/core/mode_renren.go) | US/KR/JP dramas, movies & anime via pure-Go client with danmaku |
| **Dongpian** | [mode_dongpian.go](internal/core/mode_dongpian.go) | Multi-source playback with danmaku |
| **MyTV (`TVBox`)** | [mode_tvbox.go](internal/core/mode_tvbox.go) | TVBox subscriptions, WebDAV, MKV multi-audio/subtitles, M3U live TV, and optional T3 spider engine |
| **Fanqie Novel (`MyFanqie`)** | [mode_fanqie.go](internal/core/mode_fanqie.go) | Login-free free chapters, shelf & progress sync, comments, and TTS |
| **Ximalaya (`MyXimalaya`)** | [mode_ximalaya.go](internal/core/mode_ximalaya.go) | Audiobooks & podcasts, manuscripts, and cross-device playback history |

---

## Build from source and test

### Go shared core and repository invariants

Requires **Go 1.27.3+**:

```sh
# Unit tests and repository invariants
go test -short . ./internal/...

# Apple and Android TV build-tag configurations
go test -short -tags coreheadless,applecore ./internal/core ./cmd/ioscore
go test -short -tags coreheadless,tvcore ./internal/core
```

### Apple clients (macOS / iOS)

```sh
# Build Apple XCFramework (ios-arm64 / ios-arm64-simulator / macos-arm64)
./scripts/build-apple-core.sh --copy-to apple

# Run MyDouyinKit SwiftPM unit tests
swift test --package-path apple/MyDouyinKit

# Package an unsigned iOS arm64 IPA (requires Xcode and xcodegen)
./scripts/build-ios-ipa.sh
```

### Android TV client

Requires Go, JDK 17 or 21, Android SDK / NDK, and Python 3 (see [tv/android/README.md](tv/android/README.md)):

```sh
# Build Debug APK and run JVM unit tests
./scripts/build-android-tv.sh --test debug

# Build local-signed Release split APKs and check size baselines
./scripts/build-android-tv.sh --test --local-sign release
python3 scripts/check-tv-apk-sizes.py
```

### Cross-platform contract tests

```sh
./scripts/test-mobile-contracts.sh
```

---

## Performance and history

- **Benchmarks & audits**: [PERFORMANCE.md](PERFORMANCE.md)
- **Changelog**: [CHANGELOG.md](CHANGELOG.md)
- **Engineering progress**: [PROGRESS.md](PROGRESS.md)

---

## Contributing and license

- **Issues & PRs**: Use the [issue form](https://github.com/margbug01/MyDouyin/issues/new/choose) and read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a PR.
- **Acknowledgements**: Built with [openhongguo](https://github.com/beilunyang/openhongguo), [gen2brain/h265](https://github.com/gen2brain/h265), [coder/websocket](https://github.com/coder/websocket), [andybalholm/brotli](https://github.com/andybalholm/brotli), and [FongMi/TV](https://github.com/FongMi/TV).
- **License**: [Apache License 2.0](LICENSE)
