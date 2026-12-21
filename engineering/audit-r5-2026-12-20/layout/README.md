# Apple 动态字号、电视焦点与字幕解析

2026-12-21 · 对应 [第五轮复审](../README.md) 第 10、11、13 项。本次以[上批完成后的本地源码](../next/README.md)为对照，含当时尚未提交的更改。基准机为 Apple Silicon Mac，Go 1.27.4。原始测试、每轮采样、构建尺寸和源码摘要见 [results.txt](results.txt)。

## Apple 端的实际变化

使用独立测试应用加载项目的 SwiftUI 视图。下面是同一台 iPhone 14 模拟器在最大辅助字号、320 pt 宽度下的同区域截图。阅读器只截上部，听书滚到末尾，视频使用 260 pt 高度。测试使用本地虚构书名、章节和播放状态。

| 场景 | 修改前 | 修改后 |
|---|---|---|
| 阅读器 | ![原顶部挤掉标题，评论超出视口](screens/reader-before.jpg) | ![顶部保留返回、书签和更多，书名与章名另行](screens/reader-after.jpg) |
| 听书 | ![前后跳转部分越界，时间和倍速断行](screens/audio-before.jpg) | ![听书控制分行，首集禁用上一集](screens/audio-after.jpg) |
| 视频 | ![短屏中时间被截断，播放键与时间轴交叠](screens/video-before.jpg) | ![完整的时间、播放与退出入口](screens/video-after.jpg) |

- [阅读器](../../../apple/MyDouyinApp/Reader/FanqieReaderView.swift) 将书名和章名移到独立区域，短窗口保留单行标题。长标题可省略，辅助功能标签保留全文。实测新布局可用标题宽 294 pt，原布局的评论按钮已完全超出视口。点开“更多阅读操作”可见夜间模式、缓存、章评与段评选项，缓存二级菜单四项均在。
- [听书](../../../apple/MyDouyinApp/Audio/XimalayaPlayerView.swift) 将切集与跳转分行，工具区和时长随可用宽度换行。旧版后退、前进和隔空播放三个按钮越过视口边界，改后十个被测按钮全部在内。长元数据会增加滚动距离。首集禁用上一集，末集禁用下一集。[队列逻辑](../../../apple/MyDouyinKit/Sources/MyDouyinKit/Models/EpisodeNavigation.swift) 按列表位置处理非连续编号和空队列。[系统切集命令](../../../apple/MyDouyinKit/Sources/MyDouyinKit/Stores/AppStore.swift) 在会话或朗读状态切换时更新，无新增轮询。测试应用在 iPhone 和 iPad 上直接检查系统命令中心首集、中间集和末集的启用状态。
- [视频](../../../apple/MyDouyinApp/Player/VideoPlayerView.swift) 短屏保留返回、播放、跳转、时间轴与更多菜单。最大字号时播放和滑块的辅助功能矩形原来上下交叠约 6.6 pt，改后分离。进度条宽 112.3 → 296 pt，完整显示 1:10:00 / 3:00:00。短屏只在空间不足时缩放时长。普通字号下保留切集、倍速及全屏按钮，紧凑菜单可进入选集和播放设置，设置内仍可访问隔空播放与弹幕。
- [七组控件坐标](frames.json) 覆盖 320 pt、320 × 260 pt、iPad 507 pt 容器、默认字号及最大辅助字号。共 57 个按钮样本通过视口范围、至少 44 × 44 pt 和互不交叠检查。系统工具栏、原生滑块及菜单项单独看待，滑块检查宽度不小于 120 pt。iPhone 模拟器系统为 iOS 27.2，iPad Pro 11 英寸为 27.3。另查看了 iPad 宽屏和 507 pt 听书、阅读布局。507 pt 是限定视图宽度，未操作系统分屏。
- [色彩回归](../ui_checks.py) 检查四套内置 Apple 强调色和两套电视焦点色。最低纯色对比度分别约 5.55∶1、16.97∶1。修正了主题注释，未更换配色。透明背景、系统自选色和视频画面没有计入。

## Android TV 遥控器

[侧栏](../../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/Rail.kt) 在短屏随焦点滚动，行高允许随字形增长，返回侧栏时恢复上次项目。选中页增加固定位置标记及 selected 语义，登录状态单独表达。不支持登录的平台不读登录状态。隐藏平台不参与导航。

| Robolectric，760 × 300 dp，双倍字号 | 改前 | 改后 |
|---|---:|---:|
| Android 9，API 28 | 5/10 | 10/10 |
| Android 15，API 35 | 5/10 | 10/10 |

从“继续观看”开始连续按 9 次向下键。每一步必须命中预期项目，行高至少 40 dp，整行处于去除上下各 28 dp 后的视口。结果是逐项可见数。另有[正式回归测试](../../../tv/android/app/src/test/java/dev/margbug/mydouyin/tv/ui/TvNavigationAndModalTest.kt) 覆盖上行、向右进入内容、焦点恢复、选中与登录状态、隐藏平台、触控抽屉和设置返回。

## 字幕性能与兼容性

[共享解析器](../../../internal/subutil/subutil.go) 逐行读取、按需清理文本、按起止时间稳定排序。每条字幕拥有独立的输出文本，避免一条字幕长期引用整个文件。[TikTok](../../../internal/tiktok/vtt.go) 保留原函数及类型别名，选轨和显示逻辑保持原样。合并了复审发现的 129 行重复实现。

随机种子 27，10,000 份合成输入，120,000 个候选块，输出均为 18,562 条。包含字幕顺序、时间和文本的完整输出摘要一致。覆盖换行差异、标记、实体、多行、空白、重叠、乱序、无效时间等。另用单测覆盖 70,000 字节长行与旧接口。

