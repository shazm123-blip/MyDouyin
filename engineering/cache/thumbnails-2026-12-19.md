# 第一阶段验收 · B 站与 YouTube 公开视频缩略图

2026-12-19 · Mac arm64 · 本地 3e3aff70 加工作区改动 · [验收规范](acceptance.md)

**范围**　对应工作表中三个端的“应用 / 媒体 / 缩略图”及两站相关入口。已验证共享核心、Mac 内嵌解码和电视模拟界面。iPhone、Android TV 真机可见耗时未测。本记录作为阶段证据保留，原始工作表、巡检结果和待复核项不覆盖。

## 这次改了什么

- [共享存储](../../internal/assetcache/store.go)统一合并同一资源的并发读取。单个消费者离开不影响其他消费者，最后一个离开会取消请求。清理和关闭会切断旧任务。版本目录里只有摘要文件名、完整性校验和图片数据。校验损坏视为未命中，写入失败不阻断本次展示。
- [Go 缩略图策略](../../internal/core/thumbnail.go)只接收可信 HTTPS 图床、已核实的 B 站视频归档图和 ID 匹配的 YouTube 视频图。B 站普通视频卡片与历史统一请求 640 × 360，已有变换保留。归并已知镜像，保留裁剪、格式、版本和 YouTube 的 sqp、rs 值。直播、头像及其他来源沿用已有路径。未知参数不进入新池。重新取回的备用地址不写到旧图键下。
- 新池暂取通用默认额度的 25%，iPhone 和电视各 128 MiB，Mac 512 MiB。单张最多 2 MiB，入池前完整解码 JPEG、PNG 或 WebP，过滤过小占位图、截断和超大图。7 天内复用，之后先返回旧图并合并后台刷新，满 30 天不再返回。纯本地预览从不主动回源。
- 文件按 4 KiB 向上取整。单写入者在锁内核算旧文件和临时文件并原子替换。预计超过 90% 时优先移除过期项，再按最近访问回收到约 75%。重启后按需读单张，首次写入或统计时重建索引，未访问项以文件修改时间近似最近使用。进程内统计涵盖命中、过期、未命中、合并、获取、写入、淘汰和占用。
- [Apple](../../apple/MyDouyinKit/Sources/MyDouyinKit/Cache/ImagePipeline.swift) 保留按尺寸解码与内存缓存，跳过新池资源的 URLCache 编码副本。[Android TV](../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/Components.kt) 关闭对应 Coil 磁盘写入。只在内存中区分预览、正式请求、解码尺寸和时段。预览缺图不会触发 YouTube 备用图或电视 JPEG 重试。无需修改 JSON 模型或原生桥接签名。

## 联网抽样

使用独立游客目录，从首页取样，再用相同资源构建历史卡片，未写入用户历史。计时从内嵌图片请求进入 Go 路由到响应字节就绪。首次包含网络与写入，历史包含本地查询与完整性校验。首屏元数据请求及界面绘制均在计时之外。

| 来源 | 样本 | 字节 | 首次 ms | 历史 ms | 写入 / 命中 |
|---|---:|---:|---:|---:|---:|
| B 站 | 1 | 36,208 | 54.964 | 0.059 | 1 / 1 |
| B 站 | 2 | 46,736 | 269.039 | 0.055 | 1 / 1 |
| B 站 | 3 | 39,174 | 69.945 | 0.074 | 1 / 1 |
| YouTube | 1 | 50,512 | 259.363 | 0.065 | 1 / 1 |
| YouTube | 2 | 13,536 | 90.351 | 0.053 | 1 / 1 |
| YouTube | 3 | 10,686 | 91.170 | 0.048 | 1 / 1 |

这一轮 B 站 36 张卡片有 36 张符合策略，YouTube 386 张有 357 张符合，另 29 张为直播。只下载上表六张样本，逐字节比对历史返回数据。六次命中不足以证明整体命中率达到 98%。

同轮按两站第一张样本再请求真实详情、搜索、作者页。以下耗时仅覆盖取得列表或详情后的缩略图读取。

| 入口 | B 站 | YouTube |
|---|---|---|
| 详情 | 命中 0.109 ms | 图片标识不同，保留独立版本，待同图复测 |
| 搜索 | 命中 0.094 ms | 命中 0.109 ms |
| 作者 | 首屏未含目标视频，待补样 | 命中 0.090 ms |

**Mac 解码**　另一轮通过 Swift 调用实编译的 Go 内核，从真实推荐页加载图片，清空解码内存，再从只读快照读取并生成 240 × 135 像素图片。B 站 1.005 ms、YouTube 3.431 ms，各一次。包含内嵌桥接与 ImageIO 解码，不含 SwiftUI 绘制。

