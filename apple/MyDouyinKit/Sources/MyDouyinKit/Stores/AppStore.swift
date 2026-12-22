import Foundation
import MediaPlayer
import MyDouyinActivityShared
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
}

/// Per-feed observable state container so background warmup or pagination on one
/// platform/channel never triggers SwiftUI invalidation for another mounted channel.
@Observable
@MainActor
public final class FeedChannelState {
    public internal(set) var page: CoreFeedPage?
    public internal(set) var preview: CoreFeedPage?
    public internal(set) var isLoading: Bool = false
    public internal(set) var browseError: String?
    public internal(set) var loadMoreError: String?
    public internal(set) var filters: [String: String] = [:]
    public internal(set) var filterGroups: [CoreFilterGroup] = []
    public internal(set) var visit: UUID?
    public internal(set) var pausedForDuplicates: Bool = false

    public var displayPage: CoreFeedPage? { page ?? preview }

    public init() {}
}

/// Root @Observable application store shared across macOS 15+, iPadOS 18+, and iOS 18+.
///
/// Design invariants enforced here:
/// 1. Hub content loads locally. Optional catalog warmup never blocks bootstrap.
/// 2. Starting video playback automatically pauses Ximalaya audio & Fanqie TTS (zero mixed audio).
/// 3. Entering Fanqie reader or Ximalaya audio immediately tears down the video decoder pipeline.
/// 4. Background memory cleanup is limited to the same idle background visit.
@Observable
@MainActor
public final class AppStore {
    public private(set) var runtimeState: CoreRuntimeState = .stopped
    public private(set) var client: CoreClient?

    @ObservationIgnored private(set) var browseErrors: [String: String] = [:]
    @ObservationIgnored private(set) var loadMoreErrors: [String: String] = [:]
    @ObservationIgnored private var starting = false
    @ObservationIgnored private var checkingConnection = false

    // Hub (0-network local state)
    public private(set) var history: [CoreMediaCard] = []
    public private(set) var historyRevision: UInt64 = 0
    public private(set) var downloads: [CoreDownloadItem] = [] {
        didSet {
            let count = downloads.count { $0.phase == .active }
            if activeDownloadCount != count {
                activeDownloadCount = count
            }
        }
    }
    public private(set) var activeDownloadCount: Int = 0
    public private(set) var offlineBooks: [CachedBookSummary] = []

    // Mode browsing state (lazy per mode)
    public private(set) var channelsByMode: [AppleMode: [CoreChannelTab]] = [:]
    public private(set) var activeChannelByMode: [AppleMode: String] = [:]
    @ObservationIgnored private var feedStates: [String: FeedChannelState] = [:]
    @ObservationIgnored private(set) var activeFiltersByFeed: [String: [String: String]] = [:]
    @ObservationIgnored private(set) var feedByModeChannel: [String: CoreFeedPage] = [:]
    // A preview can be displayed, but never counts as a completed request or a pagination source.
    @ObservationIgnored private(set) var feedPreviews: [String: CoreFeedPage] = [:]
    public private(set) var recommendationRevision: [AppleMode: UUID] = [:]
    // Keep the controls available while a new filter has no results yet.
    @ObservationIgnored private(set) var filterGroupsByFeed: [String: [CoreFilterGroup]] = [:]
    @ObservationIgnored var feedNow: () -> Date = { Date() }
    @ObservationIgnored private var feedLoadedAt: [String: Date] = [:]
    @ObservationIgnored private var feedRequests: [String: (id: UUID, task: Task<Void, Never>, speculative: Bool)] = [:]
    // Detached heads are placeholders only. Their cursors may already be spent.
    private struct HeadKey: Hashable {
        let feed: String
        let filter: [String: String]
    }
    @ObservationIgnored private var heads: [(HeadKey, CoreFeedPage)] = []
    @ObservationIgnored private var protectedRequests: Set<UUID> = []
    @ObservationIgnored private(set) var feedVisits: [String: UUID] = [:]
    public private(set) var accountEpoch = UUID()
    public private(set) var subscriptionID = ""
    // Non-observable internal/test diagnostic derived from @ObservationIgnored feedRequests.
    // SwiftUI views MUST observe `feedState(for: key).isLoading` instead.
    var loadingFeedKeys: Set<String> { Set(feedRequests.keys) }

    public func feedState(for key: String) -> FeedChannelState {
        if let existing = feedStates[key] { return existing }
        let state = FeedChannelState()
        feedStates[key] = state
        return state
    }

    private func syncPausedForDuplicates(for key: String, state: FeedChannelState) {
        let paused = (state.page?.hasMore == true && lastPageSizes[key] == 0)
        if state.pausedForDuplicates != paused { state.pausedForDuplicates = paused }
    }

    private func setFeedPage(_ page: CoreFeedPage?, for key: String) {
        feedByModeChannel[key] = page
        if let page {
            let state = feedState(for: key)
            state.page = page
            syncPausedForDuplicates(for: key, state: state)
        } else if let state = feedStates[key] {
            if state.page != nil { state.page = nil }
            if state.pausedForDuplicates { state.pausedForDuplicates = false }
        }
    }

    private func setFeedPreview(_ preview: CoreFeedPage?, for key: String) {
        feedPreviews[key] = preview
        if let preview {
            feedState(for: key).preview = preview
        } else if let state = feedStates[key], state.preview != nil {
            state.preview = nil
        }
    }

    private func clearAllFeedPreviews() {
        for key in feedPreviews.keys {
            if let state = feedStates[key], state.preview != nil { state.preview = nil }
        }
        feedPreviews.removeAll()
    }

    private func setBrowseError(_ error: String?, for key: String) {
        browseErrors[key] = error
        if let error {
            let state = feedState(for: key)
            if state.browseError != error { state.browseError = error }
        } else if let state = feedStates[key], state.browseError != nil {
            state.browseError = nil
        }
    }

    private func clearAllBrowseErrors() {
        for key in browseErrors.keys {
            if let state = feedStates[key], state.browseError != nil { state.browseError = nil }
        }
        browseErrors.removeAll()
    }

    private func setLoadMoreError(_ error: String?, for key: String) {
        loadMoreErrors[key] = error
        if let error {
            let state = feedState(for: key)
            if state.loadMoreError != error { state.loadMoreError = error }
        } else if let state = feedStates[key], state.loadMoreError != nil {
            state.loadMoreError = nil
        }
    }

    private func setActiveFilters(_ filters: [String: String]?, for key: String) {
        activeFiltersByFeed[key] = filters
        let resolved = filters ?? [:]
        if !resolved.isEmpty {
            let state = feedState(for: key)
            if state.filters != resolved { state.filters = resolved }
        } else if let state = feedStates[key], !state.filters.isEmpty {
            state.filters = [:]
        }
    }

    private func setFilterGroups(_ groups: [CoreFilterGroup]?, for key: String) {
        filterGroupsByFeed[key] = groups
        let resolved = groups ?? []
        if !resolved.isEmpty {
            feedState(for: key).filterGroups = resolved
        } else if let state = feedStates[key], !state.filterGroups.isEmpty {
            state.filterGroups = []
        }
    }

    private func setFeedVisit(_ visit: UUID?, for key: String) {
        feedVisits[key] = visit
        if let visit {
            let state = feedState(for: key)
            if state.visit != visit { state.visit = visit }
        } else if let state = feedStates[key], state.visit != nil {
            state.visit = nil
        }
    }

    private func setLastPageSize(_ size: Int?, for key: String) {
        lastPageSizes[key] = size
        if let state = feedStates[key] {
            syncPausedForDuplicates(for: key, state: state)
        }
    }

    private func setFeedRequest(_ request: (id: UUID, task: Task<Void, Never>, speculative: Bool)?, for key: String) {
        let previous = feedRequests[key]
        feedRequests[key] = request
        if request != nil {
            let state = feedState(for: key)
            if !state.isLoading { state.isLoading = true }
        } else {
            if let state = feedStates[key], state.isLoading { state.isLoading = false }
            if previous != nil && !feedRequests.keys.contains(where: { launchRequests[$0] == nil }) {
                idleGate.wake()
            }
        }
    }

    private func cancelAndRemoveFeedRequest(for key: String) {
        guard let removed = feedRequests.removeValue(forKey: key) else { return }
        removed.task.cancel()
        if let state = feedStates[key], state.isLoading { state.isLoading = false }
        if !feedRequests.keys.contains(where: { launchRequests[$0] == nil }) {
            idleGate.wake()
        }
    }

    private func cancelAllFeedRequests() {
        let keys = Array(feedRequests.keys)
        for (_, req) in feedRequests { req.task.cancel() }
        feedRequests.removeAll()
        for key in keys {
            if let state = feedStates[key], state.isLoading { state.isLoading = false }
        }
        if !keys.isEmpty { idleGate.wake() }
    }

    // Fanqie TTS continuation state (survives dismissing FanqieReaderView)
    public private(set) var activeTTSBookID: String = ""
    public private(set) var activeTTSBookTitle: String = ""
    public private(set) var activeTTSChapter: CoreReadChapter?
    public private(set) var activeReaderSyncedChapter: CoreReadChapter?

    // Auth, Settings & WebDAV
    public private(set) var authStatus: CoreAuthStatus = CoreAuthStatus()
    public private(set) var coreSettings: CoreSettings = CoreSettings()
    public private(set) var webdavView: CoreWebDAVView = CoreWebDAVView()
    public private(set) var lastSyncNotice: String = ""

    // Local preferences (Reader, Danmaku, Playback, Album rules, macOS options)
    public var preferences: AppLocalPreferences {
        didSet {
            savePreferences()
            if oldValue.liveActivityEnabled != preferences.liveActivityEnabled {
                LiveActivityBridge.shared.isEnabled = preferences.liveActivityEnabled
            }
            if oldValue.pauseCatalogsOnLowData != preferences.pauseCatalogsOnLowData {
                updateCatalogNetwork(currentNetworkPolicy)
            }
            if !preferences.warmCatalogsOnLaunch { stopLaunchWarmup() }
            else if !oldValue.warmCatalogsOnLaunch { scheduleLaunchWarmup() }
        }
    }

    // Active media engines
    public let videoEngine = VideoPlaybackEngine()
    public let audioEngine = AudioPlaybackEngine()
    public let ttsEngine = DualEngineTTS()

    // Active full-screen presentations
    public var activeVideoSession: CorePlaySession?
    public private(set) var isAutoAdvancingVideo: Bool = false
    public private(set) var lastAutoAdvancedSessionID: String = ""
    @ObservationIgnored private var playbackRequestID = UUID()
    @ObservationIgnored private var ttsAdvanceTask: Task<Void, Never>?
    @ObservationIgnored private var ttsAdvanceGen: UInt64 = 0
    @ObservationIgnored private var progressWrites: [String: (ticket: UUID, write: Task<Void, Never>)] = [:]

    private func invalidatePlaybackRequests() {
        playbackRequestID = UUID()
        ttsAdvanceGen &+= 1
        ttsAdvanceTask?.cancel()
        ttsAdvanceTask = nil
        audioEngine.cancelPendingLoad()
    }
    @ObservationIgnored private var automaticVideoQuality = false
    @ObservationIgnored private var recoveryAttempts: Set<String> = []
    @ObservationIgnored private var preferencesSaveTask: Task<Void, Never>?
    public var activeReaderCard: CoreMediaCard? {
        didSet {
            if let old = oldValue, activeReaderCard == nil {
                invalidateDetailCache(source: old.source, id: old.id)
                reloadCoverBitmapsIfPurged()
                idleGate.wake()
                scheduleLaunchWarmup()
            }
        }
    }
    public var activeReaderInitialItemID: String = ""
    public var activeAudioExpanded: Bool = false
    public var showDownloadsDestination: Bool = false
    public var requestedDestination: AppDestination?
    public var requestedDestinationNonce: Int = 0
    public var playerSidePaneToggleNonce: Int = 0
    public var cacheClearedNonce: Int = 0
    /// Monotonic signal observed by mounted `AsyncCoverImage` views (O(1) vs O(N) NotificationCenter publishers).
    public private(set) var memoryPurgeGeneration: UInt64 = 0
    /// Monotonic signal triggering mounted `AsyncCoverImage` views to reload once visible after a purge.
    public private(set) var coverReloadGeneration: UInt64 = 0
    /// Monotonic signal triggering mounted browse views to reload once Settings closes after cache clear.
    public private(set) var feedReloadGeneration: UInt64 = 0
    @ObservationIgnored private var coversPurged = false
    @ObservationIgnored private var feedsClearedPendingReload = false
    @ObservationIgnored private var didEnterBackgroundSinceResume = false
    public var toastMessage: String?

    public func purgeCoverBitmaps() {
        coversPurged = true
        memoryPurgeGeneration &+= 1
    }

    /// Responds to OS memory pressure without purging & immediately re-decoding
    /// visible covers on-screen (which creates a decoding spike near Jetsam limits).
    public func handleMemoryPressure() async {
        evictInactiveFeeds()
        if inBackground || activeVideoSession != nil || activeReaderCard != nil {
            purgeCoverBitmaps()
        }
        await catalogImages.clearMemory()
    }

    public func reloadCoverBitmapsIfPurged() {
        guard !inBackground else { return }
        if coversPurged {
            coversPurged = false
            coverReloadGeneration &+= 1
        }
        if feedsClearedPendingReload {
            feedsClearedPendingReload = false
            feedReloadGeneration &+= 1
        }
    }

    public func requestDestination(_ destination: AppDestination) {
        requestedDestination = destination
        requestedDestinationNonce &+= 1
    }

    @ObservationIgnored private var eventTask: Task<Void, Never>?
    @ObservationIgnored private var eventTaskClientID: ObjectIdentifier?
    @ObservationIgnored private var backgroundTrimTask: Task<Void, Never>?
    @ObservationIgnored private var fanqiePrefetchTask: Task<Void, Never>?
    @ObservationIgnored private var fanqieBookCacheTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored private var prefetchedFanqieChapters: Set<String> = []
    @ObservationIgnored private var toastTask: Task<Void, Never>?
    @ObservationIgnored private var pendingDeepLinkURL: URL?
    @ObservationIgnored private var pendingHandoffPayload: HandoffPayload?
    @ObservationIgnored private var accountRevision: UUID?
    @ObservationIgnored private var uploadingAccounts = false
    @ObservationIgnored private var lastWebDAVUploadAt: Date = .distantPast
    @ObservationIgnored private var feedLRUOrder: [String] = []
    @ObservationIgnored private var reusedFeeds: [String] = []
    @ObservationIgnored private var lastPageSizes: [String: Int] = [:]
    @ObservationIgnored private let browsingNetwork = NWPathMonitor()
    @ObservationIgnored private var lastNetworkPolicy: CatalogNetworkPolicy?
    @ObservationIgnored private var runningLaunchBatch = false
    @ObservationIgnored private var preparedModes: Set<AppleMode> = []
    @ObservationIgnored private var launchWarmup: Task<Void, Never>?
    @ObservationIgnored private var launchWarmupID: UUID?
    @ObservationIgnored private var lastWarmupCompletedAt: Date?
    @ObservationIgnored private var activeForegroundRPCs = 0
    @ObservationIgnored private let idleGate = CatalogIdleGate()
    @ObservationIgnored private var auxiliaryWarmups: [UUID: Task<Void, Never>] = [:]
    @ObservationIgnored private var launchRequests: [String: UUID] = [:]
    @ObservationIgnored private var inBackground = false

    private static let preferencesKey = "MyDouyinApple.localPreferences.v1"
    private static let maxCachedFeeds = 8
    private static let maxDetailCacheEntries = 8
    private static let detailCacheTTL: TimeInterval = 60
    private nonisolated static let maxItemsPerFeed = 300

    private struct DetailCacheEntry {
        let key: String
        let detail: CoreDetail
        let cachedAt: Date
    }
    @ObservationIgnored private var detailCache: [DetailCacheEntry] = []

    private let preferenceDefaults: UserDefaults

    private let catalogImages: ImagePipeline

