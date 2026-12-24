# 番茄小说已登录但阅读仍提示登录/后续章节锁定 — 交接文档（2026-12-24）

- **基线提交**：`main` @ `e3ce43d4`
- **状态**：已完成代码排查，未修改业务代码；待回 Mac 环境修复、重建 `MyDouyinCore.xcframework` 并真机验证。
- **问题现象**：
  - 番茄小说账号显示登录正常；
  - 看书时仍提示「需要登录 / 购买或登录后才能读」，后续章节被锁定；
  - 同一代码与账号下两台手机表现不一致：**iPhone 14 正常，iPhone 18 异常**。

---

## 一、根因排查结论

代码里**没有任何针对 iPhone 14 / iPhone 18 机型的分支**（Go 内核在两台设备上统一伪装为同一份 `Xiaomi 23127PN0CC` 安卓设备参数，见 `internal/fq/app_proto.go:58-77`）。

出现“登录正常但阅读仍提示需要登录/锁章”的完整因果链如下：

### 1. 正文阅读与目录完全不带登录态，只依赖「匿名 App 通道」
- `internal/fq/app_reader.go:98-136`：`/reading/reader/full/v` 调用的是 `c.get(...)`（`userCookie = ""`，见 `internal/fq/app_client.go:523-526`），内容密钥协商 `c.ensureContentKey(...)`（`internal/fq/app_client.go:689-691`）也写死了 `userID = "0"`、`userCookie = ""`。
- 对比之下，只有官方流式听书 `StreamTTSItem`（`internal/fq/service.go:584`）会将 `s.auth.activeSession()` 传给 App 接口。
- 因此即使用户已完成登录，免费后续章节能否读到正文**完全取决于匿名 App 通道是否成功**。

### 2. 匿名 App 通道失败后静默吞错并回退网页端，UI 统一提示“需要登录”
- `internal/fq/service.go:1019-1039`（`chapterBuiltin`）：
  - `s.app.Chapter` 只要返回任意 `appErr`（或 `ch.Locked`），就回退到 `s.web.Chapter`；
  - 只要 `s.web.Chapter` 返回 200（即使章节已锁），`appErr` 被**完全丢弃**（无日志、无原因透传）。
- `internal/fq/web.go:400-416`（`webClient.Chapter`）：
  - `fanqienovel.com/reader/<itemId>` 对非 SVIP 账号（即使已登录）的免费后续章节仍返回 `isChapterLock: true` / `扫码下载APP免费读` / `SVIP网页畅读`，被标记为 `Locked: true, LockReason: LockReasonWebSVIP`。
- `internal/core/mode_fanqie.go:709-712`（`fanqieMode.Chapter`）：
  - `case ch.Locked || len(ch.Paragraphs) == 0:` 会清空试读段落、丢弃 `LockReason`，统一写死：
    `"这一章需要在番茄小说 App 里购买或登录后才能读"`。
- `apple/MyDouyinApp/Reader/FanqieReaderView.swift:148-153`：
  - 当 `chapter.locked && chapter.paragraphs.isEmpty` 时展示锁图标与 `chapter.notice`（兜底 `"当前章节需要登录或订阅后阅读"`）。

### 3. 为何会出现「iPhone 14 正常、iPhone 18 异常」
每台手机各自在 `Library/Application Support/fanqie/fanqie-app-device.json` 维护一份独立的匿名设备档案（`internal/fq/service.go:296`、`apple/MyDouyinKit/Sources/MyDouyinKit/CoreBridge/CoreRuntime.swift:234-242`），且仅 `OfflineBookCache` 设置了 `isExcludedFromBackup = true`（`apple/MyDouyinKit/Sources/MyDouyinKit/Reader/OfflineBookCache.swift:56`），`Application Support` 未排除在备份/换机迁移之外。

以下缺陷会让单台设备卡死在回退网页端锁章状态：

1. **目录接口缺少换机重试，且锁状态会被缓存 10 分钟**
   - `internal/fq/app_catalog.go:112-126, 202-213`：`appClient.Directory` 直接调 `c.get`，没有像音频接口（`internal/fq/app_audio.go:743-749`）那样使用 `getWithDeviceRetry`。
   - 一旦设备档案触发空响应或 `code=110`，`internal/fq/service.go:922-929` 静默回退 `s.web.Directory`，后续章节全部标 `🔒`（`internal/core/mode_fanqie.go:568-570`）。
   - `internal/core/mode_fanqie.go:1284-1294`（`catalogDirectory`）会把 `Locked` 标记写入 `catalogCache` 缓存 10 分钟，不校验 `SourceName == SourceWeb`（`f.Trim()` 也不清理 `f.e.catalog`）。
