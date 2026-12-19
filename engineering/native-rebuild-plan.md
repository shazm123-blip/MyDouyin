# MyDouyin 极致原生重构 · 最终总规划

> 本规划仅面向 **Android TV（Sony BRAVIA 7 + 索尼音响）** 与 **Apple Silicon 全家桶（macOS 15+ / iPadOS 18+ / iOS 18+）**，严格遵循 **0 WebView、极致性能/低内存/低能耗、设计规范前置、兼容上游协议同步** 四大原则。

---

## 一、目标平台、硬性排除与内容矩阵

### 1. 平台与硬性约束
- **保留平台**：
  - **Android TV**：`arm64-v8a` 和 `armeabi-v7a`，**Android 9+（API 28+）**，重点调优 **Sony BRAVIA 7（Google TV / Android 12+，Mini LED）+ 索尼音响（HDMI eARC）**。
  - **macOS**：**仅 Apple Silicon（`arm64`）**，**macOS 15+（Sequoia）**，纯原生 SwiftUI。
  - **iOS / iPadOS**：`arm64`，**iOS / iPadOS 18+**，纯原生 SwiftUI（含 iPad 深度适配）。
- **硬性排除**：
  - **严格 0 WebView**（Apple 端不链接 `WebKit`/`WKWebView`，Android TV 端不拉起 `android.webkit.WebView`）。
  - 不考虑 Intel Mac（`amd64`）、Windows、Linux、Android 手机/平板、Android 5.1（API 22）、Mac Catalyst、MyGo 桌面端。
  - 裁掉抖音、TikTok、聚合直播、第三方插件市场、TVBox M3U 直播、SponsorBlock、AI Whisper 字幕、番茄第三方书源、macOS 隐身模式、TV 端离线下载、弹幕正则屏蔽。

### 2. 三端内容与认证矩阵（100% 纯 Go，零浏览器登录）

| 平台 | Android TV（5 模式） | Apple 三端（5 模式） | 纯 Go 认证方式 | 详细功能范围 |
| --- | :---: | :---: | --- | --- |
| **哔哩哔哩（MyBili）** | 保留 | 保留 | 纯 Go 扫码 / 多账号大会员 | 推荐、搜索、UP 主主页、动态流、分 P / 合集自动连播、4K / 杜比视界 / 杜比全景声清晰度记忆、一键三连与关注、评论树互动 |
| **YouTube（MyYouTube）** | 保留 | 保留 | 纯 Go OAuth2 扫码 / 多账号 | 推荐、搜索、订阅流、频道主页、视频章节导航与进度条分段预览、默认中英双语字幕、原声多音轨切换 |
| **红果短剧（MyHongguo）** | 保留 | 保留 | 免登录 / 纯 Go 扫码 | 播完自动连下一季、同番茄原著/改编关联（Apple 端点击可直跳原生番茄阅读器）；**横屏大屏专属布局**：左侧 9:16 视频 + 右侧半透明侧栏（选集/简介/弹幕），一键收起为纯黑居中 |
| **TVBox 影视（MyTV）** | 保留 | 移除 | 免登录 / 网盘鉴权 | 纯点播（无 M3U 直播）：多源聚合搜索 + 一键换源、按剧记忆跳过片头片尾、本地 `SpiderJar` 懒启动、夸克/OpenList/WebDAV 挂载、MKV 内嵌/外挂/在线搜字幕与多音轨 |
| **人人视频（MyRenren）** | 保留 | 移除 | 纯 Go 扫码 / 手机短信 | 默认最高清晰度、跳过片头片尾、自动连播下一集、弹幕与评论 |
| **懂片帝（MyDongpian）** | 保留（内置嵌入式，0 WebView） | 移除 | 免登录 / Cookie 导入 | 聚合电影、剧集、动漫、**综艺**、短剧与追剧周表，多线路 + 弹幕 + AI 找片（不开启第三方插件市场） |
| **番茄小说（MyFanqie）** | 移除 | 保留 | 免登录直读 + WebDAV 书架同步（可选导入 Cookie） | 免费章节直读、段评（行尾气泡计数可一键隐藏）/章评、云书架；**全项可自行设置**：左右滑/覆盖/无动画极速翻页、上下连续滚动、自动阅读（按字/分）、多套纸张/暗黑/纯黑 OLED 主题与字体/字号/行距/段距/边距；双引擎听书（**Apple `AVSpeechSynthesizer` + OpenAI 兼容 TTS**） |
| **喜马拉雅（MyXimalaya）** | 移除 | 保留 | 纯 Go 扫码 | 定时关闭（15/30/60 分或播完本集停）、文稿/字幕抽屉、专辑级跳过片头片尾与倍速记忆（0.75x–3.0x）、跨模式后台播放 + 底部迷你条（播视频自动暂停）、极速版账号保活解锁 |

