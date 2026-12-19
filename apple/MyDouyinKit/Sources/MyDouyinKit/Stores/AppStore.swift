import Foundation
import MediaPlayer
import Network
import Observation
#if canImport(UIKit)
import UIKit
#endif

public enum AppDestination: Hashable, Sendable {
    case home
    case search
    case mode(AppleMode)
    case downloads
    case favorites
}

/// Root @Observable application store shared across macOS 15+, iPadOS 18+, and iOS 18+.
///
/// Design invariants enforced here:
/// 1. Cold start reads ONLY local Hub history & offline cache (0 outbound site requests).
/// 2. Starting video playback automatically pauses Ximalaya audio & Fanqie TTS (zero mixed audio).
/// 3. Entering Fanqie reader or Ximalaya audio immediately tears down the video decoder pipeline.
/// 4. Backgrounding with no active audio/downloads trims Go Core & image caches after 10s.
@Observable
@MainActor
public final class AppStore {
    public private(set) var runtimeState: CoreRuntimeState = .stopped
    public private(set) var client: CoreClient?

    public private(set) var browseErrors: [String: String] = [:]
    public private(set) var loadMoreErrors: [String: String] = [:]
    private var starting = false
    private var checkingConnection = false

    // Hub (0-network local state)
    public private(set) var history: [CoreMediaCard] = []
    public private(set) var downloads: [CoreDownloadItem] = []
    public private(set) var offlineBooks: [CachedBookSummary] = []

    // Mode browsing state (lazy per mode)
    public private(set) var channelsByMode: [AppleMode: [CoreChannelTab]] = [:]
    public private(set) var activeChannelByMode: [AppleMode: String] = [:]
    public private(set) var activeFiltersByFeed: [String: [String: String]] = [:]
    public private(set) var feedByModeChannel: [String: CoreFeedPage] = [:]
    // A preview can be displayed, but never counts as a completed request or a pagination source.
    public private(set) var feedPreviews: [String: CoreFeedPage] = [:]
    public private(set) var recommendationRevision: [AppleMode: UUID] = [:]
    // Keep the controls available while a new filter has no results yet.
    public private(set) var filterGroupsByFeed: [String: [CoreFilterGroup]] = [:]
    private var feedLoadedAt: [String: Date] = [:]
    private var feedRequests: [String: (id: UUID, task: Task<Void, Never>)] = [:]
    public var loadingFeedKeys: Set<String> { Set(feedRequests.keys) }

    // Fanqie TTS continuation state (survives dismissing FanqieReaderView)
    public private(set) var activeTTSBookID: String = ""
    public private(set) var activeTTSChapter: CoreReadChapter?
    public private(set) var activeReaderSyncedChapter: CoreReadChapter?

    // Auth, Settings & WebDAV
    public private(set) var authStatus: CoreAuthStatus = CoreAuthStatus()
    public private(set) var coreSettings: CoreSettings = CoreSettings()
    public private(set) var webdavView: CoreWebDAVView = CoreWebDAVView()
    public private(set) var lastSyncNotice: String = ""

    // Local preferences (Reader, Danmaku, Playback, Album rules, macOS options)
    public var preferences: AppLocalPreferences {
        didSet { savePreferences() }
    }

    // Active media engines
    public let videoEngine = VideoPlaybackEngine()
    public let audioEngine = AudioPlaybackEngine()
    public let ttsEngine = DualEngineTTS()

    // Active full-screen presentations
    public var activeVideoSession: CorePlaySession?
    public private(set) var isAutoAdvancingVideo: Bool = false
    public private(set) var lastAutoAdvancedSessionID: String = ""
    private var playbackRequestID = UUID()
    @ObservationIgnored private var progressWrites: [String: Task<Void, Never>] = [:]

    private func invalidatePlaybackRequests() {
        playbackRequestID = UUID()
        audioEngine.cancelPendingLoad()
    }
    private var automaticVideoQuality = false
    private var recoveryAttempts: Set<String> = []
    public var activeReaderCard: CoreMediaCard?
    public var activeReaderInitialItemID: String = ""
    public var activeAudioExpanded: Bool = false
    public var showDownloadsDestination: Bool = false
    public var playerSidePaneToggleNonce: Int = 0
    public var toastMessage: String?

    private var eventTask: Task<Void, Never>?
    private var backgroundTrimTask: Task<Void, Never>?
    private var fanqiePrefetchTask: Task<Void, Never>?
    private var toastTask: Task<Void, Never>?
    private var pendingDeepLinkURL: URL?
    private var pendingHandoffPayload: HandoffPayload?
    private var accountRevision: UUID?
    private var uploadingAccounts = false
    private var lastWebDAVUploadAt: Date = .distantPast
    private var feedLRUOrder: [String] = []
    @ObservationIgnored private let browsingNetwork = NWPathMonitor()
    private var preparedModes: Set<AppleMode> = []

    private static let preferencesKey = "MyDouyinApple.localPreferences.v1"
    private static let maxCachedFeeds = 8
    private nonisolated static let maxItemsPerFeed = 300

    public init() {
        if let data = UserDefaults.standard.data(forKey: Self.preferencesKey),
           let decoded = try? CoreJSON.decoder().decode(AppLocalPreferences.self, from: data) {
            self.preferences = decoded
        } else {
            self.preferences = AppLocalPreferences()
        }
        wireEngineCallbacks()
        browsingNetwork.start(queue: DispatchQueue.global(qos: .utility))
    }

    deinit { browsingNetwork.cancel() }

    // The category directory is lightweight. Cache only the directory, never
    // guess a genre, sort order or a pagination cursor for the user.
    public func prepareBookCategories() async {
        guard let client, !Task.isCancelled else { return }
        let path = browsingNetwork.currentPath
        guard path.status == .satisfied, !path.isConstrained, !ProcessInfo.processInfo.isLowPowerModeEnabled,
              path.usesInterfaceType(.wifi) || path.usesInterfaceType(.wiredEthernet) || path.usesInterfaceType(.cellular) else { return }
        _ = try? await client.recommendations(mode: .fanqie, channel: "category", filter: ["gender": "-1"],
                                             previewOnly: false, prefetch: true)
    }

    /// Only after a user enters an online catalog. Never on local Hub startup.
    public func prepareRecommendations(entering mode: AppleMode) {
        let path = browsingNetwork.currentPath
        guard client != nil, path.status == .satisfied, !path.isExpensive, !path.isConstrained,
              path.usesInterfaceType(.wifi) || path.usesInterfaceType(.wiredEthernet),
              !ProcessInfo.processInfo.isLowPowerModeEnabled else { return }
        for other in [AppleMode.hongguo, .fanqie] where other != mode {
            let channel = other == .hongguo ? "recommend" : "discover"
            let key = feedKey(mode: other, channel: channel)
            guard preparedModes.insert(other).inserted, feedByModeChannel[key] == nil,
                  !hasFeedRequest(key), feedPreviews[key] == nil else { continue }
            _ = startFeedRequest(mode: other, channel: channel, prefetch: true)
        }
    }

    // MARK: - Cold start (0 outbound network requests)

    func replaceClient(_ newClient: CoreClient?) {
        guard client !== newClient else { return }
        for request in feedRequests.values { request.task.cancel() }
        feedRequests.removeAll()
        preparedModes.removeAll()
        feedPreviews.removeAll()
        for key in feedLRUOrder { evictFeed(key) }
        client = newClient
    }

    public func bootstrap() async {
        guard client == nil, !starting else { return }
        starting = true
        defer { starting = false }
        let state = await CoreRuntime.shared.start()
        runtimeState = state
        guard case .running(let endpoint) = state,
              let coreClient = try? CoreClient(endpoint: endpoint, embedded: true) else {
            if case .failed = state { return }
            runtimeState = .failed("本机服务未能启动")
            return
        }
        do {
            guard try await coreClient.health().ok else { throw CoreClientError.invalidResponse }
        } catch {
            await CoreRuntime.shared.stop()
            runtimeState = .failed("本机服务连接失败，请重试。")
            return
        }
        replaceClient(coreClient)

        // Local-only reads from Go Core loopback (0 external HTTP calls).
        async let h = try? coreClient.history(limit: 40)
        async let d = try? coreClient.downloads()
        async let s = try? coreClient.settings()
        async let a = try? coreClient.authStatus()
        async let w = try? coreClient.webdav()
        async let books = OfflineBookCache.shared.listBooks()

        history = await h ?? []
        downloads = await d ?? []
        if let loadedSettings = await s {
            coreSettings = loadedSettings
        }
        if let loadedAuth = await a {
            authStatus = loadedAuth
        }
        if let loadedDAV = await w {
            webdavView = loadedDAV
        }
        offlineBooks = await books

        startEventStream(client: coreClient)
        Task { [weak self] in
            await self?.silentWebDAVRestoreIfConfigured()
        }

        if let pendingURL = pendingDeepLinkURL {
            pendingDeepLinkURL = nil
            await handleDeepLink(pendingURL)
        } else if let pendingHandoff = pendingHandoffPayload {
            pendingHandoffPayload = nil
            let card = CoreMediaCard(source: pendingHandoff.source, id: pendingHandoff.id, title: pendingHandoff.title)
            await openCardForPlayback(card, episodeIndex: pendingHandoff.episodeIndex)
        }
    }

