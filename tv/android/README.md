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
