# 第五轮四项 P1 修复与验证

2026-12-20 · 对照版本 `f508d022` · Apple M5 Pro / 48 GiB。当前工作区已实现[复审报告](../README.md)的四项 P1。以下数据来自当前实现，先前的 P2 目录分层和 TVBox 摘要实验未计入本次收益。

## 结果

| 场景 | 修复前 | 修复后 | 结果 |
|---|---:|---:|---|
| 12 张封面，预取配额约 2 张，两次扫描和一次逐张打开 | 32 次取图 | 12 次取图 | 减少 62.5%，节省 1,341,860 B 的模拟图像载荷 |
| 第一次预取成功回执 / 有效文件 | 12 / 2 | 2 / 2 | 回执与可用内容一致 |
| 第二次扫描新增写入 / 上游取图 | 0 / 10 | 0 / 0 | 直接停批，前台仍能正常获取 |
| 前台浏览命中 / 读取总数 | 2 / 12 | 2 / 12 | 命中率保持 16.7%，消费 2 张后可继续预取 |
| 同键请求被预取名额阻塞 | 3/3 超时 | 0/3 超时 | 人工注入 250 ms 超时，修复后成功返回中位耗时约 0.62 ms |
| 静音 WAV 暂停回调位置误差 | 4.398 秒 | 约 0.09 ms | 前后各一次独立 AVPlayer 取样，快进目标也与期望一致 |
| 模拟延迟同步期间往返前后台 20 次 | 旧版为静态风险 | 20 次保存完成，旧任务裁剪和休眠各 0 次 | 同时覆盖后台到期、再次进入及每步中断 |

### CPU、内存与读写

[对照脚本](compare.py) 从本地 Git 导出原始提交。对照版本和当前工作区使用相同[测试代码](metrics_test.go.txt)、真实回环 HTTP 入口和模拟数据源，各执行 7 个独立进程，交替先后顺序，取中位数。每个进程先预热两次，再执行 100 批。CPU 时间为子进程用户态和内核态之和，含进程启动、数据准备、收尾验证。临时分配使用运行期间的 Go TotalAlloc 增量除以批次数。

| 指标 | 修复前 | 修复后 | 变化 |
|---|---:|---:|---:|
| 配额已满，100 批进程 CPU 时间 | 124.60 ms | 45.28 ms | −63.7% |
| 配额已满，单批耗时 | 613.27 μs | 134.96 μs | −78.0% |
| 配额已满，每批临时分配 | 245,124 B | 50,866 B | −79.2% |
| 配额已满，每批分配次数 | 2,471 | 488 | −80.3% |
| 配额已满，100 批取图 / 写入 | 1,000 / 0 | 0 / 0 | 省去了无法入库的取图 |
| 正常前台热读，100 批进程 CPU 时间 | 384.23 ms | 384.64 ms | +0.1%，在测量波动内 |
| 正常前台热读，单批耗时 | 1,704.66 μs | 1,703.18 μs | −0.1%，在测量波动内 |
| 正常前台热读，每批临时分配 | 2,871,942 B | 2,871,326 B | 变化低于 0.1% |
| 正常前台热读，命中 / 取图 / 写入 | 1,200 / 0 / 0 | 1,200 / 0 / 0 | 两组都全部命中 |

**受限场景**使用 1,044,480 B 的缩略图池和每张 67,093 B 的等大 JPEG。已满时新实现命中两个现有键，第三个键在取图前被拒绝，客户端随即停止该批。旧版会继续跑完 12 张。表中 CPU 及分配降幅仅适用于这条路径。正常前台热读单独测量，包含回环响应和响应体读取的临时开销。未知尺寸、新旧图片大小差异和并发写入仍可能造成首次取图后才发现空间不足。

**保留内存**按上轮 90 页 × 200 卡、强制两轮 GC、三组独立进程的中位数复测。低重复时 Go 保留堆增量由 15.65 变为 15.60 MiB，高重复时由 2.58 变为 2.57 MiB。未见明显变化。模拟目录初次展示 0/10，重访与缓存实例重建后均 10/10 命中，新增写入分别为 21、0、0。没有把临时分配下降换算成常驻内存或续航提升。

## 代码变更