    public func shutdown() async {
        invalidatePlaybackRequests()
        fanqiePrefetchTask?.cancel()
        fanqiePrefetchTask = nil
        eventTask?.cancel()
        eventTask = nil
        await reportVideoProgress(flush: true, closeSession: true)
        await reportAudioProgress(flush: true, closeSession: true)
        videoEngine.teardown()
        audioEngine.stop()
        ttsEngine.stop()
        await silentWebDAVUploadIfConfigured(force: true)
        replaceClient(nil)
        await CoreRuntime.shared.stop()
    }

    /// Called when the app moves to background: trims memory aggressively when idle.
    public func handleEnterBackground() {
        backgroundTrimTask?.cancel()
        let hasActiveVideo = activeVideoSession != nil && videoEngine.isPlaying
        let hasActiveDownloads = downloads.contains { $0.phase == .active }
        let shouldSuspendCore = VideoPlaybackEngine.shouldTrimResourcesInBackground(
            isPlayingVideo: hasActiveVideo,
            isPlayingAudio: audioEngine.isPlaying,
            isSpeakingTTS: ttsEngine.isSpeaking,
            hasActiveDownloads: hasActiveDownloads
        )

        #if os(iOS)
        var bgTaskID: UIBackgroundTaskIdentifier = .invalid
        bgTaskID = UIApplication.shared.beginBackgroundTask(withName: "MyDouyin.WebDAVUpload") {
            if bgTaskID != .invalid {
                UIApplication.shared.endBackgroundTask(bgTaskID)
                bgTaskID = .invalid
            }
        }
        Task { [weak self] in
            defer {
                if bgTaskID != .invalid {
                    UIApplication.shared.endBackgroundTask(bgTaskID)
                    bgTaskID = .invalid
                }
            }
            await self?.reportVideoProgress(flush: true, closeSession: false)
            await self?.reportAudioProgress(flush: true, closeSession: false)
            await self?.silentWebDAVUploadIfConfigured()
            if shouldSuspendCore {
                await CoreRuntime.shared.suspend()
            }
        }
        #else
        Task { [weak self] in
            await self?.reportVideoProgress(flush: true, closeSession: false)
            await self?.reportAudioProgress(flush: true, closeSession: false)
            await self?.silentWebDAVUploadIfConfigured()
        }
        #endif

        if !hasActiveDownloads {
            eventTask?.cancel()
            eventTask = nil
        }
        guard shouldSuspendCore else { return }

        backgroundTrimTask = Task { [weak self] in
            try? await Task.sleep(for: .seconds(10))
            guard !Task.isCancelled else { return }
            await ImagePipeline.shared.clearMemory()
            await CoreRuntime.shared.trim(level: 15)
            await MainActor.run { [weak self] in
                guard let self else { return }
                if self.activeVideoSession == nil {
                    self.videoEngine.teardown()
                }
                self.evictInactiveFeeds()
            }
        }
    }

    public func handleEnterForeground() {
        backgroundTrimTask?.cancel()
        backgroundTrimTask = nil
        Task { await resumeFromBackground() }
    }

    private func resumeFromBackground() async {
        guard !starting, client != nil else { return }
        let state = await CoreRuntime.shared.resume()
        if case .running(let endpoint) = state {
            runtimeState = state
            if client?.endpoint != endpoint {
                eventTask?.cancel()
                eventTask = nil
                if let rebuilt = try? CoreClient(endpoint: endpoint, embedded: true) {
                    replaceClient(rebuilt)
                }
            }
        }
        await checkConnection()
    }

    public func checkConnection() async {
        guard !checkingConnection, !starting else { return }
        checkingConnection = true
        defer { checkingConnection = false }
        guard let client else { await bootstrap(); return }
        do {
            guard try await client.health().ok else { throw CoreClientError.invalidResponse }
            startEventStream(client: client)
        } catch {
            // Only restart for a dead local listener, never for a remote site failure.
            guard !Task.isCancelled, self.client === client,
                  let failure = error as? URLError, failure.code == .cannotConnectToHost else { return }
            eventTask?.cancel()
            replaceClient(nil)
            runtimeState = .stopped
            await CoreRuntime.shared.stop()
            await bootstrap()
        }
    }

    // MARK: - Hub & History

    public func refreshHistory() async {
        guard let client else { return }
        if let items = try? await client.history(limit: 40) {
            history = items
        }
        offlineBooks = await OfflineBookCache.shared.listBooks()
    }

    public func removeHistoryItem(_ card: CoreMediaCard) async {
        guard let client else { return }
        try? await client.deleteHistory(source: card.source, id: card.id)
        UserDefaults.standard.removeObject(forKey: OfflineProgress.key(card.source, card.id))
        history.removeAll { $0.source == card.source && $0.id == card.id }
    }

    // MARK: - Mode Browsing (lazy on-demand)

    public func ensureChannelsLoaded(for mode: AppleMode) async {
        guard let client else { return }
        if let existing = channelsByMode[mode], !existing.isEmpty {
            if let active = activeChannelByMode[mode] {
                await ensureFeedLoaded(mode: mode, channel: active)
            }
            return
        }
        let key = feedKey(mode: mode, channel: "")
        browseErrors[key] = nil
        do {
            let channels = try await client.channels(mode: mode)
            guard !Task.isCancelled, self.client === client, channelsByMode[mode] == nil else { return }
            guard !channels.isEmpty else {
                browseErrors[key] = "暂无可用频道，请稍后刷新。"
                return
            }
            channelsByMode[mode] = channels
            if let first = channels.first {
                activeChannelByMode[mode] = first.id
                await ensureFeedLoaded(mode: mode, channel: first.id)
            }
        } catch {
            guard !Task.isCancelled, self.client === client, channelsByMode[mode] == nil else { return }
            browseErrors[key] = (error as? URLError)?.code == .cannotConnectToHost
                ? "无法连接本机服务，请重新连接。" : error.localizedDescription
        }
    }

    public func selectChannel(mode: AppleMode, channelID: String) async {
        activeChannelByMode[mode] = channelID
        await ensureFeedLoaded(mode: mode, channel: channelID)
    }

    public func feedKey(mode: AppleMode, channel: String) -> String {
        // 刷剧 and 推荐 are two presentations of the same Hongguo feed.
        let source = mode == .hongguo && channel == "recommend" ? "discover" : channel
        return "\(mode.rawValue)::\(source)"
    }

    /// Apply taps in event order, before starting any asynchronous work.
    @discardableResult
    public func requestFeedFilter(mode: AppleMode, channel: String, key: String, value: String) -> Task<Void, Never>? {
        let fKey = feedKey(mode: mode, channel: channel)
        var filters = activeFiltersByFeed[fKey] ?? [:]
        filters[key] = value.isEmpty ? nil : value
        if filters != (activeFiltersByFeed[fKey] ?? [:]) {
            activeFiltersByFeed[fKey] = filters
            // A failed refresh must never leave an old cursor usable with the new filters.
            feedByModeChannel[fKey] = nil
            feedPreviews[fKey] = nil
        }
        return startFeedRequest(mode: mode, channel: channel)
    }

    public func setFeedFilter(mode: AppleMode, channel: String, key: String, value: String) async {
        guard !Task.isCancelled else { return }
        await waitForFeed(requestFeedFilter(mode: mode, channel: channel, key: key, value: value))
    }

    private func hasFeedRequest(_ key: String) -> Bool {
        guard let request = feedRequests[key] else { return false }
        return !request.task.isCancelled
    }

