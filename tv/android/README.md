# Android TV 通用安装包

Android TV 9 及以上的 ARM 32 位和 64 位设备使用同一个 APK。Android 按系统支持的 ABI 选择原生库。即使芯片支持 64 位，32 位系统也会使用 armeabi-v7a。

在仓库根目录执行以下命令。需要 Go、JDK 17 或 21、Android SDK 和 NDK、Python 3。

```sh
# 统一开发与单元测试
scripts/build-android-tv.sh --test debug

# 本机侧载，使用本机 Android Debug 密钥签名，保留 Release 优化
scripts/build-android-tv.sh --test --local-sign release

# 发布，先在 tv/android/keystore.properties 配置发布密钥
mkdir -p build.noindex/release
scripts/build-android-tv.sh --release-dir build.noindex/release release
```

本机侧载包位于 `build.noindex/android-tv/mydouyin-tv-<版本>-universal.apk`。默认版本来自 mygo.json，移动发布流程通过 `--version` 指定版本。只有发布密钥签名的产物才能进入发布目录。本机侧载密钥不能与发布密钥互换。覆盖安装前确认应用 ID、签名一致，且版本号不低于已安装版本。签名不匹配时请保留原应用。

Go 内核与 Kotlin 界面共享同一份源码。脚本并行编译两个目标，保留 32 位旧系统的时间系统调用兼容处理，并验证 APK 内两个 ELF 文件的架构。只修改 Kotlin 时可加 `--skip-core` 复用已有的两套库。Go、JNI 或 NDK 变更后应完整重建。单独排查原生库问题可用 `scripts/build-android-tv-core.sh --abi armeabi-v7a`，出包前再运行完整构建。

## 电视本机 T3 插件信任清单

本机解析可能在电视应用的权限范围内执行第三方代码。只有同时开启本机 T3 且匹配 APK 内置清单的 JAR 才能加载。仓库默认清单为空，普通订阅不能自行授权。内置 CineFlow、普通媒体、局域网直播和回环代理不经过此 JAR 下载器。桌面伴侣有独立的执行策略。

### 登记与更新

1. 由构建维护者审核插件及其发布者。通过可信发布签名或独立渠道确认完整 JAR 的 SHA-256。可用 `shasum -a 256 plugin.jar` 核对本地文件。不要仅凭订阅或同一下载站提供的摘要登记。
2. 编辑 `app/src/main/assets/trusted-spiders.txt`。每行填写 64 位十六进制 SHA-256、一个空格、最终 HTTPS 地址。空行及以 # 开头的注释会忽略。格式示意如下，尖括号部分必须替换。

   ```text
   <64位SHA-256> https://plugins.example.invalid/releases/v1/spider.jar
   ```

3. 使用规范化的完整 URL，查询串也须匹配。不要写入口令、令牌、分号或片段标识。仅支持直连最终地址，所有重定向都会被拒绝。每个地址限一个摘要。订阅原有的 `;md5;摘要` 可作为附加检查，不能代替清单。
4. 在仓库根目录运行 `scripts/build-android-tv.sh --test debug`。验证目标插件后，按正常签名流程分发。升级插件需重新审核摘要；撤销时删除对应行。以上变更均需重新构建并安装新版 APK 才能生效，已安装的旧版不会自动收到撤销。

### 运行边界

加载前先匹配清单，下载及复用只读缓存时核对文件 SHA-256 和 DEX 结构。缓存异常时尝试重新获取可信文件，校验失败不会回退到旧缓存。缺失或格式错误的清单会阻止本机 JAR 加载。安全校验失败时请核对版本及地址或改用其他可信片源。

`:tvbox_dex` 是非导出的独立进程，仍与应用共享 UID。摘要只能确认内容与审核版本一致，不能保证插件行为安全。当前插件依赖网络、应用私有缓存和 Application 上下文，迁移至隔离 UID 需要另行设计受限的网络与文件代理。