## 离线回归

固定生成 640 × 360、114,841 字节 JPEG，使用独立目录与模拟上游。先验证预览未命中时没有联网，再测试列表、镜像历史卡片、关闭重启、重新绑定预览与再次读取。每个平台只获取一次原图。更换图片路径且请求仍带旧摘要时，核心重新计算资源身份，取得新图。

重启后重复读取，单位为毫秒。每组 30 次，按最近秩计算 P95。内嵌和回环 HTTP 均在 Mac 的 Go 测试进程内完成，文件可能已在系统页缓存中。

| 来源 | 传输 | 中位数 | P95 | 最大值 |
|---|---|---:|---:|---:|
| B 站 | 内嵌 | 0.073 | 0.217 | 0.253 |
| B 站 | HTTP | 0.241 | 0.402 | 0.638 |
| YouTube | 内嵌 | 0.070 | 0.211 | 0.223 |
| YouTube | HTTP | 0.199 | 0.494 | 0.546 |

- [存储测试](../../internal/assetcache/store_test.go)覆盖 7 天与 30 天策略对应的可控时钟边界、刷新失败保护、跨重启损坏恢复、并发合并、取消、清理时旧任务回写、容量与淘汰。竞态检测连续三轮通过。
- [核心测试](../../internal/core/thumbnail_test.go)覆盖镜像、版本、来源隔离、直播排除、解码、重启和两种传输。Go 短测试与缩略图竞态检测通过。
- [Apple 内嵌测试](../../apple/MyDouyinKit/Tests/MyDouyinKitTests/EmbeddedCoreTests.swift)与封面、筛选相关测试共 20 项通过。Apple、Go、Kotlin 契约检查通过。
- [电视渲染测试](../../tv/android/app/src/test/java/dev/margbug/mydouyin/tv/ui/CoverFallbackTest.kt)使用 Robolectric 和本机模拟服务，验证返回的图片实际显示、请求一次且 Coil 磁盘占用不增加。电视封面、预览和契约共 30 项通过。

**构建**　iOS 与 Mac Debug 完整应用通过 Xcode 无签名构建。Apple 共享核心包含 iOS 设备、模拟器和 Mac 三个 arm64 切片。Android TV 共享核心的 arm64-v8a、armeabi-v7a 两种 ABI 与 Debug APK 构建通过。没有安装到用户设备。

## 复现

仓库根目录执行，跨端工具链参见[工程约束](../DESIGN_INVARIANTS.md)。

```sh
go test -short . ./internal/...
go test -race -count=3 ./internal/assetcache
go test -race -short -run '^TestThumbnail' ./internal/core
go test -count=1 -v -run '^TestThumbnail' ./internal/core
./scripts/build-apple-core.sh --copy-to apple
./scripts/build-android-tv-core.sh
./scripts/test-mobile-contracts.sh
(cd tv/android && ./gradlew -PtvVersion="$(cat ../../mobile-version.txt)" assembleDebug testDebugUnitTest \
  --tests '*SharedThumbnailTest' --tests '*CoverFallbackTest' --tests '*FeedPreviewTest' --tests '*ContractJsonTest')
```

以下两项访问真实公开来源，按需运行。[联网探针](../../internal/core/thumbnail_live_test.go)仅输出不含账号、标题、视频 ID 或请求地址的结果。

```sh
MYDOUYIN_THUMB_PROBE=1 go test -count=1 -timeout=110s -v -run '^TestPublicThumbnailProbe$' ./internal/core
MYDOUYIN_THUMB_PROBE=1 swift test --package-path apple/MyDouyinKit --filter 'embeddedBridge|Cover|Thumbnail|FeedFilter'
```

## 未完成验收与限制

1. 两台 iPhone 与 Android TV 真机、Mac 完整界面尚未测量从可见到绘制的 200 ms 目标。需要含首次安装、重启、断网、快速滚动及焦点场景。
2. B 站作者、YouTube 同版详情待补样。不同分辨率的原生解码共享同一编码图，来源实际提供不同裁剪或版本时独立获取。
3. 每次写入会串行核算和落盘。首次写入重建索引、临近上限时批量淘汰对低端电视的影响待压测。淘汰热度未跨重启保存。现阶段按文件占用估算，尚未合并其他类型缓存、系统缓存与旧原生缓存的总账。
4. 本阶段包含存储层清理与进程内计数。管理界面、用户自定义总额度、长期统计、自适应分配和其他页面数据缓存仍按后续阶段实施。没有改动播放画质和跳转策略。
