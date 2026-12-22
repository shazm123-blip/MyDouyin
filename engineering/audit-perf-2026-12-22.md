# MyDouyin 性能、内存与耗电专项审核与治理报告

- **审核与治理日期**：2026-12-22
- **基线提交**：`04d7b79d`（`main`）
- **结项提交**：`1b3ac29d`（`main`，Wave 1 P0 + Wave 2 P1 + Wave 3 P2/P3 全部完成并合入）
- **覆盖范围**：
  - **Go 共享内核**：`cmd/ioscore/**`、`cmd/tvcore/**`、`internal/**`
  - **Apple 客户端（iOS / iPadOS / macOS）**：`apple/MyDouyinApp/**`、`apple/MyDouyinKit/Sources/**`、`apple/MyDouyinLiveActivity/**`
  - **Android TV 客户端（重点覆盖 32-bit `armeabi-v7a` 如 Sony BRAVIA 7）**：`tv/android/app/src/main/**`、`tv/android/app/build.gradle.kts`

> [!NOTE]
> **基线评价与结项状态**
> 经过前序 `audit-r7`、`audit-r8` 与缓存治理，项目底座已具备 `httpbody.Read` 限流、`assetcache` 256 桶索引 + WAL、`ttlcache` O(1) LRU、Apple `CGImageSourceCreateThumbnailAtIndex` 降采样、LiveActivity `timerInterval` 与 Android TV `:tvbox_dex` 独立进程等能力。
>
> 本文记录 2026-12-22 审核核实的全部 P0–P3 缺陷及其已落地修复（`1b3ac29d`）。原生核心产物已重建（Apple 3 切片 × 13 符号、Android TV `arm64-v8a` / `armeabi-v7a` × 6 JNI 符号 16 KB 对齐），三端全量单元测试与跨端契约校验全绿。

---

## 审核总览

| 端 / 模块 | P0（严重） | P1（高） | P2（中） | P3（低） | 状态 |
| --- | ---: | ---: | ---: | ---: | --- |
| **Go 共享内核** | 3 | 5 | 6 | 3 | 已全部修复并验证 |
| **Apple 客户端** | 3 | 5 | 7 | 3 | 已全部修复并验证 |
| **Android TV** | 3* | 5 | 4 | 3 | 已全部修复并验证 |

> *注：Android TV `onStop` 未调用 `tvcore` 的 `Suspend/Resume` 与 Go 侧 `cmd/tvcore` 缺失导出、Companion 15s 心跳/1s 重连风暴为跨层同一根因，已联动修复。

---

## 一、P0 严重（已全部修复）

### 1. [跨端 / Go Core + Android TV] 退后台未挂起 `tvcore` + Companion WebSocket 15s 心跳与断连 1s 重连风暴
- **维度**：耗电 / 内存 / 待机唤醒
- **涉及文件**：`tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/AppViewModel.kt`、`tv/android/app/src/main/java/dev/margbug/mydouyin/tv/core/CoreBridge.kt`、`tv/android/app/src/main/java/dev/margbug/mydouyin/tv/core/CoreRuntime.kt`、`cmd/tvcore/main.go`、`scripts/build-android-tv-core.sh`、`internal/companion/client.go`
- **已落地修复**：
  1. `cmd/tvcore/main.go`、`CoreBridge.kt`、`CoreRuntime.kt` 与 `scripts/build-android-tv-core.sh` 补齐 `nativeSuspend` / `nativeResume`（共 6 个 JNI 符号，由 `internal/core/tv_contract_test.go` 校验），`AppViewModel.onStop()`（`playbackStopped == true`）挂起 Go 内核、`onStart()` 恢复。
  2. `internal/companion/client.go` 仅在连接稳定存活超过阈值后才重置退避计时，握手后短时断开执行指数退避，消除 1 秒重连风暴。

### 2. [Go Core / 全端] 直播切点播时旧直播后台拉流协程未释放
- **维度**：耗电 / 性能 / 内存
- **涉及文件**：`internal/core/core.go`、`internal/media/flv.go`、`internal/media/sabr.go`、`internal/media/proxy.go`
- **已落地修复**：
  1. `Core.addSession` 在非多屏直播加窗时立即淘汰所有已有直播会话，不再留待槽位自然挤出。
  2. 为直播后台拉流循环增加读取心跳超时，超时无播放器拉取即自动中止。

### 3. [Go Core / 全端] 视频流 Remux（HEVC-TS / 伪装 Gzip TS / MKV）64 MiB 单片上限且无并发/取消控制
- **维度**：内存 / 性能
- **涉及文件**：`internal/media/ts_fmp4.go`、`internal/media/proxy.go`、`internal/media/mkv_fmp4.go`
- **已落地修复**：
  1. 为 `remuxTSToFMP4` 和 `mkvPlan.runRemux` 增加并发信号量，并为 `mkvRemux` 维护 waiter 引用计数以便取消时中止上游拉取。
  2. 移动端收紧 `maxTSSegmentSize`；伪装 Gzip TS 改为流式解压直读并补齐 `zr.Close()`。

