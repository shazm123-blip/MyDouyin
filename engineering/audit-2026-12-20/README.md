# MyDouyin 跨端代码审计与 P1–P3 修复记录

2026-12-20 · 基线 `422f6f12` · macOS arm64 · Apple M5 Pro · Go 1.27.4

**合入 main 的范围**　主线 `46d1a45d` 已移除 Web 播放器和 MyGo 桌面端。合并保留 10 项适用修复，01 和 10 仅作历史记录。两项的源码、测试和原始 7 项探针可在 `888d8140` 查阅。SwiftUI 的 Mac 与 iPhone 共用 `ImagePipeline.downsample`，原有 ImageIO 解码不受影响。第 10 项的提速数据不适用于这两个 App。

**主线复测**　从仓库根运行 `go test -short . ./internal/...`、`go vet . ./internal/...` 和 `sh engineering/audit-2026-12-20/run.sh`。Go 短测 30 个包通过、3 个包无测试，静态检查通过。当前脚本仅运行缓存与目录的 6 项探针，均通过。Swift 包测试 151 项和 Android TV 单测 483 项通过。macOS 与 iOS 真机 Release 构建及签名校验通过。

## 合并前审计记录

**原审计 12 项已完成代码修复和自动化回归，含 2 项 P1、7 项 P2 和 3 项 P3。** 复核时补上预取文件改名后的缓存恢复、视图独立预取的取消、分集 ID 校验及对应回归。原有 7 个审计探针全部通过。真实设备上的键盘与读屏体验、耗电和线上延迟仍待验收。

覆盖共享 Go 核心、缓存、SwiftUI 客户端、Android TV，抽查 MyGo 桌面图片路径、媒体代理及 Web 播放。按 `engineering/DESIGN_INVARIANTS.md` 选择发行端，未将归档 `ios/` 算入当前 Apple 实现。没有逐行审查所有站点、插件或第三方库，未安装到用户设备、使用真实账号或测量整机耗电。原工作树在修复期间被移除，本记录及审计夹具按原基线、原审计内容和留存的测量日志恢复，探针已重新运行。

## 复核结论与边界

- **已复现并修正**　冷读把预取文件改名后，进程退出可能留下指向旧路径的快照。旧实例重复关闭还可能误删下一实例的恢复标记。两种故障都在修复前由新增测试复现。
- **已复现并修正**　Apple 关闭预加载后，YouTube 书架仍可能接收尚未被用户认领的下一页。回归覆盖取消、手动展开接管和关闭后手动重试。搜索、评论、封面和番茄分类列表的独立请求也接入相同的取消管理。
- **证据范围**　“已修复”指代码和下述自动化验证完成。尚无真实账号离线续播、VoiceOver 与键盘端到端验收、实际 GPU 纹理恢复、发布版功耗或线上延迟数据。性能表来自这台 Mac 上的本地样本。所有对照都只替换被测源文件，保持测试夹具和其他代码不变。

## P1 · 已修复

### 01　Web 红果保存进度遗漏分集 ID（已随旧端移除）

**原问题**　`internal/webclient/static/player.js:118–125,189–216` 从会话取得了当前分集，提交进度却遗漏了 ID。在原 Node 夹具中播放至 35 秒后退出，实际 episodeId 为 undefined。`internal/core/mode_hongguo.go:887–907,1800–1811,2093–2099` 在 Trim 时清空分集表。此时缺 ID 会触发获取目录，失败时 `internal/core/server.go:927–939` 会在写入历史前返回。

**改动**　每个播放会话只使用其当前序号匹配到的分集字符串 ID，保留大整数精度。拖动、暂停、定期保存、隐藏及退出共用同一上报函数。未拿到分集时不回填旧请求或详情的 ID，其他平台保持原行为。沿用已有 ProgressReport 字段，未改 Go 协议。

**证据**　`internal/webclient/playback_switch_test.go` 新增两项常规测试。第一项覆盖拖动、切集、暂停、隐藏和退出共五次上报。定时器与它们共用同一函数，未单独等待定时触发。

