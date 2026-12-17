# MyMedia 完整技术规划蓝图（Rust Core + 全 SwiftUI + 谷歌原生 Android TV）

> 规划日期：2026-12-15（已按讨论定稿修订） · 协议与交互参考仓库：`/Volumes/Project/Project/MyDouyin` (`v0.3.16`)
> 仓库路径：`/Volumes/Project/Project/MyMedia` · 包名体系：`dev.mymedia.*`
> 技术路线：**Rust 从零构建共享核心** · **Apple（iOS / iPadOS / macOS Apple Silicon）全 SwiftUI 原生开发** · **Android TV（ARM）全谷歌原生开发** · **纯 ARM 生态（排除全部 x86 / x86_64 / AMD64，暂不考虑 Windows / Linux）**

> [!IMPORTANT]
> **核心研发铁律**
> 1. `/Volumes/Project/Project/MyDouyin` 仅作协议细节、界面信息架构与风控避坑参考，**严禁直接复制或搬运旧代码**；Rust Core、Apple SwiftUI 与 Android TV 原生代码必须全部从零编写。
> 2. 前端界面必须严格遵循 **Apple HIG** 与 **Android TV 原生视觉/交互规范**，并充分落地两端的原生平台特色能力。

---

## 一、产品边界与三端差异化内容矩阵

### 1. 明确砍掉的模块（Non-Goals）
从立项第一天起坚持架构洁癖，砍掉高维护成本的重型包袱：
- **不做动态插件市场与 JAR/DEX 爬虫引擎**：不引入 JVM/DEX 运行时、不加载外部 TVBox 爬虫脚本（TV 端影视点播仅以纯 Rust 内置源实现 `人人视频` 与 `懂片帝`）。
- **不做聚合直播**：不接入虎牙/斗鱼/多宫格直播（省去整套 HTTP-FLV / MPEG-TS 实时直播转封装）。
- **不做重型社交**：不接入抖音私信收发与群聊（避开重型常驻 WebView 与高频账号风控）。
- **不做付费破解**：B 站 4K 严格依赖有效大会员（支持本地多账号借用大会员流）；番茄仅读免费章节。
- **暂不做私有片库**：WebDAV / Emby / Jellyfin 媒体库本轮不纳入，后续另行评估（注：WebDAV 仅用于三端数据同步）。
- **不绑定付费 Apple 开发者账号专属能力**：当前按自签 / 免费个人证书兼容设计，**跳过 CloudKit**（改由 Rust 层 WebDAV 统一同步），不强绑 CarPlay 与 App Group 扩展（灵动岛/小组件），保证免费自签零报错编译。
- **暂不考虑 Windows / Linux 与 Docker 伴侣**：彻底摆脱 Media Foundation / GStreamer / JRE 21 包袱。
- **全面排除 x86 / x86_64（AMD64 / Intel Mac）兼容**：
  - macOS **仅支持 Apple Silicon（`aarch64-apple-darwin`）**，不编 Intel Mac、不做 `lipo` 通用胖二进制；
  - iOS / 模拟器仅支持 `aarch64-apple-ios` 与 `aarch64-apple-ios-sim`；
  - Android TV **将 `arm64-v8a`（现代 64 位主力版）与 `armeabi-v7a`（老旧 32 位兼容版）彻底物理拆分为两套独立工程与独立安装包**，代码不混写、SO 不混编、APK 不打 universal 胖包，且彻底排除 `x86` / `x86_64` ABI；
  - **排期策略**：先集中把主力端（Apple + `tv-android-v8a`）做稳，再独立启动 `tv-android-v7a` 兼容工程。

### 2. 三端内容与功能分层（编译期按 Cargo Feature 精确裁剪）

| 内容源 / 能力 | Cargo Feature | Android TV（客厅大屏） | macOS（桌面工作/摸鱼） | iOS / iPadOS（移动全能） |
| :--- | :--- | :---: | :---: | :---: |
| **哔哩哔哩** | `bili` (`src-bili`) | **主力**（4K/HDR/弹幕/番剧/SponsorBlock） | **主力**（多窗/画中画/离线下载） | **主力**（横竖屏/空间音频/后台听/离线下载） |
| **YouTube** | `youtube` (`src-youtube`) | **主力**（4K/双语字幕/原声轨） | **主力**（双语字幕/章节/代理） | **主力**（通勤/后台音频/双语字幕） |
| **红果短剧** | `hongguo` (`src-hongguo`) | **默认编入**（客厅休闲连播，非默认首屏） | **支持**（置顶小窗/侧栏刷剧） | **主力**（免广告竖屏秒切） |
| **人人视频** | `rr` (`src-rr`) | **主力**（纯 Rust 内置 · 归入「影视」入口） | **不编入** | **不编入** |
| **懂片帝** | `dongpian` (`src-dongpian`) | **主力**（纯 Rust 内置 · 归入「影视」入口） | **不编入** | **不编入** |
| **抖音 / TikTok** | `douyin` (`src-douyin`) | **绝不编入** | **支持**（置顶小窗/听音频） | **主力**（竖屏秒切/锁屏听抖音） |
| **番茄小说** | `fanqie` (`src-fanqie`) | **绝不编入** | **支持**（窄窗阅读/听书/整本缓存） | **主力**（免费章/段评/TTS/整本缓存） |
| **喜马拉雅** | `ximalaya` (`src-ximalaya`) | **绝不编入** | **支持**（菜单栏与底栏迷你条/离线下载） | **主力**（锁屏听书/AirPods 播控/离线下载） |
| **离线下载引擎** | `download` | **不编入** | **支持**（B站无损 MP4 Remux / 喜马拉雅 / 番茄） | **支持**（B站无损 MP4 Remux / 喜马拉雅 / 番茄） |