    public init(preferenceDefaults: UserDefaults = .standard, catalogImages: ImagePipeline = .shared) {
        self.catalogImages = catalogImages
        self.preferenceDefaults = preferenceDefaults
        if let data = preferenceDefaults.data(forKey: Self.preferencesKey),
           let decoded = try? CoreJSON.decoder().decode(AppLocalPreferences.self, from: data) {
            var loaded = decoded
            if preferenceDefaults === UserDefaults.standard {
                if !loaded.reader.openAITTS.apiKey.isEmpty {
                    // Migrate legacy plaintext API key out of UserDefaults into Keychain.
                    OpenAITTSKeychain.save(loaded.reader.openAITTS.apiKey)
                    if let scrubbed = try? CoreJSON.encoder().encode(loaded) {
                        preferenceDefaults.set(scrubbed, forKey: Self.preferencesKey)
                    }
                } else if let keychainKey = OpenAITTSKeychain.load() {
                    loaded.reader.openAITTS.apiKey = keychainKey
                }
            }
            self.preferences = loaded
        } else {
            var initial = AppLocalPreferences()
            if preferenceDefaults === UserDefaults.standard, let keychainKey = OpenAITTSKeychain.load() {
                initial.reader.openAITTS.apiKey = keychainKey
            }
            self.preferences = initial
        }
        LiveActivityBridge.shared.isEnabled = preferences.liveActivityEnabled
        wireEngineCallbacks()
        browsingNetwork.pathUpdateHandler = { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                self.updateCatalogNetwork(self.currentNetworkPolicy)
            }
        }
        browsingNetwork.start(queue: DispatchQueue.global(qos: .utility))
        #if os(iOS)
        memoryWarningObserver = NotificationCenter.default.addObserver(
            forName: UIApplication.didReceiveMemoryWarningNotification,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            Task { @MainActor [weak self] in
                await self?.handleMemoryPressure()
            }
        }
        liveActivityToggleObserver = NotificationCenter.default.addObserver(
            forName: MyDouyinActivityNotifications.toggleAudioPlayback,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                if self.audioEngine.isPlaying {
                    self.audioEngine.togglePlayPause()
                } else if self.ttsEngine.isSpeaking {
                    self.ttsEngine.togglePause()
                } else if self.audioEngine.hasActiveSession {
                    self.audioEngine.togglePlayPause()
                }
            }
        }
        #elseif os(macOS)
        let pressureSource = DispatchSource.makeMemoryPressureSource(eventMask: [.warning, .critical], queue: .main)
        pressureSource.setEventHandler { [weak self] in
            Task { @MainActor [weak self] in
                await self?.handleMemoryPressure()
            }
        }
        pressureSource.resume()
        memoryPressureSource = pressureSource
        #endif
    }

    @ObservationIgnored private nonisolated(unsafe) var remoteCommandTargets: [(MPRemoteCommand, Any)] = []
    @ObservationIgnored private nonisolated(unsafe) var memoryWarningObserver: NSObjectProtocol?
    @ObservationIgnored private nonisolated(unsafe) var liveActivityToggleObserver: NSObjectProtocol?
    #if os(macOS)
    @ObservationIgnored private nonisolated(unsafe) var memoryPressureSource: DispatchSourceMemoryPressure?
    #endif

    deinit {
        browsingNetwork.cancel()
        if let obs = memoryWarningObserver {
            NotificationCenter.default.removeObserver(obs)
        }
        if let obs = liveActivityToggleObserver {
            NotificationCenter.default.removeObserver(obs)
        }
        #if os(macOS)
        memoryPressureSource?.cancel()
        #endif
        for (command, target) in remoteCommandTargets {
            command.removeTarget(target)
        }
    }

    public func cacheDetail(_ detail: CoreDetail, for card: CoreMediaCard? = nil) {
        let source = card?.source.isEmpty == false ? card!.source : detail.card.source
        let id = card?.id.isEmpty == false ? card!.id : detail.card.id
        let key = detailCacheKey(source: source, id: id)
        guard !key.isEmpty else { return }
        let now = feedNow()
        detailCache.removeAll { $0.key == key || now.timeIntervalSince($0.cachedAt) >= Self.detailCacheTTL }
        detailCache.append(DetailCacheEntry(key: key, detail: detail, cachedAt: now))
        if detailCache.count > Self.maxDetailCacheEntries {
            detailCache.removeFirst(detailCache.count - Self.maxDetailCacheEntries)
        }
    }

    public func cachedDetail(source: String, id: String) -> CoreDetail? {
        let key = detailCacheKey(source: source, id: id)
        guard !key.isEmpty else { return nil }
        let now = feedNow()
        detailCache.removeAll { now.timeIntervalSince($0.cachedAt) >= Self.detailCacheTTL }
        guard let idx = detailCache.firstIndex(where: { $0.key == key }) else { return nil }
        let entry = detailCache.remove(at: idx)
        detailCache.append(entry)
        return entry.detail
    }

    public func invalidateDetailCache(source: String, id: String) {
        let key = detailCacheKey(source: source, id: id)
        guard !key.isEmpty else { return }
        detailCache.removeAll { $0.key == key }
    }

    func clearDetailCache() {
        detailCache.removeAll()
    }

    private func detailCacheKey(source: String, id: String) -> String {
        guard !source.isEmpty, !id.isEmpty else { return "" }
        return "\(source)::\(id)"
    }

    // These requests are not owned by a feed. Keep them cancellable when
    // their view disappears or the user disables automatic preloading.
    public func runCatalogRequest(prefetch: Bool, _ work: @escaping @MainActor () async -> Void) async {
        guard !Task.isCancelled else { return }
        guard prefetch else {
            activeForegroundRPCs += 1
            catalogInteraction()
            defer {
                activeForegroundRPCs = max(0, activeForegroundRPCs - 1)
                if activeForegroundRPCs == 0 { idleGate.wake() }
            }
            await work()
            return
        }
        guard allowsCatalogPrefetch else { return }
        let id = UUID()
        let task = Task { @MainActor in
            guard !Task.isCancelled else { return }
            await work()
        }
        trackPrefetch(task, id: id)
        defer { releasePrefetch(id) }
        await withTaskCancellationHandler { await task.value } onCancel: { task.cancel() }
    }

    // A shelf can transfer its running request to an explicit expansion.
    func trackPrefetch(_ task: Task<Void, Never>, id: UUID) {
        auxiliaryWarmups[id] = task
    }

    func releasePrefetch(_ id: UUID) {
        auxiliaryWarmups[id] = nil
    }

    // Lightweight directory only. Book pages use stricter launch and quota checks.
    public func prepareBookCategories() async {
        guard let client, !Task.isCancelled else { return }
        await runCatalogRequest(prefetch: true) {
            _ = try? await client.recommendations(mode: .fanqie, channel: "category", filter: ["gender": "-1"],
                                                 previewOnly: false, prefetch: true)
        }
    }

    enum CatalogNetworkPolicy: Equatable {
        case offline, paused, ready

        init(connected: Bool, constrained: Bool, pauseOnLowData: Bool = false) {
            if !connected { self = .offline }
            else if constrained && pauseOnLowData { self = .paused }
            else { self = .ready }
        }

        init(_ path: NWPath, pauseOnLowData: Bool) {
            self.init(connected: path.status == .satisfied, constrained: path.isConstrained,
                      pauseOnLowData: pauseOnLowData)
        }
    }

    private var currentNetworkPolicy: CatalogNetworkPolicy {
        CatalogNetworkPolicy(browsingNetwork.currentPath, pauseOnLowData: preferences.pauseCatalogsOnLowData)
    }

    private var catalogNetworkPolicy: CatalogNetworkPolicy {
        lastNetworkPolicy ?? currentNetworkPolicy
    }

    func updateCatalogNetwork(_ policy: CatalogNetworkPolicy) {
        guard lastNetworkPolicy != policy else { return }
        let previous = lastNetworkPolicy
        lastNetworkPolicy = policy
        idleGate.wake()
        // An idle launch batch can still have an auxiliary cover or page request.
        if policy != .ready {
            stopLaunchWarmup()
        } else if previous != nil {
            scheduleLaunchWarmup()
        }
    }

    // Visible windows can read local pages before NWPathMonitor has produced
    // its first path. Preserve that behavior unless the user opted out.
    var allowsWindowPrefetch: Bool {
        preferences.warmCatalogsOnLaunch && !inBackground && catalogNetworkPolicy != .paused
    }

    var allowsCatalogPrefetch: Bool {
        preferences.warmCatalogsOnLaunch && !inBackground &&
            catalogNetworkPolicy == .ready && !ProcessInfo.processInfo.isLowPowerModeEnabled
    }

    private var allowsDramaPrefetch: Bool {
        allowsCatalogPrefetch && activeVideoSession == nil && !audioEngine.isPlaying && !ttsEngine.isSpeaking
    }

    /// Fill missing categories when entering Hongguo after a skipped or interrupted warmup.
    public func prepareDramaCategories() async {
        guard let client, allowsDramaPrefetch else { return }
        let revision = recommendationRevision[.hongguo]
        for channel in ["live_action", "comic"] {
            do { try await Task.sleep(for: .milliseconds(350)) } catch { return }
            guard self.client === client, revision == recommendationRevision[.hongguo],
                  allowsDramaPrefetch else { return }
            let key = feedKey(mode: .hongguo, channel: channel)
            guard channel != activeChannelByMode[.hongguo], !hasFeedRequest(key),
                  feedByModeChannel[key] == nil, feedPreviews[key] == nil, browseErrors[key] == nil else { continue }
            await startFeedRequest(mode: .hongguo, channel: channel, prefetch: true)?.value
        }
    }

    public func prepareNextDrama(after card: CoreMediaCard) async {
        guard card.appleMode == .hongguo, let client, allowsDramaPrefetch,
              let channel = activeChannelByMode[.hongguo],
              ["recommend", "discover", "live_action", "comic"].contains(channel) else { return }
        let key = feedKey(mode: .hongguo, channel: channel)
        guard let page = feedByModeChannel[key], !page.positionKey.isEmpty,
              let next = page.nextDrama(after: card) else { return }
        do { try await Task.sleep(for: .milliseconds(350)) } catch { return }
        guard self.client === client, allowsDramaPrefetch, activeChannelByMode[.hongguo] == channel,
              feedByModeChannel[key]?.positionKey == page.positionKey,
              feedByModeChannel[key]?.nextDrama(after: card)?.id == next.id else { return }
        await runCatalogRequest(prefetch: true) {
            _ = try? await client.warmDrama(id: next.id, channel: channel, positionKey: page.positionKey)
        }
    }

    // Foreground consumers take ownership of a running page. The optional
    // category request only populates Go's cache, never the selected feed.
    @ObservationIgnored private var catalogSize = CGSize(width: 390, height: 800)
    @ObservationIgnored private var quietUntil = ContinuousClock.now
    @ObservationIgnored private var lookahead = FeedLookahead()
    @ObservationIgnored private var windowCovers = Set<String>()
    @ObservationIgnored private var coverTail = CoverTail()
    @ObservationIgnored private var windowTask: Task<Void, Never>?
    public private(set) var finishedCatalogBatch = false
    @ObservationIgnored private(set) var warmBookCount = 0
    @ObservationIgnored private(set) var launchCategoryReady = false

    public func updateCatalogSize(_ size: CGSize) {
        if size.width > 0 && size.height > 0 { catalogSize = size }
    }

    public func catalogInteraction() {
        quietUntil = .now.advanced(by: .milliseconds(800))
    }

    private var catalogPauseReason: String? {
        if !preferences.warmCatalogsOnLaunch { return "已关闭" }
        if inBackground { return "后台暂停" }
        if catalogNetworkPolicy == .offline { return "网络不可用" }
        if catalogNetworkPolicy == .paused { return "低数据模式下暂停" }
        if ProcessInfo.processInfo.isLowPowerModeEnabled { return "低电量模式下暂停" }
        if activeReaderCard != nil { return "阅读时暂停" }
        if activeVideoSession != nil || audioEngine.isPlaying || ttsEngine.isSpeaking { return "播放时暂停" }
        if downloads.contains(where: { $0.phase == .active }) { return "下载时暂停" }
        return nil
    }

    public var catalogPreloadStatus: String {
        if let reason = catalogPauseReason { return reason }
        if finishedCatalogBatch { return "启动批次已结束" }
        if launchWarmup == nil { return "等待启动" }
        if !runningLaunchBatch { return "启动批次已中断" }
        if ContinuousClock.now < quietUntil || activeForegroundRPCs > 0 || feedRequests.keys.contains(where: { launchRequests[$0] == nil }) {
            return "前台请求优先"
        }
        return browsingNetwork.currentPath.isConstrained ? "进行中（低数据模式）" : "启动批次进行中"
    }

    private func canPrepare() -> Bool {
        !Task.isCancelled && catalogPauseReason == nil
    }

    private func waitForIdle() async -> Bool {
        await idleGate.wait {
            guard !inBackground, preferences.warmCatalogsOnLaunch,
                  catalogNetworkPolicy == .ready else { return .stop }
            guard catalogPauseReason == nil, activeForegroundRPCs == 0,
                  !feedRequests.keys.contains(where: { launchRequests[$0] == nil }) else { return .blocked }
            return .readyAfter(quietUntil)
        }
    }

    static func launchWarmupLaneLimit(expensiveNetwork: Bool) -> Int {
        expensiveNetwork ? 1 : 2
    }

    var feedStateCountForTesting: Int {
        feedStates.count
    }

    private var isExpensiveNetwork: Bool {
        browsingNetwork.currentPath.isExpensive
    }

    // Jobs use the normal request owner for primary pages. Secondary feeds stay
    // in Go so background work never evicts the reader's active SwiftUI feed.
    func scheduleLaunchWarmup() {
        guard launchWarmup == nil, preferences.warmCatalogsOnLaunch, !inBackground, let client else { return }
        if let completedAt = lastWarmupCompletedAt, feedNow().timeIntervalSince(completedAt) < 300 {
            return
        }
        lastNetworkPolicy = catalogNetworkPolicy
        guard catalogNetworkPolicy == .ready else { return }
        finishedCatalogBatch = false
        warmBookCount = 0
        runningLaunchBatch = true
        let runID = UUID()
        launchWarmupID = runID
        launchWarmup = Task(priority: .utility) { [weak self] in
            defer {
                if let self, self.launchWarmupID == runID {
                    self.runningLaunchBatch = false
                    self.launchWarmup = nil
                    self.launchWarmupID = nil
                }
            }
            // Bootstrap already started the event stream. Yield the main actor
            // once and let the path monitor reschedule if networking isn't ready.
            await Task.yield()
            guard let self, self.client === client, !Task.isCancelled else { return }
            let preferred = self.history.first(where: { $0.appleMode != nil })?.appleMode
            let expensive = self.isExpensiveNetwork
            guard await self.waitForIdle(),
                  let jobs = try? await client.warmPlan(preferred: preferred, light: expensive),
                  !Task.isCancelled, self.client === client else { return }
            let allLanes = CatalogBatch.lanes(jobs)
            let lanes: [[CatalogJob]]
            if expensive {
                // On cellular / hotspot, warm only the single most recently used platform's
                // first screen to avoid burning cellular data and battery.
                if let preferred, let match = allLanes.first(where: { $0.first?.mode == preferred }) {
                    lanes = [match]
                } else {
                    lanes = Array(allLanes.prefix(1))
                }
            } else {
                lanes = allLanes
            }
            let laneLimit = Self.launchWarmupLaneLimit(expensiveNetwork: expensive)
            await CatalogBatch.run(lanes, limit: laneLimit) { lane in
                await self.warmPlatform(client, lane, light: expensive)
                return !Task.isCancelled
            }
            if !Task.isCancelled, self.client === client {
                self.finishedCatalogBatch = true
                self.lastWarmupCompletedAt = self.feedNow()
            }
        }
    }

    // One worker owns the whole platform, including dynamic tabs, covers and
    // nested menus. A slow provider never holds another platform's queue.
    private func warmPlatform(_ client: CoreClient, _ jobs: [CatalogJob], light: Bool = false) async {
        guard let mode = jobs.first?.mode else { return }
        if mode == .youtube, authStatus.modes[mode.rawValue]?.signedIn == true {
            for channel in ["subs", "library"] {
                guard await waitForIdle(), self.client === client else { return }
                await restoreAccountSnapshot(client, channel: channel)
            }
        }
        if mode == .fanqie {
            await warmLaunchBooks(client)
            if !light {
                await warmBatch(jobs.filter(\.secondary))
                await fillBookCategories(client, enabled: true)
            }
        } else {
            await warmBatch(light ? Array(jobs.prefix(1)) : jobs)
        }
        if light { return }
        guard await waitForIdle(), self.client === client else { return }
        if mode == .ximalaya,
           let extra = try? await client.warmPlan(preferred: nil, light: false, stage: "channels", mode: mode) {
            await warmBatch(extra.filter { $0.mode == mode })
        }
        guard mode != .youtube, mode != .fanqie || Self.mobileBookDirectory,
              await waitForIdle(), self.client === client,
              let sections = try? await client.warmPlan(preferred: nil, light: false, stage: "filters", mode: mode),
              await warmSectionGroup(client, sections.filter { $0.mode == mode }) else { return }
        if mode == .hongguo, await waitForIdle(), self.client === client,
           let boards = try? await client.warmPlan(preferred: nil, light: false, stage: "boards", mode: mode) {
            _ = await warmSectionGroup(client, boards.filter { $0.mode == mode })
        }
    }

    func restoreAccountSnapshot(_ client: CoreClient, channel: String) async {
        let key = feedKey(mode: .youtube, channel: channel)
        let revision = recommendationRevision[.youtube]
        func vacant() -> Bool {
            self.client === client && !Task.isCancelled && revision == recommendationRevision[.youtube] &&
                feedByModeChannel[key] == nil && feedPreviews[key] == nil && !hasFeedRequest(key) &&
                Set(feedLRUOrder).union(launchRequests.keys).count < Self.maxCachedFeeds
        }
        guard AppleMode.youtube.usesAccountSnapshot(channel), vacant(),
              let page = try? await client.recommendations(mode: .youtube, channel: channel, filter: [:],
                                                         previewOnly: true, prefetch: true),
              !page.items.isEmpty || !page.shelves.isEmpty, vacant() else { return }
        setFeedPreview(page, for: key)
        touchFeedLRU(key)
    }

    private func warmSectionGroup(_ client: CoreClient, _ jobs: [CatalogJob]) async -> Bool {
        for job in jobs {
            guard let filter = job.filter, !filter.isEmpty else { continue }
            guard await waitForIdle(), self.client === client else { return false }
            if let page = await preparedPage(client, job.mode, job.channel, filter), self.client === client {
                fillPosters(page, background: true)
            }
        }
        return true
    }

    private func warmBatch(_ jobs: [CatalogJob]) async {
        await CatalogBatch.run(jobs, limit: 1) { [self] job in
            guard await waitForIdle(), let client else { return false }
            let mode = job.mode, channel = job.channel
            let key = feedKey(mode: mode, channel: channel)
            let page: CoreFeedPage?
            if job.secondary || Set(feedLRUOrder).union(launchRequests.keys).count >= Self.maxCachedFeeds {
                let first = await preparedPage(client, mode, channel, [:])
                if first == nil, !Task.isCancelled {
                    do { try await Task.sleep(for: .seconds(1)) } catch { return false }
                    guard await waitForIdle(), self.client === client else { return false }
                    page = await preparedPage(client, mode, channel, [:])
                } else {
                    page = first
                }
            } else {
                let owned = beginLaunchFeed(mode, channel: channel)
                await owned?.value
                // A transient cold failure should not leave a hole in the batch.
                // Retry once only while the page is still unclaimed.
                if owned != nil, feedByModeChannel[key] == nil, feedPreviews[key] == nil,
                   browseErrors[key] == nil, !hasFeedRequest(key) {
                    do { try await Task.sleep(for: .seconds(1)) } catch { return false }
                    guard self.client === client, await waitForIdle() else { return false }
                    await beginLaunchFeed(mode, channel: channel)?.value
                }
                page = feedByModeChannel[key] ?? feedPreviews[key]
            }
            guard await waitForIdle(), self.client === client else { return false }
            if let page { await prepareWindow(page, mode: mode, home: mode == .hongguo && channel == "recommend") }
            if mode == .hongguo, channel == "recommend" {
                await fillLaunchWindow(client, mode: .hongguo, channel: channel, screens: 3)
            }
            return true
        }
    }

    // Preserve the original page tail for clients of launchFallback(for:key:).
    // The built-in browse views always reopen at the top.
    @ObservationIgnored private var launchFallbacks: [AppleMode: (key: String, index: Int)] = [:]

    func launchFallback(for mode: AppleMode, key: String) -> Int? {
        guard !key.isEmpty, let fallback = launchFallbacks[mode], fallback.key == key else { return nil }
        return fallback.index
    }

    func fillLaunchWindow(_ client: CoreClient, mode: AppleMode, channel: String, screens: Int) async {
        let key = feedKey(mode: mode, channel: channel)
        let revision = recommendationRevision[mode]
        func unclaimed() -> Bool {
            activeChannelByMode[mode] == nil && self.client === client &&
                recommendationRevision[mode] == revision && (activeFiltersByFeed[key] ?? [:]).isEmpty
        }
        guard let initial = feedByModeChannel[key] else { return }
        if unclaimed() {
            launchFallbacks[mode] = initial.positionKey.isEmpty || initial.items.isEmpty
                ? nil : (initial.positionKey, initial.items.count - 1)
        }
        while unclaimed(), canPrepare(), await waitForIdle(), unclaimed() {
            let target = CatalogWindow.launchTarget(mode: mode, size: catalogSize, screens: screens)
            guard !hasFeedRequest(key), let page = feedByModeChannel[key],
                  page.hasMore, !page.nextCursor.isEmpty, !page.items.isEmpty, page.items.count < target,
                  let task = startFeedRequest(mode: mode, channel: channel, appendingTo: page, prefetch: true)
            else { return }
            launchRequests[key] = feedRequests[key]?.id
            await task.value
            guard !Task.isCancelled, unclaimed(), let updated = feedByModeChannel[key],
                  updated.items.count > page.items.count, updated.nextCursor != page.nextCursor else { return }
            let limit = CatalogWindow.launchTarget(mode: mode, size: catalogSize, screens: 3)
            let added = updated.items.prefix(limit).dropFirst(page.items.count)
            await prepareImages(Array(added), mode: mode)
        }
    }

    private func preparedPage(_ client: CoreClient, _ mode: AppleMode, _ channel: String,
                              _ filter: [String: String]) async -> CoreFeedPage? {
        if let p = try? await client.recommendations(mode: mode, channel: channel, filter: filter, previewOnly: true, prefetch: true),
           p.warmFresh { return p }
        if !filter.isEmpty, mode == .bili {
            do { try await Task.sleep(for: .milliseconds(400)) } catch { return nil }
        }
        guard self.client === client, await waitForIdle() else { return nil }
        return try? await client.recommendations(mode: mode, channel: channel, filter: filter, previewOnly: false, prefetch: true)
    }

    private func warmLaunchBooks(_ client: CoreClient) async {
        guard await waitForIdle() else { return }
        await beginLaunchFeed(.fanqie, channel: "discover")?.value
        if let page = feedByModeChannel["fanqie::discover"] ?? feedPreviews["fanqie::discover"] {
            await prepareWindow(page, mode: .fanqie, home: true)
        }
        await fillLaunchWindow(client, mode: .fanqie, channel: "discover", screens: 3)
        if await waitForIdle(), !hasFeedRequest(feedKey(mode: .fanqie, channel: "category")),
           let result = try? await client.warmBookCategory(), result.warmed, !Task.isCancelled, self.client === client {
            launchCategoryReady = true
            await prepareImages(result.items ?? [], mode: .fanqie, list: true)
        }
    }

    nonisolated static var mobileBookDirectory: Bool {
        #if os(macOS)
        return false
        #else
        return true
        #endif
    }

    static func bookFilter(_ value: String, gender: String, mobile: Bool = mobileBookDirectory) -> [String: String] {
        guard mobile else { return ["category": value] }
        return ["gender": gender, "category": value, "status": "-1", "words": "-1", "sort": "0"]
    }

    func fillBookCategories(_ client: CoreClient, enabled: Bool, mobile: Bool = mobileBookDirectory) async {
        guard enabled else { return }
        let groups = mobile ? ["-1", "1", "0"] : ["-1"]
        var failures = 0
        for gender in groups {
            guard await waitForIdle() else { return }
            guard let directory = await preparedPage(client, .fanqie, "category", ["gender": gender]),
                  !directory.positionKey.isEmpty, let options = directory.filters.first(where: { $0.key == "category" })?.options else { continue }
            var missed = [String]()
            for pass in 0...1 {
                let values = pass == 0 ? options.map(\.value) : missed
                if values.isEmpty { break }
                // Retry isolated misses once at the end, never hammer a failing host.
                if pass == 1 {
                    do { try await Task.sleep(for: .seconds(1)) } catch { return }
                }
                await CatalogBatch.run(values, limit: 1) { [self] value in
                    let filter = Self.bookFilter(value, gender: gender, mobile: mobile)
                    while await waitForIdle() {
                        guard self.client === client, failures < 3 else { return false }
                        let result = try? await client.warmBookCategory(directory: directory.positionKey, filter: filter, covers: false)
                        if result?.paused == true {
                            do { try await Task.sleep(for: .seconds(1)) } catch { return false }
                            continue
                        }
                        if result?.warmed == true {
                            warmBookCount += 1
                            failures = 0
                        } else {
                            failures += 1
                            if pass == 0 { missed.append(value) }
                        }
                        return failures < 3
                    }
                    return false
                }
                if failures >= 3 { return }
            }
        }
    }

    // A disk snapshot should appear with the covers already available locally.
    nonisolated static func viewportPrimeLimit(isMacOS: Bool) -> Int {
        isMacOS ? 16 : 12
    }

    // Never wait for the network or decode the whole catalog before publishing it.
    private func primeViewport(_ page: CoreFeedPage, mode: AppleMode) async {
        #if os(macOS)
        let cap = Self.viewportPrimeLimit(isMacOS: true)
        #else
        let cap = Self.viewportPrimeLimit(isMacOS: false)
        #endif
        let count = min(cap, CatalogWindow.count(mode: mode, size: catalogSize, light: true))
        let cards = CatalogWindow.cards(page, count: count)
        await CatalogBatch.run(cards, limit: 4) { [catalogImages] card in
            guard let local = ImagePipeline.localCover(card.cover) else { return true }
            _ = await catalogImages.loadImage(rawURL: local, source: card.source,
                maxPixelDimension: card.resolvedAspectRatio >= 1.3 ? 640 : 480)
            return !Task.isCancelled
        }
    }

    // A view disappearing must not cancel the only pending disk write. New
    // windows take priority, with one bounded queue for all visited channels.
    @ObservationIgnored private var posterQueue = [CoreMediaCard]()
    @ObservationIgnored private var posterTask: Task<Void, Never>?

    private func fillPosters(_ page: CoreFeedPage, background: Bool = false) {
        guard canPrepare(), let client else { return }
        var seen = Set<String>()
        let candidates = CatalogWindow.cards(page, count: Self.maxItemsPerFeed).filter {
            ["hongguo", "fanqie", "ximalaya"].contains($0.source) && $0.cover.contains("cache=thumb-v1")
        }
        guard !candidates.isEmpty else { return }
        let pending = background ? posterQueue + candidates : candidates + posterQueue
        posterQueue = Array(pending.filter { seen.insert($0.stableKey).inserted }.prefix(Self.maxItemsPerFeed))
        guard posterTask == nil, !posterQueue.isEmpty else { return }
        posterTask = Task(priority: .utility) { [weak self] in
            defer { if !Task.isCancelled { self?.posterTask = nil } }
            var failures = 0
            while let self, self.client === client, await self.waitForIdle(), !self.posterQueue.isEmpty {
                let card = self.posterQueue.removeFirst()
                let result = await self.catalogImages.warmPublicPoster(card)
                guard !Task.isCancelled, self.client === client else { return }
                switch result {
                case .stored: failures = 0
                case .refreshing: continue
                case .failed: failures += 1
                case .quota:
                    // A future viewport rebuilds the batch after demand has freed capacity.
                    self.posterQueue.removeAll()
                    return
                }
                if failures >= 3 { break }
            }
        }
    }

    private func prepareWindow(_ page: CoreFeedPage, mode: AppleMode, home: Bool) async {
        fillPosters(page, background: true)
        // Only decode bitmaps into NSCache for platforms the user has entered;
        // unvisited platforms remain disk-warmed so they never evict visible covers.
        guard activeChannelByMode[mode] != nil else { return }
        let count = home ? CatalogWindow.launchTarget(mode: mode, size: catalogSize, screens: 1)
            : CatalogWindow.count(mode: mode, size: catalogSize)
        await prepareImages(CatalogWindow.cards(page, count: count), mode: mode)
    }

    private func prepareImages(_ cards: [CoreMediaCard], mode: AppleMode,
                               list: Bool = false, interactive: Bool = false, trackWindow: Bool = false) async {
        let count = list && !interactive ? CatalogWindow.count(mode: mode, size: catalogSize, list: true) : Self.maxItemsPerFeed
        for card in cards.prefix(count) {
            if interactive {
                guard canPrepare() else { return }
            } else if !(await waitForIdle()) { return }
            guard !card.cover.isEmpty, (!card.isLive || (interactive && mode == .youtube)), card.appleMode == mode else { continue }
            if trackWindow && windowCovers.contains(card.cover) { continue }
            #if os(iOS)
            let pixels = mode == .fanqie ? 420 : (card.resolvedAspectRatio >= 1.3 ? 640 : 480)
            #else
            let pixels = card.resolvedAspectRatio >= 1.3 ? 640 : 480
            #endif
            let decoded = await catalogImages.loadImage(rawURL: card.cover, source: card.source, maxPixelDimension: pixels, prefetch: true)
            if trackWindow, decoded != nil, !Task.isCancelled { windowCovers.insert(card.cover) }
        }
    }

    var canPrepareYouTube: Bool { canPrepare() }

    func prepareYouTubeImages(_ cards: [CoreMediaCard], authors: [CoreMediaCard], localOnly: Bool) async {
        guard canPrepareYouTube, let client else { return }
        // Only the active account's saved authors. No speculative channel requests.
        for author in authors where !author.authorId.isEmpty {
            guard canPrepareYouTube, self.client === client else { return }
            await restoreAccountSnapshot(client, channel: "author:" + author.authorId)
        }
        let candidates = localOnly ? cards.compactMap { card -> CoreMediaCard? in
            if card.cover.hasPrefix("cached-cover:") { return card }
            guard let url = URL(string: card.cover), ImagePipeline.thumbnailMode(url) != nil,
                  var parts = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return nil }
            // Only address the core's read-only thumbnail endpoint. No CDN URL.
            parts.queryItems = (parts.queryItems ?? []).filter { ["ck", "cache", "token"].contains($0.name) }
                + [URLQueryItem(name: "preview", value: "1")]
            guard let preview = parts.url else { return nil }
            var copy = card
            copy.cover = preview.absoluteString
            return copy
        } : cards
        await prepareImages(candidates, mode: .youtube, interactive: true)
    }

    private func cancelWindowImages() {
        windowTask?.cancel()
        coverTail = CoverTail()
    }

    public func leaveCatalogWindow() {
        cancelWindowImages()
        windowCovers.removeAll()
        lookahead = FeedLookahead()
    }

    @discardableResult
    public func prepareVisibleCards(_ items: [CoreMediaCard], visible: Set<String>, mode: AppleMode,
                                    list: Bool = false, pageKey: String = "") -> Bool {
        if mode.usesScreenWindow && visible.isEmpty { cancelWindowImages() }
        guard !visible.isEmpty, let first = items.firstIndex(where: { visible.contains($0.stableKey) }) else { return false }
        catalogInteraction()
        let end = (items.lastIndex(where: { visible.contains($0.stableKey) }) ?? first) + 1
        // Restore the cover lookahead even when the directory has no live cursor.
        let diskWindow = feedByModeChannel[pageKey] == nil && feedPreviews[pageKey]?.warmFresh == true
        guard canPrepare() else { cancelWindowImages(); return false }
        let screen = min(visible.count, end - first)
        let key = mode.rawValue + "|" + pageKey + "|" + (mode.usesScreenWindow && !pageKey.isEmpty ? "" : items.first?.stableKey ?? "")
        // A partially filled last row or the loading footer can hide most
        // targets. Keep the grid capacity separate from the visible indices.
        let grid = !list && !pageKey.isEmpty && (mode == .hongguo || mode == .fanqie)
        let capacity = grid ? CatalogWindow.count(mode: mode, size: catalogSize, light: true) : 0
        let plan = lookahead.update(key: key, end: end, total: items.count, screen: screen, capacity: capacity)
        // Visible images are requested by their views. Only prepare the missing tail.
        let cards = Array(items.dropFirst(end).prefix(plan.count))
        // Successful covers in overlapping short responses need no new
        // decode or request. Drop the marker when a cover leaves the tail.
        let track = mode == .hongguo || mode == .fanqie
        if track {
            windowCovers.formIntersection(cards.map(\.cover))
            if coverTail.replace(key: key, cards: cards, visible: visible) { return !diskWindow && plan.needsPage }
            windowTask?.cancel()
            if !cards.isEmpty {
                windowTask = Task(priority: .utility) { [weak self] in
                    while !Task.isCancelled, let self, let card = self.coverTail.next() {
                        await self.prepareImages([card], mode: mode, list: list, interactive: true, trackWindow: true)
                    }
                }
            }
        } else {
            cancelWindowImages()
            windowCovers.removeAll()
            if !cards.isEmpty {
                windowTask = Task(priority: .utility) { [weak self] in
                    do { try await Task.sleep(for: .milliseconds(120)) } catch { return }
                    guard !Task.isCancelled else { return }
                    await self?.prepareImages(cards, mode: mode, list: list, interactive: true)
                }
            }
        }
        return !diskWindow && plan.needsPage
    }

    public func prepareBookDirectory(_ directory: CoreFeedPage, gender: String, visible: Set<String>) {
        guard !directory.positionKey.isEmpty, canPrepare(),
              let options = directory.filters.first?.options, !visible.isEmpty else { return }
        catalogInteraction()
        cancelWindowImages()
        let selected = options.filter { visible.contains($0.id) }
        windowTask = Task(priority: .utility) { [weak self] in
            do { try await Task.sleep(for: .milliseconds(450)) } catch { return }
            for option in selected {
                guard let self, let client = self.client, self.canPrepare() else { return }
                let filter = Self.bookFilter(option.value, gender: gender)
                if let result = try? await client.warmBookCategory(directory: directory.positionKey, filter: filter) {
                    await self.prepareImages(result.items ?? [], mode: .fanqie, list: true, interactive: true)
                }
            }
        }
    }

    func beginLaunchFeed(_ mode: AppleMode, channel: String) -> Task<Void, Never>? {
        let key = feedKey(mode: mode, channel: channel)
        guard feedByModeChannel[key] == nil, feedPreviews[key] == nil,
              browseErrors[key] == nil, !hasFeedRequest(key),
              (activeFiltersByFeed[key] ?? [:]).isEmpty,
              let task = startFeedRequest(mode: mode, channel: channel, prefetch: true) else { return nil }
        return task
    }

    func stopLaunchWarmup() {
        posterTask?.cancel()
        posterTask = nil
        posterQueue.removeAll()
        for task in auxiliaryWarmups.values { task.cancel() }
        auxiliaryWarmups.removeAll()
        idleGate.wake()
        cancelWindowImages()
        windowCovers.removeAll()
        lookahead = FeedLookahead()
        launchWarmup?.cancel()
        launchWarmup = nil
        launchWarmupID = nil
        runningLaunchBatch = false
        launchCategoryReady = false
        for (key, id) in launchRequests where feedRequests[key]?.id == id {
            cancelAndRemoveFeedRequest(for: key)
            setFeedPreview(nil, for: key)
        }
        launchRequests.removeAll()
        if !preferences.warmCatalogsOnLaunch || catalogNetworkPolicy == .paused {
            preparedModes.removeAll()
            for (key, request) in feedRequests where request.speculative {
                cancelAndRemoveFeedRequest(for: key)
            }
        }
    }

    /// Opening a catalog may also warm the other provider when launch warmup was skipped.
    public func prepareRecommendations(entering mode: AppleMode) {
        guard client != nil, allowsCatalogPrefetch else { return }
        for other in [AppleMode.hongguo, .fanqie] where other != mode {
            let channel = other == .hongguo ? "recommend" : "discover"
            let key = feedKey(mode: other, channel: channel)
            guard preparedModes.insert(other).inserted, feedByModeChannel[key] == nil,
                  !hasFeedRequest(key), feedPreviews[key] == nil else { continue }
            _ = startFeedRequest(mode: other, channel: channel, prefetch: true)
        }
    }

    // MARK: - Local bootstrap and optional background warmup

    func replaceClient(_ newClient: CoreClient?) {
        guard client !== newClient else { return }
        backgroundTrimTask?.cancel()
        backgroundTrimTask = nil
        let oldClient = client
        stopLaunchWarmup()
        preparedModes.removeAll()
        clearAllFeedPreviews()
        let filters = activeFiltersByFeed
        clearFeedCache()
        for (key, value) in filters {
            setActiveFilters(value, for: key)
        }
        client = newClient
        oldClient?.invalidate()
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
        let hasWebDAV = isWebDAVConfigured

        if let pendingURL = pendingDeepLinkURL {
            pendingDeepLinkURL = nil
            await handleDeepLink(pendingURL)
            if hasWebDAV {
                Task { [weak self] in await self?.silentWebDAVRestoreIfConfigured(scheduleWarmupAfter: false) }
            }
        } else if let pendingHandoff = pendingHandoffPayload {
            pendingHandoffPayload = nil
            let card = CoreMediaCard(source: pendingHandoff.source, id: pendingHandoff.id, title: pendingHandoff.title)
            await openCardForPlayback(card, episodeIndex: pendingHandoff.episodeIndex)
            if hasWebDAV {
                Task { [weak self] in await self?.silentWebDAVRestoreIfConfigured(scheduleWarmupAfter: false) }
            }
        } else if hasWebDAV {
            // Avoid launching a cold warmup batch that races with silent WebDAV restore.
            Task { [weak self] in
                await self?.silentWebDAVRestoreIfConfigured(scheduleWarmupAfter: true)
            }
        } else {
            scheduleLaunchWarmup()
        }
    }

    public func shutdown() async {
        backgroundTrimTask?.cancel()
        backgroundTrimTask = nil
        flushPreferences()
        FeedPositionStore.flush()
        stopLaunchWarmup()
        invalidatePlaybackRequests()
        fanqiePrefetchTask?.cancel()
        fanqiePrefetchTask = nil
        cancelFanqieBookCache()
        stopEventStream()
        let audioWrite = enqueueAudioProgress(flush: true, closeSession: true)
        await reportVideoProgress(flush: true, closeSession: true)
        await audioWrite?.value
        videoEngine.teardown()
        audioEngine.stop()
        ttsEngine.stop()
        await silentWebDAVUploadIfConfigured(force: true)
        replaceClient(nil)
        await CoreRuntime.shared.stop()
    }

    private var canTrimInBackground: Bool {
        inBackground && VideoPlaybackEngine.shouldTrimResourcesInBackground(
            isPlayingVideo: videoEngine.isPlaying,
            isPlayingAudio: audioEngine.isPlaying,
            isSpeakingTTS: ttsEngine.isSpeaking,
            hasActiveDownloads: downloads.contains { $0.phase == .active }
        )
    }

    // Each visit owns one cancellable task. Even if the app has entered
    // background again, a cancelled visit cannot resume at the next step.
    static func scheduleBackgroundTrim(
        after wait: @escaping @MainActor () async -> Void,
        whileIdle: @escaping @MainActor () -> Bool,
        steps: [@MainActor () async -> Void]
    ) -> Task<Void, Never> {
        Task {
            await wait()
            for step in steps {
                guard !Task.isCancelled, whileIdle() else { return }
                await step()
            }
        }
    }

    public func handleEnterBackground() {
        inBackground = true
        didEnterBackgroundSinceResume = true
        backgroundTrimTask?.cancel()
        backgroundTrimTask = nil
        flushPreferences()
        FeedPositionStore.flush()
        videoEngine.setBackgroundMode(true)
        audioEngine.setBackgroundMode(true)
        ttsEngine.setBackgroundMode(true)
        stopLaunchWarmup()

        // Cancelling cleanup must never cancel progress writes or the upload.
        let audioWrite = enqueueAudioProgress(flush: true, closeSession: false)
        let sync = Task { [weak self] in
            await self?.reportVideoProgress(flush: true, closeSession: false)
            await audioWrite?.value
            await self?.silentWebDAVUploadIfConfigured()
        }
        if !downloads.contains(where: { $0.phase == .active }) {
            stopEventStream()
        }
        if canTrimInBackground {
            AudioSessionCoordinator.shared.activate(.idle)
            var steps: [@MainActor () async -> Void] = [
                { [weak self] in
                    self?.purgeCoverBitmaps()
                    await self?.catalogImages.clearMemory()
                },
                { await FanqieAlignmentCache.shared.clearMemory() },
                { [weak self] in
                    guard let self else { return }
                    if self.activeVideoSession == nil { self.videoEngine.teardown() }
                    self.evictInactiveFeeds()
                },
                { await CoreRuntime.shared.trim(level: 15) }
            ]
            #if os(iOS)
            steps.append { await CoreRuntime.shared.suspend() }
            let wait: @MainActor () async -> Void = { await sync.value }
            #else
            let wait: @MainActor () async -> Void = { try? await Task.sleep(for: .seconds(10)) }
            #endif
            backgroundTrimTask = Self.scheduleBackgroundTrim(
                after: wait, whileIdle: { [weak self] in self?.canTrimInBackground == true }, steps: steps
            )
        }

        #if os(iOS)
        // The expiration handler only ever cancels its own visit.
        let trim = backgroundTrimTask
        var bgTaskID: UIBackgroundTaskIdentifier = .invalid
        bgTaskID = UIApplication.shared.beginBackgroundTask(withName: "MyDouyin.WebDAVUpload") {
            trim?.cancel()
            if bgTaskID != .invalid {
                UIApplication.shared.endBackgroundTask(bgTaskID)
                bgTaskID = .invalid
            }
        }
        Task {
            await sync.value
            await trim?.value
            if bgTaskID != .invalid {
                UIApplication.shared.endBackgroundTask(bgTaskID)
                bgTaskID = .invalid
            }
        }
        #endif
    }

    public func handleEnterForeground() {
        inBackground = false
        videoEngine.setBackgroundMode(false)
        audioEngine.setBackgroundMode(false)
        ttsEngine.setBackgroundMode(false)
        backgroundTrimTask?.cancel()
        backgroundTrimTask = nil
        Task { await resumeFromBackground() }
    }

    private func resumeFromBackground() async {
        guard !inBackground, !starting, client != nil else { return }
        let oldEndpoint = client?.endpoint
        let state = await CoreRuntime.shared.resume()
        guard !inBackground else { return }
        var endpointRebound = false
        if case .running(let endpoint) = state {
            runtimeState = state
            if client?.endpoint != endpoint {
                endpointRebound = true
                stopEventStream()
                if let rebuilt = try? CoreClient(endpoint: endpoint, embedded: true) {
                    replaceClient(rebuilt)
                }
            }
        }
        await checkConnection()
        guard !inBackground else { return }
        let returningFromBackground = didEnterBackgroundSinceResume
        didEnterBackgroundSinceResume = false
        if endpointRebound || client?.endpoint != oldEndpoint || returningFromBackground {
            coversPurged = true
        }
        reloadCoverBitmapsIfPurged()
        scheduleLaunchWarmup()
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
            stopEventStream()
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
            historyRevision &+= 1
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
        setBrowseError(nil, for: key)
        do {
            let channels = try await client.channels(mode: mode)
            guard !Task.isCancelled, self.client === client, channelsByMode[mode] == nil else { return }
            guard !channels.isEmpty else {
                setBrowseError("暂无可用频道，请稍后刷新。", for: key)
                return
            }
            channelsByMode[mode] = channels
            if let first = channels.first {
                activeChannelByMode[mode] = first.id
                await enterFeed(mode: mode, channel: first.id)?.value
            }
        } catch {
            guard !Task.isCancelled, self.client === client, channelsByMode[mode] == nil else { return }
            setBrowseError((error as? URLError)?.code == .cannotConnectToHost
                ? "无法连接本机服务，请重新连接。" : error.localizedDescription, for: key)
        }
    }

    private func clearFeedCache(bumpAccountEpoch: Bool = true) {
        let allKeys = Set(feedLRUOrder)
            .union(feedRequests.keys)
            .union(feedByModeChannel.keys)
            .union(feedPreviews.keys)
            .union(browseErrors.keys)
            .union(loadMoreErrors.keys)
            .union(activeFiltersByFeed.keys)
            .union(filterGroupsByFeed.keys)
            .union(feedVisits.keys)
            .union(feedStates.keys)
        for key in allKeys { evictFeed(key) }
        launchFallbacks.removeAll()
        heads.removeAll()
        detailCache.removeAll()
        protectedRequests.removeAll()
        feedVisits.removeAll()
        subscriptionID = ""
        if bumpAccountEpoch {
            accountEpoch = UUID()
        }
        lastWarmupCompletedAt = nil
    }

    public func cancelFanqiePrefetch() {
        fanqiePrefetchTask?.cancel()
        fanqiePrefetchTask = nil
    }

    public func trimInactiveFeeds() {
        evictInactiveFeeds()
    }

    @discardableResult
    public func clearAllCaches(scope: String = "all") async throws -> CoreClient.CacheUsage {
        guard let client else { throw CoreClientError.invalidResponse }
        stopLaunchWarmup()
        // Cancel ALL in-flight feed requests (foreground + continuation + launch)
        // before calling Go's DELETE /api/v1/cache so none race back onto disk.
        if scope == "all" || scope == "pages" {
            cancelAllFeedRequests()
            launchRequests.removeAll()
            protectedRequests.removeAll()
        }
        if scope == "all" || scope == "covers" {
            // Cancel in-flight cover requests before clearing Go disk pools so
            // they cannot immediately write stale thumbnails back on disk.
            purgeCoverBitmaps()
            await catalogImages.clearDiskCache()
        }
        let usage = try await client.clearCache(scope: scope)
        if scope == "all" || scope == "covers" {
            purgeCoverBitmaps()
            await catalogImages.clearDiskCache()
        }
        if scope == "all" || scope == "books" {
            await FanqieAlignmentCache.shared.clearAll()
            prefetchedFanqieChapters.removeAll()
        }
        if scope == "all" || scope == "pages" {
            // Do not bump accountEpoch while Settings is presented: mounted browse
            // views behind Settings would immediately re-fetch and refill the cache.
            clearFeedCache(bumpAccountEpoch: false)
            FeedPositionStore(defaults: .standard).clear()
            preparedModes.removeAll()
            clearAllBrowseErrors()
            feedsClearedPendingReload = true
            cacheClearedNonce &+= 1
        }
        // Keep launch warmup cooled down after an explicit wipe so closing
        // Settings or a player does not immediately refill the cleared cache.
        finishedCatalogBatch = true
        lastWarmupCompletedAt = feedNow()
        return usage
    }

    func cachedHead(feed: String, filters: [String: String]) -> CoreFeedPage? {
        heads.last { $0.0 == HeadKey(feed: feed, filter: filters) }?.1
    }

    func saveHead(_ page: CoreFeedPage, feed: String, filters: [String: String]) {
        let key = HeadKey(feed: feed, filter: filters)
        var compact = page
        if compact.items.count > 40 {
            compact.items = Array(compact.items.prefix(40))
        }
        heads.removeAll { $0.0 == key }
        heads.append((key, compact))
        #if os(macOS)
        let maxHeads = Self.maxCachedFeeds * 2
        #else
        let maxHeads = Self.maxCachedFeeds
        #endif
        if heads.count > maxHeads { heads.removeFirst(heads.count - maxHeads) }
    }

    /// Only explicit navigation enters here. Returning from a player or detail reuses the live window.
    public func enterMode(_ mode: AppleMode, reselect: Bool = false) {
        guard let first = channelsByMode[mode]?.first else { return }
        let channel = reselect ? activeChannelByMode[mode] ?? first.id : first.id
        activate(mode: mode, channel: channel, repeated: reselect)
    }

    /// Returns the live page for `key` when its active filters match, or a cached
    /// first-page placeholder for `filters` during synchronous filter transitions.
    public func displayPage(for key: String, matching filters: [String: String]) -> CoreFeedPage? {
        let state = feedState(for: key)
        if state.filters == filters, let page = state.displayPage {
            return page
        }
        return cachedHead(feed: key, filters: filters)
    }

    /// Attach to the existing catalog (including a launch warmup) without starting a new visit.
    func selectChannel(mode: AppleMode, channelID: String) async {
        activeChannelByMode[mode] = channelID
        await ensureFeedLoaded(mode: mode, channel: channelID)
    }

    @discardableResult
    public func visitChannel(mode: AppleMode, channelID: String) -> Task<Void, Never>? {
        activate(mode: mode, channel: channelID, repeated: activeChannelByMode[mode] == channelID)
    }

    @discardableResult
    private func activate(mode: AppleMode, channel: String, repeated: Bool) -> Task<Void, Never>? {
        activeChannelByMode[mode] = channel
        if mode == .youtube {
            if !repeated { subscriptionID = "" }
            if channel == "subs" && !subscriptionID.isEmpty {
                return selectSubscription(subscriptionID)
            }
        }
        let key = feedKey(mode: mode, channel: channel)
        let scoped = feedByModeChannel[key] ?? feedPreviews[key]
        let keepSelection = mode.supportsPreview(channel) && scoped?.positionKey.isEmpty == false
        return enterFeed(mode: mode, channel: channel, keepFilters: repeated || keepSelection)
    }

    @discardableResult
    public func selectSubscription(_ id: String) -> Task<Void, Never>? {
        if !id.isEmpty { didBrowse(feedKey(mode: .youtube, channel: "subs")) }
        subscriptionID = id
        return enterFeed(mode: .youtube, channel: id.isEmpty ? "subs" : "author:\(id)")
    }

    /// Atomically applies a full filter dictionary for `(mode, channel)` and enters the shared feed engine.
    @discardableResult
    public func enterFeed(
        mode: AppleMode,
        channel: String,
        filters: [String: String],
        forceRefresh: Bool = false
    ) -> Task<Void, Never>? {
        activeChannelByMode[mode] = channel
        let key = feedKey(mode: mode, channel: channel)
        let previous = activeFiltersByFeed[key] ?? [:]
        if filters != previous {
            setActiveFilters(filters, for: key)
            cancelAndRemoveFeedRequest(for: key)
            setFeedPage(nil, for: key)
            setFeedPreview(nil, for: key)
        }
        return enterFeed(mode: mode, channel: channel, keepFilters: true, forceRefresh: forceRefresh)
    }

    @discardableResult
    public func enterFeed(mode: AppleMode, channel: String, keepFilters: Bool = false, forceRefresh: Bool = false) -> Task<Void, Never>? {
        let key = feedKey(mode: mode, channel: channel)
        let previousFilters = activeFiltersByFeed[key] ?? [:]
        let catalog = channel != "live" && mode.supportsPreview(channel)
        let reuse = !forceRefresh && (catalog || mode.usesAccountSnapshot(channel))
        catalogInteraction()
        launchRequests[key] = nil
        if !keepFilters {
            if !(activeFiltersByFeed[key] ?? [:]).isEmpty { setFeedPreview(nil, for: key) }
            setActiveFilters([:], for: key)
        }
        let head = cachedHead(feed: key, filters: activeFiltersByFeed[key] ?? [:])
        // A toolbar refresh or pull should not rebuild the scroll view, cancel
        // an append or replace a paginated catalog with its first page.
        let sameCatalog = catalog && previousFilters == (activeFiltersByFeed[key] ?? [:])
        if !(forceRefresh && sameCatalog) { setFeedVisit(UUID(), for: key) }
        // Keep the current window and continuation together on re-entry.
        if reuse, previousFilters == (activeFiltersByFeed[key] ?? [:]) {
            let window = feedByModeChannel[key]
            let intact = sameCatalog || window == nil || (head != nil && window?.items.first?.stableKey == head?.items.first?.stableKey)
            if intact, hasFeedRequest(key) {
                feedRequests[key]?.speculative = false
                if let existingPreview = feedPreviews[key] {
                    setFeedPreview(existingPreview.upgradingPreviewCovers(), for: key)
                }
                return feedRequests[key]?.task
            }
            if intact, window != nil, browseErrors[key] == nil, let loaded = feedLoadedAt[key],
               (0..<mode.catalogLifetime(channel, filter: previousFilters)).contains(feedNow().timeIntervalSince(loaded)) {
                touchFeedLRU(key, reused: true)
                return nil
            }
        }
        if sameCatalog, feedByModeChannel[key] != nil {
            return startFeedRequest(mode: mode, channel: channel, refresh: forceRefresh)
        }
        // A detached head may point at a spent cursor. Reload its scoped
        // disk window, including pages received before the LRU eviction.
        let checkDisk = catalog && head?.positionKey.isEmpty == false
        setFeedPage(checkDisk ? nil : head, for: key)
        if checkDisk {
            var placeholder = head
            placeholder?.hasMore = false
            placeholder?.nextCursor = ""
            setFeedPreview(placeholder, for: key)
            feedLoadedAt[key] = nil
        } else if head != nil { setFeedPreview(nil, for: key) }
        if let first = head ?? feedPreviews[key], !first.filters.isEmpty {
            setFilterGroups(first.filters, for: key)
        } else if !keepFilters {
            setFilterGroups(nil, for: key)
        }
        return startFeedRequest(mode: mode, channel: channel, refresh: forceRefresh, checkDisk: checkDisk)
    }

    // Disk previews have no reusable continuation. Ask for one only after
    // the user starts browsing or explicitly requests more rows.
    @discardableResult
    func continueDramaPreview(channel: String) -> Task<Void, Never>? {
        continuePreview(mode: .hongguo, channel: channel)
    }

    @discardableResult
    public func continuePreview(mode: AppleMode, channel: String) -> Task<Void, Never>? {
        let key = feedKey(mode: mode, channel: channel)
        guard !hasFeedRequest(key), feedByModeChannel[key] == nil,
              let page = feedPreviews[key], page.warmFresh,
              page.needsCursor || (mode == .hongguo && ["recommend", "discover"].contains(channel))
        else { return nil }
        return startFeedRequest(mode: mode, channel: channel, acquireCursor: true)
    }

    public func didBrowse(_ key: String) {
        if let request = feedRequests[key], feedByModeChannel[key] != nil || feedPreviews[key] != nil {
            protectedRequests.insert(request.id)
        }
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
        // Child controls belong to the selected parent, even when the
        // new panel happens to display the same translated label.
        if mode == .hongguo && channel == "rank" && key == "content" && value != (filters[key] ?? "all") {
            filters["board"] = nil
        }
        if mode == .bili && channel == "pgc" && key == "type" && value != (filters[key] ?? "1") {
            filters.removeAll()
        }
        filters[key] = value.isEmpty ? nil : value
        if filters != (activeFiltersByFeed[fKey] ?? [:]) {
            setActiveFilters(filters, for: fKey)
            cancelAndRemoveFeedRequest(for: fKey)
            // A failed refresh must never leave an old cursor usable with the new filters.
            setFeedPage(nil, for: fKey)
            setFeedPreview(nil, for: fKey)
        }
        return enterFeed(mode: mode, channel: channel, keepFilters: true)
    }

    func setFeedFilter(mode: AppleMode, channel: String, key: String, value: String) async {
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
        catalogInteraction()
        launchRequests[key] = nil
        feedRequests[key]?.speculative = false
        if !forceRefresh {
            if hasFeedRequest(key) { return }
            if feedByModeChannel[key] != nil {
                guard mode.supportsPreview(channel) || mode.usesAccountSnapshot(channel), let loaded = feedLoadedAt[key],
                      feedNow().timeIntervalSince(loaded) >= mode.catalogLifetime(channel, filter: activeFiltersByFeed[key] ?? [:]) else { return }
            }
        }
        await waitForFeed(startFeedRequest(mode: mode, channel: channel, refresh: forceRefresh))
    }

    func startHongguoRefill(channel: String, cursor: String, visible: Set<String>) -> Task<Void, Never>? {
        let key = feedKey(mode: .hongguo, channel: channel)
        guard channel == "discover" || channel == "recommend",
              !cursor.isEmpty, lastPageSizes[key] != 0, !hasFeedRequest(key), loadMoreErrors[key] == nil,
              let page = feedByModeChannel[key], page.hasMore, page.nextCursor == cursor,
              let last = page.items.last, !visible.contains(last.stableKey),
              page.items.dropLast().suffix(3).contains(where: { visible.contains($0.stableKey) }) else { return nil }
        return startFeedRequest(mode: .hongguo, channel: channel, appendingTo: page, prefetch: true)
    }

    public func prepareContinuation(mode: AppleMode, channel: String, cursor: String, visible: Set<String>, fillingWindow: Bool = false) {
        let key = feedKey(mode: mode, channel: channel)
        // A scroll-end signal must not override the measured window.
        guard !mode.usesScreenWindow || fillingWindow else { return }
        let eligible = mode == .youtube ? (mode.supportsPreview(channel) || channel.hasPrefix("author:") || channel == "subs")
            : (mode.supportsPreview(channel) && channel != "live")
        guard !cursor.isEmpty, lastPageSizes[key] != 0, allowsDramaPrefetch, !hasFeedRequest(key), loadMoreErrors[key] == nil,
              let page = feedByModeChannel[key], page.hasMore, page.nextCursor == cursor,
              fillingWindow ? (eligible && canPrepare()) :
              page.items.suffix(((lastPageSizes[key] ?? page.items.count) + 1) / 2).contains(where: { visible.contains($0.stableKey) }) else { return }
        _ = startFeedRequest(mode: mode, channel: channel, appendingTo: page, prefetch: true)
    }

    // A marker can disappear while a single-use cursor is in flight. The
    // store owns the task until it commits, even if the grid is laid out again.
    @discardableResult
    public func reachFeedTail(mode: AppleMode, channel: String, cursor: String, userScroll: Bool = false) -> Task<Void, Never>? {
        let key = feedKey(mode: mode, channel: channel)
        guard !hasFeedRequest(key), loadMoreErrors[key] == nil, browseErrors[key] == nil else { return nil }
        if cursor.isEmpty { return continuePreview(mode: mode, channel: channel) }
        guard let page = feedByModeChannel[key], page.hasMore, page.nextCursor == cursor,
              userScroll || lastPageSizes[key] != 0 else { return nil }
        return startFeedRequest(mode: mode, channel: channel, appendingTo: page)
    }

    public func pausedForDuplicates(_ key: String) -> Bool {
        feedByModeChannel[key]?.hasMore == true && lastPageSizes[key] == 0
    }

    public func loadMoreFeed(mode: AppleMode, channel: String, retry: Bool = false, automatic: Bool = false) async {
        let key = feedKey(mode: mode, channel: channel)
        guard !Task.isCancelled else { return }
        if automatic && pausedForDuplicates(key) { return }
        if !automatic, hasFeedRequest(key) {
            launchRequests[key] = nil
            feedRequests[key]?.speculative = false
            return
        }
        guard !hasFeedRequest(key),
              let current = feedByModeChannel[key], current.hasMore, !current.nextCursor.isEmpty,
              retry || loadMoreErrors[key] == nil else { return }
        if automatic, mode == .hongguo, mode.supportsPreview(channel), canPrepare() {
            _ = startFeedRequest(mode: mode, channel: channel, appendingTo: current, prefetch: true)
            return
        }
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
        mode: AppleMode, channel: String, appendingTo current: CoreFeedPage? = nil, refresh: Bool = false, prefetch: Bool = false,
        acquireCursor: Bool = false, checkDisk: Bool = false
    ) -> Task<Void, Never>? {
        guard let client else { return nil }
        let key = feedKey(mode: mode, channel: channel)
        guard !prefetch || allowsWindowPrefetch else { return nil }
        let filters = activeFiltersByFeed[key] ?? [:]
        let recommendations = current == nil && (mode.supportsPreview(channel) || mode.usesAccountSnapshot(channel))
        let dramaHome = mode == .hongguo && (channel == "recommend" || channel == "discover") && filters.isEmpty
        let catalog = channel != "live" && mode.supportsPreview(channel)
        let needsPreview = !refresh && recommendations && feedByModeChannel[key] == nil && !acquireCursor &&
            (checkDisk || feedPreviews[key] == nil || (!prefetch && !mode.usesAccountSnapshot(channel)
                && feedPreviews[key]?.warmFresh == true))
        let id = UUID()
        touchFeedLRU(key)
        feedRequests[key]?.task.cancel()
        if current == nil { setBrowseError(nil, for: key) }
        setLoadMoreError(nil, for: key)

        let task = Task(priority: prefetch ? .utility : nil) { [weak self] in
            defer {
                if self?.launchRequests[key] == id { self?.launchRequests[key] = nil }
                // A cancelled request may finish while its replacement is still loading.
                self?.protectedRequests.remove(id)
                if self?.feedRequests[key]?.id == id { self?.setFeedRequest(nil, for: key) }
            }
            guard !Task.isCancelled else { return }
            if needsPreview, var preview = try? await client.recommendations(mode: mode, channel: channel, filter: filters, previewOnly: true, prefetch: prefetch),
               !preview.items.isEmpty || !preview.shelves.isEmpty || !preview.filters.isEmpty, !Task.isCancelled, self?.feedRequests[key]?.id == id {
                // If a foreground visit adopted the warmup, upgrade preview=1
                // bindings to display-repairable bindings (even when stale).
                if prefetch, self?.launchRequests[key] != id {
                    if preview.warmFresh,
                       let display = try? await client.recommendations(mode: mode, channel: channel,
                           filter: filters, previewOnly: true),
                       !Task.isCancelled, self?.feedRequests[key]?.id == id {
                        preview = display
                    } else {
                        preview = preview.upgradingPreviewCovers()
                    }
                }
                let shouldPrimeViewport: Bool
                if self?.launchRequests[key] != id, let self {
                    preview = preview.upgradingPreviewCovers()
                    // Compatibility with older native-only snapshots. The new
                    // core provides an ID-bound poster for every drama channel.
                    if mode == .hongguo {
                        for i in preview.items.indices where preview.items[i].cover.hasPrefix("cached-cover:") {
                            if let url = client.dramaCoverURL(preview.items[i]) { preview.items[i].cover = url }
                        }
                    }
                    shouldPrimeViewport = self.feedPreviews[key] == nil || self.feedPreviews[key]?.warmFresh == true
                    self.fillPosters(preview)
                } else {
                    shouldPrimeViewport = false
                }
                if catalog && preview.warmFresh && !preview.positionKey.isEmpty && self?.launchRequests[key] != id {
                    self?.saveHead(preview, feed: key, filters: filters)
                }
                self?.setFeedPreview(preview, for: key)
                if !preview.filters.isEmpty { self?.setFilterGroups(preview.filters, for: key) }
                self?.touchFeedLRU(key)
                if shouldPrimeViewport, let self {
                    let snapshot = preview
                    let primeID = UUID()
                    let primeTask = Task(priority: .userInitiated) { [weak self] in
                        defer { self?.releasePrefetch(primeID) }
                        await self?.primeViewport(snapshot, mode: mode)
                    }
                    self.trackPrefetch(primeTask, id: primeID)
                }
                if !refresh, preview.warmFresh, let self {
                    // Missing artwork and short lists never trigger a live
                    // first-page fetch in a background warmup.
                    if self.launchRequests[key] == id { return }
                    if dramaHome, !preview.items.isEmpty { return }
                    if !preview.positionKey.isEmpty, !mode.usesAccountSnapshot(channel),
                       !preview.isEmptyCatalog(mode: mode, channel: channel, filter: filters) { return }
                }
            }
            guard !Task.isCancelled else { return }
            let cold = needsPreview && self?.feedPreviews[key] == nil && filters.isEmpty
            let batch = cold && mode == .hongguo && ["discover", "recommend", "live_action", "comic"].contains(channel) ? id : nil
            var bookPreview: Task<Void, Never>?
            if cold && mode == .fanqie && channel == "discover" {
                bookPreview = Task { [weak self] in
                    guard let page = try? await client.publicBookRecommendations(prefetch: prefetch), !page.items.isEmpty,
                          !Task.isCancelled, self?.client === client, self?.feedRequests[key]?.id == id else { return }
                    self?.setFeedPreview(page, for: key)
                    self?.touchFeedLRU(key)
                }
            }
            if prefetch, let bookPreview {
                await withTaskCancellationHandler { await bookPreview.value } onCancel: { bookPreview.cancel() }
            }
            guard !Task.isCancelled else { bookPreview?.cancel(); return }
            defer { bookPreview?.cancel() }
            let protectFirstPage = recommendations && mode.usesScreenWindow && mode.supportsPreview(channel)
                && (mode != .youtube || channel == "home")
            var result: Result<CoreFeedPage, Error>
            var continuationError: String?
            do {
                if recommendations {
                    let scope = self?.feedPreviews[key]?.positionKey ?? ""
                    let resume = !refresh && FeedPositionStore(defaults: .standard).hasScrolled(scope)
                    result = .success(try await client.recommendations(mode: mode, channel: channel, filter: filters,
                                                                       previewOnly: false, batch: batch, refresh: refresh,
                                                                       resume: resume, prefetch: prefetch))
                } else if catalog, let current, !current.positionKey.isEmpty,
                          current.items.count < Self.maxItemsPerFeed,
                          self?.lastPageSizes[key] == nil,
                          let disk = try? await client.catalogWindow(mode: mode, channel: channel, filter: filters),
                          let recovered = current.recoveringCatalogTail(from: disk, limit: Self.maxItemsPerFeed) {
                    // Don't spend the single-use cursor while the local window
                    // can still grow. Check once per new head, not every scroll.
                    result = .success(recovered)
                } else {
                    let fetched = try await Self.fetchFeed(
                        client: client, mode: mode, channel: channel, filters: filters, appendingTo: current, refresh: refresh,
                        prefetch: prefetch && (mode == .youtube || (mode.supportsPreview(channel) && channel != "live"))
                    )
                    result = .success(fetched.page)
                    continuationError = fetched.error
                }
            } catch {
                result = .failure(error)
            }

            if protectFirstPage, !Task.isCancelled, self?.feedRequests[key]?.id == id,
               self?.launchRequests[key] != id {
                // A foreground tap can adopt an in-flight warmup. The core may
                // skip speculative reads when the login has no stable identity.
                let retry: Bool
                switch result {
                case .success(let page):
                    retry = page.isEmptyCatalog(mode: mode, channel: channel, filter: filters) && (prefetch || (cold && !refresh))
                case .failure:
                    retry = prefetch
                }
                if retry {
                    do {
                        result = .success(try await client.recommendations(mode: mode, channel: channel,
                            filter: filters, previewOnly: false))
                    } catch {
                        result = .failure(error)
                    }
                }
            }

            // Use the same commit check for data, errors and notices, even after A → B → A.
            guard let self, !Task.isCancelled, self.client === client, self.feedRequests[key]?.id == id,
                  (self.activeFiltersByFeed[key] ?? [:]) == filters,
                  current == nil || self.feedByModeChannel[key]?.nextCursor == current?.nextCursor else { return }
            switch result {
            case .success(let page) where (protectFirstPage || (catalog && current == nil && self.feedByModeChannel[key]?.items.isEmpty == false)) && page.isEmptyCatalog(mode: mode, channel: channel, filter: filters):
                // Do not replace a usable snapshot or start the 24-hour reuse
                // period for a skipped warmup or an empty upstream response.
                if self.launchRequests[key] != id {
                    self.setBrowseError(mode == .youtube ? "YouTube 首页暂时没有返回视频，请稍后重试。" : "\(mode.displayName) 暂时没有返回内容，请稍后重试。", for: key)
                }
            case .success(let result):
                let previous = current == nil && catalog
                    ? self.feedByModeChannel[key] : nil
                let preview = self.feedPreviews[key] ?? previous
                var page = result
                if current == nil {
                    if refresh && catalog, let preview,
                       let extended = result.recoveringCatalogTail(from: preview, limit: Self.maxItemsPerFeed) {
                        page = extended
                    } else if !refresh {
                        page = result.preservingOrder(of: preview, keepRows: acquireCursor || catalog)
                    }
                    if catalog && page.items.count > Self.maxItemsPerFeed {
                        page.items = Array(page.items.prefix(Self.maxItemsPerFeed))
                    }
                    self.saveHead(page, feed: key, filters: filters)
                    if self.protectedRequests.contains(id) && !acquireCursor &&
                        !(catalog && previous == nil && !page.positionKey.isEmpty && page.positionKey == preview?.positionKey) {
                        // Preserve a live window during interaction without severing pagination
                        // or keeping local-only preview=1 cover URLs when promoting into feedByModeChannel.
                        if self.feedByModeChannel[key] == nil, var kept = preview?.upgradingPreviewCovers(from: page) {
                            if kept.nextCursor.isEmpty && page.hasMore {
                                if !page.nextCursor.isEmpty {
                                    kept.nextCursor = page.nextCursor
                                    kept.hasMore = true
                                } else {
                                    kept.needsCursor = true
                                }
                            }
                            if kept.positionKey.isEmpty && !page.positionKey.isEmpty {
                                kept.positionKey = page.positionKey
                            }
                            self.setFeedPage(kept, for: key)
                            self.feedLoadedAt[key] = page.cachedAtDate ?? self.feedNow()
                        }
                        self.setFeedPreview(nil, for: key)
                        return
                    }
                    self.feedLoadedAt[key] = page.cachedAtDate ?? self.feedNow()
                }
                self.setFeedPreview(nil, for: key)
                if let current {
                    let previous = Set(current.items.map(\.stableKey))
                    self.setLastPageSize(page.items.count { !previous.contains($0.stableKey) }, for: key)
                    self.setLoadMoreError(continuationError, for: key)
                    if catalog && !page.positionKey.isEmpty {
                        // Copy-on-write keeps the existing bounded window
                        // available during the filter-specific disk lookup.
                        self.saveHead(page, feed: key, filters: filters)
                    }
                    if !prefetch { self.touchFeedLRU(key, reused: true) }
                } else {
                    self.setLastPageSize(nil, for: key)
                }
                self.setFeedPage(page, for: key)
                if self.launchRequests[key] != id { self.fillPosters(page) }
                // Fanqie returns the directory / top-level chart list only before a sub-selection is active.
                if mode != .fanqie || (channel != "category" && channel != "charts") || (filters["category"] == nil && filters["board"] == nil) || !page.filters.isEmpty {
                    self.setFilterGroups(page.filters, for: key)
                }
                self.touchFeedLRU(key)
            case .failure where current != nil && self.launchRequests[key] == id:
                // A failed idle top-up must not block a later visible refill.
                break
            case .failure(let error) where current != nil:
                self.setLoadMoreError(error.localizedDescription, for: key)
                if !prefetch { self.showToast(error.localizedDescription) }
            case .failure where self.launchRequests[key] == id:
                if !protectFirstPage { self.setFeedPreview(nil, for: key) }
            case .failure(let error):
                if let currentPreview = self.feedPreviews[key] {
                    self.setFeedPreview(currentPreview.upgradingPreviewCovers(), for: key)
                }
                if self.protectedRequests.contains(id) { return }
                self.setBrowseError((error as? URLError)?.code == .cannotConnectToHost
                    ? "无法连接本机服务，请重新连接。" : error.localizedDescription, for: key)
            }
        }
        setFeedRequest((id, task, prefetch), for: key)
        // Visible-window continuations retain retry UI even when requested early.
        if prefetch && current == nil { launchRequests[key] = id }
        return task
    }

    private nonisolated static func fetchFeed(
        client: CoreClient, mode: AppleMode, channel: String, filters: [String: String],
        appendingTo current: CoreFeedPage?, refresh: Bool, prefetch: Bool
    ) async throws -> (page: CoreFeedPage, error: String?) {
        guard var merged = current else {
            return (try await client.feed(mode: mode, channel: channel, filter: filters, prefetch: prefetch, refresh: refresh), nil)
        }
        var seen = Set(merged.items.map(\.stableKey))
        // Personalized drama streams often replay several whole pages.
        // Bound work per gesture, but keep the next unused cursor on a pause.
        var visited = Set<String>()
        let limit = mode == .hongguo ? 10 : 3
        for _ in 0..<limit {
            try Task.checkCancellation()
            let cursor = merged.nextCursor
            visited.insert(cursor)
            let next: CoreFeedPage
            do {
                next = try await client.feed(mode: mode, channel: channel, cursor: cursor, filter: filters, prefetch: prefetch)
            } catch {
                try Task.checkCancellation()
                // A previous hop may have spent the original cursor.
                guard visited.count > 1 else { throw error }
                return (merged, error.localizedDescription)
            }
            try Task.checkCancellation()
            let count = merged.items.count
            for item in next.items where seen.insert(item.stableKey).inserted {
                var row = item
                if mode == .hongguo && channel == "rank" && row.badge.hasPrefix("TOP ") {
                    row.badge = "TOP \(merged.items.count + 1)"
                }
                merged.items.append(row)
            }
            merged.hasMore = next.hasMore && !next.nextCursor.isEmpty && !visited.contains(next.nextCursor)
            merged.nextCursor = merged.hasMore ? next.nextCursor : ""
            if merged.items.count > count || !merged.hasMore { break }
        }
        if merged.items.count > maxItemsPerFeed {
            if mode == .hongguo && channel == "rank" {
                merged.items = Array(merged.items.prefix(maxItemsPerFeed))
                merged.hasMore = false
                merged.nextCursor = ""
            } else {
                merged.items.removeFirst(merged.items.count - maxItemsPerFeed)
            }
        }
        return (merged, nil)
    }

    private func evictFeed(_ key: String) {
        setLastPageSize(nil, for: key)
        feedLoadedAt[key] = nil
        cancelAndRemoveFeedRequest(for: key)
        // The short first-page cache is bounded separately from the larger paginated windows.
        setFeedVisit(nil, for: key)
        setActiveFilters(nil, for: key)
        setFeedPage(nil, for: key)
        setFeedPreview(nil, for: key)
        setFilterGroups(nil, for: key)
        setBrowseError(nil, for: key)
        setLoadMoreError(nil, for: key)
        feedLRUOrder.removeAll { $0 == key }
        reusedFeeds.removeAll { $0 == key }
        if !visibleFeedKeys.contains(key) {
            feedStates.removeValue(forKey: key)
        }
    }

    private func touchFeedLRU(_ key: String, reused: Bool = false) {
        if reused {
            reusedFeeds.removeAll { $0 == key }
            reusedFeeds.append(key)
            if reusedFeeds.count > Self.maxCachedFeeds / 2 { reusedFeeds.removeFirst() }
        }
        feedLRUOrder.removeAll { $0 == key }
        feedLRUOrder.append(key)
        if feedLRUOrder.count > Self.maxCachedFeeds {
            let pinned = visibleFeedKeys
            let candidates = feedLRUOrder.filter { $0 != key && !pinned.contains($0) }
            if let oldest = candidates.first(where: { !reusedFeeds.contains($0) }) ?? candidates.first {
                evictFeed(oldest)
            }
        }
    }

    // A subscription screen needs both the parent channel rail and the selected author's grid.
    private var visibleFeedKeys: Set<String> {
        var keys = Set(activeChannelByMode.map { feedKey(mode: $0.key, channel: $0.value) })
        if activeChannelByMode[.youtube] == "subs" && !subscriptionID.isEmpty {
            keys.insert(feedKey(mode: .youtube, channel: "author:" + subscriptionID))
        }
        return keys
    }

    func evictInactiveFeeds() {
        let activeKeys = visibleFeedKeys
        heads.removeAll { !activeKeys.contains($0.0.feed) }
        detailCache.removeAll()
        for key in Set(feedLRUOrder).union(feedRequests.keys).union(feedStates.keys).subtracting(activeKeys) {
            evictFeed(key)
        }
    }

    // MARK: - Fanqie TTS chapter continuation (survives reader dismissal)

    public func startFanqieTTS(bookID: String, chapter: CoreReadChapter, fromParagraph: Int = 0) {
        invalidatePlaybackRequests()
        let resolvedBookID = chapter.bookId.isEmpty ? bookID : chapter.bookId
        let resolvedBookTitle = chapter.bookTitle.isEmpty ? (activeReaderCard?.title ?? "") : chapter.bookTitle
        var normalizedChapter = chapter
        if normalizedChapter.bookId.isEmpty { normalizedChapter.bookId = resolvedBookID }
        if normalizedChapter.bookTitle.isEmpty && !resolvedBookTitle.isEmpty {
            normalizedChapter.bookTitle = resolvedBookTitle
        }
        activeTTSBookID = resolvedBookID
        activeTTSBookTitle = resolvedBookTitle
        activeTTSChapter = normalizedChapter
        audioEngine.pause()
        ttsEngine.start(
            paragraphs: normalizedChapter.paragraphs,
            fromParagraph: fromParagraph,
            settings: preferences.reader,
            client: client,
            bookId: resolvedBookID,
            itemId: normalizedChapter.itemId,
            bookTitle: resolvedBookTitle,
            chapterTitle: normalizedChapter.title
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
        let requestID = playbackRequestID
        ttsAdvanceGen &+= 1
        let gen = ttsAdvanceGen
        let expectedCurrentID = current.itemId
        let bookID = current.bookId.isEmpty ? activeTTSBookID : current.bookId
        var loaded = await OfflineBookCache.shared.chapter(bookId: bookID, itemId: nextItemID)
        guard requestID == playbackRequestID, gen == ttsAdvanceGen, !Task.isCancelled,
              activeVideoSession == nil, !audioEngine.isPlaying,
              activeTTSChapter?.itemId == expectedCurrentID else { return }
        if loaded == nil, let client {
            // Go Core caches fetched Fanqie chapters under its bounded `bookCacheBytes` LRU;
            // avoid duplicating transient TTS reads into user-managed `OfflineBookCache`.
            if let fetched = try? await client.fanqieChapter(bookId: bookID, itemId: nextItemID) {
                loaded = fetched
            }
        }
        guard requestID == playbackRequestID, gen == ttsAdvanceGen, !Task.isCancelled,
              activeVideoSession == nil, !audioEngine.isPlaying,
              activeTTSChapter?.itemId == expectedCurrentID else { return }
        guard let next = loaded else {
            AudioSessionCoordinator.shared.activate(.idle)
            showToast("下一章加载失败，已停止朗读")
            return
        }
        let resolvedNextBookID = next.bookId.isEmpty ? bookID : next.bookId
        let resolvedNextBookTitle: String = {
            if !next.bookTitle.isEmpty { return next.bookTitle }
            if !activeTTSBookTitle.isEmpty { return activeTTSBookTitle }
            return activeReaderCard?.title ?? ""
        }()
        var normalizedNext = next
        if normalizedNext.bookId.isEmpty { normalizedNext.bookId = resolvedNextBookID }
        if normalizedNext.bookTitle.isEmpty && !resolvedNextBookTitle.isEmpty {
            normalizedNext.bookTitle = resolvedNextBookTitle
        }
        activeTTSBookID = resolvedNextBookID
        activeTTSBookTitle = resolvedNextBookTitle
        activeTTSChapter = normalizedNext
        activeReaderSyncedChapter = normalizedNext
        if let client {
            try? await client.saveFanqieProgress(CoreReadProgress(
                bookId: activeTTSBookID,
                itemId: normalizedNext.itemId,
                paragraph: 0
            ))
        }
        guard requestID == playbackRequestID, gen == ttsAdvanceGen, !Task.isCancelled,
              activeVideoSession == nil, !audioEngine.isPlaying else { return }
        ttsEngine.start(
            paragraphs: normalizedNext.paragraphs,
            fromParagraph: 0,
            settings: preferences.reader,
            client: client,
            bookId: activeTTSBookID,
            itemId: normalizedNext.itemId,
            bookTitle: resolvedNextBookTitle,
            chapterTitle: normalizedNext.title
        )
        let prefetchCount = preferences.reader.prefetchChapterCount
        if prefetchCount > 0 {
            let bookCard = CoreMediaCard(source: "fanqie", id: activeTTSBookID, title: resolvedNextBookTitle)
            prefetchFanqieChapters(book: bookCard, currentChapter: normalizedNext, toc: [], count: prefetchCount)
        }
    }

    private func triggerAdvanceFanqieTTSChapter() {
        ttsAdvanceTask?.cancel()
        ttsAdvanceTask = Task { @MainActor [weak self] in
            await self?.advanceFanqieTTSChapter()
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
        stopLaunchWarmup()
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
            let maxHeight = defaultMaxVideoHeight(forRequestedQuality: quality)
            let req = CorePlayRequest(
                source: card.source,
                id: card.id,
                routeId: routeId,
                episodeIndex: episodeIndex,
                episodeId: episodeId,
                quality: quality,
                audioQuality: coreSettings.biliAudioQuality,
                audioTrack: audioTrack,
                extra: card.extra,
                maxHeight: maxHeight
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
        guard let session = videoEngine.session else { return }
        if session.episodes.count > 1, let currentPos = session.episodePosition {
            if let nextPos = VideoPlaybackEngine.stepEpisodePosition(
                currentPos: currentPos,
                totalCount: session.episodes.count,
                delta: delta
            ) {
                let target = session.episodes[nextPos]
                await playVideo(card: session.asCard, episodeIndex: target.index, episodeId: target.id)
                return
            }
        }
        if delta > 0, let nextCard = session.nextCard {
            showToast("即将播放：\(nextCard.title)")
            await playVideo(card: nextCard, episodeIndex: 0)
            return
        }
        showToast(delta < 0 ? "已经是第一集" : "已经是最后一集")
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
        if let old {
            invalidateDetailCache(source: old.source, id: old.id)
        }
        Task {
            await flushAndCloseSession(old, pos: position, dur: duration, closeSession: true)
            await refreshHistory()
        }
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
        if let session {
            invalidateDetailCache(source: session.source, id: session.id)
        }

        await flushAndCloseSession(session, pos: pos, dur: dur, closeSession: true)
        await refreshHistory()
        reloadCoverBitmapsIfPurged()
        idleGate.wake()
        scheduleLaunchWarmup()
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
                _ = enqueueAudioProgress(flush: true, closeSession: true)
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
        guard let session = audioEngine.session else { return }
        invalidateDetailCache(source: session.source, id: session.id)
        let write = enqueueAudioProgress(flush: true, closeSession: true)
        audioEngine.stop()
        scheduleLaunchWarmup()
        Task {
            await write?.value
            await refreshHistory()
        }
    }

    // Snapshot the player and enqueue synchronously on the main actor. An
    // immediate stop or track change must not replace a pending pause report.
    private func enqueueAudioProgress(flush: Bool, closeSession: Bool) -> Task<Void, Never>? {
        guard let session = audioEngine.session else { return nil }
        let position = audioEngine.samplePosition()
        return enqueueProgress(session, pos: Int(position), dur: Int(audioEngine.durationSec),
                               closeSession: closeSession, flush: flush)
    }

    private func flushAndCloseSession(
        _ session: CorePlaySession?,
        pos: Int,
        dur: Int,
        closeSession: Bool,
        flush: Bool = true
    ) async {
        await enqueueProgress(session, pos: pos, dur: dur, closeSession: closeSession, flush: flush)?.value
    }

    private func enqueueProgress(
        _ session: CorePlaySession?, pos: Int, dur: Int, closeSession: Bool, flush: Bool
    ) -> Task<Void, Never>? {
        guard let client, let session, !session.sessionId.isEmpty else { return nil }
        let offline = session.sessionId.hasPrefix("offline-")
        if offline {
            guard pos > 0 else { return nil }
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
        let previous = progressWrites[id]?.write
        let ticket = UUID()
        let write = Task { [weak self] in
            await previous?.value
            try? await client.reportProgress(report)
            if closeSession && !offline {
                try? await client.closePlay(sessionId: id)
            }
            if self?.progressWrites[id]?.ticket == ticket { self?.progressWrites[id] = nil }
        }
        progressWrites[id] = (ticket, write)
        return write
    }

    public func updateXimalayaAlbumRule(albumID: String, rule: AlbumAudioRule) {
        preferences.ximalayaAlbumRules[albumID] = rule
        preferences.pruneXimalayaAlbumRules(keeping: albumID)
        if audioEngine.session?.id == albumID {
            audioEngine.setRate(rule.playbackRate)
            audioEngine.setSkipOutro(rule.skipOutroSec)
        }
    }

    /// Jumps directly from a Hongguo drama to its associated Fanqie original novel in the native reader.
    public func openFanqieOriginalNovel(bookId: String, title: String) {
        detachVideo()
        activeReaderInitialItemID = ""
        activeReaderCard = CoreMediaCard(source: AppleMode.fanqie.rawValue, id: bookId, title: title)
    }

    /// Reopens the Fanqie reader directly at the chapter currently being read aloud by TTS.
    @discardableResult
    public func openActiveTTSReader() -> Bool {
        guard ttsEngine.isSpeaking else { return false }
        let chapter = activeTTSChapter
        let bookID = !activeTTSBookID.isEmpty ? activeTTSBookID : (chapter?.bookId ?? "")
        guard !bookID.isEmpty else { return false }
        let resolvedTitle: String = {
            if let title = chapter?.bookTitle, !title.isEmpty { return title }
            if !activeTTSBookTitle.isEmpty { return activeTTSBookTitle }
            if let title = activeReaderCard?.title, !title.isEmpty { return title }
            return "番茄听书"
        }()
        detachVideo()
        activeAudioExpanded = false
        activeReaderInitialItemID = chapter?.itemId ?? ""
        let existing = activeReaderCard?.id == bookID ? activeReaderCard : nil
        activeReaderCard = CoreMediaCard(
            source: AppleMode.fanqie.rawValue,
            id: bookID,
            title: resolvedTitle,
            author: existing?.author ?? "",
            cover: existing?.cover ?? ""
        )
        HandoffCoordinator.shared.publish(HandoffPayload(
            kind: .read,
            source: AppleMode.fanqie.rawValue,
            id: bookID,
            title: resolvedTitle
        ))
        return true
    }

    // MARK: - Downloads & Offline Fanqie Cache

    public func refreshDownloads() async {
        guard let client else { return }
        if let items = try? await client.downloads() {
            downloads = items
        }
        await refreshOfflineBooks()
    }

    public func refreshOfflineBooks() async {
        offlineBooks = await OfflineBookCache.shared.listBooks()
    }

    public nonisolated static let cellularMaxVideoHeight = 1080

    /// Caps automatic video quality at 1080p on cellular/expensive networks while
    /// allowing users to manually pick any higher resolution (e.g. 2K/4K).
    public nonisolated static func defaultMaxVideoHeight(isCellular: Bool, requestedQuality: String) -> Int {
        guard isCellular, requestedQuality.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            return 0
        }
        return cellularMaxVideoHeight
    }

    private var isCellularOrExpensiveNetwork: Bool {
        let path = browsingNetwork.currentPath
        return path.usesInterfaceType(.cellular) || path.isExpensive
    }

    public func defaultMaxVideoHeight(forRequestedQuality quality: String) -> Int {
        Self.defaultMaxVideoHeight(isCellular: isCellularOrExpensiveNetwork, requestedQuality: quality)
    }

    public nonisolated static func allowsDownload(wifiOnly: Bool, isExpensive: Bool) -> Bool {
        !wifiOnly || !isExpensive
    }

    private var allowsDownloadOnCurrentNetwork: Bool {
        Self.allowsDownload(wifiOnly: preferences.wifiOnlyDownloads, isExpensive: isCellularOrExpensiveNetwork)
    }

    public func retryBiliDownload(jobId: String) async {
        guard let client else { return }
        guard allowsDownloadOnCurrentNetwork else {
            showToast("当前为蜂窝网络，已开启「仅 Wi-Fi 下载」")
            return
        }
        do {
            try await client.retryDownload(jobId: jobId)
            await refreshDownloads()
        } catch {
            showToast(error.localizedDescription)
        }
    }

    public func enqueueBiliDownload(card: CoreMediaCard, episode: CoreEpisode, quality: String = "") async {
        guard let client else { return }
        guard allowsDownloadOnCurrentNetwork else {
            showToast("当前为蜂窝网络，已开启「仅 Wi-Fi 下载」")
            return
        }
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

    public func cancelFanqieBookCache(bookID: String? = nil) {
        if let bookID {
            fanqieBookCacheTasks.removeValue(forKey: bookID)?.cancel()
        } else {
            for task in fanqieBookCacheTasks.values {
                task.cancel()
            }
            fanqieBookCacheTasks.removeAll()
        }
    }

    public func cacheFanqieChapters(book: CoreMediaCard, chapters: [CoreEpisode], startIndex: Int, count: Int?) async {
        guard let client else { return }
        guard allowsDownloadOnCurrentNetwork else {
            showToast("当前为蜂窝网络，已开启「仅 Wi-Fi 下载」")
            return
        }
        let slice: ArraySlice<CoreEpisode>
        if let count {
            let end = min(chapters.count, max(0, startIndex) + count)
            slice = chapters[min(startIndex, chapters.count)..<end]
        } else {
            slice = chapters[min(startIndex, chapters.count)...]
        }
        guard !slice.isEmpty else { return }
        cancelFanqieBookCache(bookID: book.id)
        let batchTask = Task { @MainActor [weak self] in
            guard let self else { return }
            self.showToast("开始缓存 \(slice.count) 章到本地…")
            var cachedCount = 0
            var added = 0
            var stoppedForCellular = false
            var lastTitle = book.title
            var lastTotal = chapters.count
            for ep in slice {
                if Task.isCancelled { break }
                if !self.allowsDownloadOnCurrentNetwork {
                    stoppedForCellular = true
                    break
                }
                if await OfflineBookCache.shared.hasChapter(bookId: book.id, itemId: ep.id) {
                    cachedCount += 1
                    continue
                }
                if let ch = try? await client.fanqieChapter(bookId: book.id, itemId: ep.id), !ch.paragraphs.isEmpty {
                    if Task.isCancelled { break }
                    guard await OfflineBookCache.shared.saveChapter(ch, author: book.author, cover: book.cover, deferMeta: true) else { continue }
                    if !ch.bookTitle.isEmpty { lastTitle = ch.bookTitle }
                    lastTotal = max(lastTotal, ch.total)
                    added += 1
                    cachedCount += 1
                }
            }
            if Task.isCancelled {
                self.offlineBooks = await OfflineBookCache.shared.listBooks()
                return
            }
            var indexed = true
            if cachedCount > 0 {
                indexed = await OfflineBookCache.shared.refreshMeta(bookId: book.id, title: lastTitle, author: book.author, cover: book.cover, totalChapters: lastTotal)
            }
            self.offlineBooks = await OfflineBookCache.shared.listBooks()
            guard !Task.isCancelled else { return }
            if stoppedForCellular {
                self.showToast("已切换至蜂窝网络，暂停缓存《\(book.title)》（本次新增 \(added) 章）")
                return
            }
            guard indexed else { self.showToast("章节已保存，索引写入失败，请检查存储空间"); return }
            self.showToast("《\(book.title)》新增 \(added) 章，已有 \(cachedCount - added) 章，失败 \(slice.count - cachedCount) 章")
        }
        fanqieBookCacheTasks[book.id] = batchTask
        await batchTask.value
        if fanqieBookCacheTasks[book.id] == batchTask {
            fanqieBookCacheTasks.removeValue(forKey: book.id)
        }
    }

    /// Resolves the next `count` chapter IDs after `currentChapter` using `toc` when available,
    /// falling back to `currentChapter.nextId`.
    nonisolated static func upcomingFanqieChapterIDs(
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

    /// Silently warms up to `count` upcoming Fanqie chapters inside Go Core's bounded
    /// `fanqie/cache` (controlled by `clearAllCaches(scope: "books")`), without duplicating
    /// bytes into user-managed `OfflineBookCache` or polluting "我的离线缓存".
    public func prefetchFanqieChapters(
        book: CoreMediaCard,
        currentChapter: CoreReadChapter,
        toc: [CoreEpisode],
        count: Int,
        onChapterCached: (@MainActor (String) -> Void)? = nil
    ) {
        fanqiePrefetchTask?.cancel()
        fanqiePrefetchTask = nil
        guard count > 0, let client, allowsDownloadOnCurrentNetwork else { return }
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
            if useTOC {
                for itemID in plannedIDs {
                    guard !Task.isCancelled, let self, self.allowsDownloadOnCurrentNetwork else { break }
                    let cacheKey = "\(bookID)::\(itemID)"
                    if self.prefetchedFanqieChapters.contains(cacheKey) {
                        continue
                    }
                    if await OfflineBookCache.shared.hasChapter(bookId: bookID, itemId: itemID) {
                        continue
                    }
                    if let fetched = try? await client.fanqieChapter(bookId: bookID, itemId: itemID),
                       !fetched.paragraphs.isEmpty {
                        if self.prefetchedFanqieChapters.count >= 256 {
                            self.prefetchedFanqieChapters.removeAll(keepingCapacity: true)
                        }
                        self.prefetchedFanqieChapters.insert(cacheKey)
                        onChapterCached?(itemID)
                    }
                    try? await Task.sleep(for: .milliseconds(120))
                }
            } else {
                // Follow nextId links when TOC hasn't loaded yet (e.g. background TTS continuation).
                var nextID = currentChapter.nextId
                var remaining = count
                var visited: Set<String> = [currentChapter.itemId]
                while remaining > 0, !nextID.isEmpty, !visited.contains(nextID), !Task.isCancelled {
                    guard let self, self.allowsDownloadOnCurrentNetwork else { break }
                    visited.insert(nextID)
                    remaining -= 1
                    if let existing = await OfflineBookCache.shared.chapter(bookId: bookID, itemId: nextID),
                       !existing.paragraphs.isEmpty {
                        nextID = existing.nextId
                        continue
                    }
                    guard let fetched = try? await client.fanqieChapter(bookId: bookID, itemId: nextID),
                          !fetched.paragraphs.isEmpty else { break }
                    let cacheKey = "\(bookID)::\(nextID)"
                    if self.prefetchedFanqieChapters.count >= 256 {
                        self.prefetchedFanqieChapters.removeAll(keepingCapacity: true)
                    }
                    self.prefetchedFanqieChapters.insert(cacheKey)
                    onChapterCached?(nextID)
                    nextID = fetched.nextId
                    try? await Task.sleep(for: .milliseconds(120))
                }
            }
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
                stopLaunchWarmup()
                clearFeedCache()
                channelsByMode.removeAll()
                preparedModes.removeAll()
                clearAllBrowseErrors()
                purgeCoverBitmaps()
                await catalogImages.clearMemory()
                await catalogImages.clearEncodedCache()
                lastSyncNotice = "已从云端拉取 \(res.logins) 份登录数据"
                await refreshAuthAndSettings()
                await refreshHistory()
                if !inBackground && activeVideoSession == nil && activeReaderCard == nil {
                    reloadCoverBitmapsIfPurged()
                }
                scheduleLaunchWarmup()
            }
            showToast(lastSyncNotice)
        } catch {
            showToast(error.localizedDescription)
        }
    }

    private var isWebDAVConfigured: Bool {
        !webdavView.url.isEmpty && webdavView.passwordSet && webdavView.passphraseSet
    }

    static func webdavSyncFingerprint(auth: CoreAuthStatus, settings: CoreSettings) -> String {
        let authParts = auth.modes.keys.sorted().map { mode -> String in
            let st = auth.modes[mode]
            return "\(mode):\(st?.signedIn == true ? 1 : 0):\(st?.account ?? "")"
        }.joined(separator: "|")
        return "\(authParts)#\(settings.proxyUrl)#\(settings.cacheMiB)#\(settings.adaptiveCache)#\(settings.biliAudioQuality)"
    }

    static func shouldInvalidateCachesAfterWebDAVRestore(
        beforeAuth: CoreAuthStatus,
        beforeSettings: CoreSettings,
        afterAuth: CoreAuthStatus,
        afterSettings: CoreSettings
    ) -> Bool {
        webdavSyncFingerprint(auth: beforeAuth, settings: beforeSettings)
            != webdavSyncFingerprint(auth: afterAuth, settings: afterSettings)
    }

    private func silentWebDAVRestoreIfConfigured(scheduleWarmupAfter: Bool = false) async {
        defer {
            if scheduleWarmupAfter { scheduleLaunchWarmup() }
        }
        guard let client, isWebDAVConfigured else { return }
        let beforeAuth = authStatus
        let beforeSettings = coreSettings
        if let res = try? await client.restoreWebDAV() {
            await refreshAuthAndSettings()
            await refreshHistory()
            lastSyncNotice = "启动静默同步完成（\(res.logins) 份）"
            if Self.shouldInvalidateCachesAfterWebDAVRestore(
                beforeAuth: beforeAuth,
                beforeSettings: beforeSettings,
                afterAuth: authStatus,
                afterSettings: coreSettings
            ) {
                stopLaunchWarmup()
                clearFeedCache()
                channelsByMode.removeAll()
                preparedModes.removeAll()
                clearAllBrowseErrors()
                purgeCoverBitmaps()
                await catalogImages.clearMemory()
                if !inBackground && activeVideoSession == nil && activeReaderCard == nil {
                    reloadCoverBitmapsIfPurged()
                }
                if !scheduleWarmupAfter {
                    scheduleLaunchWarmup()
                }
            }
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
                if audioEngine.isPlaying {
                    audioEngine.togglePlayPause()
                } else if ttsEngine.isSpeaking {
                    ttsEngine.togglePause()
                } else if audioEngine.hasActiveSession {
                    audioEngine.togglePlayPause()
                }
            } else {
                if audioEngine.isPlaying {
                    activeAudioExpanded = true
                } else if ttsEngine.isSpeaking {
                    openActiveTTSReader()
                } else if audioEngine.hasActiveSession {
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
        let snapshot = preferences
        let key = Self.preferencesKey
        preferencesSaveTask?.cancel()
        preferencesSaveTask = Task { [weak self] in
            do { try await Task.sleep(for: .milliseconds(250)) } catch { return }
            let encoded = await Task.detached(priority: .utility) {
                try? CoreJSON.encoder().encode(snapshot)
            }.value
            guard !Task.isCancelled, let self, let data = encoded else { return }
            if self.preferenceDefaults === UserDefaults.standard {
                OpenAITTSKeychain.save(snapshot.reader.openAITTS.apiKey)
            }
            self.preferenceDefaults.set(data, forKey: key)
        }
    }

    private func flushPreferences() {
        preferencesSaveTask?.cancel()
        preferencesSaveTask = nil
        if preferenceDefaults === UserDefaults.standard {
            OpenAITTSKeychain.save(preferences.reader.openAITTS.apiKey)
        }
        if let data = try? CoreJSON.encoder().encode(preferences) {
            preferenceDefaults.set(data, forKey: Self.preferencesKey)
        }
    }

    private func upsertDownload(_ item: CoreDownloadItem) {
        if let idx = downloads.firstIndex(where: { $0.jobId == item.jobId }) {
            downloads[idx] = item
        } else {
            downloads.insert(item, at: 0)
        }
        syncDownloadLiveActivity(latest: item)
        if inBackground && activeDownloadCount == 0 {
            stopEventStream()
            if canTrimInBackground && backgroundTrimTask == nil {
                AudioSessionCoordinator.shared.activate(.idle)
                let steps: [@MainActor () async -> Void] = [
                    { [weak self] in
                        self?.purgeCoverBitmaps()
                        await self?.catalogImages.clearMemory()
                    },
                    { [weak self] in self?.evictInactiveFeeds() },
                    { await CoreRuntime.shared.trim(level: 15) },
                    { await CoreRuntime.shared.suspend() },
                ]
                backgroundTrimTask = Self.scheduleBackgroundTrim(
                    after: { try? await Task.sleep(for: .seconds(5)) },
                    whileIdle: { [weak self] in self?.canTrimInBackground == true },
                    steps: steps
                )
            }
        }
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

    private enum ParsedCoreEvent: Sendable {
        case hongguoPreview(channel: String, requestId: String, stage: String, page: CoreFeedPage)
        case downloadUpdated(CoreDownloadItem)
        case authUpdated(mode: String?)
        case toast(String)
        case unknown
    }

    private nonisolated static func parseCoreEvent(_ data: Data) -> ParsedCoreEvent? {
        struct Envelope: Decodable {
            let type: String
        }
        guard let env = try? CoreJSON.decoder().decode(Envelope.self, from: data) else { return nil }
        switch env.type {
        case "hongguo.preview":
            struct PreviewPayload: Decodable {
                let channel: String?
                let requestId: String?
                let stage: String?
                let page: CoreFeedPage

                enum CodingKeys: String, CodingKey {
                    case channel, requestId, stage
                }

                init(from decoder: Decoder) throws {
                    let c = try decoder.container(keyedBy: CodingKeys.self)
                    channel = try c.decodeIfPresent(String.self, forKey: .channel)
                    requestId = try c.decodeIfPresent(String.self, forKey: .requestId)
                    stage = try c.decodeIfPresent(String.self, forKey: .stage)
                    page = try CoreFeedPage(from: decoder)
                }
            }
            struct PreviewEvent: Decodable {
                let payload: PreviewPayload
            }
            guard let ev = try? CoreJSON.decoder().decode(PreviewEvent.self, from: data) else { return nil }
            return .hongguoPreview(
                channel: ev.payload.channel ?? "discover",
                requestId: ev.payload.requestId ?? "",
                stage: ev.payload.stage ?? "",
                page: ev.payload.page
            )
        case CoreEvent.downloadUpdated:
            struct DownloadEvent: Decodable {
                let payload: CoreDownloadItem
            }
            guard let parsed = try? CoreJSON.decoder().decode(DownloadEvent.self, from: data) else { return nil }
            return .downloadUpdated(parsed.payload)
        case CoreEvent.authUpdated:
            struct AuthPayload: Decodable { let mode: String? }
            struct AuthEvent: Decodable { let payload: AuthPayload }
            let mode = (try? CoreJSON.decoder().decode(AuthEvent.self, from: data))?.payload.mode
            return .authUpdated(mode: mode)
        case CoreEvent.toast:
            struct ToastPayload: Decodable { let message: String? }
            struct ToastEvent: Decodable { let payload: ToastPayload }
            guard let msg = (try? CoreJSON.decoder().decode(ToastEvent.self, from: data))?.payload.message, !msg.isEmpty else {
                return .unknown
            }
            return .toast(msg)
        default:
            return .unknown
        }
    }

    private func stopEventStream() {
        eventTask?.cancel()
        eventTask = nil
        eventTaskClientID = nil
    }

    private func startEventStream(client: CoreClient) {
        let clientID = ObjectIdentifier(client)
        if let existing = eventTask, !existing.isCancelled, eventTaskClientID == clientID {
            return
        }
        stopEventStream()
        eventTaskClientID = clientID
        eventTask = Task.detached(priority: .utility) { [weak self] in
            var backoffSec: UInt64 = 2
            while !Task.isCancelled {
                guard let ws = try? client.eventsWebSocket() else {
                    try? await Task.sleep(for: .seconds(backoffSec))
                    backoffSec = min(backoffSec * 2, 15)
                    continue
                }
                while !Task.isCancelled {
                    do {
                        let message = try await withTaskCancellationHandler {
                            try await ws.receive()
                        } onCancel: {
                            ws.cancel(with: .goingAway, reason: nil)
                        }
                        guard !Task.isCancelled else { break }
                        backoffSec = 2
                        let data: Data?
                        switch message {
                        case .string(let s): data = Data(s.utf8)
                        case .data(let d): data = d
                        @unknown default: data = nil
                        }
                        guard let data, let parsed = Self.parseCoreEvent(data) else {
                            continue
                        }
                        guard !Task.isCancelled else { break }
                        await self?.handleParsedCoreEvent(parsed)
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

    private func handleParsedCoreEvent(_ event: ParsedCoreEvent) async {
        switch event {
        case .hongguoPreview(let channel, let id, let stage, let page):
            guard ["discover", "recommend", "live_action", "comic"].contains(channel) else { return }
            let key = feedKey(mode: .hongguo, channel: channel)
            guard !id.isEmpty, let requestID = feedRequests[key]?.id, requestID.uuidString == id,
                  feedByModeChannel[key] == nil,
                  !page.items.isEmpty, !page.hasMore, page.nextCursor.isEmpty else { return }
            guard !protectedRequests.contains(requestID) else { return }
            if let previous = feedPreviews[key] {
                guard stage == "tab",
                      page.extendsHongguoPreview(previous) else { return }
            }
            setFeedPreview(page, for: key)
            touchFeedLRU(key)
        case .downloadUpdated(let item):
            upsertDownload(item)
        case .authUpdated(let raw):
            stopLaunchWarmup()
            if let raw, let mode = AppleMode(rawValue: raw) {
                detailCache.removeAll { $0.key.hasPrefix(raw + "::") }
                for key in Set(feedLRUOrder).union(feedRequests.keys) where key.hasPrefix(raw + "::") || (mode == .fanqie && key == "hongguo::track") {
                    evictFeed(key)
                }
                heads.removeAll { $0.0.feed.hasPrefix(raw + "::") || (mode == .fanqie && $0.0.feed == "hongguo::track") }
                channelsByMode[mode] = nil
                preparedModes.remove(mode)
                launchFallbacks[mode] = nil
                setBrowseError(nil, for: feedKey(mode: mode, channel: ""))
                if mode == .youtube { subscriptionID = "" }
                recommendationRevision[mode] = UUID()
            } else {
                clearFeedCache()
                channelsByMode.removeAll()
                preparedModes.removeAll()
                clearAllBrowseErrors()
            }
            purgeCoverBitmaps()
            await catalogImages.clearMemory()
            await catalogImages.clearEncodedCache()
            accountRevision = UUID()
            await refreshAuthAndSettings()
            if !inBackground && activeVideoSession == nil && activeReaderCard == nil {
                reloadCoverBitmapsIfPurged()
            }
            scheduleLaunchWarmup()
        case .toast(let msg):
            showToast(msg)
        case .unknown:
            break
        }
    }

    private func wireEngineCallbacks() {
        videoEngine.onEpisodeFinished = { [weak self] in
            guard let self, let session = self.videoEngine.session else { return }
            if let nextEp = session.nextEpisode {
                self.isAutoAdvancingVideo = true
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
            self?.stepAudioEpisode(\.nextEpisode)
        }
        audioEngine.onPreviousTrackRequested = { [weak self] in
            self?.stepAudioEpisode(\.previousEpisode)
        }

        videoEngine.onPeriodicProgress = { [weak self] in
            guard let self else { return }
            Task { @MainActor [weak self] in
                await self?.reportVideoProgress(flush: false, closeSession: false)
            }
        }

        audioEngine.onPeriodicProgress = { [weak self] in
            _ = self?.enqueueAudioProgress(flush: false, closeSession: false)
        }

        audioEngine.onPauseProgressFlush = { [weak self] in
            if let session = self?.audioEngine.session {
                self?.invalidateDetailCache(source: session.source, id: session.id)
            }
            guard let write = self?.enqueueAudioProgress(flush: true, closeSession: false) else { return }
            Task { @MainActor [weak self] in
                await write.value
                await self?.refreshHistory()
            }
        }

        ttsEngine.onChapterFinished = { [weak self] in
            self?.triggerAdvanceFanqieTTSChapter()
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
            } else if self.audioEngine.isPlaying {
                self.audioEngine.play()
            } else if self.ttsEngine.isSpeaking {
                if self.ttsEngine.isPaused { self.ttsEngine.resume() }
            } else if self.audioEngine.hasActiveSession {
                self.audioEngine.play()
            }
        }

        installUnifiedRemoteCommands()
    }

    private func stepAudioEpisode(_ target: KeyPath<CorePlaySession, CoreEpisode?>) {
        guard let session = audioEngine.session, let episode = session[keyPath: target] else { return }
        Task {
            guard audioEngine.session?.sessionId == session.sessionId else { return }
            await playXimalaya(card: session.asCard, episodeIndex: episode.index, episodeId: episode.id)
        }
    }

    var remoteTrackControls: RemoteTrackControls {
        if let video = activeVideoSession {
            return .init(source: .video, previous: video.previousEpisode != nil,
                         next: video.nextEpisode != nil || video.nextCard != nil)
        }
        if ttsEngine.isSpeaking && (!ttsEngine.isPaused || !audioEngine.hasActiveSession) {
            return .init(source: .reading, previous: false, next: activeTTSChapter?.nextId.isEmpty == false)
        }
        if let audio = audioEngine.session {
            return .init(source: .audio, previous: audio.previousEpisode != nil, next: audio.nextEpisode != nil)
        }
        return .init(source: .none, previous: false, next: false)
    }

    // Session and reading transitions only. Playback position updates shouldn't
    // touch the system command center or wake a polling timer.
    private func observeRemoteTracks() {
        let controls = withObservationTracking {
            remoteTrackControls
        } onChange: { [weak self] in
            Task { @MainActor [weak self] in self?.observeRemoteTracks() }
        }
        let center = MPRemoteCommandCenter.shared()
        center.nextTrackCommand.isEnabled = controls.next
        center.previousTrackCommand.isEnabled = controls.previous
    }

    private func installUnifiedRemoteCommands() {
        let center = MPRemoteCommandCenter.shared()
        for (command, target) in remoteCommandTargets {
            command.removeTarget(target)
        }
        remoteCommandTargets.removeAll()
        func bind(_ command: MPRemoteCommand, _ handler: @escaping @Sendable (MPRemoteCommandEvent) -> MPRemoteCommandHandlerStatus) {
            let token = command.addTarget(handler: handler)
            remoteCommandTargets.append((command, token))
        }
        bind(center.playCommand) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                if self.activeVideoSession != nil {
                    self.videoEngine.play()
                } else if self.audioEngine.isPlaying {
                    self.audioEngine.play()
                } else if self.ttsEngine.isSpeaking {
                    if self.ttsEngine.isPaused { self.ttsEngine.resume() }
                } else if self.audioEngine.hasActiveSession {
                    self.audioEngine.play()
                }
            }
            return .success
        }
        bind(center.pauseCommand) { [weak self] _ in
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
        bind(center.togglePlayPauseCommand) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                if self.activeVideoSession != nil {
                    self.videoEngine.togglePlayPause()
                } else if self.audioEngine.isPlaying {
                    self.audioEngine.togglePlayPause()
                } else if self.ttsEngine.isSpeaking {
                    self.ttsEngine.togglePause()
                } else if self.audioEngine.hasActiveSession {
                    self.audioEngine.togglePlayPause()
                }
            }
            return .success
        }
        center.skipBackwardCommand.preferredIntervals = [15]
        bind(center.skipBackwardCommand) { [weak self] _ in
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
        bind(center.skipForwardCommand) { [weak self] _ in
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
        bind(center.nextTrackCommand) { [weak self] event in
            guard event.command.isEnabled else { return .noSuchContent }
            Task { @MainActor [weak self] in
                guard let self else { return }
                let controls = self.remoteTrackControls
                guard controls.next else { return }
                switch controls.source {
                case .video: self.videoEngine.onEpisodeFinished?()
                case .audio: self.audioEngine.onNextTrackRequested?()
                case .reading: self.triggerAdvanceFanqieTTSChapter()
                case .none: break
                }
            }
            return .success
        }
        bind(center.previousTrackCommand) { [weak self] event in
            guard event.command.isEnabled else { return .noSuchContent }
            Task { @MainActor [weak self] in
                guard let self else { return }
                let controls = self.remoteTrackControls
                guard controls.previous else { return }
                switch controls.source {
                case .video: await self.stepVideoEpisode(delta: -1)
                case .audio: self.audioEngine.onPreviousTrackRequested?()
                case .reading, .none: break
                }
            }
            return .success
        }
        observeRemoteTracks()
    }
}

private extension CoreMediaCard {
    var displayCover: String {
        ImagePipeline.displayCoverURL(cover, source: source, mediaID: id)
    }
}

extension CoreFeedPage {
    func nextDrama(after card: CoreMediaCard) -> CoreMediaCard? {
        guard card.appleMode == .hongguo,
              let index = items.firstIndex(where: { $0.stableKey == card.stableKey }) else { return nil }
        return items.dropFirst(index + 1).first {
            $0.appleMode == .hongguo && !$0.id.isEmpty && $0.id != card.id &&
            !$0.isReservationOnly && !$0.isLive
        }
    }

    func extendsHongguoPreview(_ previous: CoreFeedPage) -> Bool {
        previous.positionKey.isEmpty && !previous.items.isEmpty &&
            items.count > previous.items.count &&
            items.starts(with: previous.items, by: { $0.stableKey == $1.stableKey })
    }

    /// Merge by identity, never by rank. Only the active page owns a cursor.
    func recoveringCatalogTail(from cached: CoreFeedPage, limit: Int = 300) -> CoreFeedPage? {
        guard !positionKey.isEmpty, positionKey == cached.positionKey, !items.isEmpty, items.count < limit else { return nil }
        var seen = Set(items.map(\.stableKey))
        var result = self
        let ranks = items.first?.badge == "TOP 1" ? Set(items.map(\.badge)) : []
        for card in cached.items where !ranks.contains(card.badge) && !card.isLive && card.source == items.first?.source && seen.insert(card.stableKey).inserted {
            var row = card
            row.cover = card.displayCover
            if !ranks.isEmpty && card.source == "hongguo" && card.badge.hasPrefix("TOP ") {
                row.badge = "TOP \(result.items.count + 1)"
            }
            result.items.append(row)
            if result.items.count == limit { break }
        }
        return result.items.count > items.count ? result : nil
    }

    /// Upgrade local-only preview=1 cover URLs (from background bindPreview)
    /// into display-repairable URLs, preferring fresh covers from `live` when available.
    func upgradingPreviewCovers(from live: CoreFeedPage? = nil) -> CoreFeedPage {
        var freshCovers: [String: String] = [:]
        if let live {
            for card in live.items where !card.cover.isEmpty {
                freshCovers[card.stableKey] = card.displayCover
            }
            for shelf in live.shelves {
                for card in shelf.items where !card.cover.isEmpty {
                    freshCovers[card.stableKey] = card.displayCover
                }
            }
        }
        func upgraded(_ card: CoreMediaCard) -> CoreMediaCard {
            var copy = card
            if let fresh = freshCovers[card.stableKey], !fresh.isEmpty {
                copy.cover = fresh
            } else {
                copy.cover = card.displayCover
            }
            return copy
        }
        var copy = self
        if let hero = copy.hero { copy.hero = upgraded(hero) }
        copy.items = copy.items.map(upgraded)
        copy.shelves = copy.shelves.map { shelf in
            var s = shelf
            s.items = s.items.map(upgraded)
            return s
        }
        return copy
    }

    /// Retain the visible window only within the same account and filter scope.
    /// Only the live result supplies pagination or updates existing metadata.
    func preservingOrder(of preview: CoreFeedPage?, keepRows: Bool = false) -> CoreFeedPage {
        guard let preview else { return self }
        // An explicit ranking supersedes the old occupants of those slots.
        if items.first?.badge == "TOP 1" {
            return keepRows ? recoveringCatalogTail(from: preview) ?? self : self
        }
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
            updated.items = preview.items.compactMap { card in
                guard seen.insert(card.stableKey).inserted else { return nil }
                if let liveCard = fresh[card.stableKey] { return liveCard }
                var upgraded = card
                upgraded.cover = card.displayCover
                return upgraded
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
