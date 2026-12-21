# 目录更新、封面可靠性与 TV 点播统计

2026-12-21。延续[第五轮复审](../README.md)第 1、8、13、14 项，基线为[上一批交互与字幕修复](../layout/README.md)完成后的工作区，包含尚未提交的改动。两次基线的应用与核心源文件逐一比对无差异，重新测量上批产物与已有记录完全一致。单独检出 f508d022 无法还原该基线。

**本批主要收益**是减轻目录局部更新、Apple 首屏选图的计算量，避免丢失的封面仍收到成功回执，修正同大小换图以及预取和播放混算。三端 Release 均通过，五种产物增加 0.027% 至 0.056%。[分轮数据、构建检查和测试摘要](results.txt)可复核。

## 目录发布与缓存读写

[目录存储](../../../internal/core/catalog_disk.go)只有在单个卡包、无分栏、旧页未扩展，且范围、版本、有效期、卡包内容地址和逐项指纹一致时，才用现有卡片还原旧角标和副标题，省去重复解包。比较中发现内容变化时，已算过的指纹沿用到普通写入流程。旧格式、调序、数据变化、缺包或损坏走原有验证及修复流程。继续按依赖检查和原子替换发布，文件格式不变。

Apple M5 Pro、48 GiB、macOS 27.3、Go 1.27.4。每侧 9 次独立进程，交替顺序执行，表中取各指标中位数。每轮在同一页 200 张卡中修改一个角标，发布 400 次。耗时为批次墙钟时间除以操作数，CPU 为进程用户态与内核态时间之和，可能包含多个线程。

| 指标 | 改前 | 改后 | 变化 |
|---|---:|---:|---:|
| 单次发布耗时 | 976.080 µs | 748.764 µs | −23.3% |
| 400 次发布 CPU 时间 | 578.376 ms | 404.924 ms | −30.0% |
| 每次累计临时分配 | 1,350,797 B | 787,691 B | −41.7% |
| 每次分配次数 | 1,135 | 526 | −53.7% |
| 读取命中 / 写入数 | 800 / 400 | 800 / 400 | 只改清单 |
| 写入量，含校验和 | 254,271 B | 254,271 B | 持平 |

[目录回归](../../../internal/core/catalog_projection_test.go)覆盖重复提交零写入、缺包和损坏修复、调序、标题、扩展字段大整数和不同账号范围。另开三个独立进程，依次写入、改一个角标、重新读取。旧版 → 新版 → 旧版以及新版 → 旧版 → 新版两种顺序全部通过，修改只写 1 次，末次读取零写入。

后台每批写 1 个新对象，同时前台顺序读取 8 次，共 400 批，64 个固定键，每项 16 KiB。两侧每轮前台均命中 3,200/3,200，后台均写入 400 次、6,566,400 B。P50 为 21.333 → 21.125 µs，P95 为 34.083 → 33.709 µs，P99 为 83.458 → 79.625 µs。数据来自本机临时文件，可能命中操作系统页缓存。P95 变化约 0.37 µs，按持平解读。未据此调整并发或限速。

## 封面回执和首次使用

- [文件检查](../../../internal/assetcache/freshness.go)在只需回执时确认对象仍在、是普通文件、未过期且大小有效。新写入或本进程已完整读取的对象还记录末块实际长度，少 1 字节也能识别。旧索引仅有 4 KiB 计费大小，首次完整读取前只能判断跨块截断、文件消失等异常。同长度内容损坏仍由正式读取时的校验和发现。
- [B 站和 YouTube 用例](../../../internal/core/thumbnail_warm_test.go)先复现系统删除文件后仍报成功。修复后，删除和截短各只触发 1 次补取，接着只用本地预览就能取回正确字节。非法键、本地预览、占位图、配额限制均保留原约束。
- [预取计数](../../../internal/assetcache/prefetch_stats_test.go)只跟踪同一缓存实例内成功写入的预取对象版本。16 个前台并发读只记首次消费 1 次。后台读取、只修改优先级、已取消的请求、替换后的新版对象和上次进程的存量文件不会误记为该次消费。
- [用量接口](../../../internal/core/server.go)增加 thumbnailPrefetchWrites、thumbnailPrefetchConsumed、thumbnailPrefetchQuotaSkips。利用率为首次消费数除以同期成功预取写入数，零写入时没有样本。跳过数包括提前拒绝和提交时的配额拒绝。Apple 客户端收到旧版本响应时缺失字段默认为 0。只返回汇总数据。

使用本地 HTTP 和恒定的 640 × 360 JPEG。每轮先预热 12 张，再重复 20 轮，最后前台逐张比对。两版首次均获取及写入 12 次，重复 240 次均未再次获取、读取图片正文或写入，回执合计 480 B，前台均命中 12/12。只有两个预取位时均命中 2/12，两个预取对象都被使用。不能从这个固定样本推算线上命中率。