---

## 二、总体架构图

```mermaid
flowchart TB
    subgraph Apple["Apple Multiplatform App (全 SwiftUI · iOS 17+ / iPadOS 17+ / macOS 14+ · HIG)"]
        SUI_UI["SwiftUI 视图树 (浅/深色随系统 · 播放页暗黑)\nNavigationSplitView / TabView / 多窗 / 置顶小窗 / MenuBarExtra"]
        SUI_Media["纯 SwiftUI 媒体与原生音频生态\n极薄 AVPlayerLayer + PiP / AirPods 空间音频 / Canvas 弹幕 / 原生字幕 Overlay"]
    end

    subgraph AndroidTV_V8["Android TV 主力版 (tv-android-v8a · 仅 arm64-v8a · API 26+)"]
        ATV8_UI["Kotlin 2.x + Jetpack Compose for TV (深色影院风)\n首次引导 + 记忆直达 + 左侧栏(B站/YT/影视/红果) + 原生字幕/弹幕"]
        ATV8_Media["Media3 (原生 DASH 优先) + 帧率匹配 + HDMI 音频透传 + 片头片尾跳过"]
    end

    subgraph AndroidTV_V7["Android TV 32位兼容版 (tv-android-v7a · 仅 armeabi-v7a · API 22+ · v8a稳定后启动)"]
        ATV7_UI["独立传统 View / Leanback 轻量原生工程 (零 Compose 开销 · 包名 .v7a)"]
        ATV7_Media["Media3 低配加固 (H.264 优先 / 540p 降档 / 8s 看门狗 / 8 MiB 缓存)"]
    end

    subgraph FFI["UniFFI 跨语言强类型桥接 (纯 ARM 独立构建，互不混包)"]
        SwiftFFI["Swift 6 XCFramework (纯 arm64: macOS + iOS + iOS-Sim)"]
        KotlinV8["Kotlin JNI (.so 仅 arm64-v8a · tv-v8a feature)"]
        KotlinV7["Kotlin JNI (.so 仅 armeabi-v7a · tv-v7a feature)"]
    end

    subgraph RustCore["Rust Shared Core Workspace (100% 从零构建)"]
        subgraph Base["公共底座 crates"]
            M1["core-model: 统一领域模型 / 字幕时间轴模型 / CoreError"]
            M2["core-net: 双栈 reqwest (国内强直连 / 海外支持跟随系统或手动代理)"]
            M3["core-media: 本地零拷贝代理 (HLS多声道透传 / DASH多CDN / CENC / SABR / 字幕解析 / 无损MP4 Remux)"]
            M4["core-store: SQLite WAL (防断电增量落盘) + WebDAV 三端统一同步 + X25519 局域网配对"]
            M5["core-sign: 纯 Rust 签名算法 (WBI / SM3 / a_bogus / x_bogus / hgsign / rr / fq)"]
        end
        subgraph Sources["Cargo Feature 条件编译平台 crates"]
            P1["src-bili"]
            P2["src-youtube (+ rquickjs)"]
            P3["src-hongguo"]
            P4["src-rr (仅TV)"]
            P5["src-dongpian (仅TV)"]
            P6["src-douyin (仅Apple)"]
            P7["src-fanqie (仅Apple)"]
            P8["src-ximalaya (仅Apple)"]
        end
    end

    SUI_UI & SUI_Media --> SwiftFFI
    ATV8_UI & ATV8_Media --> KotlinV8
    ATV7_UI & ATV7_Media --> KotlinV7
    SwiftFFI --> RustCore
    KotlinV8 --> RustCore
    KotlinV7 --> RustCore
    M3 -.->|"音视频流 127.0.0.1:随机端口 (带一次性Token + 锁屏保活重连)"| SUI_Media
    M3 -.->|"音视频流 127.0.0.1:随机端口 (带一次性Token)"| ATV8_Media
    M3 -.->|"音视频流 127.0.0.1:随机端口 (带一次性Token)"| ATV7_Media
```

---

## 三、仓库 Monorepo 目录结构

直接平铺在 `/Volumes/Project/Project/MyMedia/` 下：