| 每次解析 1,000 条 | 耗时中位数 μs | 降幅 | 分配字节 B/op | 降幅 | 分配次数 |
|---|---:|---:|---:|---:|---:|
| 纯文本 WebVTT | 542.9 → 161.7 | 70.2% | 352,446 → 94,240 | 73.3% | 10,114 → 1,011 |
| 带标签、实体的 WebVTT | 1,053.9 → 710.2 | 32.6% | 544,696 → 254,853 | 53.2% | 21,013 → 11,011 |
| SRT | 741.7 → 334.5 | 54.9% | 521,396 → 159,392 | 69.4% | 19,014 → 4,012 |

新旧程序交替顺序执行 7 轮，每轮每种输入解析 250 次，Go 单核运行。每轮测试进程用户态与内核态 CPU 时间合计中位数 579.55 → 303.71 ms，减少 47.6%，包含进程启动和基准准备。表格使用同轮数据。早先一组独立 7 轮纯文本耗时 527.6 → 156.6 μs，方向一致。这里衡量字幕工作负载的进程 CPU 时间和累计分配量，不能推算整机 CPU 占用、常驻内存或续航。缓存策略未变。

## 构建与回归

- Go 的默认短测试 31 个包通过。补跑 Apple、TV 裁剪标签、go vet 和 core、assetcache、subutil、tiktok、yt 的 race 测试通过。
- Swift Testing 195 项、XCTest 2 项通过。首次与其他构建并行运行时，原有朗读暂停轮询测试在 3 秒内未进入预期状态。单独重测及之后隔离副本和本地工作区两次全量均通过，未修改测试超时或断言，首次波动原因未确定。
- Android TV 共 86 个测试套件，525 项通过，零跳过。iOS、macOS 和 Android TV 均通过未签名 Release 构建。正式应用也通过了 iOS 模拟器 Debug 构建。已检查三个 APK 的 CRC 和所含 ARM 共享库。Apple 原生切片覆盖 iOS 设备、模拟器、macOS arm64，电视覆盖 arm64-v8a、armeabi-v7a。目标最低版本 iOS 18、macOS 15、Android API 28。
- Apple 表中为未签名 .app 以 ZIP Deflate 6 压缩后的字节，电视为未签名 APK 字节。基线沿用上批同口径产物，包含构建波动，无法单独归因为某一处代码。未测应用商店下载大小。

| 产物 | 改前 B | 改后 B | 增量 B |
|---|---:|---:|---:|
| iOS | 9,018,918 | 9,055,320 | +36,402 |
| macOS | 8,679,443 | 8,714,963 | +35,520 |
| TV ARM64 | 12,046,797 | 12,047,621 | +824 |
| TV ARMv7 | 12,877,457 | 12,878,781 | +1,324 |
| TV 通用 | 22,155,712 | 22,158,004 | +2,292 |

模拟器检查使用单独包名和本地夹具，未调用真实媒体、账号或线上服务。未做真机 VoiceOver、TalkBack、硬件遥控或耳机、减少动态效果、macOS 键盘交互及最低 Apple 系统运行验证。建议发版前用真实设备复核朗读顺序、焦点和播放状态切换。

## 复现

在仓库根目录执行。BASE 指向本批修改前的源码副本，须含上批尚未提交的更改。电视对照脚本在临时工程中只替换 Rail.kt，使用本地 Gradle、Android SDK 和 JDK 17。

```sh
R=engineering/audit-r5-2026-12-20
BASE="$PWD/build.noindex/ui-r5/before"
go test -short . ./internal/...
go test -short -tags coreheadless,tvcore ./internal/core
go test -short -tags coreheadless,applecore ./internal/core ./cmd/ioscore
go test -short -race ./internal/core ./internal/assetcache ./internal/subutil ./internal/tiktok ./internal/yt
go vet . ./internal/...
python3 "$R/layout/compare.py" --baseline "$BASE" --rounds 7
python3 "$R/layout/rail_compare.py" --baseline "$BASE"
python3 "$R/ui_checks.py"
python3 "$R/layout/check_frames.py"
swift test --package-path apple/MyDouyinKit
(cd tv/android && bash ./gradlew --offline -PtvSplitApks=1 :app:testDebugUnitTest --rerun)
(cd tv/android && bash ./gradlew --offline -PtvSplitApks=1 :app:assembleRelease)
```

[布局夹具](preview.py) 仅在 build.noindex 下生成副本。用含模拟器切片的 XCFramework 运行下列命令。给 preview.py 增加 `--source "$BASE"` 会生成 preview-before 旧版副本。使用 Xcode 构建各自的 MyDouyinMobile 模拟器 Debug 应用。

```sh
D="$PWD/build.noindex/ui-r5"
bash scripts/build-apple-core.sh --slice device --slice simulator --slice macos --out "$D/native"
python3 "$R/layout/preview.py" --core "$D/native/MyDouyinCore.xcframework"
(cd "$D/preview/apple" && xcodebuild -quiet -scheme MyDouyinMobile -configuration Debug \
  -destination 'generic/platform=iOS Simulator' -derivedDataPath "$D/preview/sim-build" CODE_SIGNING_ALLOWED=NO build)
```

按 [frames.json](frames.json) 各键拆分启动参数，使用独立包名 dev.margbug.mydouyin.layoutqa。large 表示辅助字号第 5 档，无此参数使用默认字号。narrow 为 320 pt，short 为 260 pt 高，split 为 507 pt 宽，last 为末集。听书大字样本滚至底部采集。将新辅助功能树中的 label、frame 与禁用状态 enabled 按示例保存后执行 `python3 "$R/layout/check_frames.py" 新样本.json`。省略路径只校验留存样本。检查日志中的 LayoutPreview remote queue checked 以确认系统命令状态断言已完成。