---

## 二、仓库隔离策略与共享 Go 内核底座

### 1. 仓库结构（最大化兼容上游协议同步）
保留上游 `internal/` 目录不动；旧的 `internal/app`（MyGo）、旧 UIKit `ios/` 与 Windows/Linux 脚本仅做隔离不再维护，避免合并上游站点协议修复时产生大面积删除冲突。当前 Apple、Android TV 与 Go 内核的维护范围及契约测试入口见[维护矩阵](DESIGN_INVARIANTS.md#2-mobile-co-maintenance--contract-sync)。

```text
MyDouyin/
├── internal/                  # 保留上游纯 Go 协议客户端与 core（最小侵入扩展）
├── cmd/
│   ├── ioscore/               # 扩展为 darwin arm64 统一 C-archive（iOS + iPadOS + macOS）
│   └── tvcore/                # Android TV JNI libmydouyin_core.so（arm64-v8a 与 armeabi-v7a）
├── engineering/
│   ├── native-rebuild-plan.md # 本总规划（跟踪各阶段进度）
│   └── design-system/
│       ├── android-tv.md      # Android TV 影院级 Design System（先评审后写代码）
│       └── apple.md           # Apple 三端 HIG Design System（先评审后写代码）
├── apple/                     # 【新建】纯 SwiftUI Multiplatform 工程（XcodeGen）
│   ├── project.yml            # macOS / iOS+iPadOS / 可选 LiveActivity Extension
│   ├── MyDouyinKit/           # 共享 Swift 6 Package（0 WebKit，@Observable）
│   ├── MyDouyinApp/           # 纯 SwiftUI 视图（共享业务 + 三端原生壳）
│   └── MyDouyinLiveActivity/  # 零 App Groups 灵动岛 Widget Extension（可一键开关）
├── tv/android/                # 【瘦身升级】纯 Android TV Kotlin + Compose for TV + Media3
└── scripts/
    ├── build-apple-core.sh    # 仅编 ios-arm64 / ios-arm64-simulator / macos-arm64
    ├── build-ios-ipa.sh       # 免费签 / SideStore / AltStore 专用 .ipa 打包脚本
    └── build-android-tv.sh    # ARM 32 位和 64 位统一打包
```

### 2. Go 内核改造要点
1. **Profile 裁剪（`internal/core/core.go`）**：`core.Config` 增加 `EnabledModes []Mode`（空则保留全量兼容现有单测），启动时仅初始化本端 5 模式，未启用站点零内存、零协程；当显式配置 `EnabledModes` 且不含插件时，跳过插件注册表/动态插件加载。
2. **彻底清除 WebView 桥接**：客户端仅保留系统代理同步与 TV 端本地 `SpiderJar` 通道，移除所有 `webview.eval` 触发与 WebView 登录代码。
3. **Apple Silicon & iOS 统一 `MyDouyinCore.xcframework`（`cmd/ioscore/main.go`）**：放宽为 `//go:build darwin`，新增 `scripts/build-apple-core.sh` 仅编译 3 个 `arm64` slice（`ios-arm64`、`ios-arm64-simulator`、`macos-arm64`），开启 `-ldflags "-s -w"` 压缩体积；内存软上限 iOS/iPadOS `96 MiB`、macOS `192 MiB`。
4. **统一凭证、网络与同步**：
   - **凭证存储**：账号 Cookie 与 WebDAV 口令统一由 Go Core 私有目录（`0600`）管理，杜绝免费 Apple ID / macOS 本地频繁编译反复弹 Keychain 授权窗。
   - **WebDAV 加密同步（`internal/davsync`）**：**启动静默拉取 + 切后台/退出时按需增量推送 + 手动「立即同步」**，冲突按最新时间戳合并（零后台轮询耗电）。
   - **海外代理隔离**：默认跟随系统代理 / 软路由透明代理，支持 App 内手动填 HTTP/SOCKS5 且仅对 YouTube 生效。

---

## 三、极致性能、最少内存与最低能耗架构

围绕**「智能平衡：体感秒开 + 空闲零耗电」**设定硬性实现标准：

1. **零启动外网风暴**：默认启动进入 **聚合「继续看 / 继续读听」总览页**，冷启动仅读取本地历史与同步缓存（零外网站点预请求），点击某平台或续播项才按需初始化对应适配器。
2. **受控预加载**：仅预加载当前视口封面缩略图（解码上传 GPU 后立即释放 CPU 像素缓冲）与下一集元数据；**禁止预缓冲下一集视频流**。
3. **解码器与刷新率场景隔离**：
   - 视频硬解直出（Apple `AVPlayerLayer` + `AVURLAssetUsesNoPersistentCacheKey` 零写盘；Android TV `SurfaceView`）。
   - 切入番茄阅读或喜马拉雅纯音频时，立即彻底释放视频解码器；iOS/iPadOS 静态阅读态不维持常驻渲染循环，让 ProMotion LTPO 自然降帧省电。
   - 弹幕默认关闭；开启时使用单层 `Canvas`/`CALayer` 零分配绘制（禁用海量独立视图节点）。
4. **后台与空闲激进回收**：
   - 退后台（无音频/听书播放）超过数秒，立即调用 Go Core `Trim` 并清空内存图片池与解码缓冲。
   - TV 端 `SpiderService`（`SpiderJar`）仅在进入 TVBox 且命中 JAR 源时按需懒拉起，切离 TVBox 超时即自动销毁进程。
5. **实机量化验收门禁**：借助本机 Apple Silicon Mac、iPhone/iPad 与索尼 7 系（局域网 ADB），每阶段通过 **Xcode Instruments（Allocations / Energy Log / Time Profiler）** 与 **`adb shell dumpsys meminfo` / `gfxinfo` / `media.audio_flinger`** 实测通过才进入下一阶段。

---

## 四、统一产品体验：首页、弹幕字幕、播控与离线

- **默认聚合首页**：顶部置顶未看完的视频 / 短剧 / 小说 / 有声书卡片一键续播，下方平铺本端 5 个平台入口。
- **弹幕与字幕**：
  - 弹幕**默认关闭**，一键开关；支持字号、透明度、滚动速度、同屏区域（30%/50%）、屏蔽顶底/彩色弹幕。
  - YouTube **默认开启中英双语字幕**（无官方中文自动译中）与原声多音轨切换。
  - TVBox / 影视字幕支持字号、描边、位置及 **时间轴微调（±0.5s）**。
- **全局播控与定时**：三端支持全局默认倍速记忆、长视频定时关闭。
  - **iOS / iPadOS 手势**：左屏上下亮度、右屏上下音量、横滑快进退、长按 2x/3x、双击暂停/播放。
  - **macOS / iPad 键盘**：空格暂停、左右快进退（5s/10s 可调）、上下音量、`F` 全屏、`D` 弹幕、`C` 字幕、长按右键倍速，支持自定义快捷键。
  - **索尼电视遥控器**：左右短按 10s 快进退、长按右键 2x、上键快捷菜单（画质/音轨透传/字幕/弹幕/选集）、下键选集条、菜单键完整设置。
- **Apple 端离线缓存/下载**：
  - B 站：单集 / 多 P 勾选批量下载，默认最高可用（可选 1080p/4K），断点续传，进度同步至灵动岛；macOS 支持自定义下载目录与导出 MP4 到 Finder。
  - 番茄：支持缓存后 50 章 / 后 100 章 / 全本，断网时阅读器与系统语音听书完全离线可用。
  - 默认「仅 Wi-Fi 下载」（蜂窝提醒），设置页提供清晰的空间占用统计与按条目/全量清理。

---

## 五、Android TV 原生专项（索尼 BRAVIA 7 + 索尼音响）

### 1. 瘦身与清理（`tv/android`）
- 删除全部手机触屏 UI（`ui/phone/*`、`CompactTouchChrome.kt`、`TouchPlayback.kt` 等）、阅读器代码、`AudioPlaybackService.kt`、`WebLoginDialog.kt` 及所有 `WebView` 引用。
- 删除 `build.gradle.kts` 的 `api22` 分支，升至 `minSdk = 28`，默认生成 ARM 双架构通用 APK。
- 精简 `ModeGroups.kt`，左侧导航直接平铺 聚合首页 + 5 平台 + 搜索 + 片库 + 设置。

### 2. 索尼 BRAVIA 7 + 索尼音响（HDMI eARC）音画引擎
- **HDMI eARC 源码透传**：
  - 重构 `PlaybackController.kt`：接入 Media3 `AudioCapabilitiesReceiver` 监听索尼电视 ↔ 音响的 HDMI eARC 热插拔。
  - 默认开启「HDMI eARC 源码透传」：当播放 `AC-3` / `E-AC-3` / `Dolby Atmos` / `Dolby TrueHD` / `DTS` / `DTS-HD` / `DTS:X` 且倍速 `1.0x` 时，**自动旁路 `LoudnessAudioProcessor.kt` 与一切 PCM 重采样**，直通索尼音响解码；立体声或非 `1.0x` 倍速自动回落 PCM 响度均衡。
  - HUD 实时展示音频状态徽章（如 `Atmos · eARC 直通`、`DTS:X · 直通`、`PCM 2.0`）。
- **画质与帧率**：
  - `TvVideoSurface.kt` 强制 `SurfaceView` 完整直出 Dolby Vision / HDR10 / HLG。
  - 开启 Android 12+ 无缝帧率匹配（`VIDEO_CHANGE_FRAME_RATE_STRATEGY_ONLY_IF_SEAMLESS`，可选全帧率切换），消除 23.976fps / 24fps 电影顿挫。

### 3. 影院级 UI 与原生 TV 系统集成
- **视觉基调（Apple TV / Infuse 级影院风）**：顶部全幅渐隐海报 Hero 预览 + 下方宽敞横向泳道，纯黑 / 极深炭黑底色呵护索尼 7 系 Mini LED 控光分区，聚焦卡片轻放大 `1.05x` + 精致细白光圈边框，全链路 `focusRestorer()` 焦点精准还原。
- **系统能力**：Google TV 主屏 **Watch Next（继续观看）**、`MediaSession` + **BRAVIA Sync（HDMI-CEC）** 遥控器透传、**Android TV 原生 PiP**、系统语音搜索 + 局域网网页/扫码配对。

---

## 六、Apple 原生专项（SwiftUI：macOS 15+ / iPadOS 18+ / iOS 18+）

### 1. `MyDouyinKit` 共享层 + 三端原生 HIG 壳
- 从旧 `ios/MyDouyin/Core` 剥离 UIKit/WebKit，用 **Swift 6 + `@Observable`** 构建共享引擎层。
- **视觉基调（Apple 官方标杆风）**：对标 Apple TV / Music / Books，浅色极净毛玻璃，暗色遵循 Apple 系统层次深灰（播放页与 OLED 阅读支持纯黑），强调色跟随平台或系统蓝，留白克制宽敞。
- **平台原生能力**：
  - **macOS 15+**：`NavigationSplitView` + `.searchable` + 原生 `Settings`（`⌘,`）+ 原生多窗口（`WindowGroup`）与悬浮置顶小窗（`NSWindow.Level.floating`）+ **`MenuBarExtra` 菜单栏常驻听书播控** + 系统媒体键 + 红果左右分栏（一键纯黑居中）。
  - **iPadOS 18+**：`TabView` + `.tabViewStyle(.sidebarAdaptable)` + **Stage Manager 台前调度 / Split View 分屏** + 妙控键盘快捷键 + 触控板 `.hoverEffect` + 番茄大屏双栏排版 + 红果横屏左右分栏。
  - **iOS 18+**：原生 `TabView` + 横屏视频自动 **PiP 画中画** + **灵动岛 / 锁屏实时活动（Live Activities：喜马拉雅/听书进度与播控、离线下载进度）** + `.sensoryFeedback` 触觉反馈。
  - **Handoff 接力**：基于 `NSUserActivity` 在 Mac / iPad / iPhone 间一键接力当前视频、有声书或小说章节。

### 2. AirPods 生态与音频路由
- 视频配置 `AVAudioSession`：`.moviePlayback` + `.longFormVideo` → 激活 B 站/YouTube 多声道 **空间音频与头部追踪** 及 AirPods 跨设备自动切换。
- 喜马拉雅 / 番茄听书动态切换：`.spokenAudio` + `.longFormAudio` → 导航/语音提示自动压低暂停并优雅恢复。
- 完整监听佩戴检测（摘下暂停、戴上续播）+ `MPRemoteCommandCenter` 捏按切集/快进 15s + **AirPlay 2**（`AVRoutePickerView`）。

### 3. 免费 Apple ID（7 天 / SideStore / AltStore）签名专项
- **零 App Groups 灵动岛**：`MyDouyinLiveActivity` 仅通过 `Activity.request / update` 与 URL Scheme 交互，**零 App Groups 依赖**，免费签稳定可用。
- **App ID 配额保护**：全工程仅保留这 1 个可选 Widget Extension，并在 `apple/project.yml` 提供开关（配额紧张时可一键只编主 App，仅占 1 个 App ID）。
- **Handoff 免付费证书**：`NSUserActivity` 仅需同 Apple ID + 蓝牙/Wi-Fi，原生可用。
- **macOS 永久运行 + iOS `.ipa` 脚本**：macOS 本地签名无 7 天过期限制；提供 `scripts/build-ios-ipa.sh` 直接喂给 SideStore / AltStore 自动续签。

---

## 七、分阶段实施路线图（含设计规范评审门禁）

| 阶段 | 状态 | 核心交付 | 验收门禁 |
| --- | :---: | --- | --- |
| **Phase 0：底座打通** | 已完成 | 1. 落盘本规划至 `engineering/native-rebuild-plan.md`<br>2. `internal/core` 增加 `EnabledModes` Profile 裁剪与 0 WebView 单测<br>3. `cmd/ioscore` 扩展为 `darwin arm64`（`ios-arm64 / sim / macos-arm64`）与 `scripts/build-apple-core.sh` | `go test -short . ./internal/...` 全绿；TV 与 Apple 按各自 5 模式 Profile 启动零 WebView、零报错；`MyDouyinCore.xcframework` 编译验证通过 |
| **Phase 1A：Android TV 设计规范** | 已完成 | 输出 `engineering/design-system/android-tv.md`（Apple TV/Infuse 影院风色板、字体阶梯、Hero/泳道/焦点白框微放大规范、聚合首页、红果左右分栏、eARC 音轨 HUD 与遥控器键位图） | **审阅确认后再动 Android TV UI 代码** |
| **Phase 1B：Android TV 瘦身与索尼影院升级** | 已完成（待真机验收） | 1. 瘦身清理手机 UI、阅读器、API 22、WebView<br>2. 落地 HDMI eARC 源码透传 + 自动旁路响度均衡 + 无缝帧率匹配 + Watch Next + BRAVIA Sync + PiP + 红果左右分栏 + SpiderJar 懒回收 | 316/316 单测全绿 + `app-arm64-v8a-debug.apk`（52 MB）与 Go `go test -short . ./internal/...` 全通过；待局域网 `adb install` 到索尼 7 系真机验收 eARC/DV/24p/内存帧率 |
| **Phase 2A：Apple 设计规范** | 已完成 | 输出 `engineering/design-system/apple.md`（Apple 官方标杆色板/毛玻璃/深浅与 OLED 规范、聚合首页、macOS/iPadOS/iOS 导航与多窗口、红果分栏、番茄单双栏阅读器全配置项、喜马拉雅迷你条/菜单栏/灵动岛规范） | **已审阅通过** |
| **Phase 2B：`MyDouyinKit` + macOS & iPadOS SwiftUI** | 已完成（待真机深度联调） | 1. 建 `apple/` 工程与纯 Swift 6 `MyDouyinKit`（含 AirPods 音频路由、番茄双引擎听书、B 站/番茄离线管理）<br>2. 完成 macOS 15 + iPadOS 18 全部 5 模式原生 UI、`MenuBarExtra`、多窗口/悬浮窗、iPad Stage Manager 与双栏阅读 | `swift test` 8/8 全绿、`MyDouyinMac` & `MyDouyinMobile` 均 `arm64` 编译通过且 `otool -L` 确认 0 WebKit，iPadOS 模拟器实机跑通；待真机 Instruments 深度验收 |
| **Phase 3：iOS SwiftUI + 生态与四端联调** | 已完成（待四端真机终验） | 1. 完成 iOS 18 手势（亮度/音量/横滑快进退/长按 2x-3x/捏合画面/红果竖屏滑切与半高抽屉）、原生 `AVPictureInPictureController` PiP、零 App Groups 灵动岛 Live Activities（独立轻量 `MyDouyinActivityShared` 零 Go 内核依赖）、Handoff 接力、SideStore/AltStore `.ipa` 打包脚本（支持 `--no-live-activity` 单 App ID 模式）<br>2. Mac / iPad / iPhone / 索尼 7 系四端 WebDAV 加密同步就绪 | `MyDouyin-iOS-arm64.ipa`（含零 App Groups 灵动岛）编译验证通过（纯 `arm64`、0 `WebKit`、0 `App Groups`），iPhone 17 & iPad mini 模拟器实机跑通；待四台真机实测终验 |