```text
MyMedia/
├── Cargo.toml                         # Rust Workspace 根配置 + release 体积/LTO 优化
├── rust-toolchain.toml                # 固定 Rust stable 工具链与纯 ARM targets
├── Docs/
│   └── NEW_PROJECT_PLAN.md            # 本技术规划蓝图
├── core/
│   ├── core-model/                    # 跨端共享数据结构、字幕轨道模型、下载任务模型、CoreError
│   ├── core-net/                      # 国内直连 / 海外双模式路由、Cookie/Token、QPS 限流
│   ├── core-sign/                     # 纯算法签名库（无网络依赖，全量离线单测）
│   ├── core-media/                    # 本地回环代理、HLS 多声道透传、DASH 多 CDN、CENC、SABR、字幕解析、无损 MP4 Remux
│   ├── core-store/                    # rusqlite (WAL)、下载元数据、WebDAV 三端同步引擎、X25519+AES-GCM 局域网配对
│   ├── src-bili/                      # 哔哩哔哩（实现 ContentSource）
│   ├── src-youtube/                   # YouTube（InnerTube + SABR + rquickjs 签名求解）
│   ├── src-hongguo/                   # 红果短剧（匿名设备 + CENC 密钥 + 原著联动）
│   ├── src-rr/                        # 人人视频（仅 TV：纯 Rust HTTP 协议 + 鉴权加密 + 弹幕）
│   ├── src-dongpian/                  # 懂片帝（仅 TV：纯 Rust 内置点播源）
│   ├── src-douyin/                    # 抖音 / TikTok（仅 Apple：短视频流 + 评论 + 听音频，无私信）
│   ├── src-fanqie/                    # 番茄小说（仅 Apple：免费章解码 + 段评 + TTS + 整本缓存）
│   ├── src-ximalaya/                  # 喜马拉雅（仅 Apple：公开专辑 + 文稿 + 云端历史 + 离线缓存）
│   ├── core-ffi/                      # UniFFI 出口 crate（按 feature 编出 apple 与 tv 产物）
│   └── uniffi-bindgen/                # 独立绑定生成 CLI（生成 Swift / Kotlin 胶水代码）
├── apple/                             # Apple Multiplatform 全 SwiftUI 工程（XcodeGen 管理）
│   ├── project.yml                    # iOS 17+ / iPadOS 17+ / macOS 14+ target，包名 dev.mymedia.app，纯 arm64
│   ├── Frameworks/                    # 产出的 MyMediaCore.xcframework（git ignored）
│   └── MyMedia/
│       ├── App/                       # @main MyMediaApp.swift (WindowGroup, 置顶小窗, MenuBarExtra, Commands)
│       ├── Core/                      # UniFFI Swift 绑定、AppStore (@Observable)、NativeHost 实现
│       ├── DesignSystem/              # Apple HIG 主题、浅/深色自适应、排版、Nuke 图片加载
│       ├── Audio/                     # AVAudioSession 空间音频、AirPods 耳机柄手势、NowPlayingCoordinator
│       ├── Player/                    # 极薄 PlayerSurfaceView + PiP、SwiftUI 播控层、Canvas 弹幕、原生字幕 Overlay
│       ├── Sync/                      # WebDAV 同步设置界面 + 局域网扫码推送给 TV
│       └── Features/                  # Browse / ShortFeed / LongPlayer / Reader / AudioBar / Downloads / Search / Library / Settings
├── tv-android-v8a/                    # 现代 64 位 Android TV 主力工程（独立 Gradle 工程，仅 arm64-v8a）
│   ├── build.gradle.kts               # applicationId = "dev.mymedia.tv", minSdk = 26, abiFilters = ["arm64-v8a"]
│   └── app/src/main/
│       ├── jniLibs/arm64-v8a/         # 仅存放 64 位 libcore_ffi.so
│       └── java/dev/mymedia/tv/       # Kotlin 2.x + Compose TV + Media3（首启引导 / 左侧栏 / 帧率匹配 / HDMI透传）
├── tv-android-v7a/                    # 老旧 32 位 Android TV 兼容工程（v8a 稳定后创建，完全独立）
│   ├── build.gradle.kts               # applicationId = "dev.mymedia.tv.v7a", minSdk = 22, abiFilters = ["armeabi-v7a"]
│   └── app/src/main/
│       ├── jniLibs/armeabi-v7a/       # 仅存放 32 位极致瘦身版 libcore_ffi.so
│       └── java/dev/mymedia/tv/v7a/   # 传统 View / Leanback + Media3（低内存 / H.264 优先 / 8s 看门狗）
└── scripts/
    ├── build-apple-core.sh            # 编译纯 Apple Silicon / ARM64 XCFramework + Swift 绑定
    ├── build-tv-v8a.sh                # 独立编译 arm64-v8a Rust .so + 打包 mymedia-tv-arm64-v8a.apk
    ├── build-tv-v7a.sh                # 独立编译 armeabi-v7a Rust .so + 打包 mymedia-tv-v7a-armeabi-v7a.apk
    └── check-all.sh                   # cargo test + swift/xcodebuild check + gradle test
```

---

## 四、技术层面详细设计

### 1. Rust Core（100% 从零构建规范）

#### 1.1 Workspace 与编译优化配置（根 `Cargo.toml`）

