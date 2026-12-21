import CoreImage.CIFilterBuiltins
import ImageIO
import MyDouyinKit
import SwiftUI
#if os(macOS)
import AppKit
#elseif canImport(UIKit)
import UIKit
#endif

/// Native Apple Settings:
/// - macOS: Fixed-toolbar 5-pane native `Settings` window (`⌘,`, per HIG `settings.md › Desktop`)
/// - iPadOS / iOS: Grouped native SwiftUI `Form`
/// Strictly 0 WebView login (100% pure Go QR / OAuth2 / Cookie paste) and NO upstream auto-updater.
public struct NativeSettingsView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    #if os(macOS)
    @Environment(\.appearsActive) private var windowActive
    @AppStorage(VideoPlaybackEngine.spatializeStereoKey) private var spatializeStereo = false
    #endif
    @State private var preloadStatus = "检查中…"
    @State private var cacheUsageText = "计算中…"
    @State private var cacheDetails: CoreClient.CacheUsage?
    @State private var nativeImageBytes: Int64 = 0
    @State private var editingCache = false
    @State private var cacheSizeText = ""
    @State private var qrLoginMode: AppleMode?
    @State private var smsLoginMode: AppleMode?
    @State private var cookieImportMode: AppleMode?
    @State private var pendingLogoutMode: AppleMode?
    @State private var showClearCacheConfirm = false
    @State private var clearingCache = false
    @State private var cacheRefreshGen = 0
    @State private var showClearBooksConfirm = false
    @State private var clearingBooks = false

    public init() {}

    public var body: some View {
        settingsContent
            .task(id: store.client.map(ObjectIdentifier.init)) { await refreshCacheUsage() }
            .onChange(of: store.preferences.warmCatalogsOnLaunch) { _, _ in preloadStatus = store.catalogPreloadStatus }
            .onChange(of: store.preferences.pauseCatalogsOnLowData) { _, _ in preloadStatus = store.catalogPreloadStatus }
            .onChange(of: store.coreSettings.cacheMiB) { _, _ in
                Task { await refreshCacheUsage() }
            }
            .onChange(of: store.finishedCatalogBatch) { _, done in
                if done && !clearingCache { Task { await refreshCacheUsage() } }
            }
    }

    @ViewBuilder
    private var settingsContent: some View {
        Group {
            #if os(macOS)
            TabView {
                generalAndSyncForm
                    .tabItem { Label("通用与同步", systemImage: "arrow.triangle.2.circlepath") }
                playbackAndAudioForm
                    .tabItem { Label("播放与音频", systemImage: "play.circle") }
                readerAndTTSForm
                    .tabItem { Label("阅读与听书", systemImage: "book.closed") }
                accountsAndNetworkForm
                    .tabItem { Label("账号与网络", systemImage: "person.crop.circle") }
                storageAndAboutForm
                    .task { await refreshCacheUsage() }
                    .tabItem { Label("存储与关于", systemImage: "internaldrive") }
            }
            .onChange(of: windowActive) { _, active in
                if active { Task { await refreshCacheUsage() } }
            }
            .frame(minWidth: 560, idealWidth: 640, minHeight: 440, idealHeight: 500)
            #else
            Form {
                accountsAndNetworkSections
                webdavSyncSection
                playbackAndAudioSections
                readerAndTTSSections
                storageAndAboutSections
            }
            .navigationTitle("设置")
            #endif
        }
        .sheet(item: $qrLoginMode) { mode in
            PureGoQRLoginSheet(mode: mode)
        }
        .sheet(item: $smsLoginMode) { mode in
            PureGoSMSLoginSheet(mode: mode)
        }
        .sheet(item: $cookieImportMode) { mode in
            CookieImportSheet(mode: mode)
        }
        .confirmationDialog(
            "退出登录？",
            isPresented: Binding(
                get: { pendingLogoutMode != nil },
                set: { if !$0 { pendingLogoutMode = nil } }
            ),
            titleVisibility: .visible,
            presenting: pendingLogoutMode
        ) { mode in
            Button("退出 \(mode.displayName) 登录", role: .destructive) {
                pendingLogoutMode = nil
                Task {
                    do {
                        try await store.client?.logout(mode: mode)
                        await store.refreshAuthAndSettings()
                        store.showToast("已退出 \(mode.displayName) 登录")
                    } catch {
                        store.showToast(error.localizedDescription)
                    }
                }
            }
            Button("取消", role: .cancel) { pendingLogoutMode = nil }
        } message: { mode in
            Text("退出后需要重新登录 \(mode.displayName) 才能同步云端记录和收藏。")
        }
        .task {
            await store.refreshAuthAndSettings()
        }
    }

    // MARK: - macOS Panes

    private var generalAndSyncForm: some View {
        Form {
            webdavSyncSection
            #if os(macOS)
            Section("菜单栏听书播控") {
                Picker("显示策略", selection: Binding(
                    get: { store.preferences.menuBarVisibility },
                    set: { store.preferences.menuBarVisibility = $0 }
                )) {
                    ForEach(MenuBarExtraVisibility.allCases) { v in Text(v.displayName).tag(v) }
                }
            }
            #endif
        }
        .formStyle(.grouped)
    }

    private var playbackAndAudioForm: some View {
        Form { playbackAndAudioSections }.formStyle(.grouped)
    }

    private var readerAndTTSForm: some View {
        Form { readerAndTTSSections }.formStyle(.grouped)
    }

    private var accountsAndNetworkForm: some View {
        Form { accountsAndNetworkSections }.formStyle(.grouped)
    }

    private var storageAndAboutForm: some View {
        Form { storageAndAboutSections }.formStyle(.grouped)
    }

    // MARK: - Shared Form Sections

    @ViewBuilder
    private var webdavSyncSection: some View {
        Section("云端同步（WebDAV）") {
            WebDAVConfigEditor()
        }
    }

    @ViewBuilder
    private var playbackAndAudioSections: some View {
        Section("视频播放与快捷键") {
            Picker("全局默认倍速", selection: Binding(
                get: { store.preferences.defaultPlaybackSpeed },
                set: { store.preferences.defaultPlaybackSpeed = $0 }
            )) {
                PlaybackSpeed.options(PlaybackSpeed.defaults)
            }
            Picker("方向键快进/快退步长", selection: Binding(
                get: { store.preferences.seekStepSeconds },
                set: { store.preferences.seekStepSeconds = $0 }
            )) {
                Text("5 秒").tag(5)
                Text("10 秒").tag(10)
                Text("15 秒").tag(15)
            }
            Toggle("YouTube 默认开启中英双语字幕", isOn: Binding(
                get: { store.preferences.youtubeBilingualSubtitles },
                set: { store.preferences.youtubeBilingualSubtitles = $0 }
            ))
            Toggle("B站默认开启字幕", isOn: Binding(
                get: { store.preferences.biliSubtitlesEnabled },
                set: { store.preferences.biliSubtitlesEnabled = $0 }
            ))
            #if os(macOS)
            Toggle("允许立体声视频使用空间音频", isOn: $spatializeStereo)
                .help("下次播放时生效。关闭可以减少音频处理，不影响多声道空间音频。")
            #endif
            Picker("红果横屏默认布局", selection: Binding(
                get: { store.preferences.hongguoLandscapeLayout },
                set: { store.preferences.hongguoLandscapeLayout = $0 }
            )) {
                ForEach(HongguoLandscapeLayout.allCases) { l in Text(l.displayName).tag(l) }
            }
        }

        Section("弹幕") {
            Toggle("默认开启弹幕", isOn: Binding(
                get: { store.preferences.danmaku.enabled },
                set: { store.preferences.danmaku.enabled = $0 }
            ))
            Toggle("屏蔽顶部/底部弹幕", isOn: Binding(
                get: { store.preferences.danmaku.blockTopBottom },
                set: { store.preferences.danmaku.blockTopBottom = $0 }
            ))
            Toggle("屏蔽彩色弹幕", isOn: Binding(
                get: { store.preferences.danmaku.blockColored },
                set: { store.preferences.danmaku.blockColored = $0 }
            ))
        }
    }

    @ViewBuilder
    private var readerAndTTSSections: some View {
        Section("番茄小说默认排版") {
            Toggle("跟随系统深色模式", isOn: Bindable(store).preferences.reader.autoNightDarkTheme)
            Picker("默认纸张主题", selection: Binding(
                get: { store.preferences.reader.paperTheme },
                set: { store.preferences.reader.paperTheme = $0 }
            )) {
                ForEach(ReaderPaperTheme.allCases) { t in Text(t.displayName).tag(t) }
            }
            Picker("默认翻页方式", selection: Binding(
                get: { store.preferences.reader.pageTurnMode },
                set: { store.preferences.reader.pageTurnMode = $0 }
            )) {
                ForEach(ReaderPageTurnMode.allCases) { m in Text(m.displayName).tag(m) }
            }
            Picker("大屏分栏策略", selection: Binding(
                get: { store.preferences.reader.columnMode },
                set: { store.preferences.reader.columnMode = $0 }
            )) {
                ForEach(ReaderColumnMode.allCases) { c in Text(c.displayName).tag(c) }
            }
            Toggle("显示行尾段评气泡", isOn: Binding(
                get: { store.preferences.reader.showParagraphCommentBadges },
                set: { store.preferences.reader.showParagraphCommentBadges = $0 }
            ))
            Picker("自动预缓存后续章节", selection: Binding(
                get: { store.preferences.reader.prefetchChapterCount },
                set: { store.preferences.reader.prefetchChapterCount = $0 }
            )) {
                ForEach(ReaderSettings.prefetchChapterOptions, id: \.self) { count in
                    Text(count == 0 ? "关闭" : "后 \(count) 章").tag(count)
                }
            }
        }

        Section("听书语音") {
            Picker("首选语音引擎", selection: Binding(
                get: { store.preferences.reader.ttsEngine },
                set: { store.preferences.reader.ttsEngine = $0 }
            )) {
                ForEach(ReaderTTSEngine.allCases) { e in Text(e.displayName).tag(e) }
            }
            if store.preferences.reader.ttsEngine == .openAI {
                TextField("OpenAI Base URL", text: Binding(
                    get: { store.preferences.reader.openAITTS.baseURL },
                    set: { store.preferences.reader.openAITTS.baseURL = $0 }
                ))
                .autocorrectionDisabled()
                #if os(iOS)
                .keyboardType(.URL)
                .textInputAutocapitalization(.never)
                #endif
                SecureField("API Key", text: Binding(
                    get: { store.preferences.reader.openAITTS.apiKey },
                    set: { store.preferences.reader.openAITTS.apiKey = $0 }
                ))
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
                TextField("Model（如 tts-1 / kokoro）", text: Binding(
                    get: { store.preferences.reader.openAITTS.model },
                    set: { store.preferences.reader.openAITTS.model = $0 }
                ))
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
                TextField("Voice（如 alloy / nova）", text: Binding(
                    get: { store.preferences.reader.openAITTS.voice },
                    set: { store.preferences.reader.openAITTS.voice = $0 }
                ))
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
            }
        }
    }

    @ViewBuilder
    private var accountsAndNetworkSections: some View {
        Section("平台账号") {
            ForEach(AppleMode.allCases) { mode in
                let st = store.authStatus.modes[mode.rawValue]
                #if os(iOS)
                NavigationLink {
                    AccountModeDetailView(
                        mode: mode,
                        onStartQR: { qrLoginMode = mode },
                        onStartSMS: { smsLoginMode = mode },
                        onImportCookie: { cookieImportMode = mode }
                    )
                } label: {
                    let rowLayout = dynamicTypeSize.isAccessibilitySize
                        ? AnyLayout(VStackLayout(alignment: .leading, spacing: 4))
                        : AnyLayout(HStackLayout(spacing: 12))
                    rowLayout {
                        Label(mode.displayName, systemImage: mode.sfSymbol)
                        if !dynamicTypeSize.isAccessibilitySize {
                            Spacer(minLength: 8)
                        }
                        if let st, st.signedIn {
                            Label(st.account.isEmpty ? "已登录" : st.account, systemImage: "checkmark.circle.fill")
                                .font(.subheadline)
                                .foregroundStyle(Color.semanticSuccess(for: scheme))
                                .lineLimit(1)
                        } else {
                            Text("未登录")
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                        }
                    }
                    .frame(minHeight: 36)
                }
                #else
                HStack {
                    Label(mode.displayName, systemImage: mode.sfSymbol)
                    Spacer()
                    if let st, st.signedIn {
                        Label(st.account.isEmpty ? "已登录" : st.account, systemImage: "checkmark.circle.fill")
                            .font(.caption)
                            .foregroundStyle(Color.semanticSuccess(for: scheme))
                        Button("退出登录", role: .destructive) {
                            pendingLogoutMode = mode
                        }
                        .buttonStyle(.bordered)
                    } else {
                        if mode == .fanqie || mode == .hongguo || (st?.canSms ?? false) {
                            Button("短信登录") { smsLoginMode = mode }
                                .buttonStyle(.bordered)
                        }
                        if mode == .hongguo {
                            Button("扫码登录") { qrLoginMode = mode }
                                .buttonStyle(.bordered)
                        } else if mode != .fanqie {
                            Button("扫码登录") { qrLoginMode = mode }
                                .buttonStyle(.bordered)
                        }
                        if mode == .fanqie || (st?.canImport ?? false) {
                            Button("导入 Cookie") { cookieImportMode = mode }
                                .buttonStyle(.bordered)
                        }
                    }
                }
                #endif
            }
        }

        Section("YouTube 网络代理") {
            ProxyConfigEditor()
        }
    }

    private func refreshCacheUsage() async {
        guard !clearingCache else { return }
        cacheRefreshGen &+= 1
        let gen = cacheRefreshGen
        preloadStatus = store.catalogPreloadStatus
        guard let client = store.client else {
            cacheDetails = nil
            cacheUsageText = "暂不可用"
            return
        }
        let usage = try? await client.cacheUsage()
        let imageBytes = await ImagePipeline.shared.diskUsageBytes
        guard !Task.isCancelled, !clearingCache, cacheRefreshGen == gen, store.client === client else { return }
        cacheDetails = usage
        guard let usage else {
            cacheUsageText = "暂不可用"
            return
        }
        nativeImageBytes = imageBytes
        cacheUsageText = cacheSize(usage.usedBytes + imageBytes)
    }

    private func cacheSize(_ bytes: Int64) -> String {
        bytes < 1_048_576
            ? MediaFormatting.byteCount(bytes)
            : String(format: "%.1f MB", Double(bytes) / 1_048_576)
    }

    @ViewBuilder
    private var storageAndAboutSections: some View {
        Section("存储与缓存") {
            Toggle("自动预加载目录和封面", isOn: Binding(
                get: { store.preferences.warmCatalogsOnLaunch },
                set: { store.preferences.warmCatalogsOnLaunch = $0 }
            ))
            if store.preferences.warmCatalogsOnLaunch {
                Toggle("低数据模式下暂停预加载", isOn: Binding(
                    get: { store.preferences.pauseCatalogsOnLowData },
                    set: { store.preferences.pauseCatalogsOnLowData = $0 }
                ))
            }
            Text("自动预加载会使用网络流量。低电量模式下会自动暂停。暂停或关闭后，仍可正常打开页面和翻页。")
                .font(.caption).foregroundStyle(.secondary)
            Toggle("自动分配封面与页面缓存", isOn: Binding(
                get: { store.coreSettings.adaptiveCache },
                set: { enabled in Task { await store.setAdaptiveCache(enabled) } }
            ))
            Text("关闭后重置分配记录，恢复固定比例。").font(.caption).foregroundStyle(.secondary)
            Picker("通用缓存上限", selection: Binding(
                get: { store.coreSettings.cacheMiB },
                set: { size in
                    if size == -1 {
                        cacheSizeText = String(store.coreSettings.cacheMiB)
                        editingCache = true
                    } else {
                        Task { await store.setCacheLimit(size) }
                    }
                }
            )) {
                ForEach(Set(CoreSettings.cacheOptions + [store.coreSettings.cacheMiB]).sorted(), id: \.self) { size in
                    Text("\(size) MB" + (size == CoreSettings.defaultCacheMiB ? "（默认）" : "")).tag(size)
                }
                Text("自定义…").tag(-1)
            }
            .alert("自定义通用缓存", isPresented: $editingCache) {
                TextField("256–8192 MB", text: $cacheSizeText)
                    #if os(iOS)
                    .keyboardType(.numberPad)
                    #endif
                Button("取消", role: .cancel) {}
                Button("保存") {
                    if let size = Int(cacheSizeText) { Task { await store.setCacheLimit(size) } }
                }.disabled(!(256...8192).contains(Int(cacheSizeText) ?? 0))
            } message: {
                Text("请输入 256 至 8192 之间的整数（单位：MB）。")
            }
            DisclosureGroup {
                if let usage = cacheDetails {
                    LabeledContent("页面与目录", value: cacheSize(usage.pageBytes))
                    LabeledContent("图片", value: cacheSize(usage.thumbnailBytes + nativeImageBytes))
                    if usage.bookCacheBytes > 0 {
                        LabeledContent("书城与阅读临时缓存", value: cacheSize(usage.bookCacheBytes))
                    }
                    LabeledContent("其中未使用的预热缓存", value: cacheSize(usage.unusedPrefetchBytes))
                }
                LabeledContent("预加载状态（刷新时）", value: preloadStatus)
                Button("刷新占用") { Task { await refreshCacheUsage() } }
            } label: {
                LabeledContent("通用缓存占用", value: cacheUsageText)
            }
            .monospacedDigit()
            Text("包含已写入磁盘的预热数据。仅在内存中的内容、播放缓存和主动下载另计。")
                .font(.footnote).foregroundStyle(.secondary)
            Button(role: .destructive) {
                showClearCacheConfirm = true
            } label: {
                if clearingCache {
                    HStack(spacing: 8) {
                        ProgressView().controlSize(.small)
                        Text("正在清理通用磁盘缓存…")
                    }
                } else {
                    Text("清理全部通用磁盘缓存")
                }
            }
            .disabled(clearingCache)
            .confirmationDialog(
                "清理全部通用磁盘缓存？",
                isPresented: $showClearCacheConfirm,
                titleVisibility: .visible
            ) {
                Button("清理全部缓存", role: .destructive) {
                    Task {
                        clearingCache = true
                        cacheRefreshGen &+= 1
                        defer { clearingCache = false }
                        do {
                            let usage = try await store.clearAllCaches(scope: "all")
                            let imageBytes = await ImagePipeline.shared.diskUsageBytes
                            cacheDetails = usage
                            nativeImageBytes = imageBytes
                            cacheUsageText = cacheSize(usage.usedBytes + imageBytes)
                            preloadStatus = store.catalogPreloadStatus
                            store.showToast("已清理全部通用缓存")
                        } catch {
                            store.showToast("清理缓存失败：\(error.localizedDescription)")
                        }
                    }
                }
                Button("取消", role: .cancel) {}
            } message: {
                Text("将清空页面快照、封面和阅读临时缓存，不影响登录账号、观看进度、离线书籍与主动下载。")
            }
            Button("仅释放运行内存（不删磁盘缓存）") {
                Task {
                    await ImagePipeline.shared.clearMemory()
                    store.trimInactiveFeeds()
                    await CoreRuntime.shared.trim(level: 15)
                    store.showToast("已释放运行内存（磁盘占用不变）")
                    await refreshCacheUsage()
                }
            }
            LabeledContent("番茄离线书籍占用", value: MediaFormatting.byteCount(
                store.offlineBooks.reduce(0) { $0 + $1.sizeBytes }
            ))
            .monospacedDigit()
            .task { await store.refreshOfflineBooks() }
            Button(role: .destructive) {
                showClearBooksConfirm = true
            } label: {
                if clearingBooks {
                    HStack(spacing: 8) {
                        ProgressView().controlSize(.small)
                        Text("正在清空离线书籍缓存…")
                    }
                } else {
                    Text("清空番茄离线书籍缓存")
                }
            }
            .disabled(clearingBooks)
            .confirmationDialog(
                "清空所有已缓存的离线章节？",
                isPresented: $showClearBooksConfirm,
                titleVisibility: .visible
            ) {
                Button("清空离线书籍缓存", role: .destructive) {
                    Task {
                        clearingBooks = true
                        defer { clearingBooks = false }
                        store.cancelFanqiePrefetch()
                        await OfflineBookCache.shared.clearAll()
                        await store.refreshOfflineBooks()
                        store.showToast("已清空番茄离线缓存")
                    }
                }
                Button("取消", role: .cancel) {}
            } message: {
                Text("此操作不可撤销，离线阅读需重新缓存章节。")
            }
        }

        Section("关于 MyMedia") {
            LabeledContent("支持平台", value: "B站 · YouTube · 红果 · 番茄 · 喜马拉雅")
            LabeledContent("更新方式", value: "本地手动更新")
        }
    }
}

