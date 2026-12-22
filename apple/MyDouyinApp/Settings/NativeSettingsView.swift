import MyDouyinKit
import SwiftUI

/// Native Apple Settings:
/// - macOS: Fixed-toolbar 5-pane native `Settings` window (`⌘,`, per HIG `settings.md › Desktop`)
/// - iPadOS / iOS: Grouped native SwiftUI `Form`
/// Strictly 0 WebView login (100% pure Go QR / OAuth2 / Cookie paste) and NO upstream auto-updater.
public struct NativeSettingsView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    #if os(macOS)
    private enum SettingsPane: String, CaseIterable {
        case general
        case playback
        case reader
        case accounts
        case storage

        var title: String {
            switch self {
            case .general: "通用与同步"
            case .playback: "播放与音频"
            case .reader: "阅读与听书"
            case .accounts: "账号与网络"
            case .storage: "存储与关于"
            }
        }
    }

    @Environment(\.appearsActive) private var windowActive
    @AppStorage("settings.lastPane") private var selectedPane: SettingsPane = .general
    @AppStorage(VideoPlaybackEngine.spatializeStereoKey) private var spatializeStereo = false
    #endif
    @State private var preloadStatus = "检查中…"
    @State private var cacheUsageText = "计算中…"
    @State private var cacheDetails: CoreClient.CacheUsage?
    @State private var nativeImageBytes: Int64 = 0
    @State private var alignmentCacheBytes: Int64 = 0
    @State private var editingCache = false
    @State private var cacheSizeText = ""
    @State private var qrLoginMode: AppleMode?
    @State private var smsLoginMode: AppleMode?
    @State private var cookieImportMode: AppleMode?
    @State private var pendingLogoutMode: AppleMode?
    @State private var showClearCacheConfirm = false
    @State private var clearingCache = false
    @State private var cacheRefreshGen = 0
    @State private var lastCacheRefreshAt: ContinuousClock.Instant?
    @State private var isRefreshingCache = false
    @State private var showClearBooksConfirm = false
    @State private var clearingBooks = false
    @State private var openAIKeyDraft = ""

    public init() {}

    public var body: some View {
        settingsContent
            .task(id: store.client.map(ObjectIdentifier.init)) { await refreshCacheUsage() }
            .onChange(of: store.preferences.warmCatalogsOnLaunch) { _, _ in preloadStatus = store.catalogPreloadStatus }
            .onChange(of: store.preferences.pauseCatalogsOnLowData) { _, _ in preloadStatus = store.catalogPreloadStatus }
            .onChange(of: store.coreSettings.cacheMiB) { _, _ in
                Task { await refreshCacheUsage(force: true) }
            }
            .onChange(of: store.finishedCatalogBatch) { _, done in
                if done && !clearingCache { Task { await refreshCacheUsage() } }
            }
    }

    @ViewBuilder
    private var settingsContent: some View {
        Group {
            #if os(macOS)
            TabView(selection: $selectedPane) {
                generalAndSyncForm
                    .tabItem { Label("通用与同步", systemImage: "arrow.triangle.2.circlepath") }
                    .tag(SettingsPane.general)
                playbackAndAudioForm
                    .tabItem { Label("播放与音频", systemImage: "play.circle") }
                    .tag(SettingsPane.playback)
                readerAndTTSForm
                    .tabItem { Label("阅读与听书", systemImage: "book.closed") }
                    .tag(SettingsPane.reader)
                accountsAndNetworkForm
                    .tabItem { Label("账号与网络", systemImage: "person.crop.circle") }
                    .tag(SettingsPane.accounts)
                storageAndAboutForm
                    .task { await refreshCacheUsage() }
                    .tabItem { Label("存储与关于", systemImage: "internaldrive") }
                    .tag(SettingsPane.storage)
            }
            .navigationTitle(selectedPane.title)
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
            #if os(iOS)
            Toggle("在灵动岛和锁屏显示实时活动", isOn: Binding(
                get: { store.preferences.liveActivityEnabled },
                set: { store.preferences.liveActivityEnabled = $0 }
            ))
            #endif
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
                let hasSavedKey = !store.preferences.reader.openAITTS.apiKey.isEmpty
                HStack(spacing: 8) {
                    SecureField(hasSavedKey ? "API Key（已保存，输入新密钥将覆盖）" : "API Key", text: $openAIKeyDraft)
                        .autocorrectionDisabled()
                        .textContentType(.password)
                        #if os(iOS)
                        .textInputAutocapitalization(.never)
                        #endif
                        .onSubmit {
                            let trimmed = openAIKeyDraft.trimmingCharacters(in: .whitespacesAndNewlines)
                            guard !trimmed.isEmpty else { return }
                            store.preferences.reader.openAITTS.apiKey = trimmed
                            openAIKeyDraft = ""
                            store.showToast("已更新语音服务 API Key")
                        }
                    if !openAIKeyDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        Button("保存") {
                            let trimmed = openAIKeyDraft.trimmingCharacters(in: .whitespacesAndNewlines)
                            store.preferences.reader.openAITTS.apiKey = trimmed
                            openAIKeyDraft = ""
                            store.showToast("已更新语音服务 API Key")
                        }
                        .buttonStyle(.bordered)
                    } else if hasSavedKey {
                        Button("清除", role: .destructive) {
                            store.preferences.reader.openAITTS.apiKey = ""
                            store.showToast("已清除语音服务 API Key")
                        }
                        .buttonStyle(.bordered)
                    }
                }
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
                    AccountModeDetailView(mode: mode)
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

    private func refreshCacheUsage(force: Bool = false) async {
        guard !clearingCache else { return }
        let now = ContinuousClock.now
        if !force {
            if isRefreshingCache { return }
            if let last = lastCacheRefreshAt, last.duration(to: now) < .seconds(1) {
                return
            }
        }
        lastCacheRefreshAt = now
        isRefreshingCache = true
        defer { isRefreshingCache = false }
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
        let alignBytes = await FanqieAlignmentCache.shared.diskUsageBytes
        guard !Task.isCancelled, !clearingCache, cacheRefreshGen == gen, store.client === client else { return }
        cacheDetails = usage
        guard let usage else {
            cacheUsageText = "暂不可用"
            return
        }
        nativeImageBytes = imageBytes
        alignmentCacheBytes = alignBytes
        cacheUsageText = MediaFormatting.byteCount(usage.usedBytes + imageBytes + alignBytes)
    }

    private static var appVersionText: String {
        let info = Bundle.main.infoDictionary
        let shortVersion = info?["CFBundleShortVersionString"] as? String ?? "1.0.0"
        let buildVersion = info?["CFBundleVersion"] as? String ?? ""
        return buildVersion.isEmpty ? shortVersion : "\(shortVersion) (\(buildVersion))"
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
                    LabeledContent("页面与目录", value: MediaFormatting.byteCount(usage.pageBytes))
                    LabeledContent("图片", value: MediaFormatting.byteCount(usage.thumbnailBytes + nativeImageBytes))
                    if usage.bookCacheBytes + alignmentCacheBytes > 0 {
                        LabeledContent("书城与阅读临时缓存", value: MediaFormatting.byteCount(usage.bookCacheBytes + alignmentCacheBytes))
                    }
                    LabeledContent("其中未使用的预热缓存", value: MediaFormatting.byteCount(usage.unusedPrefetchBytes))
                }
                LabeledContent("预加载状态（刷新时）", value: preloadStatus)
                Button("刷新占用") { Task { await refreshCacheUsage(force: true) } }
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
                            let alignBytes = await FanqieAlignmentCache.shared.diskUsageBytes
                            cacheDetails = usage
                            nativeImageBytes = imageBytes
                            alignmentCacheBytes = alignBytes
                            cacheUsageText = MediaFormatting.byteCount(usage.usedBytes + imageBytes + alignBytes)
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
                    store.purgeCoverBitmaps()
                    await ImagePipeline.shared.clearMemory()
                    await FanqieAlignmentCache.shared.clearMemory()
                    store.trimInactiveFeeds()
                    await CoreRuntime.shared.trim(level: 15)
                    #if os(macOS)
                    store.reloadCoverBitmapsIfPurged()
                    #endif
                    store.showToast("已释放运行内存（磁盘占用不变）")
                    await refreshCacheUsage(force: true)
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
                        store.cancelFanqieBookCache()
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
            LabeledContent("版本", value: Self.appVersionText)
                .monospacedDigit()
            LabeledContent("支持平台", value: "B站 · YouTube · 红果 · 番茄 · 喜马拉雅")
            LabeledContent("更新方式", value: "本地手动更新")
        }
    }
}
