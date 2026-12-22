# Android TV 分架构安装包

Android TV 9 及以上使用构建脚本打 Release 包时会生成三个独立安装包，只需安装其中一个。Debug 和直接运行 Gradle 的 `assembleRelease` 默认生成通用包。

| 系统支持的 ABI | APK 文件后缀 |
|---|---|
| 32 位 ARM，包括 64 位芯片运行 32 位系统 | `-armeabi-v7a.apk` |
| 64 位 ARM | `-arm64-v8a.apk` |
| 不确定 ARM 系统位数 | `-universal.apk` |

下载页能确认当前 Android 浏览器的 ARM 架构和位数时，会优先展示对应分包，并同步更新 ADB 安装命令。无法确定、用电脑代下或同版本缺少对应分包时，默认提供通用包。通用包只含两套 ARM 库。

已安装的电视可在「设置 → 关于与诊断」点击「当前版本」查看本机建议。也可用 `adb shell getprop ro.product.cpu.abilist` 查看系统支持的 ABI。本分支关闭了上游自动更新。

在仓库根目录执行以下命令。需要 Go、JDK 17 或 21、Android SDK 和 NDK、Python 3。

```sh
# 统一开发与单元测试
scripts/build-android-tv.sh --test debug

# 本机侧载，使用本机 Android Debug 密钥签名，保留 Release 优化
scripts/build-android-tv.sh --test --local-sign release

# 发布，先在 tv/android/keystore.properties 配置发布密钥
mkdir -p build.noindex/release
scripts/release-mobile.sh --only android --no-upload --out "$PWD/build.noindex/release"
```

构建脚本和直接运行 Gradle 都默认读取仓库根目录的 `mobile-version.txt`。临时指定版本可给脚本传 `--version X.Y.Z` 或给 Gradle 传 `-PtvVersion=X.Y.Z`。例如 `0.4.1` 对应 `versionName=0.4.1-tv` 和 `versionCode=401`。

本机侧载包位于 `build.noindex/android-tv/mydouyin-tv-<版本>-<架构>.apk`。只有发布密钥签名的产物才能进入发布目录。本机侧载密钥不能与发布密钥互换。覆盖安装前确认应用 ID、签名一致，且版本号不低于已安装版本。签名不匹配时请保留原应用。

PR 检查使用 `--local-sign release` 核对版本、架构和签名。运行 `python3 scripts/check-tv-apk-sizes.py` 可比较三包与各自的本机签名 Release 基线。任一包增长超过 5% 时提示人工复核。更新基线前请用相同构建配置确认增长原因。

Go 内核与 Kotlin 界面共享同一份源码。脚本并行编译两个目标，保留 32 位旧系统的时间系统调用兼容处理，并逐包检查 ABI 集合、Go 库 ELF 架构、6 个 CoreBridge JNI 导出符号（含 `nativeSuspend` / `nativeResume`）、16 KB 页面对齐和 ZIP 完整性。只修改 Kotlin 时可加 `--skip-core` 复用已有的两套库。Go、JNI 或 NDK 变更后应完整重建。单独排查原生库问题可用 `scripts/build-android-tv-core.sh --abi armeabi-v7a`，出包前再运行完整构建。

## 正式签名与发布前核验

1. 已发布的应用应使用原发布私钥。用 SDK 的 `apksigner verify --print-certs 旧版.apk` 从可信的历史发布包核对证书 SHA-256。找不到原密钥时暂停升级发布，避免用户无法覆盖安装。只有首次发行才创建新密钥，例如在仓库外的私有目录运行下列命令，按提示设置密码并离线备份密钥和密码。

   ```sh
   keytool -genkeypair -keystore mydouyin-tv.p12 -storetype PKCS12 -alias mydouyin-tv -keyalg RSA -keysize 3072 -validity 10000
   keytool -list -v -keystore mydouyin-tv.p12 -alias mydouyin-tv
   ```

2. 在仓库根目录执行以下命令，已有配置时保留原文件。

   ```sh
   (umask 077 && cp -n tv/android/keystore.properties.example tv/android/keystore.properties)
   chmod 600 tv/android/keystore.properties
   ```

   在本机编辑 `tv/android/keystore.properties`。将 `storeFile` 设为密钥库绝对路径，相对路径从 `tv/android` 开始解析，不展开 `~`。填写 `storePassword`、`keyAlias` 和 `keyPassword`。上述 PKCS12 示例使用同一密码。按 Java Properties 规则转义反斜杠。禁止提交密钥、密码和本地配置。

3. 核对 `mobile-version.txt`，确保升级时 versionCode 递增。建议将环境变量 `TV_SIGNER_SHA256` 设为先前核对的证书 SHA-256，允许带冒号。未设置时只检查 APK 签名有效、三包同证书且不使用标准 Android Debug 证书，无法证明和历史版本同签。

   ```sh
   scripts/release-mobile.sh --only android --no-upload --out "$PWD/build.noindex/release"
   (cd build.noindex/release/android-tv && shasum -a 256 -c ../SHA256SUMS)
   ```

4. 在对应架构的设备上用历史正式包验证覆盖安装、播放与弹幕。确认发布目标后再单独执行上传。移除 `--no-upload` 会写入远端。单平台发布会保留线上清单中另一平台的条目，并跳过旧包清理。离线演练默认只包含本次产物，可通过 `EXISTING_MOBILE_MANIFEST_FILE` 指定可信的已有清单。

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