// MARK: - Sub-editors & Pure-Go QR Login Sheet

private struct WebDAVConfigEditor: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @State private var url = ""
    @State private var dir = "/MyDouyin"
    @State private var user = ""
    @State private var password = ""
    @State private var passphrase = ""
    @State private var isTesting = false
    @State private var isSyncing = false

    var body: some View {
        Group {
            TextField("WebDAV 地址（如 坚果云 / NAS）", text: $url)
                .autocorrectionDisabled()
                #if os(iOS)
                .keyboardType(.URL)
                .textInputAutocapitalization(.never)
                #endif
            TextField("目录路径", text: $dir)
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
            TextField("账号", text: $user)
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
            SecureField(store.webdavView.passwordSet ? "密码（已保存，留空不变）" : "密码", text: $password)
            SecureField(store.webdavView.passphraseSet ? "加密口令（已保存，至少 8 位）" : "加密口令（至少 8 位）", text: $passphrase)

            let buttonLayout = dynamicTypeSize.isAccessibilitySize
                ? AnyLayout(VStackLayout(alignment: .leading, spacing: 10))
                : AnyLayout(HStackLayout(spacing: 10))
            buttonLayout {
                Button {
                    Task { await saveAndTest() }
                } label: {
                    if isTesting {
                        HStack(spacing: 6) {
                            ProgressView().controlSize(.small)
                            Text("测试中…")
                        }
                    } else {
                        Text("保存并测试")
                    }
                }
                .buttonStyle(.borderedProminent)
                .disabled(isTesting || isSyncing)

                Button("立即上传") {
                    Task {
                        guard !isSyncing else { return }
                        isSyncing = true
                        defer { isSyncing = false }
                        await store.syncWebDAVNow(upload: true)
                    }
                }
                .buttonStyle(.bordered)
                .disabled(isTesting || isSyncing)

                Button("云端拉取") {
                    Task {
                        guard !isSyncing else { return }
                        isSyncing = true
                        defer { isSyncing = false }
                        await store.syncWebDAVNow(upload: false)
                    }
                }
                .buttonStyle(.bordered)
                .disabled(isTesting || isSyncing)
            }

            if !store.lastSyncNotice.isEmpty {
                Text(store.lastSyncNotice)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
        .onAppear {
            url = store.webdavView.url
            dir = store.webdavView.dir.isEmpty ? "/MyDouyin" : store.webdavView.dir
            user = store.webdavView.user
        }
    }

    private func saveAndTest() async {
        guard !isTesting, let client = store.client else { return }
        isTesting = true
        defer { isTesting = false }
        do {
            _ = try await client.updateWebDAV(CoreWebDAVPatch(
                url: url.trimmingCharacters(in: .whitespacesAndNewlines),
                dir: dir.trimmingCharacters(in: .whitespacesAndNewlines),
                user: user.trimmingCharacters(in: .whitespacesAndNewlines),
                password: password.isEmpty ? nil : password,
                passphrase: passphrase.isEmpty ? nil : passphrase
            ))
            _ = try await client.testWebDAV()
            await store.refreshAuthAndSettings()
            store.showToast("WebDAV 连接测试通过")
        } catch {
            store.showToast(error.localizedDescription)
        }
    }
}

private struct ProxyConfigEditor: View {
    @Environment(AppStore.self) private var store
    @State private var proxyText = ""
    @State private var isApplying = false

    var body: some View {
        Group {
            TextField("留空跟随系统代理（例如 http://127.0.0.1:7890）", text: $proxyText)
                .autocorrectionDisabled()
                #if os(iOS)
                .keyboardType(.URL)
                .textInputAutocapitalization(.never)
                #endif
            Button {
                Task {
                    guard !isApplying, let client = store.client else { return }
                    isApplying = true
                    defer { isApplying = false }
                    let trimmed = proxyText.trimmingCharacters(in: .whitespacesAndNewlines)
                    do {
                        let updated = try await client.updateSettings(["proxyUrl": .string(trimmed)])
                        await store.refreshAuthAndSettings()
                        store.showToast(updated.proxyUrl.isEmpty ? "已恢复跟随系统代理" : "已应用独立代理")
                    } catch {
                        store.showToast(error.localizedDescription)
                    }
                }
            } label: {
                if isApplying {
                    HStack(spacing: 6) {
                        ProgressView().controlSize(.small)
                        Text("正在应用…")
                    }
                } else {
                    Text("应用代理（仅对 YouTube 生效）")
                }
            }
            .buttonStyle(.bordered)
            .disabled(isApplying)
        }
        .onAppear {
            proxyText = store.coreSettings.proxyUrl
        }
    }
}

private struct PureGoQRLoginSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    let mode: AppleMode

    @State private var qrStart: CoreQRStart?
    @State private var statusText = "正在获取登录二维码…"
    @State private var qrCGImage: CGImage?
    @State private var reloadNonce = 0
    @State private var canRetry = false

    var body: some View {
        NavigationStack {
            VStack(spacing: 18) {
                if let qrCGImage {
                    Image(decorative: qrCGImage, scale: 1.0)
                        .interpolation(.none)
                        .resizable()
                        .scaledToFit()
                        .frame(width: 200, height: 200)
                        .padding(14)
                        .background(Color.white, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                } else if !canRetry {
                    ProgressView()
                        .frame(width: 200, height: 200)
                }

                if let code = qrStart?.userCode, !code.isEmpty {
                    VStack(spacing: 8) {
                        Text("设备验证码：\(code)")
                            .font(.title3.weight(.bold).monospaced())
                            .textSelection(.enabled)
                        HStack(spacing: 12) {
                            Button("复制验证码") {
                                Self.copyToClipboard(code)
                                store.showToast("已复制验证码 \(code)")
                            }
                            .buttonStyle(.bordered)
                            if let rawURL = qrStart?.verificationUrl, let url = URL(string: rawURL) {
                                Link("打开验证页", destination: url)
                                    .buttonStyle(.borderedProminent)
                            }
                        }
                    }
                }

                Text(statusText)
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, 24)

                if canRetry {
                    Button("重新获取二维码") {
                        reloadNonce += 1
                    }
                    .buttonStyle(.borderedProminent)
                }
            }
            .padding(24)
            .navigationTitle("\(mode.displayName) · 扫码登录")
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
            }
        }
        #if os(macOS)
        .frame(minWidth: 360, minHeight: 400)
        #endif
        .task(id: reloadNonce) {
            await runQRFlow()
        }
    }

    private func runQRFlow() async {
        guard let client = store.client else { return }
        canRetry = false
        qrCGImage = nil
        statusText = "正在获取登录二维码…"
        do {
            let started = try await client.startQR(mode: mode)
            qrStart = started
            statusText = started.hint.isEmpty ? "请使用对应 App 扫描二维码完成登录" : started.hint
            let qrTarget = started.qrUrl.isEmpty ? started.verificationUrl : started.qrUrl
            qrCGImage = Self.renderQRImage(from: qrTarget)

            var pollInterval = max(2, started.pollIntervalSec)
            while !Task.isCancelled {
                try await Task.sleep(for: .seconds(pollInterval))
                let poll = try await client.pollQR(mode: mode, sessionId: started.sessionId)
                if !poll.qrUrl.isEmpty, let refreshed = Self.renderQRImage(from: poll.qrUrl) {
                    qrCGImage = refreshed
                }
                if poll.slowDown {
                    pollInterval = min(pollInterval + 5, 30)
                }
                switch poll.status {
                case "confirmed":
                    await store.refreshAuthAndSettings()
                    store.showToast("\(mode.displayName) 登录成功")
                    dismiss()
                    return
                case "scanned":
                    statusText = "已扫码，请在手机上确认登录…"
                case "expired", "failed":
                    statusText = poll.message.isEmpty ? "二维码已过期，请重新获取" : poll.message
                    canRetry = true
                    return
                default:
                    break
                }
            }
        } catch {
            if !Task.isCancelled {
                statusText = error.localizedDescription
                canRetry = true
            }
        }
    }

    private static func copyToClipboard(_ text: String) {
        #if os(macOS)
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
        #elseif canImport(UIKit)
        UIPasteboard.general.string = text
        #endif
    }

    private static func renderQRImage(from string: String) -> CGImage? {
        let trimmed = string.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        if trimmed.lowercased().hasPrefix("data:image/"),
           let comma = trimmed.firstIndex(of: ",") {
            let base64 = String(trimmed[trimmed.index(after: comma)...])
            if let data = Data(base64Encoded: base64, options: .ignoreUnknownCharacters),
               let source = CGImageSourceCreateWithData(data as CFData, nil),
               let image = CGImageSourceCreateImageAtIndex(source, 0, nil) {
                return image
            }
            return nil
        }
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data(trimmed.utf8)
        filter.correctionLevel = "M"
        guard let output = filter.outputImage else { return nil }
        let scaled = output.transformed(by: CGAffineTransform(scaleX: 8, y: 8))
        return CIContext().createCGImage(scaled, from: scaled.extent)
    }
}