```toml
[workspace]
resolver = "2"
members = [
    "core/core-model",
    "core/core-net",
    "core/core-sign",
    "core/core-media",
    "core/core-store",
    "core/src-bili",
    "core/src-youtube",
    "core/src-hongguo",
    "core/src-rr",
    "core/src-dongpian",
    "core/src-douyin",
    "core/src-fanqie",
    "core/src-ximalaya",
    "core/core-ffi",
    "core/uniffi-bindgen",
]

[workspace.dependencies]
tokio = { version = "1", features = ["rt-multi-thread", "net", "time", "sync", "macros"] }
reqwest = { version = "0.12", default-features = false, features = ["rustls-tls", "gzip", "brotli", "deflate", "socks", "json", "stream"] }
hyper = { version = "1", features = ["server", "http1"] }
hyper-util = { version = "0.1", features = ["tokio"] }
http-body-util = "0.1"
bytes = "1"
serde = { version = "1", features = ["derive"] }
serde_json = "1"
prost = "0.13"
rusqlite = { version = "0.32", features = ["bundled"] }
uniffi = { version = "0.28", features = ["tokio"] }
aes = "0.8"
ctr = "0.9"
aes-gcm = "0.10"
x25519-dalek = { version = "2", features = ["static_secrets"] }
sm3 = "0.4"
rquickjs = { version = "0.8", features = ["bindgen", "classes"] }
thiserror = "2"
tracing = "0.1"

[profile.release]
opt-level = "s"        # tv-v7a 构建脚本覆盖为 "z"
lto = "thin"
codegen-units = 1
strip = true
panic = "abort"
```

#### 1.2 Cargo Features 按端精确裁剪（`core/core-ffi/Cargo.toml`）

```toml
[lib]
crate-type = ["staticlib", "cdylib"]   # staticlib -> Apple XCFramework，cdylib -> Android JNI .so

[features]
default = []
bili = ["dep:src-bili"]
youtube = ["dep:src-youtube"]
hongguo = ["dep:src-hongguo"]
rr = ["dep:src-rr"]
dongpian = ["dep:src-dongpian"]
douyin = ["dep:src-douyin"]
fanqie = ["dep:src-fanqie"]
ximalaya = ["dep:src-ximalaya"]
download = ["core-media/download"]     # 离线下载队列与 B站无损 MP4 Remux
low-mem = ["core-media/low-mem"]       # 仅在 tv-v7a 开启的编译期低内存预设

# 端侧构建预设
tv-v8a = ["bili", "youtube", "hongguo", "rr", "dongpian"]
tv-v7a = ["bili", "youtube", "hongguo", "rr", "dongpian", "low-mem"]
apple-all = ["bili", "youtube", "hongguo", "douyin", "fanqie", "ximalaya", "download"]
```

#### 1.3 双栈网络路由与海外双模式（`core-net`）

```rust
pub enum NetRoute {
    /// 国内平台（B站/红果/人人/懂片帝/抖音/番茄/喜马拉雅）：强制 no_proxy，避免国内 CDN 绕路或风控
    Direct,
    /// 海外平台（YouTube / TikTok）：支持两种运行模式热切换，无需重启
    Overseas,
}

pub enum OverseasProxyMode {
    /// 跟随系统网络 / 软路由透明代理 / 本机 Surge・Clash TUN（不额外配置应用层代理）
    SystemOrDirect,
    /// 手动指定应用层代理（HTTP / HTTPS / SOCKS5），与国内直连严格隔离
    Manual { url: String },
}
```

#### 1.4 统一平台抽象与 UniFFI 契约（`core-ffi`）

- 内部平台 crate 实现统一的 `ContentSource`（以及可选 `ReaderSource` / `AudioSource` / `DownloadableSource`）。
- **核心 UniFFI 接口要点**：
  - `ModeId`: `Bili | Youtube | Hongguo | Rr | Dongpian | Douyin | Tiktok | Fanqie | Ximalaya`
  - `ClientPlatform`: `AppleIos | AppleMacos | AndroidTvV8a | AndroidTvV7a`（传入 `open_play` 决定输出本地 HLS fMP4 还是原生 DASH MPD）
  - `PlaySession`:
    - `session_id`, `stream_url`, `stream_format` (`HlsFmp4 | DashMpd | DirectMp4 | DirectAudio`), `headers`
    - `qualities`, `audio_tracks`（含 `channels: u8`, `codec: String`, `is_spatial_capable: bool` 供 AirPods 空间音频与 HDMI 透传识别）
    - `subtitles`（含已解析或按需拉取的统一 `SubtitleCue` 时间轴）
    - `loudness_lufs`, `loudness_peak`, `skip_intro_ms`, `skip_outro_ms`
    - `resume_play(session_id)`：供 iOS 锁屏/后台挂起唤醒后重连本地回环代理恢复播放
  - `NativeHost`（反向原生桥）：
    - `keychain_get` / `keychain_set`（Apple Keychain / Android EncryptedSharedPreferences）
    - `web_eval`：**仅 Apple 端按需实现**；**Android TV 端彻底零 WebView 依赖**（直接返回 `CoreError::Unsupported`，TV 登录与代理全走原生扫码 / 手机 X25519 推送）。

#### 1.5 本地零拷贝流代理、空间音频透传与无损 Remux（`core-media`）

仅绑定 `127.0.0.1:0`，每条 `PlaySession` 生成 128-bit 一次性随机路径 Token：

1. **端侧差异化流输出策略**：
   - **Apple 端（`AVPlayer`）**：B 站 DASH 分离 `.m4s` 经本地代理包装为轻量 **HLS Master Playlist（fMP4）**，并在 `#EXT-X-MEDIA` / `#EXT-X-STREAM-INF` 中**严格保留多声道与杜比全景声属性**（如 `CHANNELS="6"` / `CHANNELS="16/JOC"`、`CODECS="ec-3"`），确保 iOS / macOS 正确触发 **AirPods 空间音频与头部追踪**；
   - **Android TV 端（`Media3`）**：对 B 站 / YouTube 优先输出本地代理的 **原生 DASH MPD**（Media3 原生硬解与 seek 最稳、同时支持多 CDN 分块测速与慢尾块对冲，且直出多声道供 HDMI 音频透传）；仅红果 CENC、YouTube SABR 等特殊加密流走本地流式解密/重封装代理。
