# 播放真机专项验收

对应[审核报告的四组场景](audit-2026-12-19.md#回归与真机验收)。每台设备、每个构建和每组固定片源各填一份。对比基线与候选版本时，保持网络、码率、帧率、亮度、温度区间和缓存起点一致。单独记下系统版本、实际界面分辨率、测试包来源及构建标识。同版本号可能对应不同源码。

## 先跑自动化

在仓库根目录执行。Apple 需匹配当前源码的 macOS Core，TV 需配置 JDK 17 和 Android SDK。

```sh
go test -short . ./internal/...
go test -race -short -count=3 ./internal/core -run '^Test(HundredVODSwitchesRetireProxyRoutes|TrimKeepsPlaybackWhilePrefetchCloses)$'
go test -race -count=1 ./internal/companion ./internal/core ./internal/fq ./internal/hg ./internal/media ./internal/netproxy ./internal/tvbox -run 'AuditPerf|PerfP'
swift test --package-path apple/MyDouyinKit --filter 'PlaybackStabilityTests|AuditPerfP0Tests|AuditPerfP1Tests|AuditPerfP2P3Tests'
(cd tv/android && ./gradlew testDebugUnitTest --tests '*MediaDiskCacheTest' --tests '*PlaybackStabilityAndDiagnosticsTest' --tests '*PrefetchGateTest' --tests '*AuditPerfP0Test' --tests '*AuditPerfP1Test' --tests '*AuditPerfP2P3Test')
python3 -B -m unittest discover -s scripts -p 'test_playback_acceptance.py'
```

- Go 用本地 HTTP 校验 100 次切换、延迟关闭和内存回收后的视频字节与旧路由失效。
- Apple 用 AVPlayerItem 通知及嵌入播放器回调模拟迟到事件，检查 100 次切换后进度、播放状态和自动下一集。
- TV 在 Robolectric 中交替换集和换剧 100 次，核对播放器、媒体项与关闭请求。另用每秒 1 KiB 的固定数据模拟重开后离线回退 30 秒及切画质。
- 以上仅覆盖逻辑与本地数据路径。黑屏、双音、功耗和硬件解码器释放需真机观察。

## 按设备准备

Apple 先确认测试机空闲、已信任、有可用的开发连接及目标构建。Instruments 选定目标进程，分别使用 Time Profiler、Allocations 和可用的能耗工具。记录观察方式与采样开销。

TV 先用 `adb devices -l` 确认目标在线。每次采样前复核设备、包和进程。以下只读命令需先设置当前设备的 `SERIAL`，无线连接恢复后重新确认。不要把地址、序列号、媒体 URL、账号或原始诊断日志写入共享记录。

```sh
adb -s "${SERIAL:?请选择当前电视}" shell 'getprop ro.product.cpu.abilist; wm size; which perfetto'
adb -s "$SERIAL" shell 'dumpsys package dev.margbug.mydouyin.tv | grep -E "versionName=|versionCode="; pidof dev.margbug.mydouyin.tv'
adb -s "$SERIAL" shell 'dumpsys meminfo dev.margbug.mydouyin.tv | grep -E "Java Heap:|Native Heap:|Graphics:|TOTAL PSS:|TOTAL RSS:"'
adb -s "$SERIAL" shell 'dumpsys gfxinfo dev.margbug.mydouyin.tv | grep -E "Total frames rendered:|Janky frames:|th percentile:"'
```

出现掉线、进程重启或计数回退时分段重测。帧数与卡顿数按同一进程起止差计算。gfxinfo 覆盖界面渲染，另查 Media3 掉帧及 Perfetto 中的解码活动。以实际界面尺寸区分 1080p 与 4K。

## 启动与切换

在本地生成空表，示例代号需按实际情况替换。工具拒绝覆盖已有文件。每份表 120 行，填好后再运行汇总。

```sh
mkdir -p build.noindex/acceptance
python3 scripts/playback_acceptance.py template build.noindex/acceptance/tv01.csv --device tv01 --build candidate01 --fixture pair01
python3 scripts/playback_acceptance.py summary build.noindex/acceptance/tv01.csv
```

1. 每场景做 30 次。冷启动 `cold` 从进程未运行开始，同剧换集 `next` 固定 A→B，跨源 `cross` 固定两源和画质，快速切换 `rapid` 固定 A→B→C 的间隔，以最后一次按键到 C 为一次。每次检查是否误播 B 或残留旧音轨。
2. 以启动或切换按键为零点。用同一时间基准记录解析完成、首字节、目标首帧、可听声音及旧会话关闭的相对毫秒数。冷启动留空 `old_close_ms`。按键前已完成的解析或首字节记 `pre`。未采集留空，只有实测为零才填 0。录屏可核对画面和声音，内部事件需额外时间戳。
3. `result` 填 `ok` 或 `fail`，黑屏、错集、双音分别在 `black`、`wrong`、`double_audio` 填 1 或 0。超时或失败保留原试次。按会话跟踪预取范围与实际消费范围，`wasted_bytes` 填未消费预取字节。仅有缓存写入量时留空。
4. 汇总逐场景输出异常、缺项及每项有效样本数。只对成功且三个异常均为 0 的可用时间取最近秩 P50/P95，预取提前完成的字段不参与。失败和异常仍统计浪费字节。退出码 0 表示记录齐全且无异常，1 表示有缺项或异常，2 表示输入错误。先排查错集和双音，再对照样本量及分位数评估设备延时预算。

## 长稳、缓存与交互

| 项目 | 操作与记录 | 判定 |
|---|---|---|
| 资源与耗电 | 播放、暂停、非画中画后台各 10 分钟，至少三轮。记录起止与中间样本，分列 Go 堆、Java/Swift、原生与图形、进程占用和 CPU。电视用外接功率计 | 暂停后无持续无效解码。另做 100 次切换，比较开始、结束、稳定后与退出时的会话和解码器数。CPU 无法代替功率 |
| 缓存与网络 | 冷播、回退 30 秒、同片重开、换画质、断网再恢复。在隔离测试环境模拟低磁盘和内存警告。逐层记录命中及请求字节，分开计算播放与预取 | 命中区可回读，未缓存区恢复网络后可重试。无串片、旧清单或进度错位，缓存不可用时能回源。TV 诊断的同会话、跨会话命中与写入量按阶段取差值 |
| UI 与无障碍 | iPhone 最大辅助字号、iPad 分屏、Mac 窄窗及键盘、TV 720p/1080p/4K 遥控及慢速 TalkBack。覆盖浅深色与高亮视频 | 核对读屏顺序、提示停留、焦点返回、字幕可辨性、点击区域与对比度，按设备单独留证 |
