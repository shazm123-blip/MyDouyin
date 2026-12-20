# 红果分类、待看队列和下一部详情

2026-12-19。对照项目 Hongguo 为本地 8dd6624（v1.5.2）。仅调用现成的 macOS 静态库和查阅源码，数据、日志使用临时目录，未改变该项目。MyDouyin 在 c20f4840 及[提前翻页](hongguo-reference-2026-12-19.md)的基础上试验。下列数据来自同一台 Mac、同一家庭网络，使用独立游客目录。计时到数据可用，未计封面加载、UI 绘制或开始播放。样本少，网络与上游会波动。

## 真人剧和漫剧为何流畅

- Hongguo 的 Apple 端 CatalogBrowseView 和 HongguoAPIClient 调用 /api/catalog。BrowseCategory 的真人短剧对应 real-drama，另一个 hot-drama 是热剧榜。Rust 端 router_data.rs 将真人、漫剧分别映射到 short_play、comic_series。app_catalog.rs 直接用分类落地页 /reading/distribution/category/landpage/v/，会话有效期 120 秒，最多 32 个会话，每个会话最多缓存 8 页。
- rust/app/src/lib.rs 在设备准备后启动推荐预热，约 250 毫秒后预热热剧榜和漫剧。真人短剧不在该预热列表。启动运行时后等 4 秒再请求，两次漫剧分别为 1.59、0.55 毫秒，真人分别为 873、708 毫秒。立即请求的三轮中，两者都能在第二次读取时达到亚毫秒。日志有匿名设备注册失败，分类请求仍成功。未测试播放。
- MyDouyin 旧版把两个频道都交给 Discover，先取 tab，再按会话取 cell/change。新版游客使用现有 SDK 的 ShortFilter 分类接口 /reading/distribution/category/landpage/v1/。首个分类请求最多等 3 秒，失败或空页可在总计 9 秒内回退原频道。游标带有分类来源，续页失败保留原列表，不切换数据源。旧游标和登录账号继续用原逻辑。推荐和刷剧仍走原正式推荐。分类的顺序和剧目会与原推荐不同。

下表为新游客首次调用的三轮中位数，单位毫秒。Hongguo 通过本地 Rust RPC，Go 两组用相同 SDK、每组独立新建游客目录。第一页和第二页均检查有效 ID 和标题，两页间允许少量重复，按 ID 去重。

| 来源 | 真人剧 | 漫剧 | 首次整页部数 |
|---|---:|---:|---:|
| Hongguo | 1123 | 892 | 30 |
| MyDouyin 原 Discover | 3882 | 3661 | 9 |
| MyDouyin 新 ShortFilter | 1491 | 1745 | 18 |

Go 两组中位数分别降低约 62% 和 52%。没有验证单纯更换 URL 版本的收益。保留当前 SDK 的解析、请求与游标处理。

## Apple 切换频道

iOS 和 Mac 在进入红果后约 350、700 毫秒分两次开始预热真人剧和漫剧，跳过正在显示、已加载或已有请求的频道。仅限满足网络条件的 Wi-Fi 或有线网络，低电量、受限、高费用网络或正在使用媒体播放器时跳过。首次进入本地首页不触发。用户提前点击时复用正在进行的请求。

Mac 嵌入式测试调用实际 AppStore、CoreClient 和 Go 核心，每轮从空目录打开红果，先点真人剧，再点漫剧。每次返回 18 部。切换耗时从点击对应的 selectChannel 开始，等待列表完成，包含测试的 5 毫秒轮询间隔。两次点击时间不同。

| 每种场景三次 | 真人剧等待范围 ms | 漫剧等待范围 ms |
|---|---:|---:|
| 约 0.70～0.74 秒点真人剧，约 1.39～1.84 秒点漫剧 | 668～1100 | 261～612 |
| 约 3.05 秒后依次切换 | 0.063～0.242 | 0.007～0.027 |

