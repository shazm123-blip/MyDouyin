# MyDouyin 第五轮跨端复审

2026-12-20 · 主分支 `f508d022` · Apple M5 Pro、48 GiB、macOS 27.3、Go 1.27.4。覆盖 Go 核心、SwiftUI / MyDouyinKit、Android TV Compose / Media3。按缓存、播放、生命周期和首屏路径抽查。本文及探针是审核交付物，产品代码未改动。

后续实施记录见 [P1 四项修复](p1/README.md)、[P2 目录与内存分层](p2/README.md)、[封面预热、复用统计、Apple 交互与三端包大小实测](next/README.md)、[Apple 动态字号、电视焦点与字幕解析对照](layout/README.md) 和 [目录更新、封面可靠性与 TV 点播统计](remaining/README.md)。下文保留复审时的基线。

**建议先处理封面和音频，再做目录优化。** 预取失败时仍报成功，会持续浪费请求。前台封面还会继承后台排队。锁屏听书时暂停和跳转使用旧位置。这三项直接影响用户。没有证据支持全局调大缓存或统一缩小播放缓冲。

## 预计收益和证据

| 优先级与改动 | 当前 | 对照或验收目标 | 如何解读 |
|---|---:|---:|---|
| P1 预取配额耗尽后及时停队列 | 两次扫描加一次浏览，共 32 次取图 | 模拟改后 18 次，少 43.8% | 12 张等大图、只有 2 个预取位、连续 3 次未写入就停止。前台命中仍为 2/12 |
| P1 同键前台请求接管排队 | 3/3 次跟随预取超时 | 同一夹具 0 次超时 | 回归目标。测试主动占用名额并注入 250 ms 超时 |
| P1 暂停及跳转即时采样 | 单次暂停误差 4.40 秒 | 本次小于 1 毫秒 | Mac 本地静音音频临时对照，保留 15 秒低频上报。设备目标 ≤0.5 秒 |
| P2 TVBox 不变目录跨秒复用 | 1.013 ms/次 | 0.200 ms/次，少 80.2% | 临时代码对照，测试进程 CPU 时间少 77.9% |
| P2 满额预取跳过无用模板 | 489 μs/页 | 134 μs/页，少 72.6% | 临时代码对照，测试进程 CPU 时间少 71.6% |
| P2 低重复目录分层 | 15.65 MiB | 7.07 MiB，少 54.8% | 模拟 12 个热页，测 Go 保留堆。高重复样本反而多 111.5% |
| P2 倍速显示统一 | 6 文件 11 处，1.25 显示 1.2 | 1 个格式函数，全部档位精确 | Swift 格式实测，实际播放速率未被舍入 |

上述各行分母不同，不能相加或套到整机。耗电取决于屏幕、解码器、无线传输与系统调度，没有用 CPU 时间换算续航。**本次没有真机能耗、在线用户命中率、启动 P95 或播放时进程峰值。**

## P1 · 封面、播放与前后台切换

### 1. 封面预取的成功回执没有保证下次能读到