2. **红果 CENC 流式解密**：首轮 512 KiB Range 探测一次拉齐 `moov`/`senc`/`saiz`/`saio` 索引，后续任意 Range 请求按 AES-128-CTR 16 字节块对齐实时解密返回 `206 Partial Content`，全程零落盘。
3. **YouTube SABR + `rquickjs`**：纯 Rust `prost` 实现 SABR 客户端；`rquickjs` 仅按需创建求解签名，闲置 60 秒自动 drop 释放。
4. **统一原生字幕解析**：Rust 统一解析 SRT / WebVTT / YouTube JSON3 / ASS 文本时间轴，合并双语轨道为统一 `SubtitleCue { start_ms, end_ms, primary_text, secondary_text }`，交由 Apple SwiftUI 与 TV 原生 Overlay 渲染。
5. **离线下载与 B 站无损 MP4 Remux（Apple `download` feature）**：
   - 并发分片下载、断点续传、进度回调；
   - B 站下载完成的分离音视频 `.m4s`（H.264/HEVC + AAC/EC-3/FLAC）由纯 Rust **零转码无损 Remux 为标准 `.mp4`**，离线播放直接走原生 `AVPlayer` 硬解，无需唤醒本地代理；
   - 番茄整本章节直接存解密后的结构化文本与段落索引到 SQLite，喜马拉雅音频分集落本地目录。
6. **锁屏挂起保活与统一内存硬约束**：
   - 本地回环代理支持快速重建监听并映射原 `session_id`，iOS 从后台恢复时端侧无缝续播；
   - 编译期统一有界 LRU 块缓存上限：**Apple `48 MiB` · `tv-v8a` `24 MiB` · `tv-v7a` `8 MiB`**（`close_play` 或 `trim_memory` 时立即清空）。

#### 1.6 持久化、防断电与三端统一同步（`core-store` · SQLite WAL）

- **WAL 模式 + 定时增量落盘**：播放进度每 10–15 秒写入 WAL，彻底防止电视直接拔电源或杀后台丢进度。
- **核心表结构**：
  - `history(id, mode, item_id, title, cover, ep_id, ep_title, position_ms, duration_ms, skip_intro_ms, skip_outro_ms, updated_at, dirty)`
  - `favorites(id, mode, item_id, payload_json, updated_at, deleted)`
  - `bookshelf(book_id, title, author, cover, chapter_id, chapter_index, char_offset, updated_at)`（仅 `fanqie`）
  - `cached_chapters(book_id, chapter_id, title, content_json, updated_at)`（仅 `fanqie` + `download`）
  - `downloads(task_id, mode, item_id, ep_id, title, local_path, total_bytes, downloaded_bytes, status, updated_at)`（仅 `download`）
  - `accounts(id, mode, uid, display_name, is_vip, is_active, keychain_ref, updated_at)`（敏感 Cookie 存系统钥匙串/加密存储）
  - `kv_settings(key PRIMARY KEY, value_json, updated_at)`
- **三端统一同步（零 CloudKit 依赖）**：
  - **WebDAV 同步**：三端（iOS / macOS / Android TV）统一通过 Rust `core-store` 对接任意标准 WebDAV（坚果云、自有 NAS、Nextcloud 等），按 `updated_at` / tombstone 做增量合并（历史、收藏、书架、片头片尾记忆、通用设置）。
  - **局域网 X25519 + AES-GCM 扫码配对**：TV 端生成临时密钥二维码，iPhone / Mac 扫码后一次性端到端加密推送 B 站/YouTube Cookie、代理配置与 WebDAV 凭据，全程零遥控器打字。

---

### 2. Apple 端：全 SwiftUI 原生开发规范（iOS 17+ / iPadOS 17+ / macOS 14+）

严格遵循 **“100% 原生 SwiftUI 从零编写，遵循 Apple HIG，零 `UIViewController` / `NSViewController` 业务页面”** 原则：

#### 2.1 视觉规范、多端形态与自签友好边界
- **视觉与语言**：遵循 Apple HIG 系统视觉语言，**浅色/深色模式自动随系统切换**，视频全屏/播放舞台固定沉浸暗黑；界面默认简体中文，文案统一走 `Localizable.xcstrings` 预留国际化 Key。
- **免费/自签证书兼容**：主工程不依赖 CloudKit、CarPlay 与 App Group 扩展，确保个人免费签名可一键真机运行，同时完整保留免费证书支持的 **后台音频（`UIBackgroundModes: audio`）** 与 **原生画中画（PiP）**。