private struct CookieImportSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    let mode: AppleMode
    @State private var cookieText = ""

    var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: 12) {
                Text("粘贴 \(mode.displayName) 的完整 Cookie 字符串（仅加密保存在本机私有目录）。")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                TextEditor(text: $cookieText)
                    .font(.system(.body, design: .monospaced))
                    .frame(minHeight: 140)
                    .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Color.appHairline))
            }
            .padding(20)
            .navigationTitle("导入 Cookie")
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("导入") {
                        Task {
                            guard let client = store.client else { return }
                            do {
                                _ = try await client.importAuth(mode: mode, cookieHeader: cookieText.trimmingCharacters(in: .whitespacesAndNewlines))
                                await store.refreshAuthAndSettings()
                                store.showToast("Cookie 导入成功")
                                dismiss()
                            } catch {
                                store.showToast(error.localizedDescription)
                            }
                        }
                    }
                    .disabled(cookieText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
        #if os(macOS)
        .frame(minWidth: 420, minHeight: 280)
        #endif
    }
}

#if os(iOS)
private struct AccountModeDetailView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme

    let mode: AppleMode
    let onStartQR: () -> Void
    let onStartSMS: () -> Void
    let onImportCookie: () -> Void
    @State private var confirmLogout = false

    private var status: CoreAuthState? {
        store.authStatus.modes[mode.rawValue]
    }

    var body: some View {
        Form {
            Section("当前状态") {
                if let status, status.signedIn {
                    LabeledContent("状态") {
                        Label(status.account.isEmpty ? "已登录" : status.account, systemImage: "checkmark.circle.fill")
                            .foregroundStyle(Color.semanticSuccess(for: scheme))
                    }
                } else {
                    LabeledContent("状态", value: "未登录")
                }
            }

            Section("账号操作") {
                if let status, status.signedIn {
                    Button("退出登录", role: .destructive) {
                        confirmLogout = true
                    }
                    .confirmationDialog("退出 \(mode.displayName) 登录？", isPresented: $confirmLogout, titleVisibility: .visible) {
                        Button("退出登录", role: .destructive) {
                            Task {
                                do {
                                    try await store.client?.logout(mode: mode)
                                    await store.refreshAuthAndSettings()
                                    store.showToast("已退出 \(mode.displayName) 登录")
                                } catch {
                                    store.showToast(error.localizedDescription)
                                }
                            }
                        }
                        Button("取消", role: .cancel) {}
                    } message: {
                        Text("退出后需要重新登录才能同步云端记录和收藏。")
                    }
                } else {
                    if mode != .fanqie {
                        Button {
                            onStartQR()
                        } label: {
                            Label("扫码登录", systemImage: "qrcode")
                                .frame(maxWidth: .infinity)
                        }
                        .buttonStyle(.borderedProminent)
                        .listRowInsets(EdgeInsets(top: 10, leading: 16, bottom: 10, trailing: 16))
                    }
                    if mode == .fanqie || (status?.canSms ?? false) {
                        Button(action: onStartSMS) {
                            Label("短信登录", systemImage: "message")
                        }
                    }
                    if mode == .fanqie || (status?.canImport ?? false) {
                        Button {
                            onImportCookie()
                        } label: {
                            Label("导入 Cookie", systemImage: "key.horizontal")
                        }
                    }
                }
            }
        }
        .navigationTitle(mode.displayName)
        .navigationBarTitleDisplayMode(.inline)
    }
}
#endif