    public func ensureFeedLoaded(mode: AppleMode, channel: String, forceRefresh: Bool = false) async {
        let key = feedKey(mode: mode, channel: channel)
        guard !Task.isCancelled else { return }
        if !forceRefresh {
            if hasFeedRequest(key) { return }
            if feedByModeChannel[key] != nil {
                guard mode.supportsPreview(channel), let loaded = feedLoadedAt[key],
                      Date().timeIntervalSince(loaded) >= 86_400 else { return }
            }
        }
        await waitForFeed(startFeedRequest(mode: mode, channel: channel, refresh: forceRefresh))
    }

    public func loadMoreFeed(mode: AppleMode, channel: String, retry: Bool = false) async {
        let key = feedKey(mode: mode, channel: channel)
        guard !Task.isCancelled, !hasFeedRequest(key),
              let current = feedByModeChannel[key], current.hasMore, !current.nextCursor.isEmpty,
              retry || loadMoreErrors[key] == nil else { return }
        await waitForFeed(startFeedRequest(mode: mode, channel: channel, appendingTo: current))
    }

    private func waitForFeed(_ task: Task<Void, Never>?) async {
        guard let task else { return }
        await withTaskCancellationHandler {
            await task.value
        } onCancel: {
            task.cancel()
        }
    }

    private func startFeedRequest(
        mode: AppleMode, channel: String, appendingTo current: CoreFeedPage? = nil, refresh: Bool = false, prefetch: Bool = false
    ) -> Task<Void, Never>? {
        guard let client else { return nil }
        let key = feedKey(mode: mode, channel: channel)
        let filters = activeFiltersByFeed[key] ?? [:]
        let recommendations = current == nil && mode.supportsPreview(channel)
        let needsPreview = recommendations && feedByModeChannel[key] == nil && feedPreviews[key] == nil
        let id = UUID()
        if feedLRUOrder.contains(key) { touchFeedLRU(key) }
        feedRequests[key]?.task.cancel()
        if current == nil { browseErrors[key] = nil }
        loadMoreErrors[key] = nil

        let task = Task { [weak self] in
            defer {
                // A cancelled request may finish while its replacement is still loading.
                if self?.feedRequests[key]?.id == id { self?.feedRequests[key] = nil }
            }
            guard !Task.isCancelled else { return }
            if needsPreview, let preview = try? await client.recommendations(mode: mode, channel: channel, filter: filters, previewOnly: true, prefetch: prefetch),
               !preview.items.isEmpty || !preview.shelves.isEmpty || !preview.filters.isEmpty, !Task.isCancelled, self?.feedRequests[key]?.id == id {
                self?.feedPreviews[key] = preview
                if !preview.filters.isEmpty { self?.filterGroupsByFeed[key] = preview.filters }
                self?.touchFeedLRU(key)
            }
            guard !Task.isCancelled else { return }
            let cold = needsPreview && self?.feedPreviews[key] == nil && filters.isEmpty
            let batch = cold && mode == .hongguo && ["discover", "recommend", "live_action", "comic"].contains(channel) ? id : nil
            var bookPreview: Task<Void, Never>?
            if cold && mode == .fanqie && channel == "discover" {
                bookPreview = Task { [weak self] in
                    guard let page = try? await client.publicBookRecommendations(), !page.items.isEmpty,
                          !Task.isCancelled, self?.client === client, self?.feedRequests[key]?.id == id else { return }
                    self?.feedPreviews[key] = page
                    self?.touchFeedLRU(key)
                }
            }
            defer { bookPreview?.cancel() }
            let result: Result<CoreFeedPage, Error>
            do {
                if recommendations {
                    let scope = self?.feedPreviews[key]?.positionKey ?? ""
                    let resume = FeedPositionStore(defaults: .standard).hasScrolled(scope)
                    result = .success(try await client.recommendations(mode: mode, channel: channel, filter: filters,
                                                                       previewOnly: false, batch: batch, refresh: refresh,
                                                                       resume: resume, prefetch: prefetch))
                } else {
                    result = .success(try await Self.fetchFeed(
                        client: client, mode: mode, channel: channel, filters: filters, appendingTo: current
                    ))
                }
            } catch {
                result = .failure(error)
            }

            // Use the same commit check for data, errors and notices, even after A → B → A.
            guard let self, !Task.isCancelled, self.client === client, self.feedRequests[key]?.id == id,
                  (self.activeFiltersByFeed[key] ?? [:]) == filters,
                  current == nil || self.feedByModeChannel[key]?.nextCursor == current?.nextCursor else { return }
            switch result {
            case .success(let result):
                let preview = self.feedPreviews[key]
                let recommendation = (mode == .fanqie && channel == "discover") ||
                    (mode == .hongguo && ["discover", "recommend"].contains(channel))
                let keepRows = recommendation && preview != nil &&
                    FeedPositionStore(defaults: .standard).hasScrolled(result.positionKey)
                let page = refresh ? result : result.preservingOrder(of: preview, keepRows: keepRows)
                if current == nil { self.feedLoadedAt[key] = Date() }
                self.feedPreviews[key] = nil
                self.feedByModeChannel[key] = page
                // Fanqie returns the directory only before a category is selected.
                if mode != .fanqie || channel != "category" || filters["category"] == nil || !page.filters.isEmpty {
                    self.filterGroupsByFeed[key] = page.filters
                }
                self.touchFeedLRU(key)
            case .failure(let error) where current != nil:
                self.loadMoreErrors[key] = error.localizedDescription
                self.showToast(error.localizedDescription)
            case .failure(let error):
                self.browseErrors[key] = (error as? URLError)?.code == .cannotConnectToHost
                    ? "无法连接本机服务，请重新连接。" : error.localizedDescription
            }
        }
        feedRequests[key] = (id, task)
        return task
    }

    private nonisolated static func fetchFeed(
        client: CoreClient, mode: AppleMode, channel: String, filters: [String: String],
        appendingTo current: CoreFeedPage?
    ) async throws -> CoreFeedPage {
        guard var merged = current else {
            return try await client.feed(mode: mode, channel: channel, filter: filters)
        }
        let originalCount = merged.items.count
        var seen = Set(merged.items.map(\.stableKey))
        // Skip up to two pages of duplicates without publishing intermediate cursors.
        for _ in 0..<3 {
            try Task.checkCancellation()
            let cursor = merged.nextCursor
            let next = try await client.feed(mode: mode, channel: channel, cursor: cursor, filter: filters)
            try Task.checkCancellation()
            let count = merged.items.count
            for item in next.items where seen.insert(item.stableKey).inserted {
                merged.items.append(item)
            }
            merged.hasMore = next.hasMore && !next.nextCursor.isEmpty && next.nextCursor != cursor
            merged.nextCursor = merged.hasMore ? next.nextCursor : ""
            if merged.items.count > count || !merged.hasMore { break }
        }
        // A visible end marker must never keep requesting duplicate-only pages.
        if merged.items.count == originalCount {
            merged.hasMore = false
            merged.nextCursor = ""
        }
        if merged.items.count > maxItemsPerFeed {
            merged.items.removeFirst(merged.items.count - maxItemsPerFeed)
        }
        return merged
    }

    private func evictFeed(_ key: String) {
        feedLoadedAt[key] = nil
        feedRequests.removeValue(forKey: key)?.task.cancel()
        feedByModeChannel[key] = nil
        feedPreviews[key] = nil
        filterGroupsByFeed[key] = nil
        browseErrors[key] = nil
        loadMoreErrors[key] = nil
        feedLRUOrder.removeAll { $0 == key }
    }

    private func touchFeedLRU(_ key: String) {
        feedLRUOrder.removeAll { $0 == key }
        feedLRUOrder.append(key)
        while feedLRUOrder.count > Self.maxCachedFeeds, let oldest = feedLRUOrder.first {
            evictFeed(oldest)
        }
    }

    private func evictInactiveFeeds() {
        let activeKeys = Set(activeChannelByMode.map { feedKey(mode: $0.key, channel: $0.value) })
        for key in Set(feedLRUOrder).union(feedRequests.keys).subtracting(activeKeys) {
            evictFeed(key)
        }
    }

    // MARK: - Fanqie TTS chapter continuation (survives reader dismissal)