#### 2.2 Apple 原生特色能力清单
- **iOS / iPadOS**：
  - **AirPods 空间音频与耳机生态**：
    - `AVAudioSession` 配置 `.playback`、多声道支持与 iOS 17+ `intendedSpatialExperience`（头部追踪 / 固定空间音频）；
    - 当音轨为多声道（杜比全景声 / 5.1）且输出支持空间音频时，自动旁路双声道响度均衡，保证原生空间音频声场不被破坏；
    - `MPRemoteCommandCenter` 按内容形态动态切换耳机柄手势（长视频 / 喜马拉雅 / 听书 → ±15s 快进快退；抖音 / 短剧 → 上一条/下一条），正确处理 AirPods 摘下暂停与戴上恢复；
  - **原生画中画（PiP）**：极薄 `PlayerSurfaceView` 绑定 `AVPictureInPictureController`，切后台自动悬浮小窗；
  - **触觉反馈与 iPad 适配**：关键交互配 `UIImpactFeedbackGenerator` / `.sensoryFeedback`，iPad 完整适配 `NavigationSplitView`、Stage Manager 与外接键盘快捷键。
- **macOS**：
  - **原生多窗口**：`WindowGroup(id: "player")` 支持同时打开多个独立播放窗拖至副屏全屏；
  - **窗口置顶（Always on Top）**：播放窗与短剧/抖音小窗支持一键置顶（桌面摸鱼核心体验）；
  - **菜单栏迷你音频控制（`MenuBarExtra`）**：听喜马拉雅 / 听书 / 听 B 站 / 听抖音时直接在顶部菜单栏切歌与暂停；
  - **完整桌面快捷键**：`.commands` 注册空格暂停、方向键快进退、`Cmd+F` 搜索、`Cmd+W` 关窗、原生画中画。

#### 2.3 四大重型场景纯 SwiftUI 实现标准
| 重型场景 | 纯 SwiftUI 实现方案 | 性能与稳定性要点 |
| :--- | :--- | :--- |
| **视频舞台 + PiP + 字幕** | ~40 行极薄 `PlayerSurfaceView`（包装 `AVPlayerLayer` + `AVPictureInPictureController`）；播控栏、手势（单击/双击/长按倍速/横滑）、选集、原生双语字幕 Overlay 100% 纯 SwiftUI | `AVURLAssetUsesNoPersistentCacheKey: true` 防刷视频写爆临时盘；监听前后台切换触发 `resume_play` 防锁屏断流 |
| **短视频上下秒切** | `ScrollView(.vertical) { LazyVStack(spacing: 0) ... }.scrollTargetLayout().scrollTargetBehavior(.paging)` + `.scrollPosition(id: $activeID)` | 仅播放 `activeID`，前后各预热 1 条 `AVPlayerItem`（缓冲 3s），离屏超 2 格立刻释放 |
| **高密度实时弹幕** | `TimelineView(.animation(paused: isPaused)) { Canvas { ctx, size in ... } }` | 直走 CoreAnimation / Metal，零视图树 diff；自动避让底部原生字幕区 |
| **番茄阅读器 + 离线下载** | SwiftUI 滚动/仿真翻页阅读 + 段落评论内嵌气泡 + `AVSpeechSynthesizer` / TTS 听书；离线下载页直接管理 B站 MP4 / 喜马拉雅 / 番茄缓存 | 与喜马拉雅/听抖音共享唯一 `NowPlayingCoordinator` 接管锁屏与控制中心 |

---

### 3. Android TV 端：全谷歌原生双工程完全隔离方案（`v8a` 主力先做，`v7a` 稳定后启动）

#### 3.1 客厅大屏核心交互规范（`v8a` / `v7a` 共用产品体验）
- **视觉与语言**：固定**深色影院风**（高对比 D-pad 焦点高亮边框与柔和缩放），默认简体中文（预留 `strings.xml` 国际化）。
- **零 WebView 原则**：TV 端不嵌入任何系统 WebView；B 站 / YouTube 走原生二维码登录，Cookie / 代理 / WebDAV 配置支持手机扫码 X25519 一键推送。
- **首次启动与日常导航流**：
  1. **仅首次启动弹出极简引导页**：勾选要启用的频道 + 选择默认首页（光标默认停在 `B站` 或 `影视`，**不默认进红果**），右侧同步展示「手机扫码快速配对导入账号与代理」二维码；
  2. **后续每次冷启动**：自动**记住上次离开的频道直达**（设置中可改为“始终进指定默认频道”）；
  3. **日常一键秒切**：采用 Android TV 标准**左侧导航栏（Navigation Rail）**，在列表页按遥控器 **左键** 呼出，收纳为 **「B站 / YouTube / 影视（人人+懂片帝）/ 红果 / 历史收藏 / 设置」**（4 个内容入口，遥控器上下最多按 3 下；支持在设置中隐藏或调整频道顺序）。

#### 3.2 `tv-android-v8a` 与 `tv-android-v7a` 差异对照

| 维度 | `tv-android-v8a/`（64 位主力版 · Phase 0 启动） | `tv-android-v7a/`（32 位兼容版 · `v8a` 稳定后启动） |
| :--- | :--- | :--- |
| **ABI 与包名** | 仅 `arm64-v8a` · `dev.mymedia.tv` | 仅 `armeabi-v7a` · `dev.mymedia.tv.v7a` |
| **系统基线** | `minSdk = 26`（Android 8.0+） | `minSdk = 22`（Android 5.1+） |
| **Rust Core 预设** | `--target aarch64-linux-android` + `--features tv-v8a`（24 MiB 流缓存） | `--target armv7-linux-androideabi` + `--features tv-v7a`（`opt-level="z"` + 8 MiB 缓存） |
| **原生 UI 框架** | Kotlin 2.x + Jetpack Compose + `androidx.tv:tv-material` | 传统 **View / Leanback (`RecyclerView` / `BrowseSupportFragment`)**，零 Compose 冷启与 GC 开销 |
| **Media3 解码与原生特色** | 原生 DASH 优先、4K / HEVC / HDR10 / Dolby Vision、**API 30+ 自动帧率匹配（24fps 电影防抖）**、**HDMI 音频直通（EAC-3/AC-3）**、片头片尾跳过 + 下一集倒计时、Compose 原生字幕 Overlay 与 2–6 行弹幕 | 原生 DASH 优先、**H.264 优先 + 无 H.264 时 HEVC 降档 540p**、`SurfaceView` 优先 + **8 秒已缓冲无出帧看门狗**、关闭模糊与复杂动效、轻量 Canvas 字幕/弹幕 |