后组 6 次切换前均已取到数据。另测 Go 核心重启保留游客身份、首次打开分类，5 次中位数分别为 1032 和 1068 毫秒，同会话重复读取为 0.36 和 0.39 毫秒。冷启动和快速点击仍有超过一秒的样本。

## 跨会话待看与详情

- 刷剧和推荐共用按账号隔离的脱敏快照，复用通用缓存额度、实体去重与清理机制。保留最多 30 部待看剧目，24 小时到期，续页与自动恢复不延长原有效期。只将当前列表的有效游标对应的新卡片加入队列，超限时保留最近部分。游标不写入磁盘。用户主动刷新以新列表为准。观看进度仍由原历史存储保管。
- 播放进度大于零或播完才标记已看。缓存最多保留 128 个按账号计算的剧目摘要用于过滤，24 小时失效。只看列表、打开详情或预取都不会消耗待看项目。标记只用于待看恢复，上游仍可能在新推荐中返回同一部剧。
- Apple 端打开列表中的剧目，当前详情就绪后延迟 350 毫秒，在允许预热时选择后面第一部可用剧目，跳过重复、跨来源、直播或待上线内容。只预取一部的资料、选集及相关作品，不请求播放流、视频文件或云进度。Go 核心核对频道和账号对应的页面标识，限时 6 秒，和前台复用同一份内容缓存。实际打开时重新计算观看进度。
- 六次 Go 测试中一次在正式推荐首页约 9 秒时返回 504，尚未进入队列和详情阶段，已将失败计入记录，随后单独重测成功。其余五次取完首页和续页再重启，均恢复 15～18 部，无可消费的旧游标，核心读取中位 0.51 毫秒，范围 0.33～0.78 毫秒。
- 五次详情测试在同一轮对同一 ID 先预取、读取，再用空目录冷开对照。前三次取队列第 2 部，均为 191 集，后两次取末尾，分别 655、210 集。核对 ID 和有效集数。冷开包含新游客准备，中位 3276 毫秒；有游客身份时预取本身中位 2510 毫秒，预取完成后再读取中位 1.31 毫秒。Mac 客户端六次预取含延迟为 2755～4754 毫秒，之后读取为 2.14～4.02 毫秒。提前点击仍可能等待。
- 未做登录账号联网、iPhone 真机或电视验收。Apple 测试直接调用列表和详情方法，未在屏幕上模拟手势。电视沿用共享核心，未添加 Apple 端的调度。

## 记录与复测

[逐次计时 CSV](hongguo-queue-2026-12-19.csv) 共 139 条分阶段记录。Hongguo 和 Hongguo-delay 是参考项目，discover 和 category 是 Go SDK 对照，core 是 Go 页面与重启测试，apple-warm 和 apple-early 是 Mac 嵌入式测试。start_offset_ms 为从启动到调用的计划延迟或实测点击时间，detail 行的数量为分集数。空列表示未采集或上一步失败。

Go 短测、相关竞态测试两轮、Swift 102 项、Apple 三份核心切片和 iOS、macOS 无签名 Debug 构建均通过。单元测试覆盖分类回退、游标隔离、队列过期与容量、播放消费、跨账号隔离和选取下一部。以下联网探针默认关闭。

```sh
go test -short . ./internal/...
go test -short -race -run '^Test(Hongguo|Catalog)' -count=2 ./internal/core
MYDOUYIN_HG_CATEGORY=1 go test -count=3 -run '^TestHongguoCategoryProbe$' -v ./internal/core
MYDOUYIN_HG_QUEUE=1 go test -count=3 -run '^TestHongguoQueueProbe$' -v ./internal/core
MYDOUYIN_HG_QUEUE=tail go test -count=2 -run '^TestHongguoQueueProbe$' -v ./internal/core
./scripts/build-apple-core.sh --copy-to apple
swift test --package-path apple/MyDouyinKit
MYDOUYIN_HG_WARM=1 swift test --package-path apple/MyDouyinKit --filter embeddedBridge
MYDOUYIN_HG_WARM=1 MYDOUYIN_HG_EARLY=1 swift test --package-path apple/MyDouyinKit --filter embeddedBridge
```
