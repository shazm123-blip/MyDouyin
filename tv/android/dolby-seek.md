# Android TV 杜比片源快进与后退复测

2026-12-19 在 macOS arm64、Go 1.27.4、FFmpeg 9.1 上测试，基于 cee1037b 加本地取流修改。

## 从仓库根目录复现

```sh
bash scripts/test-dolby-seek.sh
```

需要 curl、Go、ffmpeg 和 ffprobe。首次运行从 [Apple TV Trailer Advanced](https://developer.apple.com/streaming/examples/advanced-stream-dv-atmos.html) 下载约 155 MiB，自第二次起复用 `build.noindex/dolby-seek/` 中的文件。测试需要支持 Dolby Vision RPU 帧信息和 Atmos 音频标识的 ffprobe。普通 Go 短测试默认跳过媒体下载和解码。

脚本从 [原始 HLS 清单](https://devstreaming-cdn.apple.com/videos/streaming/examples/adv_dv_atmos/main.m3u8) 取 797 档 4K 杜比视界 Profile 5 视频和英语 DD+ JOC 原轨，各约 72 秒。两轨分别无损重封装为可按字节定位的 MP4，另将音频重编码成普通 DD+ 5.1（384 kbps）。该测试覆盖应用的 DD+ 字节范围预检和分轨点播代理。没有经过 YouTube 的视频选轨，也没有测试原始 HLS 自适应切换。

## 判定方法与本次结果

每条轨道使用同一个 ffprobe 进程依次前后跳转，分别解码后按媒体时间比较。每次只统计目标时刻开始的 3 秒，丢弃关键帧预读部分。读取窗口多留 1 秒，以便解码器输出重排序的视频帧。脚本在轨道缺失、时间戳不连续、窗口覆盖不足、视频缺少 RPU 或音频丢失六声道时失败。

| 目标秒 | 4K 视频帧 | 普通 DD+ 音频帧 | 原轨音频帧 | 普通 DD+ 首帧差 ms | 原轨首帧差 ms |
|---:|---:|---:|---:|---:|---:|
| 43 | 72 | 94 | 94 | 1.375 | 6.708 |
| 10 | 72 | 94 | 94 | 0.667 | 6.000 |
| 54 | 72 | 94 | 94 | 1.625 | 3.708 |
| 3 | 72 | 94 | 94 | 0.333 | 5.000 |
| 65 | 72 | 94 | 93 | 4.625 | 0.708 |
| 20 | 72 | 93 | 94 | 6.667 | 20.000 |
| 38 | 72 | 94 | 94 | 27.333 | 22.000 |

504 个视频帧均带有 RPU，帧间隔 1001/24000 秒。两条音频各 657 帧，每帧 1536 个采样、48 kHz、6 声道，帧间隔 32 ms。窗口边界落在不同采样位置，所以每段包含 93 或 94 帧。首帧差为同一窗口内首个音频帧和视频帧的媒体时间戳之差的绝对值，均小于一个视频帧。此数值不能衡量等待播放的时长、音响延时或实际口型同步。软件解码仅验证六声道，未验证 Atmos 对象渲染及杜比视界显示。

## Android 模拟器与 YouTube 的边界

- 在 Android 35 arm64 模拟器上另用临时测试构建，把两条原轨的本机代理地址传入播放控制器。使用 MediaExtractor 对两轨分别执行上述 7 次 SEEK_TO_PREVIOUS_SYNC，依次读取并按显示时间排序，结果与表中视频及原轨帧数一致。最大相邻间隔分别为 41709 和 32000 微秒。
- Media3 识别出 dvhe.05.06 与 audio/eac3-joc，两个轨道均为 supported=false、selected=false。9 次播放器跳转观察均没有音视频渲染输出，进度条移动不能计为通过。模拟器检查独立于上述脚本，需要支持相应格式的设备才能验证播放输出。
- 测试 [YouTube 样片](https://www.youtube.com/watch?v=ijBkrUO6jw0) 时，DD+ 与 DD 在文件 60%、75%、91% 的 Range 请求返回 403。上次 16 组播放器跳转验证的是 AAC 回退。脚本包含主接口和补充接口的模拟 403 用例，检查开头、中段、末尾可读性及选轨回退。预检仅抽样，不能保证其余区间或过期后的地址仍可读。
- 当前 YouTube 直连选轨支持 AVC、AV1、VP9，未选择 dvh1、dvhe 等杜比视界轨道。三段 YouTube 实测片源均未发现杜比视界。后续真机测试应分别核对输入格式、Android AudioTrack 输出、电视画面模式及功放显示，并在跳转后确认两轨都持续输出。