---

## 五、跨端编译与自动化构建链

### 1. Apple XCFramework 构建流（`scripts/build-apple-core.sh`）
> **纯 Apple Silicon / ARM64**：无需 `lipo`，XcodeGen `project.yml` 锁定 `ARCHS: arm64`、`EXCLUDED_ARCHS: x86_64`。注意将 C 头文件与 `module.modulemap` 单独放在 `Headers/` 目录传给 `xcodebuild -headers`，避免与 `.swift` 文件混放导致模块冲突。

```bash
# 1. 编译纯 ARM64 静态库（macOS + iOS 真机 + Apple Silicon iOS 模拟器）
cargo build --release -p core-ffi --no-default-features --features apple-all --target aarch64-apple-darwin
cargo build --release -p core-ffi --no-default-features --features apple-all --target aarch64-apple-ios
cargo build --release -p core-ffi --no-default-features --features apple-all --target aarch64-apple-ios-sim

# 2. 生成 Swift 绑定，并分离 .swift 源码与 Headers (.h + module.modulemap)
cargo run -p uniffi-bindgen -- generate \
    --library target/aarch64-apple-darwin/release/libcore_ffi.a \
    --language swift --out-dir target/uniffi-swift
mkdir -p apple/MyMedia/Core/Generated target/uniffi-headers
cp target/uniffi-swift/*.swift apple/MyMedia/Core/Generated/
cp target/uniffi-swift/*.h target/uniffi-swift/*.modulemap target/uniffi-headers/
mv target/uniffi-headers/*FFI.modulemap target/uniffi-headers/module.modulemap 2>/dev/null || true

# 3. 打包纯 ARM64 XCFramework
rm -rf apple/Frameworks/MyMediaCore.xcframework
xcodebuild -create-xcframework \
    -library target/aarch64-apple-darwin/release/libcore_ffi.a -headers target/uniffi-headers \
    -library target/aarch64-apple-ios/release/libcore_ffi.a -headers target/uniffi-headers \
    -library target/aarch64-apple-ios-sim/release/libcore_ffi.a -headers target/uniffi-headers \
    -output apple/Frameworks/MyMediaCore.xcframework
```

### 2. Android TV 64 位主力版构建（`scripts/build-tv-v8a.sh`）

```bash
# 1. 仅编译 arm64-v8a Rust 内核（tv-v8a 预设）
cargo ndk -t arm64-v8a -p 26 \
    -o tv-android-v8a/app/src/main/jniLibs \
    build --release -p core-ffi --no-default-features --features tv-v8a

# 2. 生成 Kotlin UniFFI 绑定
cargo run -p uniffi-bindgen -- generate \
    --library tv-android-v8a/app/src/main/jniLibs/arm64-v8a/libcore_ffi.so \
    --language kotlin --out-dir tv-android-v8a/app/src/main/java

# 3. 独立打包 64 位 Release APK
(cd tv-android-v8a && ./gradlew assembleRelease)
```

### 3. Android TV 32 位兼容版构建（`scripts/build-tv-v7a.sh` · `v8a` 稳定后启用）

```bash
# 1. 仅编译 armeabi-v7a Rust 内核（tv-v7a + low-mem + opt-level=z）
RUSTFLAGS="-C opt-level=z" cargo ndk -t armeabi-v7a -p 22 \
    -o tv-android-v7a/app/src/main/jniLibs \
    build --release -p core-ffi --no-default-features --features tv-v7a

# 2. 生成 v7a 工程专属 Kotlin UniFFI 绑定
cargo run -p uniffi-bindgen -- generate \
    --library tv-android-v7a/app/src/main/jniLibs/armeabi-v7a/libcore_ffi.so \
    --language kotlin --out-dir tv-android-v7a/app/src/main/java

# 3. 独立打包 32 位兼容 Release APK
(cd tv-android-v7a && ./gradlew assembleRelease)
```

---

## 六、MyDouyin 协议与交互参考对照表

> 仅用于查协议字段、加密逻辑、风控避坑与页面功能对齐，**严禁直接拷贝源码**。参考根路径：`/Volumes/Project/Project/MyDouyin`。