private struct PureGoSMSLoginSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme
    @Environment(\.dismiss) private var dismiss

    let mode: AppleMode
    @State private var mobile = ""
    @State private var code = ""
    @State private var sending = false
    @State private var verifying = false
    @State private var codeSent = false
    @State private var cooldown = 0
    @State private var statusText = "输入手机号获取官方短信验证码登录。"
    @State private var errorText: String?
    @State private var captchaRequired = false
    @State private var cooldownTask: Task<Void, Never>?

    var body: some View {
        NavigationStack {
            Form {
                Section("手机号") {
                    HStack(spacing: 10) {
                        TextField("11 位手机号（境外如 +886 0912345678）", text: $mobile)
                            #if os(iOS)
                            .keyboardType(.phonePad)
                            .textContentType(.telephoneNumber)
                            #endif
                        Button(sendButtonTitle) {
                            Task { await sendCode() }
                        }
                        .buttonStyle(.bordered)
                        .disabled(sending || verifying || cooldown > 0 || mobile.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    }
                }

                Section("短信验证码") {
                    TextField("4~8 位数字验证码", text: $code)
                        #if os(iOS)
                        .keyboardType(.numberPad)
                        .textContentType(.oneTimeCode)
                        #endif
                }

                Section {
                    if let errorText, !errorText.isEmpty {
                        Text(errorText)
                            .font(.subheadline)
                            .foregroundStyle(captchaRequired ? Color.semanticWarning(for: scheme) : Color.red)
                    } else {
                        Text(statusText)
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                    }
                    if captchaRequired {
                        Text(mode == .hongguo ? "提示：触发安全滑块风控时，可改用「扫码登录」或在桌面端登录。" : "提示：触发安全滑块风控时，可先在桌面端登录或改用「导入 Cookie」。")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            }
            .navigationTitle("短信登录 \(mode.displayName)")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(verifying ? "登录中…" : "验证并登录") {
                        Task { await verifyCode() }
                    }
                    .disabled(sending || verifying || code.trimmingCharacters(in: .whitespacesAndNewlines).count < 4)
                }
            }
        }
        #if os(macOS)
        .frame(minWidth: 420, minHeight: 300)
        #endif
        .onDisappear {
            cooldownTask?.cancel()
            cooldownTask = nil
        }
    }

    private var sendButtonTitle: String {
        if sending { return "发送中…" }
        if cooldown > 0 { return "\(cooldown)s 后重发" }
        return codeSent ? "重新发送" : "获取验证码"
    }

    private func startCooldown(_ seconds: Int) {
        guard seconds > 0 else { return }
        cooldown = max(cooldown, seconds)
        cooldownTask?.cancel()
        cooldownTask = Task {
            while !Task.isCancelled && cooldown > 0 {
                try? await Task.sleep(for: .seconds(1))
                guard !Task.isCancelled else { break }
                cooldown = max(0, cooldown - 1)
            }
        }
    }

    private func sendCode() async {
        guard let client = store.client else {
            errorText = "本机服务尚未就绪"
            return
        }
        sending = true
        errorText = nil
        captchaRequired = false
        defer { sending = false }

        do {
            let res = try await client.sendSMSCode(mode: mode, mobile: mobile.trimmingCharacters(in: .whitespacesAndNewlines))
            if res.retrySeconds > 0 {
                startCooldown(res.retrySeconds)
            }
            if res.success {
                codeSent = true
                if !res.maskedMobile.isEmpty {
                    statusText = "验证码已发送至 \(res.maskedMobile)，请查收短信"
                } else {
                    statusText = res.notice.isEmpty ? "验证码已发送，请查收短信" : res.notice
                }
            } else {
                captchaRequired = res.captchaRequired
                errorText = res.notice.isEmpty ? "发送验证码失败，请稍后重试" : res.notice
            }
        } catch {
            errorText = error.localizedDescription
        }
    }

    private func verifyCode() async {
        guard let client = store.client else {
            errorText = "本机服务尚未就绪"
            return
        }
        verifying = true
        errorText = nil
        captchaRequired = false
        defer { verifying = false }

        do {
            let res = try await client.verifySMSCode(mode: mode, code: code.trimmingCharacters(in: .whitespacesAndNewlines))
            if res.retrySeconds > 0 {
                startCooldown(res.retrySeconds)
            }
            if res.success {
                await store.refreshAuthAndSettings()
                let account = res.auth?.account ?? ""
                store.showToast(account.isEmpty ? "\(mode.displayName) 已登录" : "\(mode.displayName) 已登录：\(account)")
                dismiss()
            } else {
                captchaRequired = res.captchaRequired
                if res.errorCode == 1203 {
                    code = ""
                }
                errorText = res.notice.isEmpty ? "验证码校验失败，请重试" : res.notice
            }
        } catch {
            errorText = error.localizedDescription
        }
    }
}