### 4. [Apple] 内存警告触发“清缓存后立即全屏重解码封面”
- **维度**：内存 / 性能
- **涉及文件**：`apple/MyDouyinKit/Sources/MyDouyinKit/Stores/AppStore.swift`、`apple/MyDouyinKit/Sources/MyDouyinKit/CoreBridge/CoreRuntime.swift`
- **已落地修复**：内存警告仅释放 `NSCache`、非活跃 feed 与 Go 核缓存，不再对前台可见浏览封面执行 purge + 立即全屏 reload；收口重复内存压力监听。

### 5. [Apple] `WebMVideoSurface` 切后台未暂停 `<video>`
- **维度**：耗电 / 内存
- **涉及文件**：`apple/MyDouyinApp/Player/WebVideoSurfaces.swift`、`apple/MyDouyinKit/Sources/MyDouyinKit/Media/WebMSource.swift`
- **已落地修复**：进入后台立即执行 JS `v.pause()` 并中止拉流，回前台再同步恢复；`teardown` 前显式卸载 `<video>` 与 MSE 源。

### 6. [Apple] 弹幕层 `LiveDanmakuLayer` 空弹幕时段满频 60fps 重绘
- **维度**：耗电 / 性能
- **涉及文件**：`apple/MyDouyinApp/Player/PlayerHUDComponents.swift`、`apple/MyDouyinKit/Sources/MyDouyinKit/Media/DanmakuEngine.swift`
- **已落地修复**：弹幕窗口查询改二分查找并增加 `nextEventTime(after:)`，空窗期暂停 `TimelineView`；缓存弹幕排版结果并降低低电量模式帧率。

### 7. [Android TV] `rememberReducedMotion()` 在每个列表卡片和按钮组合期同步执行主线程 Binder IPC
- **维度**：性能（D-Pad 滚动与首屏卡顿）
- **涉及文件**：`tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/Components.kt`、`tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/AppRoot.kt`
- **已落地修复**：引入 `LocalReducedMotion`，在 `AppRoot` 统一异步读取并注入整棵 Compose 树。

### 8. [Android TV / Go Core] 32-bit `armeabi-v7a` 封面预热击穿 Coil 内存上限 + `GOMEMLIMIT` 未区分位数
- **维度**：内存（32-bit OOM / 反复解码 GC）
- **涉及文件**：`tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/CatalogWindow.kt`、`tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/AppViewModel.kt`、`cmd/tvcore/main.go`
- **已落地修复**：视口外预热默认 `memoryWrite = false`（仅落盘不占 Coil 内存缓存）；`cmd/tvcore/main.go` 按 `strconv.IntSize == 32` 下调 `GOMEMLIMIT`。

---

## 二、P1 高优先级（已全部修复）

### Go 共享内核（5 项）
- **G-P1-1**（`internal/core/server.go`）：`/api/v1/play/progress` 改为挂接 `stopCtx` 的有界异步上报，不再跨网络持有 `profileMu.RLock()`。
- **G-P1-2**（`internal/hg/history.go`、`internal/hub/log.go`、`internal/core/companion.go`）：`hg` 历史与 `hub.Log` 补齐防抖、锁外排序与伴侣进度推送节流，切集/暂停/`Suspend()` 立即 flush。
- **G-P1-3**（`cmd/ioscore/main.go`、`internal/media/proxy_cache.go`、`internal/media/sabr.go`、`internal/core/yt_nplayer_apple.go`、`internal/companion/client.go`）：对齐 macOS/iOS 内存配额，`Suspend()` 释放原生 JSC，收紧 32-bit 伴侣单次响应上限。
- **G-P1-4**（`internal/media/dash.go`、`internal/media/cenc.go`、`internal/media/mkv_fmp4.go`）：统一用 `canSkipRange`（`<= 1 MiB`）约束忽略 `Range` 返回 `200 OK` 的丢弃上限。
- **G-P1-5**（`internal/netproxy/mirror.go`、`internal/media/proxy_cache.go`、`internal/media/proxy.go`、`internal/yt/direct_media.go`、`internal/tvbox/client.go`、`internal/dongpian/client.go`）：全部 6 处自定义 `http.RoundTripper` 补齐 `CloseIdleConnections()` 透传。