| MyMedia Rust / 端侧模块 | MyDouyin 参考路径 | 重点参考内容 |
| :--- | :--- | :--- |
| `core-net` | `internal/netproxy/proxy.go` | 国内直连与海外代理隔离策略、系统代理检测 |
| `core-media` | `internal/media/proxy.go` · `proxy_cache.go` · `dash.go` · `dash_fmp4.go` · `cenc.go` · `sabr.go` · `loudness.go` | Range 回环代理、多 CDN 分块测速与对冲、DASH/HLS 桥接、红果 CENC 512 KiB 探测、YouTube SABR、BS.1770-4 响度 |
| `core-sign` | `internal/bili/wbi.go` · `internal/sign/abogus.go` · `sm3.go` · `tiktok/xbogus.go` · `internal/hg/hgsign/` · `internal/rr/crypto.go` | 各平台纯算法签名与字节顺序边界 |
| `src-bili` | `internal/bili/client.go` · `app_feed.go` · `accounts.go` · `danmaku.go` · `sponsorblock.go` | 访客 1080P、多账号借大会员 4K/杜比流、App 推荐流、6 分钟分段弹幕、SponsorBlock |
| `src-youtube` | `internal/yt/client.go` · `oauth.go` · `parse.go` | InnerTube 解析、YouTube TV OAuth2 扫码登录、多语言音轨与双语字幕 |
| `src-hongguo` | `internal/hg/auth.go` · `client.go` · `discover.go` | 匿名设备注册/限流重置、多季归并、番茄原著联动、`x-medusa` 避坑 |
| `src-rr`（仅 TV） | `internal/rr/auth.go` · `client.go` · `crypto.go` · `danmu.go` · `types.go` | 人人视频鉴权加密、频道/搜索/剧集详情、播放地址解析与弹幕 |
| `src-dongpian`（仅 TV） | `internal/plugin/builtin/dongpian/` · `internal/plugin/dongpian_plugin_test.go` | 懂片帝列表/搜索/详情/线路解析规则（用纯 Rust 重写为内置源） |
| `src-douyin`（仅 Apple） | `internal/dy/client.go` · `internal/tiktok/` | `is_ads` 过滤、短视频详情与评论分页、WebVTT 字幕 |
| `src-fanqie`（仅 Apple） | `internal/fq/app_catalog.go` · `app_reader.go` · `comments.go` · `font.go` | 匿名免费章解码与 `<p idx>` 段落索引、`need_pay` 锁章、WOFF/TTF 字体解包 |
| `src-ximalaya`（仅 Apple） | `internal/xm/endpoints.go` · `crypto.go` · `client.go` | 公开专辑直听、文稿拉取、`nyx` 云端历史合并 |
| `core-store` 同步与配对 | `internal/companion/protocol.go` · `discover.go` · `internal/davsync/davsync.go` | UDP 局域网发现、X25519 + AES-GCM 加密推送协议、WebDAV 增量同步 |
| `tv-android` 避坑 | `tv/android/app/src/main/java/.../player/` · `remote/` | Media3 `LoudnessAudioProcessor`、老电视 HEVC 降档看门狗、遥控器 `KeyRepeatFilter` |
| `apple` 避坑 | `PERFORMANCE.md` | `AVURLAssetUsesNoPersistentCacheKey` 零写盘、`NowPlayingOwner` 音频焦点、防内存暴涨 |

---

## 七、分阶段开发路线与 Phase 0 验收清单

```mermaid
flowchart LR
    P0["Phase 0 (第1周)\nRust Workspace + UniFFI 最小闭环\nrquickjs iOS/Android 交叉编译验证\nApple (macOS/iOS) + TV v8a 调通本地代理测试流"]
    P1["Phase 1 (第2-5周)\nsrc-bili + src-youtube + src-rr + src-dongpian\nApple 全 SwiftUI 播控/空间音频/弹幕/双语字幕\nTV v8a 首次引导/左侧栏/原生DASH/帧率匹配率先毕业"]
    P2["Phase 2 (第6-9周)\nsrc-hongguo + src-fanqie + src-ximalaya\n离线下载引擎 (B站无损MP4 Remux / 喜马拉雅 / 番茄)\nWebDAV 三端统一同步 + 手机扫码 X25519 推送 TV"]
    P3["Phase 3 (第10-12周)\nsrc-douyin / tiktok + Paging 预热池\n启动独立工程 tv-android-v7a (View/Leanback + low-mem)\nInstruments / Profiler 内存压测与锁屏保活回归"]

    P0 --> P1 --> P2 --> P3
```

### Phase 0 最小闭环验收标准
1. **Rust Core 骨架**：`core-model`、`core-net`、`core-media`、`core-store`、`core-ffi`、`uniffi-bindgen` 全部编译通过，单测绿灯；提前跑通 `rquickjs` 在 `aarch64-apple-ios` 与 `aarch64-linux-android` 的交叉编译冒烟验证。
2. **Apple 端最小闭环**：`scripts/build-apple-core.sh` 生成 `MyMediaCore.xcframework`，macOS 与 iOS 模拟器（纯 SwiftUI）调用 `engine.ping()` 与 `engine.startTestProxy()` 成功播通测试流。
3. **Android TV `v8a` 最小闭环**：`scripts/build-tv-v8a.sh` 编译 `arm64-v8a` `.so` 并生成 Kotlin 绑定，`tv-android-v8a`（Compose TV + Media3）调用 `engine.ping()` 与本地代理流播放成功。
4. **测试与防回归原则**：每个 `src-*` crate 保留脱敏真实响应 fixture 做离线 `cargo test`；任何 `core-ffi` 契约修改后自动校验 Swift 与 Kotlin 编译，保证跨语言契约零漂移。
