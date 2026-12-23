# MyMedia

**开源原生多端影音、短剧、小说与有声书客户端（Go 共享内核 + Apple Silicon SwiftUI + Android TV）**

**简体中文** · [English](README.en.md)

[![Apache-2.0](https://img.shields.io/badge/License-Apache%202.0-2563eb?style=flat-square)](LICENSE)

[平台与架构](#平台与架构) · [内置模式](#内置模式) · [从源码构建与测试](#从源码构建与测试) · [性能记录](PERFORMANCE.md) · [更新日志](CHANGELOG.md) · [贡献指南](CONTRIBUTING.md)

MyMedia 以统一的 Go 共享内核驱动 Apple 原生 SwiftUI 与 Android TV 客户端，集成 **哔哩哔哩、YouTube、红果短剧、人人视频、懂片帝、TVBox 影视、番茄小说、喜马拉雅** 八种模式。视频直走系统硬件解码管线，无需 Electron、FFmpeg 或 Node / Deno / yt-dlp，国内平台直连与海外代理自动隔离。

> [!IMPORTANT]
> MyMedia 是个人开源项目，与上述任何内容平台均无官方关联。数据仅存于本地，零遥测收集；请仅使用个人账号并遵守对应平台条款。
>
> TVBox 模式不内置、不提供也不推荐任何片源；番茄小说模式仅直读免费章节，不绕过任何付费鉴权。自定义书源、订阅源与第三方插件均由用户自行配置，请自行确认其合法性。

---

## 平台与架构

| 端侧 / 模块 | 系统与架构要求 | 实现与管线 | 说明 |
| --- | --- | --- | --- |
| **Go 共享内核** | Go `1.27.3+` | `internal/core`、`cmd/ioscore`、`cmd/tvcore` | 协议解析、代理分块缓存、流式 CENC/MKV/TS/FLV 解封装与 `CoreSuspend/CoreResume` 生命周期 |
| **macOS** | macOS 15.0+（`arm64` Apple Silicon） | 原生 SwiftUI（Swift 6.0）+ AVFoundation 硬解 | [XcodeGen 配置](apple/project.yml) · [构建 Apple Core](scripts/build-apple-core.sh) |
| **iOS / iPadOS** | iOS 18.0+（`arm64`） | 原生 SwiftUI（Swift 6.0）+ AVFoundation + 灵动岛扩展 | [打包未签名 IPA](scripts/build-ios-ipa.sh) |
| **Android TV** | Android 9+（API 28+，`arm64-v8a` / `armeabi-v7a` / `universal`） | Kotlin + Jetpack Compose for TV + Media3（0 WebView） | [分架构打包说明](tv/android/README.md) |

---

## 内置模式

| 模式 | 对应内核模块 | 说明 |
| --- | --- | --- |
| **哔哩哔哩（MyBili）** | [mode_bili.go](internal/core/mode_bili.go) | App / 网页双推荐源、DASH 多 CDN 加速、分段弹幕与登录 |
| **YouTube（MyYouTube）** | [mode_youtube.go](internal/core/mode_youtube.go) | 纯 Go SABR 播放、多音轨/双语字幕、章节与 OAuth2 登录 |
| **红果短剧（MyHongguo）** | [mode_hongguo.go](internal/core/mode_hongguo.go) | 免登录短剧/漫剧、流式 CENC 解密与连播 |
| **人人视频（MyRenren）** | [mode_renren.go](internal/core/mode_renren.go) | 美剧 / 韩剧 / 日剧 / 电影 / 动漫直连与弹幕 |
| **懂片帝（Dongpian）** | [mode_dongpian.go](internal/core/mode_dongpian.go) | 多线路播放与弹幕 |
| **影视（MyTV / TVBox）** | [mode_tvbox.go](internal/core/mode_tvbox.go) | TVBox 订阅、WebDAV、MKV 多音轨/字幕、M3U 直播与可选 T3 引擎 |
| **番茄小说（MyFanqie）** | [mode_fanqie.go](internal/core/mode_fanqie.go) | 免登录直读免费章节、书架与进度同步、评注与听书 |
| **喜马拉雅（MyXimalaya）** | [mode_ximalaya.go](internal/core/mode_ximalaya.go) | 有声书/播客、文稿与跨端历史续播 |

---

## 从源码构建与测试

### Go 共享内核与仓库不变量

需要 **Go 1.27.3+**：

```sh
# 单元测试与仓库不变量校验
go test -short . ./internal/...

# Apple / TV 条件编译配置测试
go test -short -tags coreheadless,applecore ./internal/core ./cmd/ioscore
go test -short -tags coreheadless,tvcore ./internal/core
```

### Apple 客户端（macOS / iOS）

```sh
# 构建 Apple XCFramework（ios-arm64 / ios-arm64-simulator / macos-arm64）
./scripts/build-apple-core.sh --copy-to apple

# 运行 MyDouyinKit SwiftPM 单元测试
swift test --package-path apple/MyDouyinKit

# 打包未签名 iOS arm64 IPA（需要 Xcode 与 xcodegen）
./scripts/build-ios-ipa.sh
```

### Android TV 客户端

需要 Go、JDK 17 或 21、Android SDK / NDK 与 Python 3（详见 [tv/android/README.md](tv/android/README.md)）：

```sh
# 构建 Debug 包并运行 JVM 单元测试
./scripts/build-android-tv.sh --test debug

# 本机侧载签名 Release 分包与体积基线检查
./scripts/build-android-tv.sh --test --local-sign release
python3 scripts/check-tv-apk-sizes.py
```

### 跨端契约校验

```sh
./scripts/test-mobile-contracts.sh
```

---

## 性能与演进

- **性能实测与治理记录**：[PERFORMANCE.md](PERFORMANCE.md)
- **版本更新日志**：[CHANGELOG.md](CHANGELOG.md)
- **工程进度**：[PROGRESS.md](PROGRESS.md)

---

## 贡献与开源许可

- **反馈与贡献**：提交 Issue 请使用 [Issue 表单](https://github.com/margbug01/MyDouyin/issues/new/choose)，提交 PR 前请阅读 [CONTRIBUTING.md](CONTRIBUTING.md)。
- **致谢**：感谢 [openhongguo](https://github.com/beilunyang/openhongguo)、[gen2brain/h265](https://github.com/gen2brain/h265)、[coder/websocket](https://github.com/coder/websocket)、[andybalholm/brotli](https://github.com/andybalholm/brotli)、[FongMi/TV](https://github.com/FongMi/TV) 等开源项目。
- **开源许可**：[Apache License 2.0](LICENSE)