### Apple 客户端（5 项）
- **A-P1-1**（`VideoPlaybackEngine.swift`、`AudioPlaybackEngine.swift`、`DualEngineTTS.swift`、`MacShellView.swift`）：治理后台多路唤醒（暂停/后台停 `stallCheck`、后台进度放宽至 60s、TTS 后台原子短路、去重辅助窗定时）。
- **A-P1-2**（`DualEngineTTS.swift`、`FanqieAudioAligner.swift`）：>4 MiB 或受限网络跳过二次全量下载对齐，Viterbi 扁平化并按缓冲余量退避轮询。
- **A-P1-3**（`AppPreferences.swift`、`AppStore.swift`、`ImagePipeline.swift`）：蜂窝网络降级预热、预热仅落盘不解码占 `NSCache`。
- **A-P1-4**（`VideoPlayerView.swift`、`MacShellView.swift`、`PlayerHUDComponents.swift`、`XimalayaPlayerView.swift`）：抽离字幕子视图避免整树重绘，显式 `compact` 布局替代高频进度条内 `ViewThatFits`。
- **A-P1-5**（`AppStore.swift`、`AudioPlaybackEngine.swift`）：清理非活跃 `feedStates` 键，音频时间轴隐藏时降频轮询。

### Android TV 客户端（5 项）
- **T-P1-1**（`AppViewModel.kt`、`CoreClient.kt`）：`discoverCompanions()` 绑定生命周期与 `onStop` 取消，避免泄漏 `MulticastLock`。
- **T-P1-2**（`ShortPlayerScreen.kt`、`PlayerScreens.kt`）：非交互态降频短剧进度轮询。
- **T-P1-3**（`CoreClient.kt`）：2xx 响应切换 `decodeFromStream` 流式解码，错误分支限制 `peekBody(4096)`。
- **T-P1-4**（`PlayerScreens.kt`）：弹幕去模糊阴影（`blurRadius = 0f`）、限帧与收紧 `TextMeasurer` 缓存。
- **T-P1-5**（`BrowsePanes.kt`、`Rail.kt`、`Components.kt`）：下沉 `vm.hero`、优化 `Rail` 动画、复用 `TextMeasurer` 并限制跑马灯次数。

---

## 三、P2 / P3 优化与长期稳健性（已全部修复）

### Go 共享内核（P2 × 6 + P3 × 3）
- **G-P2-1**：`internal/fq/scores.go` 锁内 `maps.Clone`、锁外 `json.Marshal`；`internal/fq/cache.go` `Clear()` 原子改名后锁外 `os.RemoveAll`。
- **G-P2-2**：`internal/media/dash.go`、`cenc.go` 改用 `readBounded`；`flv.go`、`hls_split.go` 滑窗淘汰尾部置零并将 `hlsSplit` 接入 `trimRouteCaches()`。
- **G-P2-3**：`cmd/ioscore/request.go` 引入 `embeddedBufPool`（超 256 KiB 丢弃）且空 body 使用 `http.NoBody`。
- **G-P2-4**：`internal/bili/live_ws.go` 复用 `liveBrotliPool` 并在心跳写失败时 `CloseNow()`。
- **G-P2-5**：`internal/netproxy/proxy.go` macOS 首次 `readSystemProxies()` 移出 `sysProxy.Mutex` 单飞执行。
- **G-P2-6**：`internal/core/mode_youtube_sign.go` `fetchJS` 移出互斥锁单飞；`yt_nplayer_apple.go` 补 `malloc` `NULL` 检查。
- **G-P3-1**：`internal/core/image.go`、`downloads.go` 与 `internal/media/proxy.go` 非 200 / 重试响应排空复用连接。
- **G-P3-2**：`internal/core/hidden.go`、`internal/hub/log.go`、`internal/hg/history.go`、`internal/core/mode_ximalaya.go` 给墓碑表、空榜与喜马拉雅专辑缓存设上限（移动端/32 位缩容）。
- **G-P3-3**：`internal/tvbox/live.go` 无单频道覆盖共享只读 `playlistDefaults`；`internal/core/mode_tvbox.go` 移动端/32 位将 `liveData` 缓存缩至 12。