[public_poster.go L80–141](../../internal/core/public_poster.go#L80) 在预取时只要 GetHit 没有报错就回复 `ok`。[store.go L1105、1204、1433–1456](../../internal/assetcache/store.go#L1433) 在未消费预取占比超过 15%、全池接近 90% 等情况下会跳过写入，仍可以给当前调用返回图片。普通显示请求可以这样做，后台只要回执时会误判。过期内容异步刷新、无效图片不落盘也要分开计数。

[Apple 队列 L639–656](../../apple/MyDouyinKit/Sources/MyDouyinKit/Stores/AppStore.swift#L639) 和 [TV 队列 L1810–1825](../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/AppViewModel.kt#L1810) 都会因成功回执清零连续失败数，队列最多 300 项。Apple 只检查 HTTP 200，TV 检查正文，需同步改协议。

**实测**　用仓库假数据源生成 67,093 B 合法 JPEG，12 个不同 ID，缩略图池 1,044,480 B，按块计费后恰可预取 2 张。三次重复一致。这个极端配额用于复现，日常默认容量要大得多。

| 阶段 | 返回 ok | 新写入 | 跳过写入 | 向数据源取图 | 结果 |
|---|---:|---:|---:|---:|---|
| 第一次预取 | 12 | 2 | 10 | 12 | 可复用 2 张 |
| 同批再预取 | 12 | 0 | 10 | 10 | 仍为 2 张 |
| 逐张前台打开 | — | 10 | 0 | 10 | 2 张直接命中，10 张重新获取 |

**整改**　给只需回执的请求增加已存在、已写入、配额不足、刷新中、不能持久化几种结果。成功必须对应有效的本地内容。取图前用剩余配额及近期尺寸估计做准入，提交时仍按真实大小复核。配额拒绝时结束该批，等有前台消费或容量变化再继续。保留前台正常显示能力，避免失败立即重试。

**队列模拟**　保留原 HTTP 接口，测试程序改查实际新鲜状态，并模拟现有连续三次失败停止机制。三轮都得到第一次取 5 张、第二次取 3 张，加上前台 10 张共 18 次，较 32 次少 43.8%，少取约 0.90 MiB 图片载荷。前台命中仍为 2/12。若取图前能准确预知大小，理想情况共取 12 次，少 62.5%。这是理论上限。

### 2. 同一张图的前台读取继承了后台等待

[store.go L1398–1429](../../internal/assetcache/store.go#L1398) 创建共享任务时继承了首位调用方的预取标记。前台加入仅修改 `unused`，影响写入归类，已在原上下文中等待的任务没有收到提权信号。[thumbnail.go L261–276](../../internal/core/thumbnail.go#L261) 和 [public_poster.go L87–105](../../internal/core/public_poster.go#L87) 会等同一来源的单并发名额。Apple 的数据请求已分开预取键，仍会在 Go 层重新合并。

**实测**　TestR5Gate 使用实际缩略图 Store 和 warmSlot，替换上游回调。占满 B 站预取名额后发起同键前台请求，3 次都合并，等待约 251 ms 后得到超时，前台回调没有执行。生产取图设置 10 秒超时，排队会消耗该预算，未测得用户实际等待 10 秒。

**整改**　共享任务增加一次性前台接管通知。尚在等名额时允许转入正常前台路径，已经发出的请求继续复用。预取失败且前台仍有效时，最多再尝试一次。保留清缓存代次、最后一位消费者取消、严格本地预览不能联网等约束。覆盖等待、已发出、取消、清缓存四种时序，确保成功路径仍只发一份网络请求。

### 3. 后台听书暂停和快进使用旧位置，切集也有风险

[AudioPlaybackEngine.swift L89–141、L252–276](../../apple/MyDouyinKit/Sources/MyDouyinKit/Media/AudioPlaybackEngine.swift#L89) 后台从每 0.5 秒回调改为每 15 秒采样。暂停未重读播放器时间，跳转基于旧的 currentTimeSec。[AppStore.swift L2118、2154、2167、2829、2921–2933](../../apple/MyDouyinKit/Sources/MyDouyinKit/Stores/AppStore.swift#L2164) 也使用这个值。后台任务在暂停或无会话时仍有定时检查，系统冻结应用期间不会按期运行。

**实测**　Mac 以独立测试包、静音本地 WAV 手动调用后台模式，等待约 4 秒。暂停时 AVPlayer 为 4.898 秒，回调拿到 0.500 秒，随后快进 30 秒请求 30.500 秒，期望 34.898 秒。测到的是暂停回调值，没有写入真实账号历史。在相同静音媒体的临时副本中，只在暂停和相对跳转时取即时值，第二次暂停误差约 0.07 ms，快进目标和期望相同。每种版本各观察一次，不能外推误差分布。iOS 锁屏、流媒体及连续跳转尚需复核。

**整改**　保留低频轮询，在暂停、相对跳转、切集、关闭时立即读取当前项有效时间，存在未完成 seek 时优先使用目标值。在启动异步写入前冻结会话、位置和时长。仅在后台实际播放期间维持定时任务，停止和暂停时撤销。片尾观察器目前仅在进后台时安装，切集、时长延迟可用和片尾规则变化时需重新绑定并核对 item 身份。验收覆盖 1×、3×、连续切两集和系统遥控。

### 4. iOS 快速返回前台可能触发过时的后台清理

[AppStore.swift L927–1023](../../apple/MyDouyinKit/Sources/MyDouyinKit/Stores/AppStore.swift#L927) 在进入后台时保存一次清理判断。iOS 分支匿名任务等进度和 WebDAV 上传后直接清图、裁剪并 suspend。返回前台只取消了另一个任务句柄。此时若用户已重新播放，旧任务仍可能调用 [Core.Trim / Suspend](../../internal/core/core.go#L383)，清理缓存、主动 GC 或丢弃媒体预读连接。**静态风险，未在设备上复现。**

将同步与内存清理分开，给清理任务绑定前后台代次。前台恢复或后台任务到期时取消清理，在每次异步等待后核对生命周期和当前播放、朗读、下载状态。用可控延迟的同步服务测 20 次快速往返，目标是回前台后旧任务执行 trim/suspend 为 0 次，同时保存进度仍能完成。

## P2 · 目录、CPU、内存和缓存效率

### 5. TVBox 的五分钟去重在跨秒后失效

[catalog_feed.go L319–362](../../internal/core/catalog_feed.go#L319) 先将当前秒写入 CachedAt，再对整页编码计算摘要。相同内容跨秒访问也需要读取旧清单、解包、比对和检查指针。后续仍能阻止重复落盘。**浪费发生在读和计算，不能把它算成写入收益。**

使用同一模拟适配器，5 个公开栏目各 40 张卡，每次虚拟时钟前进 1 秒，200 次均在五分钟内。试验版在副本上去掉 CachedAt，并加入当前页键，仍然每次读取适配器。上线时只对确定可公开的投影和作用域做指纹，不能缓存用户历史。手动刷新、切账号、切目录、缺失依赖、到期和内容变动必须绕过去重。

### 6. 已满的预取内存区还在生成卡片模板

[catalog.go L528–561](../../internal/core/catalog.go#L528) 在判断 90 页或 80% 预取上限前先调用 pack。[catalog_entities.go L109–143](../../internal/core/catalog_entities.go#L109) 逐卡编码、计算标识、拷贝 Extra 并建立弱引用。随后可能直接丢掉结果。建议先做廉价准入检查，保留最终锁内复核。若有前台后来接管，可先用已编码的整页，再根据热度转为模板。不要把逐卡操作移进全局锁。

**临时对照实测**　[trial.py](trial.py) 只在临时目录替换上述两段逻辑。基线与试验按交替顺序各运行 7 个独立进程，每进程 200 次取中位数。单次耗时用 Go benchmark，CPU 为整个子进程的用户态与内核态时间之和，含启动和退出。测的是本机 Go 代码，省略上游延迟。满额场景含整页编码，不含磁盘发布。

| 场景 | 每次耗时 | 每次临时分配 | 每次分配次数 | 每 200 次进程 CPU |
|---|---:|---:|---:|---:|
| TVBox 同内容跨秒 | 1,013 → 200 μs | 1,010,112 → 186,153 B | 3,806 → 41 | 334.8 → 73.9 ms |
| 预取已满，新增 200 卡 | 489 → 134 μs | 596,460 → 77,196 B | 2,954 → 805 | 177.0 → 50.2 ms |

第一行每次从 3 次内部文件命中降至 0 次，前后均无新增写入。第二行分配字节少 87.1%。这两条路径若在日常负载中很少出现，整机改善也会较小。上线前先计数，按各自 CPU 占比乘以对应降幅估算整体收益。

### 7. 用序列化长度给对象计费，低估低重复页面开销

[catalog.go L73–80、L400–430](../../internal/core/catalog.go#L400) 目录内存预算在 darwin 为 32 MiB，其余平台为 8 MiB。计费只看 JSON 长度，保留的对象还含字符串、map、模板索引和清理回调。使用独立进程、每次两轮 GC，手动设置 8 MiB 预算，90 页 × 200 卡，三轮中位数。以下 6 种情况账面均为 4.99 MiB，测量只含 Go 保留堆增量。

| 卡片重复度 | 全部共享模板（当前） | 12 页模板，其余 JSON | 全部 JSON |
|---|---:|---:|---:|
| 每页 ID 不同 | 15.65 MiB | 7.07 MiB | 5.76 MiB |
| 90 页相同 | 2.58 MiB | 5.46 MiB | 5.76 MiB |

**结论**　限制新模板的数量有价值。统一把冷页都转 JSON 会破坏高重复页面共享优势。200 卡的模板读取 32.47 μs、116,497 B 分配，JSON 读取 302.88 μs、345,055 B，慢约 9.3 倍。先统计每页新模板数、共享数和二次访问率。对低复用且超预算的预取页优先只留磁盘投影，或保留能安全解码的进程内 JSON。保留热页和高共享页的快速路径，验证 64 位 ID、Extra 类型、账号隔离、首屏 P95 和重开命中。12 页只是试验取值。

### 8. 读写、复用与命中率要分开看

仓库基准跑 3 轮，每轮 300 ms，按中位数列出。并行 benchmark 的时间为总耗时除以操作数，用于比较吞吐，不能当作一次请求的延迟。文件可能在 OS 页缓存中。

| 测试 | 结果 | 解释 |
|---|---:|---|
| 16 KiB 并行文件命中 | 10.81 μs/op | 约 9.25 万次/秒 |
| 后台连续写入时并行读 | 15.62 μs/op | 约 6.40 万次/秒，两套夹具键数不同，只作压力提示 |
| 16 KiB 连续 Put | 146.97 μs/op | 约 6,804 次/秒，未计 Close |
| 同键 128 KiB 重叠读取 | 3.83 μs/op | 约 7.6 KiB 分配/调用，保留已有合并机制 |
| 1 MiB VOD 内存命中 | 12.70 μs/op | 0 B 分配，保留现有读取路径 |
| 200 卡只变一个角标 | 1.24 ms/op | 约 1.30 MiB 临时分配，低频时无需优先改 |

角标更新的独立分配采样中，JSON 解码结构处理占 19.3%，切片扩容占 13.6%，bytes.Clone 占 12.9%。先减少无效发布，再考虑只读头部或复用已核验的卡包。保留原子写入、校验、清除和断电恢复。对真实交互加预取背压，补相同键分布下的前台读 P95，对比限速前后差异。

**命中率复现**　模拟 B 站 10 个筛选键各返回同一张卡，先读显示快照，未命中则请求适配器。三轮一致。

| 阶段 | 页面直接显示 | 适配器调用 | 内部文件命中/未命中 | 写入 |
|---|---:|---:|---:|---:|
| 冷启动首次打开 | 0/10 | 10 | 18/22 | 21 |
| 同进程重访 | 10/10 | 0 | 20/0 | 0 |
| 关闭并重建缓存实例 | 10/10 | 0 | 20/0 | 0 |

冷启动 21 次写入包括 1 个共享卡包、10 个清单、10 次最近页指针。本轮重访相同内容无需重复写，指针可评估只在页面稳定后合并保存，代价是进程被杀时最近一次位置可能未保存。首轮文件命中率 18/40 = 45%，页面实际直接命中为零。上一轮校验夹具也复测通过，第 0、16、17 分钟分别新增 2、1、0 次写入。

[server.go L365–368](../../internal/core/server.go#L365) 用请求参数判断复用，普通 prefer 内存命中得不到复用加权。[cache_budget.go L148–194](../../internal/core/cache_budget.go#L148) 会据此调整配额。[TV 诊断](../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/player/PlaybackDiagnostics.kt#L157) 已有同会话、跨会话读取字节和写入量，但写入量包括预取，不能充当实际播放未命中分母。

建议按最终响应来源区分内存、新鲜磁盘、过期兜底、合并等待、上游获取。记录聚合计数，不保存 URL、令牌或用户 ID。

- 页面直接命中率 = 无需请求适配器即可完整展示的新鲜页面数 / 有效前台首屏请求数。明确排除手动刷新，单列部分命中。
- 预取利用率 = 同一观察窗口内被前台首次消费的预取对象数 / 成功持久化的预取对象数。另列跳过率、重复获取字节、首次消费等待。
- VOD 字节命中率 = 播放实际读取的缓存字节 / 播放读取的缓存与上游字节之和。单列预取流量。避免把 Go 与 Media3 同一段内容重复累加。

## P2 · 常驻开销和耗电

### 9. 先削减无效传输与解码，保留前台需要的预热

**Mac 进程观察**　对已启动的 MyMedia 低活动窗口每 5 秒采一次，共 12 个点。约 56 秒里累计 CPU 时间由 11.19 变为 11.20 秒，折合单核占用低于 0.1%，计数精度有限。RSS 153,536–153,728 KiB，约 150 MiB。进程可执行文件与本机此前的签名交付物一致，其原生库带有更早的构建标记。该数据只能作现场参考，无法确定当时播放状态，也无法据此判断当前提交的播放峰值、泄漏或功耗。

**Apple**　[AppStore.swift L252–266、L325–428](../../apple/MyDouyinKit/Sources/MyDouyinKit/Stores/AppStore.swift#L252) 已在低电量模式暂停目录任务。低数据模式仍允许完整预热，[设置文案](../../apple/MyDouyinApp/Settings/NativeSettingsView.swift#L414) 已明确告知。用 B 站为首选、启用五个平台调用 [warmPlan](../../internal/core/catalog_warm.go#L57)，完整计划 21 个初始任务，轻量计划 2 个，少 90.5%。该比例仅描述任务数，各任务的大小和命中率不同。

建议保留既有开关语义，额外提供“低数据模式只预载当前平台”或“低数据模式暂停”。若选轻量，书籍填充、动态频道、筛选与榜单也要受同一策略控制。保留当前屏和下一个可见窗口。若前台二次打开变慢或重复请求上升，可单独回退。

**电视**　[AppViewModel.kt L1941–1958](../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/AppViewModel.kt#L1941) 非首选、非当前平台的无筛选预热任务最多取 12 张图。[CatalogWarmup.kt L64–87](../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/CatalogWarmup.kt#L64) 仍调用 Coil 的 execute，而 [Components.kt L437–461](../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/Components.kt#L437) 关闭内存缓存的读写，取图成功时可能解码后立即丢弃。

对有稳定 thumb-v1 键且由 Go 管理的封面，优先复用[红果已有的纯落盘接口](../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/core/CoreClient.kt#L133)，先修第 1 项回执，再按来源扩展。严格本地预览继续禁止联网，临时签名地址不跨账号复用。主平台继续解码。每个符合条件的任务理论上可少 0–12 次解码，实际取决于可用封面和请求成功率。

**设备验收**　对同一片源和码率固定屏幕亮度、网络、温度与电量区间。分别测冷启动后静置 5 分钟、连续滚动并回访 3 分钟、视频播放 20 分钟、锁屏听书 30 分钟，前后版本交替各 5 轮。Apple 记录 Instruments 的 CPU 时间、分配、常驻峰值和能耗指标。TV 记录 Perfetto、PSS、解码次数、卡顿和网络字节，有功率计时再对比整机 Wh。同步收集首帧与首屏 P95、重缓冲时长、丢帧、每分钟唤醒和命中率。若多轮波动大于差值，标记为无结论。

## P2 · UI 设计、HIG 与电视遥控

### 10. 倍速标签、动态字号与操作反馈

**可复现**　[音频菜单及朗读标签](../../apple/MyDouyinApp/Audio/XimalayaPlayerView.swift#L131)、[视频菜单](../../apple/MyDouyinApp/Player/VideoPlayerView.swift#L1369)、[迷你播放条](../../apple/MyDouyinApp/Audio/MiniAudioBar.swift#L220)、[详情](../../apple/MyDouyinApp/Detail/MediaDetailView.swift#L603)、[Mac 侧栏](../../apple/MyDouyinApp/Shell/MacShellView.swift#L388) 和[默认设置](../../apple/MyDouyinApp/Settings/NativeSettingsView.swift#L177) 共 11 处使用 `%.2gx`。两位有效数字把 1.25 显示成 1.2x，1.75 显示成 1.8x。实际选中值正确，屏幕与 VoiceOver 文案有误。建议统一为按地区格式化、保留 0 至 2 位小数的函数，视觉用 ×，朗读用“倍”。给每个可选速率做显示、选中和朗读一致性测试。

**窄屏与大字风险**　[Apple HIG · Typography，Supporting Dynamic Type](https://developer.apple.com/design/human-interface-guidelines/typography) 提醒 “Make sure your app’s layout adapts to all font sizes.” 下列判断来自 SwiftUI 约束，尚未通过真机截图、辅助功能树或用户走查确认。

| 界面 | 发现 | 调整与验收 |
|---|---|---|
| [阅读器顶部](../../apple/MyDouyinApp/Reader/FanqieReaderView.swift#L559) | 紧凑模式由宽度小于 500 pt 触发。4 个 44 pt 控件、5 个间距和左右边距占 211 pt。320 pt 可用宽度时仅余 109 pt 放固定宽度返回按钮、书名与章名 | 书名优先。用 ViewThatFits 或无障碍字号分支，折叠缓存、评论等次要动作。宽度不足时改双行，保留返回和书签 |
| [音频控制区](../../apple/MyDouyinApp/Audio/XimalayaPlayerView.swift#L70) | 五键最小占宽 300 pt，图标还会放大。首尾集仍可按上一集或下一集，[回调](../../apple/MyDouyinKit/Sources/MyDouyinKit/Stores/AppStore.swift#L2793) 越界时静默返回 | 根据队列状态禁用不可用动作并同步系统遥控能力。窄屏缩小间距或分行，保留点击区域 |
| [视频浮层](../../apple/MyDouyinApp/Player/VideoPlayerView.swift#L1155) | 单行标题与操作组在横屏短高度或大字下竞争空间 | 保留播放、关闭与时间轴，次要操作归入更多。用长标题、最大字号、iPad 分屏、减少动态效果和 VoiceOver 逐项验收 |

**保留有效设计**　[Apple HIG · Accessibility，Mobility](https://developer.apple.com/design/human-interface-guidelines/accessibility) 建议 “Offer alternatives to gestures.” [阅读器](../../apple/MyDouyinApp/Reader/FanqieReaderView.swift#L1289) 已提供翻页、菜单与朗读的辅助功能操作。[Mac 命令](../../apple/MyDouyinApp/App/MyDouyinApp.swift#L128) 和播放条的图标标签与点击区值得保留。Mac 单独做窄窗口、键盘导航和菜单状态检查。

**色彩**　[主题标记](../../apple/MyDouyinApp/DesignSystem/ThemeTokens.swift#L69) 写明所有模式至少 6.1∶1。按[强调色资源](../../apple/MyDouyinApp/Resources/Assets.xcassets/AccentColor.colorset/Contents.json) 与前景色计算，浅色、浅色高对比、深色、深色高对比分别为 6.17、9.04、5.55、8.32∶1。深色普通模式低于注释值。先修正文档和色值回归测试。实际系统强调色、半透明背景和视频叠层要另测。

### 11. TV 侧栏需要把焦点、当前页和登录状态分开表达

[Rail.kt L79、L142–179、L203–255](../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/Rail.kt#L142) 已有焦点恢复与向右回内容区逻辑。[两套焦点色](../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/theme/TvTheme.kt#L129) 的纯色对比度约 17.69 和 16.97∶1。选中状态主要靠着色，登录状态只有小圆点。添加固定位置的选中标记、`selected` 语义和登录状态描述，验证 TalkBack 在收起和展开时都能读出名称与状态。

六个平台全显示时，十项 × 40 dp、两个 9 dp 分隔、十二个 4 dp 间距及上下各 28 dp 安全区，总计约 522 dp。设计高度 540 dp 时尚余约 18 dp，TV 分支没有纵向滚动。小于该高度或大字号时存在末项不可见或文字被裁的风险。建议空间不足时让侧栏随焦点滚动。依据 [Android TV 导航指南](https://developer.android.com/training/tv/get-started/navigation?hl=en)，用方向键逐项走通内容区、侧栏、设置和返回，另测隐藏平台、触控模式与非标准显示缩放。未连接电视验证。

## P3 · 安装包与可维护性

### 12. 新构建的体积基线

通过 `git archive f508d022` 生成独立源码副本，重编 Go 核心，分别构建 Apple Silicon macOS、iOS 真机和两种 TV ABI。Apple 禁用签名，TV 用离线 Gradle 构建 unsigned Release。逐个检查 APK 的 ZIP 完整性和内部核心库字节与新构建结果相等。此前本机交付物的原生库包含更早的 `5379ac57` 和工作区修改标记，因此未混用其包大小做版本比较。

| 产物 | 未压缩内容合计 | 压缩体积 | 主要占用 |
|---|---:|---:|---|
| iOS arm64 .app | 19.78 MiB | ZIP 估算 8.57 MiB | 主程序 18.76 MiB，Assets.car 0.79 MiB，扩展可执行文件 0.16 MiB |
| macOS arm64 .app | 19.17 MiB | ZIP 估算 8.24 MiB | 主程序 18.62 MiB，Assets.car 0.50 MiB |
| Android TV arm64-v8a | 26.56 MiB | APK 11.47 MiB | 压缩核心库 8.82 MiB，DEX 2.56 MiB |
| Android TV armeabi-v7a | 28.15 MiB | APK 12.26 MiB | 压缩核心库 9.61 MiB，DEX 2.56 MiB |
| Android TV 双架构 | 49.75 MiB | APK 21.08 MiB | 两个核心库合计压缩约 18.44 MiB |

1 MiB = 1,048,576 B。Apple 的 ZIP 用 DEFLATE 级别 6 压缩 .app 文件，未包含商店处理或签名。APK 是实际文件大小。未压缩合计不含设备文件系统分块、运行时优化产物或用户缓存。实际商店下载和安装后占用需另测。

[Apple 构建设置](../../apple/project.yml#L34) 已启用体积优化、全模块编译与 Thin LTO。[TV 配置](../../tv/android/app/build.gradle.kts#L25) 已有架构拆包、R8 与资源收缩。给确定 ABI 的设备分发对应包，比双架构包分别节省 45.6% 和 41.9%。这部分能力已经具备。32 位设备保留 armeabi-v7a，架构未知时保留通用包。优先对每次产物记录核心提交、签名状态、ABI 与字节数。

**停用模块的真实收益**　[TV 更新入口](../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/AppViewModel.kt#L4475) 已关闭上游更新，只回到 Idle 并提示。下载、安装状态和部分[客户端方法](../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/core/CoreClient.kt#L153)、[安装组件](../../tv/android/app/src/main/AndroidManifest.xml#L49)、[Go 路由](../../internal/core/server.go#L63) 仍存在。独立构建中用禁用实现替代更新代码，arm64 和 v7a 原生库分别减少 35,456 和 37,816 B，按 DEFLATE 6 仅省 15,433 和 17,241 B，约占单架构 APK 的 0.13%。这是单个库的压缩估算，未重新打包该试验版。若后续清理，先核实外部客户端、手动安装与权限用途，按构建目标隔离，保留明确的禁用响应。主要收益是减少需要维护的状态和分支。

### 13. 可合并和可清理的代码

| 位置 | 证据与建议 |
|---|---|
| [subutil.go](../../internal/subutil/subutil.go#L32) 和 [tiktok/vtt.go](../../internal/tiktok/vtt.go#L28) | WebVTT 解析、时间转换与文本清理有 129 行相同的非空非注释代码。将解析实现归入 subutil，保留旧入口、类型兼容和选轨逻辑。用现有时间轴、实体转义与异常输入测试做等价校验。两端发布依赖不包含该 TikTok 包，无需计入包体收益 |
| [AppStore.swift](../../apple/MyDouyinKit/Sources/MyDouyinKit/Stores/AppStore.swift#L499) 和 [OfflineBookCache.swift](../../apple/MyDouyinKit/Sources/MyDouyinKit/Reader/OfflineBookCache.swift#L197) | `launchAnchor` 固定为 0，仍写入和清空尾部回退字典。`launchFallback(for:key:)` 与 `totalSizeBytes()` 仓内未见调用。先确认公开 API 的外部使用，再逐步弃用，并保留重新打开时从首屏预载的回归测试 |
| [PlaybackController.kt](../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/player/PlaybackController.kt#L1438) | 旧的布尔预算、两档大小和构造重载在仓内只被测试或旧重载调用。实际播放走三档策略 16、24、32 MiB。让测试直接覆盖正式入口，尤其是高内存 32 位设备的 24 MiB 与 4 秒回退缓冲，再移除旧分支 |
| [AppStore.swift](../../apple/MyDouyinKit/Sources/MyDouyinKit/Stores/AppStore.swift)、[AppViewModel.kt](../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/ui/AppViewModel.kt)、[PlayerScreens.kt](../../tv/android/app/src/main/java/dev/margbug/mydouyin/tv/player/PlayerScreens.kt) | 分别 3,067、5,802、3,825 行。随修复逐步拆分预取队列、前后台切换、播放命令和展示。Go 统一回执含义与准入，Swift 和 Kotlin 各自负责取消和呈现。文件行数只反映维护范围，不用来估计运行时收益 |

冗余判断使用跨文件重复片段、逐处引用核查与发布依赖图。离线环境未能完整运行 deadcode 分析，原生桥接与公开接口也需要人工核对调用方。此表为候选清单。

## 验证结果与复跑

### 14. 电视版 Go 测试还缺一道检查

| 检查 | 结果 |
|---|---|
| `go test -short . ./internal/...`，另以 `-count=1` 复跑 | 30 个包通过，3 个没有测试。go vet 通过 |
| 上轮 6 个缓存探针 | 通过，包含发布互斥、重校验、共享模板和堆采样 |
| Go 核心加 `coreheadless,applecore` 标签 | 目录和缩略图相关用例通过 |
| Go 核心加 `coreheadless,tvcore` 标签 | **测试包编译失败**，未运行用例 |
| MyDouyinKit | 182 项通过，17 个套件。独立源码副本与新核心库组合再次通过 |
| Android TV Debug 单测 | 85 个结果文件，516 项通过，0 失败、0 错误、0 跳过 |
| 未签名 Release | macOS、iOS、TV 双架构与两个单架构构建成功。未安装或发布 |

[author_comments_nonapple_test.go](../../internal/core/author_comments_nonapple_test.go#L49)、[mode_douyin_test.go](../../internal/core/mode_douyin_test.go#L437)、[audit_r3_batch2_test.go](../../internal/core/audit_r3_batch2_test.go#L35) 仅排除了 Apple，[cache_p2_regression_test.go](../../internal/core/cache_p2_regression_test.go#L145) 也直接引用番茄。TV 编译目标没有对应的 ttAPI、dyAPI、ximalayaMode 和 newFanqieMode 等定义。Go 在筛选用例前就编译全部测试文件。建议先拆开平台相关的辅助函数与用例，匹配各自生产文件的构建标签，保留公共的目录和封面测试。持续集成增加两套标签并保留默认套件。原生库与 APK 构建已成功，该问题影响测试覆盖。

Swift 两次并行运行均在临时 Cache.db 路径打印 URLCache 数据库错误 14 和 10。独立副本加 `--no-parallel` 后 182 项仍通过，错误 14 仍出现。[CoverCacheTests.swift](../../apple/MyDouyinKit/Tests/MyDouyinKitTests/CoverCacheTests.swift#L197) 会在测试返回时删除目录。仅串行执行无法消除错误。应核对异步清理与删除顺序，必要时统一在测试进程结束后删除专属根目录。现有日志不足以说明生产数据损坏。

### 复跑命令

在仓库根目录执行。先准备相应平台工具链。基线试验针对本文提交，Go 代码通过 overlay 编译，音频对照在临时 Swift 包内执行，体积对照不会复制回应用。探针以观察结果为主，PASS 仅说明取样成功。正式修复时需要增加能捕获回归的行为断言。部分基准与文件系统、编译器、系统负载相关。

```sh
go test -short . ./internal/...
go test -short -count=1 . ./internal/...
go vet . ./internal/...
go test -short -tags coreheadless,applecore -run 'Test(Catalog|Thumbnail|PublicPoster|HongguoPoster)' ./internal/core
go test -short -tags coreheadless,tvcore -run 'Test(Catalog|Thumbnail|PublicPoster|HongguoPoster)' ./internal/core
sh engineering/audit-2026-12-20/run.sh
go test -short -run '^$' -bench 'ConcurrentReadHit|ReadUnderBackgroundWrite|PutThroughput|SharedReadHit|CatalogHashBytesVsCatalogKey|CatalogBadgeUpdate|VODCachedRead' -benchmem -benchtime=300ms -count=3 ./internal/assetcache ./internal/core ./internal/media

R=engineering/audit-r5-2026-12-20
sh "$R/run.sh"
python3 "$R/trial.py"
python3 "$R/ui_checks.py"

# Apple 需要 Xcode 及含 macOS slice 的 MyDouyinCore.xcframework
swift test --package-path apple/MyDouyinKit
sh "$R/audio.sh"
sh "$R/audio.sh" --trial

# Android 需要 JDK 17、SDK、NDK 与离线依赖
(cd tv/android && bash ./gradlew --offline testDebugUnitTest --rerun-tasks)
python3 "$R/size.py"
```

安装包复测应在独立源码副本中执行。先用 `scripts/build-apple-core.sh` 生成 device 与 macos 两个 slice，在 apple 下运行 xcodegen，再分别对 MyDouyinMobile 和 MyDouyinMac 执行 Release 构建并关闭签名。TV 在副本中用 `scripts/build-android-tv-core.sh` 重编两种 ABI，随后在 tv/android 执行 `bash ./gradlew --offline -PtvSplitApks=1 :app:assembleRelease`。用 [measure.py](measure.py) 按文件顶部的说明核对产物。数据和错误摘录见 [results.txt](results.txt)。

### 建议实施顺序

1. **封面与听书**　先补失败用例和电视版测试标签，修正文案与回执，前台优先，播放操作即时采样。验收同键不重复下载、配额拒绝时及时停队列、锁屏暂停位置准确。
2. **前后台与目录**　处理过期清理，记录实际来源、复用和队列等待，再合入两个已做局部对照的 CPU 改动。低重复目录仅在设备数据支持时启用分层。
3. **交互与维护**　按大字、分屏与电视方向键走查补齐界面验证。逐步清除旧预算分支、字幕重复和无调用状态。保留现有 ABI 分包，不以约 0.13% 的体积收益为由优先改造安装流程。