1. [封面准入](../../../internal/assetcache/store.go#L277) 与[回执](../../../internal/core/public_poster.go#L80)在新请求前按最近一张未消费对象的计费大小估计，估算上限为 64 KiB。提交时仍以真实大小核验 15% 未消费预算和 90% 总量门槛。新鲜内容返回 `200 ok`，刷新中返回 `202 refreshing`，配额不足返回 `429 quota`，无法持久化返回 `409 not-stored`。已有新鲜命中和新写入保留同一成功响应。[Swift](../../../apple/MyDouyinKit/Sources/MyDouyinKit/Cache/ImagePipeline.swift) 与 [Kotlin](../../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/core/CoreClient.kt#L135) 同时检查状态及响应体。配额不足清空本批待办，下次窗口触发时重新评估。普通前台显示不受预取门槛限制。
2. [共享请求](../../../internal/assetcache/store.go#L1450)收到前台需求后通知[平台排队逻辑](../../../internal/core/catalog_warm.go#L18)立即放行同键请求，保留原有预取名额的所有权。已发出的请求复用原结果。失败后若仍有前台等待者，所有消费者共用至多一次前台重试。严格本地预览、清理、撤销及最后一个等待者退出仍受约束。
3. [音频引擎](../../../apple/MyDouyinKit/Sources/MyDouyinKit/Media/AudioPlaybackEngine.swift#L100)在暂停、相对跳转及进度采集时读取播放时钟，未完成的 seek 使用最新目标。后台 15 秒任务只在有会话且处于播放状态时保留。片尾观察器随播放项、时长与跳过规则更新。[AppStore](../../../apple/MyDouyinKit/Sources/MyDouyinKit/Stores/AppStore.swift#L2160)在异步写入前固定会话、位置与时长，按会话串行写入和关闭。
4. [后台清理](../../../apple/MyDouyinKit/Sources/MyDouyinKit/Stores/AppStore.swift#L938)为每次进入后台创建独立任务。回前台、换客户端、退出、再次进入后台或 iOS 任务到期时取消对应清理。同步进度与 WebDAV 上传独立运行，每次清理动作开始前重新检查活动状态。[核心运行时](../../../apple/MyDouyinKit/Sources/MyDouyinKit/CoreBridge/CoreRuntime.swift#L108)执行裁剪与休眠前再次检查任务取消状态。

## 测试和边界

- 新增 [Go 请求共享](../../../internal/assetcache/promotion_test.go)、[封面与前台接管](../../../internal/core/poster_priority_test.go)、[Swift 媒体进度](../../../apple/MyDouyinKit/Tests/MyDouyinKitTests/CoreContractTests.swift#L849)、[后台任务与回执](../../../apple/MyDouyinKit/Tests/MyDouyinKitTests/BackgroundCleanupTests.swift)和 [Android 回环客户端](../../../tv/android/app/src/test/java/dev/margbug/mydouyin/tv/core/CoreClientTest.kt)回归测试。修复前已复现配额、无效内容、等待超时、重试缺失以及音频采样与关闭时丢失进度的问题。
- 默认 Go 短测试和 go vet 通过。封面与请求共享相关回归在竞态检测下通过 3 轮。Apple 构建标签下核心与 iOS 桥接目标测试通过。Swift 套件 190 项、Android 517 项通过。Swift 测试仍偶发临时 Cache.db 的错误 10 或 14，已在原报告记录，未导致本轮断言失败。
- 完整 `coreheadless,tvcore` 测试包仍引用未打入 TV 的平台类型，编译失败。保留全部原测试。[独立 TV 检查](tv_probe.py)另取构建标签选出的 59 个生产文件和对应资源，加上 5 个封面用例及所需辅助函数，启用竞态检测后连续 3 轮通过。该检查只覆盖这次的目标路径。
- iOS、macOS、Android TV 双架构和两个单架构 Release 均已在隔离目录完成未签名构建。已将验证过的本地 Apple 核心库及 TV 两个 ABI 库同步回项目的忽略目录。未修改系统安装、签名或发布状态。
- 后台行为使用 Mac 的 AVPlayer 和可控制的任务调度测试。未连接真机测量 iOS 锁屏、WebDAV 实际弱网、电视遥控、播放中进程峰值或整机功耗。预计收益集中在预取配额吃紧、前台与后台争抢同键封面和后台听书场景。

### 复跑

在仓库根目录运行。性能脚本要求本地 Git 可读取基线提交。完整数据与测试选段见 [results.txt](results.txt)。

```sh
go test -short . ./internal/...
go test -short -count=1 . ./internal/...
go vet . ./internal/...
go test -short -race -count=3 -run 'Test(PublicPoster|HongguoPoster|ThumbnailForeground|PromotedPrefetch|SharedCancellation|LastConsumer|StoreConcurrentPromote|SpeculativeHit)' ./internal/core ./internal/assetcache
go test -short -tags coreheadless,applecore -run 'Test(Catalog|Thumbnail|PublicPoster|HongguoPoster|StopCancels)' ./internal/core ./cmd/ioscore
swift test --package-path apple/MyDouyinKit
(cd tv/android && bash ./gradlew --offline testDebugUnitTest)
R=engineering/audit-r5-2026-12-20
python3 "$R/p1/tv_probe.py"
python3 "$R/p1/compare.py"
sh "$R/run.sh"
sh "$R/audio.sh"
```