    public func startFanqieTTS(bookID: String, chapter: CoreReadChapter, fromParagraph: Int = 0) {
        invalidatePlaybackRequests()
        let resolvedBookID = chapter.bookId.isEmpty ? bookID : chapter.bookId
        activeTTSBookID = resolvedBookID
        activeTTSChapter = chapter
        audioEngine.pause()
        ttsEngine.start(
            paragraphs: chapter.paragraphs,
            fromParagraph: fromParagraph,
            settings: preferences.reader,
            client: client,
            bookId: resolvedBookID,
            itemId: chapter.itemId,
            chapterTitle: chapter.title
        )
    }

    public func selectFanqieTone(_ id: Int64, bookID: String) {
        preferences.reader.fanqieToneID = id
        guard activeTTSBookID == bookID, let chapter = activeTTSChapter else { return }
        ttsEngine.switchOfficialTone(id, bookId: bookID, itemId: chapter.itemId) { [weak self] previous in
            guard let self, self.preferences.reader.fanqieToneID == id else { return }
            self.preferences.reader.fanqieToneID = previous
            self.showToast("音色切换失败，已保留原音色")
        }
    }

    public func advanceFanqieTTSChapter() async {
        guard let current = activeTTSChapter else {
            AudioSessionCoordinator.shared.activate(.idle)
            return
        }
        let nextItemID = current.nextId
        guard !nextItemID.isEmpty else {
            AudioSessionCoordinator.shared.activate(.idle)
            return
        }
        let bookID = current.bookId.isEmpty ? activeTTSBookID : current.bookId
        var loaded = await OfflineBookCache.shared.chapter(bookId: bookID, itemId: nextItemID)
        if loaded == nil, let client {
            if let fetched = try? await client.fanqieChapter(bookId: bookID, itemId: nextItemID) {
                loaded = fetched
                if !fetched.paragraphs.isEmpty {
                    await OfflineBookCache.shared.saveChapter(fetched)
                }
            }
        }
        guard let next = loaded else {
            AudioSessionCoordinator.shared.activate(.idle)
            showToast("下一章加载失败，已停止朗读")
            return
        }
        activeTTSBookID = next.bookId.isEmpty ? bookID : next.bookId
        activeTTSChapter = next
        activeReaderSyncedChapter = next
        if let client {
            try? await client.saveFanqieProgress(CoreReadProgress(
                bookId: activeTTSBookID,
                itemId: next.itemId,
                paragraph: 0
            ))
        }
        ttsEngine.start(
            paragraphs: next.paragraphs,
            fromParagraph: 0,
            settings: preferences.reader,
            client: client,
            bookId: activeTTSBookID,
            itemId: next.itemId,
            chapterTitle: next.title
        )
        let prefetchCount = preferences.reader.prefetchChapterCount
        if prefetchCount > 0 {
            let bookCard = CoreMediaCard(source: "fanqie", id: activeTTSBookID, title: next.bookTitle)
            prefetchFanqieChapters(book: bookCard, currentChapter: next, toc: [], count: prefetchCount)
        }
    }

    // MARK: - Playback orchestration (strict decoder & audio isolation)

    /// Opens a media card in the right native stage:
    /// - Fanqie -> Reader (tears down video decoder)
    /// - Ximalaya -> Audio player (tears down video decoder)
    /// - Bilibili / YouTube / Hongguo -> Video player (auto-pauses Ximalaya & TTS)
    public func openCardForPlayback(
        _ card: CoreMediaCard,
        episodeIndex: Int = 0,
        episodeId: String = "",
        routeId: String = "",
        quality: String = ""
    ) async {
        if card.isReservationOnly {
            showToast("这部短剧还未上线")
            return
        }
        guard let mode = card.appleMode else { return }
        switch mode {
        case .fanqie:
            detachVideo()
            activeReaderInitialItemID = episodeId
            activeReaderCard = card
            HandoffCoordinator.shared.publish(HandoffPayload(
                kind: .read, source: mode.rawValue, id: card.id, title: card.title
            ))
        case .ximalaya:
            detachVideo()
            ttsEngine.stop()
            await playXimalaya(card: card, episodeIndex: episodeIndex, episodeId: episodeId)
        case .bili, .youtube, .hongguo:
            // Auto-pause background audio/TTS before starting video (zero mixed audio).
            audioEngine.pause()
            ttsEngine.stop()
            await playVideo(card: card, episodeIndex: episodeIndex, episodeId: episodeId, routeId: routeId, quality: quality)
        }
    }

    public func playVideo(
        card: CoreMediaCard,
        episodeIndex: Int = 0,
        episodeId: String = "",
        routeId: String = "",
        quality: String = "",
        audioTrack: String = "",
        replacingSessionID: String? = nil,
        recovering: Bool = false,
        autoAdvancing: Bool = false
    ) async {
        guard let client else {
            isAutoAdvancingVideo = false
            return
        }
        if let replacingSessionID, videoEngine.session?.sessionId != replacingSessionID { return }
        let expiration = videoEngine.countdown.expiration
        invalidatePlaybackRequests()
        let requestID = playbackRequestID
        isAutoAdvancingVideo = autoAdvancing
        if !autoAdvancing {
            lastAutoAdvancedSessionID = ""
        }
        automaticVideoQuality = false
        if !recovering { recoveryAttempts.removeAll() }
        let previousSession = videoEngine.session
        // Snapshot at commit, after resolving the new source. Never wait for an
        // old progress upload before handing the screen to its replacement.
        func commitPosition(for session: CorePlaySession) -> Int? {
            let position = Int(videoEngine.currentTimeSec.rounded())
            let duration = Int(videoEngine.durationSec)
            if let previousSession, previousSession.sessionId != session.sessionId {
                Task {
                    await flushAndCloseSession(previousSession, pos: position, dur: duration, closeSession: true)
                }
            }
            guard replacingSessionID != nil, previousSession?.source == session.source,
                  previousSession?.id == session.id, previousSession?.currentEpisodeIndex == session.currentEpisodeIndex
            else { return nil }
            return position
        }
        audioEngine.pause()
        ttsEngine.stop()

        // Check offline completed download first for zero-network playback.
        if quality.isEmpty, audioTrack.isEmpty, let completed = downloads.first(where: {
            $0.source == card.source && $0.mediaId == card.id && $0.episodeIndex == episodeIndex && $0.phase == .completed &&
            (episodeId.isEmpty || $0.episodeId.isEmpty || $0.episodeId == episodeId)
        }), let offlineURL = completed.offlinePlaybackURL(resolve: { client.tokenizedURL($0) }) {
            guard requestID == playbackRequestID, !Task.isCancelled, !videoEngine.countdown.expireIfDue() else {
                if requestID == playbackRequestID { isAutoAdvancingVideo = false }
                return
            }
            var offlineSession = CorePlaySession(
                sessionId: "offline-\(completed.jobId)",
                source: card.source,
                id: card.id,
                title: card.title,
                subtitle: completed.subtitle,
                author: card.author,
                cover: card.cover,
                streamUrl: offlineURL.absoluteString,
                streamType: completed.streamType
            )
            offlineSession.currentEpisodeIndex = episodeIndex
            var episode = CoreEpisode(index: episodeIndex, id: completed.episodeId)
            episode.ref = Int64(completed.episodeId) ?? 0
            offlineSession.episodes = [episode]
            let historyCard = history.first { $0.source == card.source && $0.id == card.id }
            offlineSession.resumePositionSec = OfflineProgress.start(for: offlineSession, history: historyCard)
            if autoAdvancing {
                lastAutoAdvancedSessionID = offlineSession.sessionId
            }
            let resumeAtSec = commitPosition(for: offlineSession)
            activeVideoSession = offlineSession
            await videoEngine.load(
                session: offlineSession,
                client: client,
                defaultSpeed: preferences.defaultPlaybackSpeed,
                preferBilingualSubtitles: preferences.youtubeBilingualSubtitles,
                enableBiliSubtitles: preferences.biliSubtitlesEnabled,
                offlineURL: offlineURL,
                overrideStartAtSec: resumeAtSec
            )
            if requestID == playbackRequestID {
                isAutoAdvancingVideo = false
            }
            return
        }

        do {
            let req = CorePlayRequest(
                source: card.source,
                id: card.id,
                routeId: routeId,
                episodeIndex: episodeIndex,
                episodeId: episodeId,
                quality: quality,
                audioQuality: coreSettings.biliAudioQuality,
                audioTrack: audioTrack,
                extra: card.extra
            )
            let session = try await client.play(request: req)
            guard requestID == playbackRequestID, !Task.isCancelled,
                  expiration == videoEngine.countdown.expiration, !videoEngine.countdown.expireIfDue() else {
                if requestID == playbackRequestID { isAutoAdvancingVideo = false }
                try? await client.closePlay(sessionId: session.sessionId)
                return
            }
            if recovering, let actual = session.qualities.first(where: \.active) {
                showToast("播放中断，已切换到 " + actual.label)
            } else if !quality.isEmpty, let actual = session.qualities.first(where: \.active), actual.id != quality {
                showToast("所选画质不可用，当前播放 " + actual.label)
            }
            let resumeAtSec = commitPosition(for: session)
            automaticVideoQuality = quality.isEmpty || recovering
            if autoAdvancing {
                lastAutoAdvancedSessionID = session.sessionId
            }
            activeVideoSession = session
            await videoEngine.load(
                session: session,
                client: client,
                defaultSpeed: preferences.defaultPlaybackSpeed,
                preferBilingualSubtitles: preferences.youtubeBilingualSubtitles,
                enableBiliSubtitles: preferences.biliSubtitlesEnabled,
                overrideStartAtSec: resumeAtSec
            )
            guard requestID == playbackRequestID else { return }
            isAutoAdvancingVideo = false
            HandoffCoordinator.shared.publish(HandoffPayload(
                kind: .watch,
                source: session.source,
                id: session.id,
                title: session.title,
                episodeIndex: session.currentEpisodeIndex,
                positionSec: resumeAtSec ?? session.resumePositionSec
            ))
        } catch {
            guard requestID == playbackRequestID, !Task.isCancelled else { return }
            isAutoAdvancingVideo = false

            // The lower rendition can fail before a new AVPlayerItem even exists.
            if recovering, let previousSession, previousSession.sessionId == activeVideoSession?.sessionId,
               videoEngine.useYouTubePlayer(sessionID: previousSession.sessionId) { return }

            showToast(error.localizedDescription)
        }
    }