| 场景 | 预期及结果 |
| --- | --- |
| 第一集拖动到 35 秒、36 秒切集 | 两次均传原字符串 9223372036854775807，未经过 JS 数值转换 |
| 第二集 40 秒暂停、42 秒隐藏、43 秒退出 | 三次均为序号 1，ID 为 ep-2，切换后不串集 |
| 红果无分集、序号不匹配、空白或数值 ID，B 站有分集 | 均不加 episodeId，避免使用过时或无关的 ID |
| Core 清空目录后保存 | 既有 TestHongguoFlushBeforeContinueWatching 在分集服务数据不可用时保存到磁盘，恢复目录后本地历史、详情和重播都定位第二集 43 秒 |

两个层级分别使用本地夹具。最终验收仍需真实浏览器切集、清内存、断网退出并重开，观察是否多拉目录及能否续播。未验证服务端云同步。

### 02　Apple 订阅状态只靠颜色区分

**原问题**　侧栏和紧凑头像条用 6 pt 或 10 pt 圆点分别以红色、强调色表示直播、更新，二者同时存在时只能看到一种。按钮没有读屏状态，紧凑版缺选中语义，频道弹窗只显示更新。原头像条标题固定宽 56 pt，限一行。

**改动**　`apple/MyDouyinApp/Browse/ModeBrowseView.swift:491–649` 三处共用 subscriptionButton。直播显示广播图标，更新显示圆点，两者可同时显示。列表选中时显示勾号，紧凑版保留头像轮廓。按钮提供完整频道名、状态值和选中属性，隐藏装饰图形的独立朗读。紧凑版宽度随字号调整，辅助字号允许两行，状态移出头像。侧栏与弹窗在辅助字号下允许多行，并把状态移至标题下方。