2. **正文重试覆盖不全，密钥缓存失败不失效**
   - `internal/fq/app_reader.go:142-149` 仅在 `errEmptyResponse` 或 `code == 110` 时调用 `c.resetDevice()`。
   - 遇到 `raw.Content == "Invalid"`（第 125 行）、`registerkey` 报错（第 111 / 128 行）、或 `decryptChapterContent` 解密失败（第 132 行）时，不会清除 `contentKey` / `keyTried` 也不会换机重试。
   - `internal/fq/app_client.go:646-686`（`ensureContentKeyWithAuth`）只要 `key != nil && (version == 0 || tried)` 就一直复用缓存密钥；且无论 `version` 是否非 0，都先请求 `keyver: 0`，仅在报错时才尝试 `version`。
3. **退出重登、清理缓存都不会重置 `fanqie-app-device.json`**
   - `ClearAuth`（`internal/fq/service.go:1550-1561`）和 `clearDiskCache`（`internal/core/mode_fanqie.go:78-84`）均未调用 `s.app.resetDevice()`。
4. **网络/直连与本地缓存差异（待实机确认）**
   - `internal/fq/types.go:146`（`DefaultConfig`）强制内置番茄请求直连（`ProxyFunc` 返回 `nil, nil`，忽略 `systemProxy`）；若 iPhone 18 网络/VPN 对 `log-lq.snssdk.com` 或 `api5-normal-sinfonlinea.fqnovel.com` 连通异常而 `fanqienovel.com` 可达，也会表现为同样的回退锁章。
   - 若 iPhone 14 已缓存过相应章节（`OfflineBookCache` 或 `Caches/MyDouyinCore/fanqie/cache/`），会掩盖匿名通道故障；若两台手机经换机迁移共用了同一个 `fanqie-app-device.json`，也可能触发风控。

### 次要备注
- 短信登录 `internal/fq/sms_auth.go:183-190` 在 `/api/reader/user/info` 探测失败时会退回 `passport/account/info/v2/` 判定成功；但这不是导致免费章节在已登录非 SVIP 账号下被锁的主因（主因仍是匿名 App 通道失败后回退网页端）。
- `internal/fq/service.go:1528-1540`：`SetAuthCookies` 内 `a.SetCookies` 返回空的 `UserID`，当从匿名（`prevUID == ""`）切换登录态时不会触发缓存清理。

---

## 二、回到 Mac 前的临时核对项（用户侧记录）

- [ ] 对比两台手机 **设置 → 关于 MyMedia → 版本** 是否一致。
- [ ] 用一本**两台手机都未打开过、确认免费的长篇小说**对比第 20 章以后，并记录 iPhone 18 的**目录是否出现 🔒**。
- [ ] 在 iPhone 18 上分别测试：强杀重开 App + 清理全部通用磁盘缓存、切换 Wi-Fi ↔ 蜂窝（关闭 VPN/代理）、点开一章「官方 AI 朗读」（利用 `getWithDeviceRetry` 尝试触发 `resetDevice()`）后强杀重开。
- [ ] 若有机会查看沙盒，检查/备份后尝试删除 iPhone 18 上 `Library/Application Support/fanqie/fanqie-app-device.json`（保留 `fanqie-shelf.json` 与 `fanqie-session.json`）。
- [ ] 注意：App 为本地手动更新，在无重装条件前不要直接卸载。

---

## 三、待修复方案（回到 Mac 后执行）

### 1. 透传真实失败原因与日志（避免掩盖 `appErr`）
- `internal/fq/service.go`（`chapterBuiltin`）：
  - 记录 `appErr` 脱敏诊断日志（注意遵守 `privacy.LogWriter` / 不打印 Cookie 与敏感信息）。
  - 区分并向调用层透传：真正付费章节（`LockReasonPaid`）、网页端 SVIP 墙（`LockReasonWebSVIP`）、以及匿名 App 通道失败（`appErr`）。
- `internal/core/mode_fanqie.go`（`Chapter`）：
  - 不再把 `ch.Locked || len(ch.Paragraphs) == 0` 全部写死为 `"这一章需要在番茄小说 App 里购买或登录后才能读"`；按 `LockReason` 和错误类型返回准确提示：
    - `LockReasonPaid`：提示为付费/短篇/出版章节，需在番茄官方 App 购买；
    - `LockReasonWebSVIP` / `appErr`：明确提示「正文章节拉取失败，请检查网络或重试」，避免误导已登录用户去重复登录。
  - 若 `app` 失败且 `web` 仅返回试读锁定，考虑是否保留 `webCh` 错误原因说明或直接返回可重试错误。