| 240 次重复预热 | 改前 | 改后 |
|---|---:|---:|
| CPU 时间 | 17.104 ms | 17.644 ms |
| 墙钟时间 | 10.980 ms | 11.278 ms |
| 累计临时分配 | 2,462,696 B | 2,609,864 B |
| 测试进程峰值 RSS | 32,325,632 B | 32,161,792 B |

每次回执增加约 2.25 µs CPU 和 613 B 临时分配，换取文件核验。峰值 RSS 变化约 0.16 MiB，按持平看待。临时分配量与常驻内存分开统计，未测整机电耗。

## Apple 首屏与封面

[首屏选图](../../../apple/MyDouyinKit/Sources/MyDouyinKit/Stores/CatalogWarmup.swift)最多检查前六个非空栏目，达到目标或遍历完可用列就停止。去重集合和结果数组按目标数与当前列表剩余长度的较小值预分配。重新打开从首屏预载，替换客户端时清空上次回退位置。保留公开的 launchFallback 和 totalSizeBytes 接口，避免影响仓外调用方。

真实 MyDouyinKit Release 模块，每轮每场景调用 10,000 次，交替运行 9 轮。每页另有 80 张普通卡，栏目按行轮流取图。单位为 µs/次，仅覆盖选图函数，不含加载、解码和绘制。四个场景使用同一版选图代码，之后的封面锁改动不进入该函数。

| 选图场景 | 改前 | 改后 | 降幅 |
|---|---:|---:|---:|
| 纯列表取 18 张 | 3.811 | 1.969 | 48.3% |
| 6 栏 × 8 张取 18 张 | 3.983 | 2.169 | 45.5% |
| 24 栏 × 8 张取 18 张 | 4.332 | 2.212 | 48.9% |
| 6 栏 × 2 张加列表取 60 张 | 13.130 | 6.453 | 50.9% |

[封面缓存](../../../apple/MyDouyinKit/Sources/MyDouyinKit/Cache/CoverResponseCache.swift)把清理时间、代次和清空状态移入各实例，消除不断积累的全局对象标识表。写入比较真实字节，内容相同不会延长 24 小时有效期，同大小不同内容正常更新。清理前发起的请求不能重新写回。

[封面回归](../../../apple/MyDouyinKit/Tests/MyDouyinKitTests/CoverCacheTests.swift)发现两类独立问题。旧版五项测试三轮日志分别出现 7、5、3 行 Cache.db 或 error-code=。进程退出钩子仍可能早于系统异步写入完成，改为下次测试启动时只回收已退出进程的专属临时目录。最后一组临时数据会保留至下次启动。中间版本按实例加锁和禁用内存缓存时，分别在第 13、19 轮复现 CFNetwork 读取崩溃。最终继续跨实例串行访问 URLCache，状态仍各自独立。两组各 50 次新进程、每次 5 个用例全部通过，无相关日志和崩溃。有限复跑不能保证所有系统版本均无此问题。

另在 iPhone 14 模拟器 iOS 27.2 上用单独包名编译同一缓存源码，校验安装内容一致。三次进程启动依次验证 8 KiB 等长换图、重开后读到正确内容并拒绝清理前的写入、再次打开后旧图消失且新图仍可读。未访问账号或真实媒体，结束后已关闭模拟器。

## Android TV 点播缓存

[Media3 流量统计](../../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/player/DiskCacheMeter.kt)按实际成功读取的字节计数。命中率取同会话和跨会话的缓存读取之和，除以这两者和播放上游读取的总和。预取上游、总写入分列，尚未播放时显示“暂无播放读取”。统计只覆盖可验证内容键的渐进式点播，不叠加 Go 层命中，不覆盖直播、HLS、DASH 和绕开磁盘缓存的流。上游是播放器向本地核心取得的字节，不能等同于公网下载。

[API 28、35 回归](../../../tv/android/app/src/test/java/dev/margbug/mydouyin/tv/player/MediaDiskCacheTest.kt)使用 Media3 SimpleCache 和固定 64 KiB 数据。重复预取不多计流量。另覆盖打开失败、音频离线区间读取、重建磁盘索引、质量切换和取消。

| 累计阶段 | 播放读缓存 | 播放读上游 | 预取读上游 | 播放字节命中率 |
|---|---:|---:|---:|---:|
| 预取头部两次 | 0 | 0 | 16 KiB | 暂无样本 |
| 播放前 16 KiB | 16 KiB | 0 | 16 KiB | 100% |
| 换会话读取完整文件 | 32 KiB | 48 KiB | 16 KiB | 40% |
| 再次完整读取 | 96 KiB | 48 KiB | 16 KiB | 66.7% |

这些数值用于校验统计口径。最后一次读取全部来自缓存，累计比率仍包含上一次的 48 KiB 上游读取。

## 构建、包大小和兼容性