依据 [Apple HIG 色彩](https://developer.apple.com/design/human-interface-guidelines/color)（color.md › Inclusive color，“Avoid relying solely on color”）及[布局](https://developer.apple.com/design/human-interface-guidelines/layout)（layout.md › Adaptability，“Be prepared for text-size changes”）。保留原有频道选择、筛选、可见项追踪和弹窗关闭行为。

**证据**　`apple/MyDouyinKit/Tests/MyDouyinKitTests/YouTubeChannelStatusTests.swift` 验证实际供视图使用的状态模型，覆盖普通、直播、更新、同时存在，分别组合未筛选、选择自己和选择他人，另测顶层 isLive 及「全部订阅」。macOS 和 iOS 模拟器目标均已编译。模型测试无法替代屏幕阅读器验收。

**真机验收**　在 iPhone 头像条和弹窗、iPad 与 Mac 侧栏切换灰度及 VoiceOver，逐项检查下表。iPhone 和 iPad 再切到最大辅助字号，检查长标题、头像和状态是否重叠，聚焦后是否能听到完整标题。

| 状态 | 灰度下的图形 | 预期辅助功能值 |
| --- | --- | --- |
| 普通 | 无标记 | 空 |
| 仅直播 | 广播图标 | 正在直播 |
| 仅更新 | 圆点 | 有更新 |
| 同时存在 | 广播图标和圆点 | 正在直播，有更新 |

选中时另有系统选中属性。选择「全部订阅」应清除频道筛选，弹窗关闭，返回后仍能使用键盘或触控切换。

## P2 · 已修复

| 编号 | 原审计现象 | 本轮复测 |
| --- | --- | --- |
| 03 | 90 页同一卡片有 90 份模板 | 同一作用域内共享 1 份模板 |
| 04 | WAL 丢失后只计 4,096 B，清理后仍命中 | 恢复 8,192 B，清理后冷读未命中 |
| 05 | 第 0、16、17 分钟累计回源 1、2、3 次 | 累计 1、2、2 次，未延长 24 小时保留期 |
| 06 | 模拟写盘暂停时无法获取目录锁 | 写入尚未放行，另一平台已命中热页 |
| 07 | 预先取消的写入仍返回成功并替换原值 | 返回失败，原值、清单、同键请求和写入计数保持正常 |
| 08 | Apple 每 250 ms、TV 每 350 ms 查询忙闲状态 | 等待状态变化，交互结束后按截止时间唤醒 |
| 09 | Apple 关闭启动预热仍可触发跨平台预取 | 关闭后无新增预测请求，已接管的请求、主动打开和翻页可用 |

### 03　跨页共享卡片模板

`internal/core/catalog_entities.go` 原先只共享版本标识，每页单独复制卡片。现在按账号、平台、端点所在的命名空间和卡片内容摘要查找模板。页面持有强引用，索引只持有弱引用，清理旧条目时核对指针，避免误删替换项。角标、副标题和进度仍随页面保存，命中后返回独立副本。`TestSharedCardLifetimeAndIsolation` 检查跨页共享、账号隔离、内容变更和嵌套字段修改。

**Go 堆复测**　每组 90 页，每页 200 张卡片，每张含一个 Extra 字段，记账均为 5,243,850 B。用 Go overlay 仅将 `internal/core/catalog_entities.go` 还原为 `422f6f12` 版本作为对照。基线与当前实现各启动三个独立测试进程执行 TestAuditHeapSample，取两次 GC 之间 HeapAlloc 增量的中位数。

| 样本 | 基线 | 当前 | 降幅 |
| --- | ---: | ---: | ---: |
| 每页重复同组卡片 | 11,507,488 B | 2,437,616 B | 78.8% |
| 每页改变标题，18,000 个不同版本 | 21,667,632 B | 16,335,816 B | 24.6% |

重复样本中同一卡片的版本数和模板数均为 1。第二组刻意保持 ID、标题长度和其他字段不变，衡量版本无法共享时的开销。两组的堆增量都含运行时噪声。低复用样本实际堆增量仍明显高于记账，缓存预算未提高。不能据此推算进程 RSS、整机内存或真实内容分布的收益。

### 04　恢复日志缺失的对象，清理覆盖索引外文件

`internal/assetcache/index.go` 和 `store.go` 在首次写入前记录未完成标记。异常中断后首次初始化完整索引会扫描对象并校正用量，正常关闭并成功持久化后移除标记。单键冷读仍可直接探测路径。后台日志写入失败会增加 WriteErrors 并安排下次变更或关闭时重建快照。

Clear 与对象读写互斥，取消在途请求，按文件名清除根目录和一级十六进制分桶里的缓存对象、预取副本及临时文件。返回前重置索引和用量，保留无关文件。`TestRecoverUnjournaledObjectsAndClear` 覆盖平铺、分桶、路径末尾的斜杠、先读与先统计、清理后重开。`TestJournalFailureRetriedAsSnapshot` 注入日志写失败并验证重开。

**复核补充**　首次冷读将预取副本改名为正式副本前也写入恢复标记。若未初始化完整索引，只有本次新建且已成功写回日志的标记才允许移除。继承的标记留给完整恢复流程。写日志及关闭日志文件失败会计入 WriteErrors。Close 可重复调用，恢复扫描只移除本缓存格式的临时文件。TestInterruptedColdPromotionRecoversAfterIndexFirst、TestRecoveryMarkerBelongsToCurrentSession 和 TestColdCloseDoesNotRetireInheritedMarker 覆盖中断、写入故障及跨实例的标记归属。

**成本边界**　单个 Store 独占目录，故障注入模拟进程中断，未模拟掉电或多个进程并发写同一目录。显式清理和异常退出后的首次完整初始化需要目录遍历。正常关闭后的 10,000 对象基准每轮 30 次，共两轮，分桶 1.90–1.98 ms，平铺 1.93–2.00 ms，每次约 3.56 MB、10,067 次分配。基准未测异常恢复耗时，不能据此推断移动端被系统终止后的冷启动速度。

### 05　相同内容验证成功后复用短期新鲜度

`internal/core/catalog_disk.go`、`catalog_feed.go` 和 `feed_preview.go` 把原始保存时间 Saved 与最近成功验证时间 Validated 分开。旧快照缺少新字段时继续使用 Saved。普通首页超过短期有效期且成功取得相同投影时复用卡片包，更新清单。硬过期仍从 Saved 起算。失败、续页和恢复的旧列表不按完整新首页续期，红果待播队列及 TVBox 保留独立策略。

B 站榜单探针逐次断言本地行数、新鲜度、累计回源数和对象写入次数。第 0、16、17 分钟分别写入 2、1、0 个对象，第 17 分钟命中已验证的本地页。`TestCatalogRevalidationPreservesHardExpiry` 另测离线失败、恢复后再次验证、第 1,439 分钟确认不变，以及第 1,440 分钟旧快照过期。

### 06　后台写盘不再占用跨平台目录锁

`internal/core/catalog.go` 将目录内存更新与磁盘发布分开。发布按平台串行，等待后重新核对请求归属、账号有效性和取消状态，在释放目录锁后持久化。重置与发布互斥。红果队列和番茄分类历史按各自平台的写入顺序处理，磁盘统计移出目录锁。

`TestCatalogSlowPublisherAllowsOtherHits` 暂停番茄写入，在放行前完成 B 站热读。`TestCatalogResetFencesQueuedPublication` 确认重置会拦截已排队的旧响应。保留同键强刷覆盖、账号变化及队列测试。同平台写入和重置仍可能等待磁盘，未实测线上 p95 或 p99。

### 07　阻止已取消的显式写入

`internal/assetcache/store.go` 让普通对象和依赖清单使用调用方上下文。在准备写入、取得写锁和最终替换前检查取消状态。显式写入成功后才取消同键旧请求。目录写入路径继续传递上下文，复核时补齐番茄分类访问记录和预测标记。`TestCancelledExplicitWritesPreserveFetchAndManifest` 验证预先取消时原对象、清单、在途抓取及写入计数不受影响。TestCancelWhileWaitingForCacheCommit 用分桶锁暂停提交，临时文件出现后取消，验证旧值、写入计数及临时文件清理。已经完成的原子替换不会因之后发生的取消而回滚。

### 08　暂停预热期间停止定时轮询

Apple 的 `CatalogIdleGate.swift` 为多个平台共享一次状态观察和一个交互截止计时器，监听电源状态变化，由 AppStore 转发网络变化。单独取消一路等待不会中断其余任务。TV 的 `CatalogWarmup.kt` 通过 snapshotFlow 等待播放、待播和列表状态变化，仅在交互安静期按剩余时间延迟，随后重新检查。

`CatalogIdleGateTests` 验证多路等待、取消、唤醒和截止时间延长。`CatalogIdleTest` 用虚拟时钟推进 10 秒，忙碌期间检查次数未增加，另测延长等待及取消后不恢复。测试计数针对预热逻辑。系统级 CPU 唤醒、网络用量和耗电仍待设备测量。

### 09　统一 Apple 自动预加载开关

`NativeSettingsView.swift` 将选项改为「自动预加载目录和封面」，沿用原设置键、默认值及低数据网络策略。`AppStore.swift` 将开关应用到启动批次、浏览时跨平台推荐、分类、前方窗口、封面及下一部短剧准备。关闭时取消尚未被前台接管的工作，保留用户已经选择的列表、正常打开和翻页。可见列表提前翻页失败时仍提供重试。

`FeedFilterTests` 使用隔离偏好设置，验证关闭后进入 B 站不会新发红果或番茄预测请求，未接管的预热被取消，已接管的请求只发一次并能完成，主动加载和翻页正常。保留偏好迁移与重试测试。复核增加 shelfOptOutCancelsOnlyUnclaimedPages，验证了书架自动翻页取消与手动接管。YouTube 搜索、评论、封面及 iOS 番茄分类和榜单复用 AppStore.runCatalogRequest，测试覆盖开关与手动分流，未逐一自动操作这些页面。已发出的网络字节无法撤回。

## P3 · 已修复

### 10　桌面缩图冷解码耗时（已随旧端移除）

**原问题**　桌面端把大图完整解码后再缩放、压缩并交给 UI。原审计的 1920×1080 全透明 PNG，原尺寸解码 9.76–10.29 ms，限长边 720 后为 12.22–12.86 ms。缩小后的像素量为 1,166,400 B，较原尺寸 8,294,400 B 少约 86%。

**改动**　`internal/app/images.go` 先检查源图像素上限和目标尺寸。macOS 对需缩小的 JPEG、PNG、WebP 复用已有 ImageIO 缩略图路径，必要时校正短边舍入差异。原生解码失败或其他系统继续使用 Go 解码和缩放。透明缩图使用 PNG 快速无损压缩，不透明缩图保留 JPEG。小图仍可直接复用源字节，动图预览保留首帧。保留压缩数据供磁盘缓存和 ReleasePixels 后恢复。

**复核对照**　用 Go overlay 仅替换 `internal/app/images.go` 为基线版本，与当前版本同机各跑两轮，每轮 10 次，表中取两轮每次耗时的均值。第一行沿用原夹具，其余三行使用仓库 `docs/screenshots/hero.webp`（1480×977）和由该图生成的 JPEG、半透明 PNG，长边限 640。计时覆盖解码、缩放、重编码和生成 UI 位图，排除网络、磁盘和测试图片生成时间。

| 样本 | 修改前 | 修改后 | 耗时下降 | Go 每次分配，前 → 后 |
| --- | ---: | ---: | ---: | ---: |
| 1080p 全透明 PNG | 10.49 ms | 7.36 ms | 29.8% | 13.08 → 4.46 MB |
| JPEG | 14.39 ms | 8.42 ms | 41.5% | 4.99 → 2.75 MB |
| WebP | 40.16 ms | 23.01 ms | 42.7% | 14.81 → 4.91 MB |
| 半透明 PNG | 35.59 ms | 25.78 ms | 27.6% | 11.24 → 4.88 MB |

未改动的 1080p 原尺寸路径两组均值为 8.01 和 8.83 ms，提示基准本身存在波动。限尺寸后像素量与修改前一致。全透明 PNG 的 Go 分配次数从 74 增至 146–181 次。WebP、半透明 PNG 样本的压缩缓存各从约 236、237 KB 增至 246、245 KB。Go 分配不含 ImageIO 的原生内存，不能推算进程 RSS 或 GPU 驻留变化。未测其他系统的加速幅度、真实列表首屏 p95 及功耗。

`internal/app/thumbnail_test.go` 中的 TestThumbnailAlphaAndRestore 用非对称色块检查方向、透明度和颜色，比较释放像素前后及从缓存重建后的无窗口渲染结果。TestThumbnailBoundsAndCache 覆盖 JPEG、WebP、长图阅读、奇数尺寸、小图免重编码和超限拒绝。仍需用实际 GPU 验收纹理重传和主观清晰度。

### 11　macOS 播放键与常用快捷键重叠

**原问题**　播放菜单占用 ⌘P、⌘←/→ 和 ⌘[/]，与打印、文本行首行尾、导航返回或前进重叠。按 [Apple 标准快捷键](https://support.apple.com/en-us/102650) 和 [HIG 键盘建议](https://developer.apple.com/design/human-interface-guidelines/keyboards)（keyboards.md › Best practices，“Respect standard keyboard shortcuts”），保留标准组合。下表是本项目选用的自定义键位。

| 播放菜单 | macOS 键位 |
| --- | --- |
| 快退、播放或暂停、快进 | ⌥⌘J、⌥⌘K、⌥⌘L |
| 上一集、下一集 | ⌥⇧⌘J、⌥⇧⌘L |
| 切换侧栏 | ⇧⌘B |
| 开关弹幕 | 菜单操作，释放 ⌘D |

`MacPlaybackMenu.swift` 按焦点窗口选择播放引擎。无会话时禁用播放命令，独立视频窗口只控制本窗口，朗读只提供暂停或继续。直播禁用跳转，首尾集禁用越界切集。`MacShellView.swift` 只在播放器所属的活动窗口处理局部按键，遇到编辑或弹窗时让出。启用全键盘控制时保留焦点导航，影院全屏可用 Esc 退出。`VideoPlayerView.swift` 移除 macOS 上重复注册的按键，iOS 的处理保持原样。

`MacPlaybackCommandTests` 检查命令组合唯一性、标准键位让出、编辑和全键盘控制、全屏退出及不同会话的菜单可用性。测试覆盖策略层。仍需在真实窗口中分别聚焦搜索框、播放器、设置和独立窗口，核对文字选择、行首行尾、历史导航、菜单状态及全键盘控制。

### 12　IPv6 回退测试依赖随机端口可用

**原问题**　测试把前两次健康探测一律判为 IPv4 失败。当随机高端口绑定失败而跳过探测时，IPv6 变成第二次探测并被误拒。原审计在 50 轮中复现 1 次。

**改动与复测**　`internal/media/proxy_test.go` 按实际地址族模拟 IPv4 探测失败。可绑定分支使用系统分配的本地端口，另一个分支固定让第二个 IPv4 绑定失败。两个分支均通过真实 IPv6 回环完成健康探测和视频内容校验，并断言绑定次数、探测次数和回退诊断。增加全部绑定失败时的错误、停止状态及零探测断言，保留全部探测失败时的诊断测试。代理生产代码保持原样。

开启 race 后连续运行 50 轮，50 轮全部通过，两个 IPv6 分支均无跳过。无 IPv6 回环的环境仍会明确跳过这两个集成分支。

## 合并前验证与复现

下表及后文命令对应 `888d8140`，请在该版本的独立工作树中复现。主线验证命令见文首。

| 检查 | 合并前结果 |
| --- | --- |
| Go 短测 | 禁用结果缓存，37 个包通过，4 个包无测试。桌面包 223.198 秒。Web 进度与红果续播另行点名运行通过。短测不覆盖需额外启用的在线探针 |
| Go 静态和竞态检查 | go vet 通过。assetcache、core、media、webclient 的 race 通过，另跑桌面图片相关 race 通过。四个缓存复核用例另在 race 下重复 20 轮 |
| 审计夹具 | 7 项通过，含 6 个行为测试与 1 项双样本堆采样，退出码 0。已增加恢复用量、清理后冷读、取消返回值和各次启动的断言 |
| Swift | 完整 MyDouyinKit 包 13 个套件共 151 项通过，包含嵌入式 Core 桥接、播放命令、订阅状态与预热控制 |
| Apple 构建 | 重建 macOS 和 iOS 模拟器的 Go 核心库，MyDouyinMac、MyDouyinMobile 的 Debug 无签名构建通过 |
| Android TV | 离线 Gradle 强制重跑 33 个任务，本地单测 77 个套件共 483 项，0 失败、0 跳过。未重新打包或在电视上运行 APK |

从仓库根执行。Go 单测在缺少 Node.js 时会跳过 Web 夹具，审计脚本会主动报错以避免误报全通过。审计脚本用 Python 3 和 Go overlay 加载临时夹具，预期成功退出。Swift 测试使用本机构建的 Core，TV 使用 JDK 17 和本机 Android SDK。

```sh
GOMEMLIMIT=1500MiB go test -short -parallel=4 -count=1 . ./internal/...
go vet . ./internal/...
go test -short -count=1 ./internal/core ./internal/webclient -run 'TestWeb(Hongguo|Progress)|TestHongguoFlushBeforeContinueWatching' -v
go test ./internal/assetcache -run '^$' -bench 'ColdIndexLoad' -benchmem -benchtime=30x -count=2
go test -race -short -count=1 ./internal/assetcache ./internal/core ./internal/media ./internal/webclient
go test -race -short ./internal/assetcache -run 'TestCancelWhileWaitingForCacheCommit|TestColdCloseDoesNotRetireInheritedMarker|TestInterruptedColdPromotion|TestRecoveryMarkerBelongs' -count=20
go test -race -short -count=1 ./internal/app -run 'TestThumbnail|TestImagesSized|TestBiliPostLongPicture'
go test -race -short ./internal/media -run '^TestStreamProxyLoopbackSelfProbeFallback$' -count=50 -v
go test -short ./internal/app -run '^$' -bench '^Benchmark(PictureDecode|CoverThumbnail)$' -benchmem -benchtime=10x -count=2
sh engineering/audit-2026-12-20/run.sh
bash scripts/build-apple-core.sh --slice macos --slice simulator --copy-to apple
swift test --package-path apple/MyDouyinKit
xcodegen generate --spec apple/project.yml
xcodebuild -project apple/MyDouyinApple.xcodeproj -scheme MyDouyinMac -configuration Debug -destination 'generic/platform=macOS' CODE_SIGNING_ALLOWED=NO build
xcodebuild -project apple/MyDouyinApple.xcodeproj -scheme MyDouyinMobile -configuration Debug -destination 'generic/platform=iOS Simulator' CODE_SIGNING_ALLOWED=NO build
(cd tv/android && bash gradlew --offline --console=plain -PtvVersion="$(cat ../../mobile-version.txt)" testDebugUnitTest --rerun-tasks)
```

### 复现 03 和 10 的单文件对照

以下命令只读取基线源文件，临时映射测试源码。堆采样每次使用单独的进程，避免沿用同一个进程的弱引用索引。对照依赖本地 Git 中存在基线提交。

```sh
python3 - <<'PY'
import json, pathlib, subprocess, tempfile
root = pathlib.Path.cwd()
probe = root / "engineering/audit-2026-12-20/catalog_test.go.txt"
with tempfile.TemporaryDirectory() as temp:
    folder = pathlib.Path(temp)
    overlay = folder / "overlay.json"
    for package, source in [("core", "catalog_entities.go"), ("app", "images.go")]:
        directory = root / "internal" / package
        original = folder / source
        original.write_bytes(subprocess.check_output(["git", "show", f"422f6f12:internal/{package}/{source}"]))
        for baseline in [True, False]:
            print(package, "baseline" if baseline else "current", flush=True)
            mapping = {str(directory / source): str(original)} if baseline else {}
            if package == "core":
                mapping[str(directory / "audit_probe_test.go")] = str(probe)
            overlay.write_text(json.dumps({"Replace": mapping}))
            cmd = ["go", "test", "-overlay=" + str(overlay), "-short", "./internal/" + package]
            if package == "core":
                for _ in range(3):
                    subprocess.run(cmd + ["-run", "^TestAuditHeapSample$", "-count=1", "-v"], check=True)
            else:
                subprocess.run(cmd + ["-run", "^$", "-bench", "^Benchmark(PictureDecode|CoverThumbnail)$",
                                      "-benchmem", "-benchtime=10x", "-count=2"], check=True)
PY
```

### 原审计基线与回归边界

- 原 Go 短测首次桌面测试进程 RSS 超过 5 GiB，主动中止并采栈。限制并行度重跑，37 个包通过，4 个无测试。桌面包 207.868 秒，仍观察到约 6 GB RSS。Go 内存软限制不覆盖全部原生分配，不能推断发行端泄漏。go vet 通过，assetcache、core 的 race 通过，media 首轮因 12 失败，整包重跑通过。原 Swift 筛选 90 项通过，Android 离线 Gradle 76 个套件 481 项通过，部分构建步骤使用缓存。
- 原探针有 6 项失败和 1 项堆采样。10,000 个 2 KiB 对象的持久索引，分桶重开 2.25–2.51 ms，平铺 2.15–2.24 ms，每次分配约 3.56 MB、10,062 次。每轮 30 次，共两轮，文件系统缓存可能已热。`internal/assetcache/bench_test.go:25–56` 的整数补零键都落在 00 桶，需另补均匀散列和热点分布才能评估多桶并发。部分基准与桌面测试并行运行，不作为发布门槛。
- 复查 12 月 19 日问题。`internal/core/core.go:772–795` 的 Trim 已保留会话，TestTrimKeepsPlaybackWhilePrefetchCloses 覆盖两种释放顺序。媒体缓存已有区间及版本验证，见 `internal/media/proxy_cache.go:514–540,648–674`、`vod_version_test.go`。Apple 跨集定时和同集重载保留暂停、倍速用例通过。
- `internal/core/feed_preview.go:224–252` 清除进度、非必要附加字段和原始封面地址，`thumbnail.go:36–98` 限定跨账号复用的公开资源并验证图片。保留账号切换及目录脱敏回归。Apple ImagePipeline.swift:18–84,255–279 已限制缓存成本、合并同键请求并按消费者取消，NSCache 限额不是进程硬上限。
- TV MainActivity.kt:47–55,164–191 控制常亮、失焦时重置按键并在停止时通知播放器。TvFocusVisibilityTest 等本地测试通过。按 [Android TV 导航指南](https://developer.android.com/training/tv/get-started/navigation) 仍需真机验证长按、跨行、返回焦点、播放结束和画中画。

```sh
go vet . ./internal/...
go test -race -short ./internal/assetcache ./internal/core ./internal/media
go test -race -short ./internal/media -run '^TestStreamProxyLoopbackSelfProbeFallback$' -count=50
go test ./internal/assetcache -run '^$' -bench 'ColdIndexLoad|ConcurrentReadHit|ReadUnderBackgroundWrite' -benchmem -benchtime=30x -count=2
go test -short ./internal/app -run '^$' -bench '^BenchmarkPictureDecode$' -benchmem -benchtime=10x -count=2
(cd tv/android && bash gradlew --offline --console=plain -PtvVersion="$(cat ../../mobile-version.txt)" testDebugUnitTest)
```

**后续真机测量**　固定网络、片源、亮度及温度，分别测预加载开关两组，各跑三轮。先冷启动与快速滚动，再播放、暂停、后台各 10 分钟，最后模拟内存紧张后续播。Apple 用 Instruments，Android 用 Perfetto、meminfo 和电量统计。分开记录首屏与首帧 p95、掉帧、请求与流量、CPU 唤醒、物理内存及解码器占用。电视整机功耗还需外接功率计。未测前不给出续航收益百分比。