    public func stepVideoEpisode(delta: Int) async {
        guard let session = videoEngine.session, session.episodes.count > 1 else { return }
        let currentPos = session.episodes.firstIndex(where: { $0.index == session.currentEpisodeIndex }) ?? 0
        guard let nextPos = VideoPlaybackEngine.stepEpisodePosition(
            currentPos: currentPos,
            totalCount: session.episodes.count,
            delta: delta
        ) else {
            showToast(delta < 0 ? "已经是第一集" : "已经是最后一集")
            return
        }
        let target = session.episodes[nextPos]
        await playVideo(card: session.asCard, episodeIndex: target.index, episodeId: target.id)
    }

    public func togglePlayerSidePane() {
        playerSidePaneToggleNonce &+= 1
    }

    /// Only automatic playback steps down. Never silently override a manual choice.
    public func recoverYouTubeIfNeeded(_ session: CorePlaySession) async {
        guard automaticVideoQuality, session.sessionId == activeVideoSession?.sessionId,
              session.source == "youtube", !session.isLive, videoEngine.errorMessage != nil else { return }
        automaticVideoQuality = false
        guard recoveryAttempts.count < (session.streamType == "webm-vp9" ? 3 : 1),
              let quality = session.lowerYouTubeQuality(excluding: recoveryAttempts) else {
            videoEngine.useYouTubePlayer(sessionID: session.sessionId)
            return
        }
        recoveryAttempts.insert(quality)
        await playVideo(card: session.asCard, episodeIndex: session.currentEpisodeIndex, quality: quality,
                        audioTrack: session.audioTracks.first(where: \.active)?.id ?? "",
                        replacingSessionID: session.sessionId, recovering: true)
    }

    private func detachVideo() {
        invalidatePlaybackRequests()
        let old = videoEngine.session
        let position = Int(videoEngine.currentTimeSec)
        let duration = Int(videoEngine.durationSec)
        isAutoAdvancingVideo = false
        lastAutoAdvancedSessionID = ""
        videoEngine.teardown()
        activeVideoSession = nil
        HandoffCoordinator.shared.clear()
        Task { await flushAndCloseSession(old, pos: position, dur: duration, closeSession: true) }
    }

    public func closeVideoPlayer() async {
        invalidatePlaybackRequests()
        isAutoAdvancingVideo = false
        lastAutoAdvancedSessionID = ""
        let session = videoEngine.session
        let pos = Int(videoEngine.currentTimeSec)
        let dur = Int(videoEngine.durationSec)
        videoEngine.teardown()
        activeVideoSession = nil
        HandoffCoordinator.shared.clear()

        await flushAndCloseSession(session, pos: pos, dur: dur, closeSession: true)
        await refreshHistory()
    }

    public func playXimalaya(card: CoreMediaCard, episodeIndex: Int = 0, episodeId: String = "") async {
        guard let client else { return }
        invalidatePlaybackRequests()
        let requestID = playbackRequestID
        let previousSession = audioEngine.session
        let expiration = audioEngine.countdown.expiration
        do {
            let req = CorePlayRequest(
                source: AppleMode.ximalaya.rawValue,
                id: card.id,
                episodeIndex: episodeIndex,
                episodeId: episodeId,
                extra: card.extra
            )
            let session = try await client.play(request: req)
            guard requestID == playbackRequestID, !Task.isCancelled,
                  expiration == audioEngine.countdown.expiration, !audioEngine.countdown.expireIfDue() else {
                try? await client.closePlay(sessionId: session.sessionId)
                return
            }
            if previousSession?.sessionId != session.sessionId {
                let previousPos = Int(audioEngine.currentTimeSec)
                let previousDur = Int(audioEngine.durationSec)
                Task { [weak self] in
                    await self?.flushAndCloseSession(previousSession, pos: previousPos, dur: previousDur, closeSession: true)
                }
            }
            let rule = preferences.ximalayaAlbumRules[card.id] ?? AlbumAudioRule()
            await audioEngine.load(session: session, client: client, albumRule: rule)
            guard requestID == playbackRequestID else { return }
            HandoffCoordinator.shared.publish(HandoffPayload(
                kind: .listen,
                source: AppleMode.ximalaya.rawValue,
                id: card.id,
                title: session.title,
                episodeIndex: session.currentEpisodeIndex,
                positionSec: session.resumePositionSec
            ))
        } catch {
            if requestID == playbackRequestID && !Task.isCancelled { showToast(error.localizedDescription) }
        }
    }

    public func reportVideoProgress(flush: Bool, closeSession: Bool) async {
        await flushAndCloseSession(
            videoEngine.session,
            pos: Int(videoEngine.currentTimeSec),
            dur: Int(videoEngine.durationSec),
            closeSession: closeSession,
            flush: flush
        )
    }

    public func closeAudioPlayer() {
        invalidatePlaybackRequests()
        // stop() clears the session and time. Capture both before dismissing the bar.
        guard let session = audioEngine.session else { return }
        let position = Int(audioEngine.currentTimeSec)
        let duration = Int(audioEngine.durationSec)
        audioEngine.stop()
        Task {
            await flushAndCloseSession(session, pos: position, dur: duration, closeSession: true)
            await refreshHistory()
        }
    }

    public func reportAudioProgress(flush: Bool, closeSession: Bool) async {
        await flushAndCloseSession(
            audioEngine.session,
            pos: Int(audioEngine.currentTimeSec),
            dur: Int(audioEngine.durationSec),
            closeSession: closeSession,
            flush: flush
        )
    }

    private func flushAndCloseSession(
        _ session: CorePlaySession?,
        pos: Int,
        dur: Int,
        closeSession: Bool,
        flush: Bool = true
    ) async {
        guard let client, let session, !session.sessionId.isEmpty else { return }
        let offline = session.sessionId.hasPrefix("offline-")
        if offline {
            guard pos > 0 else { return }
            OfflineProgress.save(session, position: pos, duration: dur)
        }
        let currentEp = session.episodes.first { $0.index == session.currentEpisodeIndex }
            ?? (session.episodes.indices.contains(session.currentEpisodeIndex) ? session.episodes[session.currentEpisodeIndex] : nil)
        var report = CoreProgressReport(
            sessionId: session.sessionId,
            source: session.source,
            id: session.id,
            episodeIndex: session.currentEpisodeIndex,
            episodeId: currentEp?.id ?? "",
            ref: currentEp?.ref ?? 0,
            positionSec: max(0, pos),
            durationSec: max(0, dur),
            finished: CorePlaySession.didFinish(source: session.source, position: pos, duration: dur),
            flush: flush,
            card: session.asCard
        )
        if offline { report.localOnly = true }
        // A slow periodic write must not overtake the final position or close.
        let id = session.sessionId
        let previous = progressWrites[id]
        let write = Task {
            await previous?.value
            try? await client.reportProgress(report)
            if closeSession && !offline {
                try? await client.closePlay(sessionId: id)
            }
        }
        progressWrites[id] = write
        await write.value
        if progressWrites[id] == write { progressWrites[id] = nil }
    }

