# MyDouyin Design Invariants

Hard engineering rules for automated agents and PR reviewers. Violations fail `go test -short . ./internal/...`.

## 1. Release & Maintenance Scope

- **Maintained clients**: Apple Silicon (`apple/`: macOS 15+, iOS/iPadOS 18+, SwiftUI) and Android TV (`tv/android/`: ARM `arm64-v8a` / `armeabi-v7a`, Kotlin/Compose), backed by the shared Go core (`internal/core/`, `cmd/ioscore/`, `cmd/tvcore/`).
- Version lives in `mobile-version.txt`.

## 2. Mobile Co-Maintenance & Contract Sync

| Scope | Maintained source and build entry | Contract coverage |
| --- | --- | --- |
| Shared Go core | `internal/core/`, `cmd/ioscore/`, `cmd/tvcore/` | `internal/core/contract_test.go` generates and checks `internal/core/testdata/contract_fixtures.json` |
| Apple SwiftUI | `apple/project.yml` defines `MyDouyinMobile` (iOS/iPadOS), `MyDouyinMac` and the Live Activity extension. Use `scripts/build-apple-core.sh` and `scripts/build-ios-ipa.sh`. | `apple/MyDouyinKit` owns `CoreBridge/WireModels.swift` and `MyDouyinKitTests/CoreContractTests.swift` |
| Android TV | `tv/android/` and `scripts/build-android-tv.sh` | `core/Models.kt` and `core/ContractJsonTest.kt` read the same fixtures |

Check shared UX changes on both shipping clients. After Go wire changes, regenerate the fixture from Go, then update both clients' affected models and tests. Never edit the JSON fixture by hand.

```bash
go test ./internal/core -run '^TestContractFixturesInSync$' -update-contract
```

Run `./scripts/test-mobile-contracts.sh` from an Apple Silicon Mac with Xcode, Go, JDK 17 and the Android SDK. It checks Go, Swift and Kotlin without rewriting fixtures. It builds the Apple framework if absent. After changes to the native bridge (including lifecycle hooks `MyDouyinCoreSuspend`/`MyDouyinCoreResume` on Apple [13 exported symbols] and `nativeSuspend`/`nativeResume` on Android TV [6 JNI symbols, verified by `internal/core/tv_contract_test.go`]), rebuild both cores with `./scripts/build-apple-core.sh --copy-to apple` and `./scripts/build-android-tv-core.sh` before testing or device installs.

The icon master is `apple/MyDouyinApp/Resources/Assets.xcassets/AppIcon.appiconset/AppIcon-iOS.png`. Use `./scripts/build-ios-icon.sh` to export assets and `./scripts/test-export-icons.sh` to check isolation in a temporary directory.

The TV layout defaults to remote navigation. Keep the explicit touch override and both focus paths covered by `TvFocusVisibilityTest`. Device detection also controls theme and reader defaults.

## 3. Native Playback & No Bundled FFmpeg

- Never commit FFmpeg executables or DLLs (`ffmpeg*`, `ffprobe*`, `avcodec*`, `avformat*`, `avutil*`, `avfilter*`, `swresample*`, `swscale*`). Enforced by `TestNoBundledFFmpegBinaries`.
- Changes under `internal/media/` or `internal/netproxy/` are high-risk and require human review.

## 4. Test Integrity & Isolation

- Never delete, skip, or weaken existing test assertions (`*_test.go`, `*Test.kt`, `*Tests.swift`, `scripts/test-*.sh`) to make a fix pass.
- Every bug fix must add behavior-level regression tests covering the user-visible failure mode.
- Isolate temporary files and caches in tests: use `t.TempDir()` in Go tests and `$TMPDIR` in shell scripts; never write to `~/Library/Caches` (enforced by `TestTestsIsolateTempAndCacheDirs`).