### 2. 加固 `appClient` 设备重试与密钥失效恢复
- `internal/fq/app_catalog.go`（`fetchDirectoryRaw`）：
  - 改用 `c.getWithDeviceRetry(...)`（复用 `internal/fq/app_audio.go:743-749` 的实现），让目录接口在空响应和 `code=110` 时同样换机重试一次。
- `internal/fq/app_client.go`（`ensureContentKeyWithAuth`）：
  - `version != 0` 时优先以 `keyver: version` 注册，失败再回退 `0`；
  - 新增清除当前匿名 `contentKey` / `keyTried` 的 helper，供解密失败或 `"Invalid"` 占位时强制重新协商。
- `internal/fq/app_reader.go`（`fetchChapterRaw` / `Chapter`）：
  - 当 `raw.Content == "Invalid"`、`registerkey` 失败或 `decryptChapterContent` 失败时，先清密钥重试一次，仍失败再触发 `c.resetDevice()` 并重拉一次（限制重试次数防止死循环）。

### 3. 目录缓存与设备档案生命周期
- `internal/core/mode_fanqie.go`（`catalogDirectory`）：
  - 避免把 `SourceName == SourceWeb` 的目录锁状态写入 10 分钟 `catalogCache`（或与 `service.go` `usable` 语义保持一致，仅缓存 `SourceApp` 目录）。
- `internal/fq/service.go` & 设置入口：
  - 评估在 `ClearAuth`（或独立「重置番茄匿名设备档案」诊断操作）中调用 `s.app.resetDevice()`，便于用户在单机设备档案被风控时无需卸载 App 即可自愈。
  - 检查 iOS 上 `fanqie-app-device.json` 是否应排除 iCloud/换机迁移备份（设置 `isExcludedFromBackup = true`），避免两台手机共用同一匿名 `device_id`/`install_id`。

### 4. 可选排查项
- 评估 `appClient.Chapter` 在用户已登录时是否需要/适合附带登录 Cookie 与 `userID`（需先用真实抓包确认，并注意账号风控与密钥作用域 `authKeyScope` 隔离）。
- 核对 `internal/fq/sms_auth.go` 退回 passport 探测后 `web` 接口是否完整可用。
- 评估 `DefaultConfig` 的直连策略在用户开启系统代理/特定网络环境下的表现。

---

## 四、验证清单

- [ ] 在 `internal/fq/app_client_test.go` 补充单测：
  - `appClient.Directory` 遇到空响应 / `code=110` 时自动 `resetDevice()` 并重试成功；
  - `appClient.Chapter` 遇到 `"Invalid"` / `decryptChapterContent` 失败 / 错误 `key_version` 时清除密钥或换机重试成功；
  - `chapterBuiltin` 失败回退 web 时保留可区分的错误原因/状态。
- [ ] 在 `internal/core/mode_fanqie_test.go` 补充单测：
  - `LockReasonPaid` 与 `LockReasonWebSVIP` 返回不同提示文案（不再误导已登录用户）；
  - `SourceWeb` 目录不污染 `catalogDirectory` 缓存。
- [ ] 执行全量 Go 短测：`go test -short . ./internal/...`（在 macOS/Linux 上执行）。
- [ ] 若改动 `internal/fq` 或 `internal/core`，在 Mac 上执行 `scripts/build-apple-core.sh` 重建 `MyDouyinCore.xcframework`，重新编译安装到 iPhone 18 与 iPhone 14 真机对比验证。
- [ ] （如有）使用 `FQ_LIVE_TEST=1 go test -v -run TestLiveAppChannel ./internal/fq` 验证真实番茄匿名通道行为。

---

## 五、顺带发现的 Windows 测试环境问题（与本 Bug 无关）

在 Windows（`go version go1.27.5 windows/amd64`）上运行 `go test -short . ./internal/...` 时：
- 通过（13 个包）：`douyin`（含 `repo_invariants_test.go`）、`assetcache`、`atomicfile`、`bytelogin`、`hg/hgsign`、`httpbody`、`hub`、`privacy`、`sign/bdprim`、`sign/fq`、`subutil`、`textutil`、`ttlcache`；
- 无测试文件（1 个包）：`douyin/internal/davsync/davtest`；
- 编译失败（13 个包）：`douyin/internal/netproxy` 报错：
  ```text
  internal\netproxy\proxy.go:421:9: undefined: readSystemProxies
  internal\netproxy\proxy.go:440:13: undefined: readSystemProxies
  ```
  原因是 `internal/netproxy/proxy_darwin.go` 为 `darwin && !ios`，`internal/netproxy/proxy_other.go` 为 `(!darwin || ios) && !windows`，仓库中缺少 `proxy_windows.go`，导致依赖 `netproxy` 的包（含 `internal/fq` 与 `internal/core`）无法在 Windows 上直接编译测试。