    public func updateXimalayaAlbumRule(albumID: String, rule: AlbumAudioRule) {
        preferences.ximalayaAlbumRules[albumID] = rule
        if audioEngine.session?.id == albumID {
            audioEngine.setRate(rule.playbackRate)
        }
    }

    /// Jumps directly from a Hongguo drama to its associated Fanqie original novel in the native reader.
    public func openFanqieOriginalNovel(bookId: String, title: String) {
        detachVideo()
        activeReaderInitialItemID = ""
        activeReaderCard = CoreMediaCard(source: AppleMode.fanqie.rawValue, id: bookId, title: title)
    }

    // MARK: - Downloads & Offline Fanqie Cache

    public func refreshDownloads() async {
        guard let client else { return }
        if let items = try? await client.downloads() {
            downloads = items
        }
        offlineBooks = await OfflineBookCache.shared.listBooks()
    }

    public func enqueueBiliDownload(card: CoreMediaCard, episode: CoreEpisode, quality: String = "") async {
        guard let client else { return }
        do {
            let req = CoreDownloadRequest(
                source: card.source,
                id: card.id,
                title: card.title,
                subtitle: episode.title,
                author: card.author,
                cover: card.cover,
                aspect: card.aspect,
                episodeIndex: episode.index,
                episodeId: episode.id,
                quality: quality.isEmpty ? preferences.preferredBiliDownloadQuality : quality
            )
            let item = try await client.enqueueDownload(req)
            upsertDownload(item)
            showToast("已加入离线下载：\(episode.title.isEmpty ? card.title : episode.title)")
        } catch {
            showToast(error.localizedDescription)
        }
    }

    public func cacheFanqieChapters(book: CoreMediaCard, chapters: [CoreEpisode], startIndex: Int, count: Int?) async {
        guard let client else { return }
        let slice: ArraySlice<CoreEpisode>
        if let count {
            let end = min(chapters.count, max(0, startIndex) + count)
            slice = chapters[min(startIndex, chapters.count)..<end]
        } else {
            slice = chapters[min(startIndex, chapters.count)...]
        }
        guard !slice.isEmpty else { return }
        showToast("开始缓存 \(slice.count) 章到本地…")
        var cachedCount = 0
        var added = 0
        var lastTitle = book.title
        var lastTotal = chapters.count
        for ep in slice {
            if Task.isCancelled { break }
            if let existing = await OfflineBookCache.shared.chapter(bookId: book.id, itemId: ep.id), !existing.paragraphs.isEmpty {
                cachedCount += 1
                continue
            }
            if let ch = try? await client.fanqieChapter(bookId: book.id, itemId: ep.id), !ch.paragraphs.isEmpty {
                guard await OfflineBookCache.shared.saveChapter(ch, author: book.author, cover: book.cover, deferMeta: true) else { continue }
                if !ch.bookTitle.isEmpty { lastTitle = ch.bookTitle }
                lastTotal = max(lastTotal, ch.total)
                added += 1
                cachedCount += 1
            }
        }
        var indexed = true
        if cachedCount > 0 {
            indexed = await OfflineBookCache.shared.refreshMeta(bookId: book.id, title: lastTitle, author: book.author, cover: book.cover, totalChapters: lastTotal)
        }
        offlineBooks = await OfflineBookCache.shared.listBooks()
        guard !Task.isCancelled else { return }
        guard indexed else { showToast("章节已保存，索引写入失败，请检查存储空间"); return }
        showToast("《\(book.title)》新增 \(added) 章，已有 \(cachedCount - added) 章，失败 \(slice.count - cachedCount) 章")
    }

    /// Resolves the next `count` chapter IDs after `currentChapter` using `toc` when available,
    /// falling back to `currentChapter.nextId`.
    public nonisolated static func upcomingFanqieChapterIDs(
        currentItemID: String,
        nextItemID: String,
        toc: [CoreEpisode],
        count: Int
    ) -> [String] {
        guard count > 0 else { return [] }
        if !toc.isEmpty, let pos = toc.firstIndex(where: { $0.id == currentItemID }) {
            let start = pos + 1
            guard start < toc.count else { return [] }
            let end = min(toc.count, start + count)
            return toc[start..<end].map(\.id).filter { !$0.isEmpty }
        }
        return nextItemID.isEmpty ? [] : [nextItemID]
    }

    public func cancelFanqiePrefetch() {
        fanqiePrefetchTask?.cancel()
        fanqiePrefetchTask = nil
    }

    /// Silently pre-caches up to `count` upcoming Fanqie chapters in the background,
    /// skipping chapters already present in `OfflineBookCache`.
    public func prefetchFanqieChapters(
        book: CoreMediaCard,
        currentChapter: CoreReadChapter,
        toc: [CoreEpisode],
        count: Int,
        onChapterCached: (@MainActor (String) -> Void)? = nil
    ) {
        fanqiePrefetchTask?.cancel()
        fanqiePrefetchTask = nil
        guard count > 0, let client else { return }
        let bookID = currentChapter.bookId.isEmpty ? book.id : currentChapter.bookId
        guard !bookID.isEmpty else { return }
        let plannedIDs = Self.upcomingFanqieChapterIDs(
            currentItemID: currentChapter.itemId,
            nextItemID: currentChapter.nextId,
            toc: toc,
            count: count
        )
        guard !plannedIDs.isEmpty else { return }

        let useTOC = !toc.isEmpty && toc.contains(where: { $0.id == currentChapter.itemId })
        fanqiePrefetchTask = Task { [weak self] in
            var added = 0
            var lastTitle = currentChapter.bookTitle.isEmpty ? book.title : currentChapter.bookTitle
            var lastTotal = max(toc.count, currentChapter.total)

            if useTOC {
                for itemID in plannedIDs {
                    guard !Task.isCancelled else { break }
                    if let existing = await OfflineBookCache.shared.chapter(bookId: bookID, itemId: itemID),
                       !existing.paragraphs.isEmpty {
                        continue
                    }
                    if let fetched = try? await client.fanqieChapter(bookId: bookID, itemId: itemID),
                       !fetched.paragraphs.isEmpty {
                        if await OfflineBookCache.shared.saveChapter(
                            fetched,
                            author: book.author,
                            cover: book.cover,
                            deferMeta: true
                        ) {
                            if !fetched.bookTitle.isEmpty { lastTitle = fetched.bookTitle }
                            lastTotal = max(lastTotal, fetched.total)
                            added += 1
                            onChapterCached?(itemID)
                        }
                    }
                    try? await Task.sleep(for: .milliseconds(120))
                }
            } else {
                // Follow nextId links when TOC hasn't loaded yet (e.g. background TTS continuation).
                var nextID = currentChapter.nextId
                var remaining = count
                var visited: Set<String> = [currentChapter.itemId]
                while remaining > 0, !nextID.isEmpty, !visited.contains(nextID), !Task.isCancelled {
                    visited.insert(nextID)
                    remaining -= 1
                    if let existing = await OfflineBookCache.shared.chapter(bookId: bookID, itemId: nextID),
                       !existing.paragraphs.isEmpty {
                        nextID = existing.nextId
                        continue
                    }
                    guard let fetched = try? await client.fanqieChapter(bookId: bookID, itemId: nextID),
                          !fetched.paragraphs.isEmpty else { break }
                    if await OfflineBookCache.shared.saveChapter(
                        fetched,
                        author: book.author,
                        cover: book.cover,
                        deferMeta: true
                    ) {
                        if !fetched.bookTitle.isEmpty { lastTitle = fetched.bookTitle }
                        lastTotal = max(lastTotal, fetched.total)
                        added += 1
                        onChapterCached?(nextID)
                    }
                    nextID = fetched.nextId
                    try? await Task.sleep(for: .milliseconds(120))
                }
            }

            guard added > 0 else { return }
            _ = await OfflineBookCache.shared.refreshMeta(
                bookId: bookID,
                title: lastTitle,
                author: book.author,
                cover: book.cover,
                totalChapters: lastTotal
            )
            guard let self, !Task.isCancelled else { return }
            self.offlineBooks = await OfflineBookCache.shared.listBooks()
        }
    }