| 未签名产物 | 上批 B | 本批 B | 增量 B | 变化 |
|---|---:|---:|---:|---:|
| iOS | 9,055,320 | 9,060,368 | +5,048 | +0.056% |
| macOS | 8,714,963 | 8,717,328 | +2,365 | +0.027% |
| TV ARM64 | 12,047,621 | 12,054,277 | +6,656 | +0.055% |
| TV ARMv7 | 12,878,781 | 12,882,397 | +3,616 | +0.028% |
| TV 通用 | 22,158,004 | 22,167,740 | +9,736 | +0.044% |

Apple 采用 Release .app 的 ZIP Deflate 6，未压缩分别为 20,941,532 B 和 20,289,798 B。TV 采用 Release APK 文件字节。小幅变化包含构建和压缩波动。未测签名后分发、App Store 下载或安装后磁盘占用。

- Go 默认短测 31 个有测试的包通过。TV、Apple 标签测试、go vet 以及 core、assetcache、subutil、tiktok、yt 的竞态检测均通过。
- Xcode 27.3、Swift 6.4.4。iOS 与 macOS Release、iOS 模拟器 Debug 均构建成功。检查 Mach-O 最低系统为 iOS 18.0、macOS 15.0，三种切片均为 arm64。Swift Testing 199 项、XCTest 2 项在隔离工程并行、串行和工作区均通过。
- Android TV Release 分架构包和通用包全部生成。86 个套件，528 项测试全部通过，零跳过。APK 最低 API 28、目标 35。ARM64 和 ARMv7 共享库分别通过 3 个 JNI 符号和 16 KiB 对齐检查。三个 APK 通过 CRC、ABI 和共享库逐字节校验。保留双架构和安装流程。
- 工作区原有的四个被 Git 忽略的设备库已备份并更新，旧库备份位于 build.noindex/remaining-r5/previous-libraries.zip。模拟器切片只放在本轮构建目录。没有更改签名设置或对外发版。

**验证边界**　Android API 28、35 使用 Robolectric。Apple 最低版本按部署目标和二进制检查，额外运行了 iOS 27.2 模拟器专项探针和 macOS 27.3 测试。未在最低 Apple 系统、实体手机或电视上运行，未测真实媒体长播、整机功耗和线上命中率。发版前建议在 32 位电视与最低支持版本的 iPhone 上复核长播、系统清理缓存后重开及弱网前后台切换。

## 复跑

在仓库根目录执行。BASE 指向本批改动前的完整工作区副本，Apple 两侧需有可用于 macOS 的核心库。本机保留本批修改前的源码副本供两侧探针复测。对其他机器，需自行提供包含前几批修复的同等基线。探针通过 Go overlay 或独立 Swift 包编译，不往应用中加入测试逻辑。

~~~bash
R=engineering/audit-r5-2026-12-20
F="$R/remaining"
BASE="$PWD/build.noindex/remaining-r5/before"
go test -short . ./internal/...
go test -short -tags coreheadless,tvcore ./internal/core
go test -short -tags coreheadless,applecore ./internal/core ./cmd/ioscore
go test -short -race ./internal/core ./internal/assetcache ./internal/subutil ./internal/tiktok ./internal/yt
go vet . ./internal/...
swift test --package-path apple/MyDouyinKit
swift test --package-path apple/MyDouyinKit --no-parallel
python3 "$F/repeat_covers.py" --rounds 50
python3 "$F/compare.py" --baseline "$BASE" --rounds 9
python3 "$F/window.py" --baseline "$BASE" --rounds 9
bash "$F/build_probe.sh"
(cd tv/android && bash ./gradlew --offline -PtvSplitApks=1 :app:assembleRelease :app:testDebugUnitTest)
~~~

[模拟器探针](cover_probe.swift.txt)编译到 build.noindex/remaining-r5/CoverProbe.app。安装到独立 iOS 模拟器并核对本地构建，依次以 seed、reopen、verify 三种参数重新启动，每次页面显示 PASS 后再启动下一次。应用包名 dev.margbug.mydouyin.probe.covers 与正式应用隔离。

本次构建先用 scripts/build-apple-core.sh 生成 device、macos、simulator 三个切片，用 scripts/build-android-tv-core.sh 生成两种 ABI，放入隔离副本，再用 XcodeGen 生成工程。Xcode 方案为 MyDouyinMobile 和 MyDouyinMac，设置 CODE_SIGNING_ALLOWED=NO。复核已生成的隔离产物可执行以下命令。

~~~bash
C="$PWD/build.noindex/remaining-r5/after"
python3 engineering/audit-r5-2026-12-20/measure.py \
  --app "$C/ios-build/Build/Products/Release-iphoneos/MyMedia.app" \
  --app "$C/mac-build/Build/Products/Release/MyMedia.app" \
  --apk-dir "$C/tv/android/app/build/outputs/apk/release" \
  --libs "$C/tv/android/app/src/main/jniLibs"
~~~