### Apple 客户端（P2 × 7 + P3 × 3）
- **A-P2-1**：`ImagePipeline.swift` 新增 512 项并发安全 `DigestCache`（并改 `Decoded` 为组合包装满足 Swift 6 `Sendable`）。
- **A-P2-2**：`AppStore.swift` 与 `YouTubeWindow.swift` 尾图预取加 120ms 防抖。
- **A-P2-3**：`FanqieReaderView.swift` 分页完成后一次性更新 `@State pages`，目录与段内搜索加 150ms 防抖后台过滤。
- **A-P2-4**：`HubHomeView.swift`（`.drawingGroup(opaque: false)` + `LazyVStack`）、`ModeBrowseView.swift`、`MediaComponents.swift`（`LazyHStack`）、`PlayerCatalogPanel.swift`（`LazyVStack`）。
- **A-P2-5**：`CoreRuntime.swift` 将同步 CGO 启停/`trim`/`suspend` 卸载至独立 `cgoQueue`。
- **A-P2-6**：`MacShellView.swift` 补齐 `MacVideoScreen.deinit` 与限定窗口通知；`MyDouyinApp.swift` 监听 `didHide`/`didUnhide` 触发后台休眠与恢复。
- **A-P2-7**：`AudioSessionCoordinator.swift` `setActive(true)` 失败回滚 `activeContext`；可裁剪后台切回 `.idle`。
- **A-P3-1**：`OfflineProgress.swift`、`AppPreferences.swift`、`FanqieReaderView.swift` 为 `UserDefaults` 键加 128 项 LRU 裁剪。
- **A-P3-2**：`AppStore.upsertDownload` 后台最后下载结束后停止事件流并触发延迟 `trim/suspend`。
- **A-P3-3**：`SettingsAccountEditors.swift` 移除常驻 Metal `CIContext()` 改局部软件渲染；`hongguo.preview` 合并单次 JSON 解码。

### Android TV 客户端（P2 × 4 + P3 × 3）
- **T-P2-1**：`PlaybackController.kt` 在 `prepareSwitch`、`prepareEpisodeSwitch`、`failSwitch` 入口调用 `cancelMediaPrefetch()`。
- **T-P2-2**：`DetailScreen.kt` 复用 `heroBackdropDecodeBounds()`；`DynamicPostDialog.kt` 接入 32 位 `960×960` 上限与 HEIF→JPEG 回退。
- **T-P2-3**：`AppViewModel.trimMemory` 补齐 `replyThreads`、非直播 `liveList`、非活跃 `knownChannels` 清理；`MediaDiskCache.kt` 通过 `pendingClose`/`closingBarrier` 串行化 `configure()` 重开、`clear()` 与旧 `Store.close()`。
- **T-P2-4**：`CatalogWindow.kt` 新增 `Long` 打包无分配 `CatalogWindowRangeEffect` 并切换全部调用方；`PlayerChrome.kt` `ChannelList` 补齐稳定 `key` 与 `remember` 偏移。
- **T-P3-1**：`PlayerScreens.kt` 与 `ShortPlayerScreen.kt` 为 `shouldShowTvPlayerClock` 接入 `activityStopped = vm.activityStopped`。
- **T-P3-2**：`CoverImages.kt` `HeifDecoder` 对 `≤ 512 KiB` 未落盘缩略图改走 `ImageDecoder.createSource(ByteBuffer.wrap(bytes))` 内存直解。
- **T-P3-3**：`AppViewModel.startCore` 替换 `client` 前在 IO 线程关闭旧客户端；`PlayerDrawers.kt` 睡眠定时抽屉用 `derivedStateOf` 隔离 1 Hz 重组。

---

## 四、回归验证与新增测试清单

- **新增 16 个回归测试文件**：
  - Go：`internal/companion/audit_perf_p0_test.go`、`internal/core/audit_perf_p0_test.go`、`internal/core/audit_perf_p1_test.go`、`internal/core/audit_perf_p2_test.go`、`internal/fq/audit_perf_p2_test.go`、`internal/hg/audit_perf_p1_test.go`、`internal/media/audit_perf_p0_test.go`、`internal/media/audit_perf_p1_test.go`、`internal/netproxy/audit_perf_p1_test.go`、`internal/tvbox/audit_perf_p3_test.go`
  - Apple：`apple/MyDouyinKit/Tests/MyDouyinKitTests/AuditPerfP0Tests.swift`、`AuditPerfP1Tests.swift`、`AuditPerfP2P3Tests.swift`
  - Android TV：`tv/android/app/src/test/java/dev/margbug/mydouyin/tv/ui/AuditPerfP0Test.kt`、`AuditPerfP1Test.kt`、`AuditPerfP2P3Test.kt`
- **已通过的验证命令**：
  - `./scripts/build-apple-core.sh --copy-to apple`（3 切片 × 13 符号）
  - `./scripts/build-android-tv-core.sh`（`arm64-v8a` / `armeabi-v7a` × 6 JNI 符号，16 KB 对齐）
  - `go test -short -count=1 . ./internal/...`
  - `cd apple/MyDouyinKit && swift test`
  - `xcodebuild -project apple/MyDouyinApple.xcodeproj -scheme MyDouyinMac -destination 'platform=macOS' -configuration Debug CODE_SIGNING_ALLOWED=NO build`
  - `cd tv/android && ./gradlew --console=plain testDebugUnitTest`
  - `./scripts/test-mobile-contracts.sh`