    // MARK: - WebDAV Sync & Auth

    public func setAdaptiveCache(_ enabled: Bool) async {
        guard let client else { return }
        do {
            let updated = try await client.updateSettings(["adaptiveCache": .bool(enabled)])
            if self.client === client { coreSettings = updated }
        } catch { showToast(error.localizedDescription) }
    }

    public func setCacheLimit(_ size: Int) async {
        guard let client, (256...8192).contains(size) else { return }
        do {
            let updated = try await client.updateSettings(["cacheMiB": .int(size)])
            if self.client === client { coreSettings = updated }
        } catch { showToast(error.localizedDescription) }
    }

    public func refreshAuthAndSettings() async {
        guard let client else { return }
        async let a = try? client.authStatus()
        async let s = try? client.settings()
        async let w = try? client.webdav()
        if let loadedAuth = await a { authStatus = loadedAuth }
        if let loadedSettings = await s { coreSettings = loadedSettings }
        if let loadedDAV = await w { webdavView = loadedDAV }
    }

    public func syncWebDAVNow(upload: Bool) async {
        guard let client else { return }
        do {
            if upload {
                let revision = accountRevision
                let res = try await client.uploadWebDAV()
                if accountRevision == revision { accountRevision = nil }
                lastWebDAVUploadAt = Date()
                lastSyncNotice = "已加密上传 \(res.logins) 份登录与同步数据"
            } else {
                let res = try await client.restoreWebDAV()
                lastSyncNotice = "已从云端拉取 \(res.logins) 份登录数据"
                await refreshAuthAndSettings()
                await refreshHistory()
            }
            showToast(lastSyncNotice)
        } catch {
            showToast(error.localizedDescription)
        }
    }

    private func silentWebDAVRestoreIfConfigured() async {
        guard let client, !webdavView.url.isEmpty, webdavView.passwordSet, webdavView.passphraseSet else { return }
        if let res = try? await client.restoreWebDAV() {
            lastSyncNotice = "启动静默同步完成（\(res.logins) 份）"
            await refreshAuthAndSettings()
            await refreshHistory()
        }
    }

    private func silentWebDAVUploadIfConfigured(force: Bool = false) async {
        guard let client, !webdavView.url.isEmpty, webdavView.passwordSet, webdavView.passphraseSet else { return }
        guard let revision = accountRevision, !uploadingAccounts,
              force || Date().timeIntervalSince(lastWebDAVUploadAt) >= 300 else { return }
        uploadingAccounts = true
        defer { uploadingAccounts = false }
        if (try? await client.uploadWebDAV()) != nil {
            if accountRevision == revision { accountRevision = nil }
            lastWebDAVUploadAt = Date()
        }
    }

    // MARK: - Helpers

    public func showToast(_ message: String) {
        toastMessage = message
        toastTask?.cancel()
        toastTask = Task { [weak self] in
            try? await Task.sleep(for: .seconds(3))
            guard !Task.isCancelled else { return }
            self?.toastMessage = nil
        }
    }

    public func handleHandoff(_ activity: NSUserActivity) async {
        guard let payload = HandoffCoordinator.parse(activity) else { return }
        guard client != nil else {
            pendingHandoffPayload = payload
            return
        }
        let card = CoreMediaCard(source: payload.source, id: payload.id, title: payload.title)
        await openCardForPlayback(card, episodeIndex: payload.episodeIndex)
    }

    /// Handles zero-App-Groups Live Activity & Handoff deep links (`mydouyin://...`).
    public func handleDeepLink(_ url: URL) async {
        guard url.scheme?.lowercased() == "mydouyin" else { return }
        let host = url.host?.lowercased() ?? ""
        let path = url.path.lowercased()
        if host == "play" && client == nil {
            pendingDeepLinkURL = url
            return
        }
        switch host {
        case "audio":
            if path.contains("toggle") {
                if audioEngine.hasActiveSession {
                    audioEngine.togglePlayPause()
                } else if ttsEngine.isSpeaking {
                    ttsEngine.togglePause()
                }
            } else {
                if audioEngine.hasActiveSession {
                    activeAudioExpanded = true
                }
            }
        case "downloads":
            showDownloadsDestination = true
        case "play":
            if let comps = URLComponents(url: url, resolvingAgainstBaseURL: false),
               let source = comps.queryItems?.first(where: { $0.name == "source" })?.value,
               let id = comps.queryItems?.first(where: { $0.name == "id" })?.value,
               !source.isEmpty, !id.isEmpty {
                let ep = Int(comps.queryItems?.first(where: { $0.name == "ep" })?.value ?? "0") ?? 0
                let title = comps.queryItems?.first(where: { $0.name == "title" })?.value ?? ""
                let card = CoreMediaCard(source: source, id: id, title: title)
                await openCardForPlayback(card, episodeIndex: ep)
            }
        default:
            break
        }
    }

    private func savePreferences() {
        if let data = try? CoreJSON.encoder().encode(preferences) {
            UserDefaults.standard.set(data, forKey: Self.preferencesKey)
        }
    }

    private func upsertDownload(_ item: CoreDownloadItem) {
        if let idx = downloads.firstIndex(where: { $0.jobId == item.jobId }) {
            downloads[idx] = item
        } else {
            downloads.insert(item, at: 0)
        }
        syncDownloadLiveActivity(latest: item)
    }

    private func syncDownloadLiveActivity(latest: CoreDownloadItem) {
        let active = downloads.filter { $0.phase == .active }
        if let first = active.first {
            let pct = Int(round(first.progress * 100))
            LiveActivityBridge.shared.updateDownload(
                title: first.title.isEmpty ? "离线下载" : first.title,
                activeCount: active.count,
                progress: first.progress,
                trailingText: "\(pct)%"
            )
        } else if latest.phase == .completed {
            LiveActivityBridge.shared.endDownload(completedTitle: latest.title)
        } else {
            LiveActivityBridge.shared.endDownload(completedTitle: nil)
        }
    }

    private func startEventStream(client: CoreClient) {
        eventTask?.cancel()
        eventTask = Task { [weak self] in
            var backoffSec: UInt64 = 2
            while !Task.isCancelled {
                guard let ws = try? client.eventsWebSocket() else {
                    try? await Task.sleep(for: .seconds(backoffSec))
                    backoffSec = min(backoffSec * 2, 15)
                    continue
                }
                while !Task.isCancelled {
                    do {
                        let message = try await ws.receive()
                        backoffSec = 2
                        let data: Data?
                        switch message {
                        case .string(let s): data = Data(s.utf8)
                        case .data(let d): data = d
                        @unknown default: data = nil
                        }
                        guard let data, let event = try? CoreJSON.decoder().decode(CoreEvent.self, from: data) else {
                            continue
                        }
                        await self?.handleCoreEvent(event)
                    } catch {
                        break
                    }
                }
                ws.cancel(with: .goingAway, reason: nil)
                guard !Task.isCancelled else { break }
                try? await Task.sleep(for: .seconds(backoffSec))
                backoffSec = min(backoffSec * 2, 15)
            }
        }
    }

    private func handleCoreEvent(_ event: CoreEvent) async {
        switch event.type {
        case "hongguo.preview":
            let channel = event.payload["channel"]?.stringValue ?? "discover"
            guard ["discover", "recommend", "live_action", "comic"].contains(channel) else { return }
            let key = feedKey(mode: .hongguo, channel: channel)
            guard let id = event.payload["requestId"]?.stringValue, feedRequests[key]?.id.uuidString == id,
                  feedByModeChannel[key] == nil,
                  let data = try? CoreJSON.encoder().encode(event.payload),
                  let page = try? CoreJSON.decoder().decode(CoreFeedPage.self, from: data),
                  !page.items.isEmpty, !page.hasMore, page.nextCursor.isEmpty else { return }
            if let previous = feedPreviews[key] {
                guard event.payload["stage"]?.stringValue == "tab",
                      page.extendsHongguoPreview(previous) else { return }
            }
            feedPreviews[key] = page
            touchFeedLRU(key)
        case CoreEvent.downloadUpdated:
            if let data = try? CoreJSON.encoder().encode(event.payload),
               let item = try? CoreJSON.decoder().decode(CoreDownloadItem.self, from: data) {
                upsertDownload(item)
            }
        case CoreEvent.authUpdated:
            if let raw = event.payload["mode"]?.stringValue, let mode = AppleMode(rawValue: raw) {
                for key in Set(feedLRUOrder).union(feedRequests.keys) where key.hasPrefix(raw + "::") {
                    evictFeed(key)
                }
                recommendationRevision[mode] = UUID()
            }
            accountRevision = UUID()
            await refreshAuthAndSettings()
        case CoreEvent.toast:
            if let msg = event.payload["message"]?.stringValue, !msg.isEmpty {
                showToast(msg)
            }
        default:
            break
        }
    }

    private func wireEngineCallbacks() {
        videoEngine.onEpisodeFinished = { [weak self] in
            guard let self, let session = self.videoEngine.session else { return }
            let nextIdx = session.currentEpisodeIndex + 1
            if nextIdx < session.episodes.count {
                self.isAutoAdvancingVideo = true
                let nextEp = session.episodes[nextIdx]
                Task {
                    await self.playVideo(
                        card: session.asCard,
                        episodeIndex: nextEp.index,
                        episodeId: nextEp.id,
                        autoAdvancing: true
                    )
                }
            } else if let nextCard = session.nextCard {
                // Hongguo automatic next-season seamless playback!
                self.isAutoAdvancingVideo = true
                self.showToast("即将连播：\(nextCard.title)")
                Task {
                    await self.playVideo(card: nextCard, episodeIndex: 0, autoAdvancing: true)
                }
            }
        }

        audioEngine.onNextTrackRequested = { [weak self] in
            guard let self, let session = self.audioEngine.session else { return }
            let nextIdx = session.currentEpisodeIndex + 1
            if nextIdx < session.episodes.count {
                let nextEp = session.episodes[nextIdx]
                Task {
                    await self.playXimalaya(card: session.asCard, episodeIndex: nextEp.index, episodeId: nextEp.id)
                }
            }
        }

        audioEngine.onPreviousTrackRequested = { [weak self] in
            guard let self, let session = self.audioEngine.session else { return }
            let prevIdx = session.currentEpisodeIndex - 1
            if prevIdx >= 0 && prevIdx < session.episodes.count {
                let prevEp = session.episodes[prevIdx]
                Task {
                    await self.playXimalaya(card: session.asCard, episodeIndex: prevEp.index, episodeId: prevEp.id)
                }
            }
        }

        videoEngine.onPeriodicProgress = { [weak self] in
            guard let self else { return }
            Task { @MainActor [weak self] in
                await self?.reportVideoProgress(flush: false, closeSession: false)
            }
        }

        audioEngine.onPeriodicProgress = { [weak self] in
            guard let self else { return }
            Task { @MainActor [weak self] in
                await self?.reportAudioProgress(flush: false, closeSession: false)
            }
        }

        audioEngine.onPauseProgressFlush = { [weak self] in
            guard let self else { return }
            Task { @MainActor [weak self] in
                await self?.reportAudioProgress(flush: true, closeSession: false)
                await self?.refreshHistory()
            }
        }

        ttsEngine.onChapterFinished = { [weak self] in
            guard let self else { return }
            Task { @MainActor [weak self] in
                await self?.advanceFanqieTTSChapter()
            }
        }

        // Unified AudioSessionCoordinator & MPRemoteCommandCenter routing across Video / Ximalaya / TTS.
        AudioSessionCoordinator.shared.onPauseRequested = { [weak self] in
            guard let self else { return }
            if self.videoEngine.isPlaying { self.videoEngine.pause() }
            if self.audioEngine.isPlaying { self.audioEngine.pause() }
            if self.ttsEngine.isSpeaking && !self.ttsEngine.isPaused { self.ttsEngine.pause() }
        }
        AudioSessionCoordinator.shared.onResumeAfterInterruption = { [weak self] in
            guard let self else { return }
            if self.activeVideoSession != nil {
                self.videoEngine.play()
            } else if self.audioEngine.hasActiveSession {
                self.audioEngine.play()
            } else if self.ttsEngine.isSpeaking && self.ttsEngine.isPaused {
                self.ttsEngine.resume()
            }
        }

        installUnifiedRemoteCommands()
    }

    private func installUnifiedRemoteCommands() {
        let center = MPRemoteCommandCenter.shared()
        center.playCommand.addTarget { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                if self.activeVideoSession != nil {
                    self.videoEngine.play()
                } else if self.audioEngine.hasActiveSession {
                    self.audioEngine.play()
                } else if self.ttsEngine.isSpeaking {
                    self.ttsEngine.resume()
                }
            }
            return .success
        }
        center.pauseCommand.addTarget { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                if self.videoEngine.isPlaying {
                    self.videoEngine.pause()
                } else if self.audioEngine.isPlaying {
                    self.audioEngine.pause()
                } else if self.ttsEngine.isSpeaking {
                    self.ttsEngine.pause()
                }
            }
            return .success
        }
        center.togglePlayPauseCommand.addTarget { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                if self.activeVideoSession != nil {
                    self.videoEngine.togglePlayPause()
                } else if self.audioEngine.hasActiveSession {
                    self.audioEngine.togglePlayPause()
                } else if self.ttsEngine.isSpeaking {
                    self.ttsEngine.togglePause()
                }
            }
            return .success
        }
        center.skipBackwardCommand.preferredIntervals = [15]
        center.skipBackwardCommand.addTarget { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                if self.activeVideoSession != nil {
                    self.videoEngine.skip(by: -15)
                } else if self.audioEngine.hasActiveSession {
                    self.audioEngine.skip(by: -15)
                }
            }
            return .success
        }
        center.skipForwardCommand.preferredIntervals = [30]
        center.skipForwardCommand.addTarget { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                if self.activeVideoSession != nil {
                    self.videoEngine.skip(by: 30)
                } else if self.audioEngine.hasActiveSession {
                    self.audioEngine.skip(by: 30)
                }
            }
            return .success
        }
        center.nextTrackCommand.addTarget { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                if self.activeVideoSession != nil {
                    self.videoEngine.onEpisodeFinished?()
                } else if self.audioEngine.hasActiveSession {
                    self.audioEngine.onNextTrackRequested?()
                } else if self.ttsEngine.isSpeaking {
                    await self.advanceFanqieTTSChapter()
                }
            }
            return .success
        }
        center.previousTrackCommand.addTarget { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                if self.audioEngine.hasActiveSession {
                    self.audioEngine.onPreviousTrackRequested?()
                }
            }
            return .success
        }
    }
}

extension CoreFeedPage {
    func extendsHongguoPreview(_ previous: CoreFeedPage) -> Bool {
        previous.positionKey.isEmpty && !previous.items.isEmpty &&
            items.count > previous.items.count &&
            items.starts(with: previous.items, by: { $0.stableKey == $1.stableKey })
    }

    /// A scrolled recommendation stays stable until the user refreshes.
    /// Only the live result supplies pagination or updates existing metadata.
    public func preservingOrder(of preview: CoreFeedPage?, keepRows: Bool = false) -> CoreFeedPage {
        guard let preview else { return self }
        func ordered(_ items: [CoreMediaCard], _ old: [CoreMediaCard]) -> [CoreMediaCard] {
            guard !old.isEmpty else { return items }
            var ranks: [String: Int] = [:]
            for (index, item) in old.enumerated() { ranks[item.stableKey] = index }
            return items.sorted { (ranks[$0.stableKey] ?? Int.max) < (ranks[$1.stableKey] ?? Int.max) }
        }
        var updated = self
        if keepRows, !positionKey.isEmpty, positionKey == preview.positionKey {
            let fresh = Dictionary(items.map { ($0.stableKey, $0) }, uniquingKeysWith: { first, _ in first })
            var seen = Set<String>()
            updated.items = preview.items.compactMap {
                seen.insert($0.stableKey).inserted ? fresh[$0.stableKey] ?? $0 : nil
            }
            updated.items += items.filter { seen.insert($0.stableKey).inserted }
        } else {
            updated.items = ordered(items, preview.items)
        }
        for i in shelves.indices {
            if let old = preview.shelves.first(where: { $0.id == shelves[i].id }) {
                updated.shelves[i].items = ordered(shelves[i].items, old.items)
            }
        }
        return updated
    }
}
