import Foundation
import Synchronization
import Testing
@testable import MyDouyinKit

private final class DirectCDNFallbackProtocol: URLProtocol, @unchecked Sendable {
    private static let pngData = Mutex<Data>(Data())

    static func setPayload(_ data: Data) {
        pngData.withLock { $0 = data }
    }

    override class func canInit(with request: URLRequest) -> Bool {
        request.url?.host == "i.ytimg.com"
    }

    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let data = Self.pngData.withLock { $0 }
        guard let url = request.url, !data.isEmpty,
              let response = HTTPURLResponse(url: url, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "image/png"]) else {
            client?.urlProtocol(self, didFailWithError: URLError(.fileDoesNotExist))
            return
        }
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .allowed)
        client?.urlProtocol(self, didLoad: data)
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}

struct AuditR7Wave2Tests {
    // MARK: - P1-3: WebDAV restore diff gating

    @Test @MainActor func webdavRestoreOnlyInvalidatesCachesWhenAuthOrSettingsChange() {
        var authA = CoreAuthStatus()
        var biliA = CoreAuthState()
        biliA.signedIn = true
        biliA.account = "alice"
        authA.modes["bili"] = biliA

        let settingsA = CoreSettings()

        // Unchanged auth & settings must NOT trigger cache destruction.
        #expect(!AppStore.shouldInvalidateCachesAfterWebDAVRestore(
            beforeAuth: authA,
            beforeSettings: settingsA,
            afterAuth: authA,
            afterSettings: settingsA
        ))

        // Login change triggers invalidation.
        var authB = authA
        var yt = CoreAuthState()
        yt.signedIn = true
        yt.account = "yt-user"
        authB.modes["youtube"] = yt
        #expect(AppStore.shouldInvalidateCachesAfterWebDAVRestore(
            beforeAuth: authA,
            beforeSettings: settingsA,
            afterAuth: authB,
            afterSettings: settingsA
        ))

        // Proxy or cache setting change triggers invalidation.
        var settingsB = settingsA
        settingsB.proxyUrl = "http://127.0.0.1:7890"
        #expect(AppStore.shouldInvalidateCachesAfterWebDAVRestore(
            beforeAuth: authA,
            beforeSettings: settingsA,
            afterAuth: authA,
            afterSettings: settingsB
        ))
    }

    // MARK: - P1-4: Background TTS skips blocking whole-chapter predownload

    @Test @MainActor func ttsSkipsBlockingPredownloadInBackgroundAndForLargeChapters() {
        // Background listening must ALWAYS stream immediately via AVPlayer without blocking download.
        #expect(!DualEngineTTS.shouldPredownloadChapterAudio(
            inBackground: true,
            hasDenseExact: false,
            spokenParaCount: 20,
            sizeBytes: 1_500_000
        ))
        // Dense exact timestamps already exist -> no predownload needed.
        #expect(!DualEngineTTS.shouldPredownloadChapterAudio(
            inBackground: false,
            hasDenseExact: true,
            spokenParaCount: 20,
            sizeBytes: 1_500_000
        ))
        // Compact foreground chapter (<= 4 MiB) shares one local download with alignment.
        #expect(DualEngineTTS.shouldPredownloadChapterAudio(
            inBackground: false,
            hasDenseExact: false,
            spokenParaCount: 20,
            sizeBytes: 2_500_000
        ))
        // Large or unknown-size chapter streams immediately without stalling playback startup.
        #expect(!DualEngineTTS.shouldPredownloadChapterAudio(
            inBackground: false,
            hasDenseExact: false,
            spokenParaCount: 20,
            sizeBytes: 12 * 1024 * 1024
        ))
        #expect(!DualEngineTTS.shouldPredownloadChapterAudio(
            inBackground: false,
            hasDenseExact: false,
            spokenParaCount: 20,
            sizeBytes: 0
        ))
    }

    // MARK: - P1-5: CachedBookSummary cover URL fallback

    @Test func cachedBookSummaryResolvesPersistedOrSynthesizedCoverURL() throws {
        let endpoint = CoreEndpoint(apiBaseUrl: "http://127.0.0.1:43210", token: "tok-book")
        let client = try CoreClient(endpoint: endpoint, embedded: false)
        defer { client.invalidate() }

        let withCover = CachedBookSummary(
            bookId: "7276384138653862966",
            bookTitle: "测试小说",
            author: "作者",
            cover: "https://p3-novel.byteimg.com/cover.jpg",
            cachedChapterCount: 10,
            totalChapters: 100,
            sizeBytes: 10240,
            updatedAt: Date()
        )
        #expect(withCover.resolvedCoverURL(client: client) == "https://p3-novel.byteimg.com/cover.jpg")

        let strippedCover = CachedBookSummary(
            bookId: "7276384138653862966",
            bookTitle: "测试小说",
            author: "作者",
            cover: "",
            cachedChapterCount: 10,
            totalChapters: 100,
            sizeBytes: 10240,
            updatedAt: Date()
        )
        let synthesized = strippedCover.resolvedCoverURL(client: client)
        #expect(synthesized.contains("/api/v1/image"))
        #expect(synthesized.contains("source=fanqie"))
        #expect(synthesized.contains("cover=7276384138653862966"))
        #expect(synthesized.contains("token=tok-book"))
        #expect(strippedCover.resolvedCoverURL(client: nil).isEmpty)
    }

    // MARK: - P1-6: CoverResponseCache metadata dedup & lock-free I/O + ImagePipeline fallback backfill

    @Test func coverResponseCacheDedupsIdenticalAndOverwritesEqualSizeDifferentBytes() throws {
        let dir = try coverTestDirectory()
        let urlCache = URLCache(memoryCapacity: 2 * 1024 * 1024, diskCapacity: 2 * 1024 * 1024, directory: dir)
        let cache = CoverResponseCache(urlCache: urlCache, directory: dir)
        let key = String(repeating: "a", count: 64)
        let now = Date()

        let first = Data("12345678".utf8)
        let secondSameSize = Data("87654321".utf8)

        cache.store(first, key: key, now: now)
        #expect(cache.data(key: key, now: now) == first)

        // Identical bytes later must NOT extend original TTL.
        cache.store(first, key: key, now: now.addingTimeInterval(3600))
        #expect(cache.data(key: key, now: now.addingTimeInterval(86_401)) == nil)

        // Equal-size different bytes MUST overwrite cleanly.
        let freshNow = now.addingTimeInterval(86_500)
        cache.store(first, key: key, now: freshNow)
        cache.store(secondSameSize, key: key, now: freshNow.addingTimeInterval(1))
        #expect(cache.data(key: key, now: freshNow.addingTimeInterval(2)) == secondSameSize)
    }

    @Test func imagePipelineDirectCDNAndFallbackBackfillAlignWithMemoryDigest() async throws {
        let dir = try coverTestDirectory()
        let pipeline = ImagePipeline(cacheDirectory: dir)
        await pipeline.configure(
            endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1:49999", token: "tok"),
            embedded: false
        )
        let png = try makeSamplePNG(width: 24, height: 24)
        let primaryKeyRAM = String(repeating: "9", count: 64)
        let primaryKeyDisk = String(repeating: "8", count: 64)

        // Direct HTTPS CDN digest matches memoryDigest even when local == false.
        let cdnURL = "https://i.ytimg.com/vi/0SXVsOH_HLw/hqdefault.jpg"
        let digest = ImagePipeline.memoryDigest(rawURL: cdnURL, source: "youtube")
        #expect(digest.count == 64)
        await pipeline.storeEncodedCover(png, key: digest)

        // Direct loadImage on non-local HTTPS CDN URL hits encodedCache via staticCDNDigest and aligns with memoryCover.
        let loadedDirect = await pipeline.loadImage(rawURL: cdnURL, source: "youtube", maxPixelDimension: 520)
        #expect(loadedDirect != nil)
        #expect(pipeline.memoryCover(rawURL: cdnURL, source: "youtube", maxPixels: 520) === loadedDirect)

        // Case 1: cached-cover:<primaryKeyRAM> falls back to RAM-cached YouTube hqdefault,
        // aliases RAM under primaryKeyRAM, AND backfills encodedCache!
        let missingRAM = "cached-cover:\(primaryKeyRAM)"
        let fallbackFromRAM = await pipeline.loadCover(
            rawURL: missingRAM,
            source: "youtube",
            mediaID: "0SXVsOH_HLw",
            previous: "",
            maxPixels: 520,
            allowSnapshotRepair: true
        )
        #expect(fallbackFromRAM != nil)
        #expect(pipeline.memoryCover(rawURL: missingRAM, source: "youtube", maxPixels: 520) === fallbackFromRAM)
        await pipeline.clearMemory()
        #expect(await pipeline.hasLocalCovers([missingRAM]))

        // Case 2: After RAM is cleared, cached-cover:<primaryKeyDisk> falls back to disk-cached
        // YouTube hqdefault, decodes off-thread, AND backfills encodedCache under primaryKeyDisk!
        let missingDisk = "cached-cover:\(primaryKeyDisk)"
        let fallbackFromDisk = await pipeline.loadCover(
            rawURL: missingDisk,
            source: "youtube",
            mediaID: "0SXVsOH_HLw",
            previous: "",
            maxPixels: 520,
            allowSnapshotRepair: true
        )
        #expect(fallbackFromDisk != nil)
        #expect(pipeline.memoryCover(rawURL: missingDisk, source: "youtube", maxPixels: 520) === fallbackFromDisk)
        await pipeline.clearMemory()
        #expect(await pipeline.hasLocalCovers([missingDisk]))
    }

    // MARK: - P1-7: Single O(1) memoryPurgeGeneration signal

    @Test @MainActor func appStorePurgeCoverBitmapsIncrementsGeneration() {
        let suite = "AuditR7Wave2Tests.Purge.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite) ?? .standard
        defer { UserDefaults.standard.removePersistentDomain(forName: suite) }

        let store = AppStore(preferenceDefaults: defaults)
        let initial = store.memoryPurgeGeneration
        let initialReload = store.coverReloadGeneration

        // Reload without a prior purge is a no-op.
        store.reloadCoverBitmapsIfPurged()
        #expect(store.coverReloadGeneration == initialReload)

        store.purgeCoverBitmaps()
        #expect(store.memoryPurgeGeneration == initial + 1)
        store.purgeCoverBitmaps()
        #expect(store.memoryPurgeGeneration == initial + 2)

        // Reload in foreground bumps coverReloadGeneration once and resets purged state.
        store.reloadCoverBitmapsIfPurged()
        #expect(store.coverReloadGeneration == initialReload + 1)
        store.reloadCoverBitmapsIfPurged()
        #expect(store.coverReloadGeneration == initialReload + 1)

        // Purging while backgrounded must not trigger reload until foregrounded.
        store.handleEnterBackground()
        store.purgeCoverBitmaps()
        store.reloadCoverBitmapsIfPurged()
        #expect(store.coverReloadGeneration == initialReload + 1)
    }

    @Test func cellularVideoQualityCapAllowsManualOverride() throws {
        #expect(AppStore.defaultMaxVideoHeight(isCellular: false, requestedQuality: "") == 0)
        #expect(AppStore.defaultMaxVideoHeight(isCellular: true, requestedQuality: "") == 1080)
        #expect(AppStore.defaultMaxVideoHeight(isCellular: true, requestedQuality: "   ") == 1080)
        // Explicit user quality selection (e.g. 2K/4K) must bypass the cellular cap.
        #expect(AppStore.defaultMaxVideoHeight(isCellular: true, requestedQuality: "2160") == 0)
        #expect(AppStore.defaultMaxVideoHeight(isCellular: true, requestedQuality: "120") == 0)

        let req = CorePlayRequest(source: "youtube", id: "dQw4w9WgXcQ", maxHeight: 1080)
        let encoded = try CoreJSON.encoder().encode(req)
        let decoded = try CoreJSON.decoder().decode(CorePlayRequest.self, from: encoded)
        #expect(decoded.maxHeight == 1080)
    }

    @Test @MainActor func youtubeShelfWindowSyncReplacesRefreshedShelfWithoutResettingSameSnapshot() throws {
        let previewShelf = try CoreJSON.decoder().decode(
            CoreShelf.self,
            from: Data(#"{"id":"FEhistory","title":"历史记录","items":[{"source":"youtube","id":"vidA","title":"Old"}],"hasMore":true,"cursor":"FEhistory|c1"}"#.utf8)
        )
        let liveShelf = try CoreJSON.decoder().decode(
            CoreShelf.self,
            from: Data(#"{"id":"FEhistory","title":"历史记录","items":[{"source":"youtube","id":"vidB","title":"New"},{"source":"youtube","id":"vidA","title":"Old"}],"hasMore":true,"cursor":"FEhistory|c2"}"#.utf8)
        )

        let window = YouTubeShelfWindow(previewShelf)
        #expect(window.items.map(\.id) == ["vidA"])
        #expect(window.cursor == "FEhistory|c1")

        // Identical source shelf is a no-op.
        window.sync(with: previewShelf)
        #expect(window.items.map(\.id) == ["vidA"])
        #expect(window.cursor == "FEhistory|c1")

        // Updated shelf (preview -> live or pull-to-refresh) replaces items and cursor cleanly.
        window.sync(with: liveShelf)
        #expect(window.items.map(\.id) == ["vidB", "vidA"])
        #expect(window.shown == 2)
        #expect(window.cursor == "FEhistory|c2")
    }

    @Test @MainActor func detailCacheInvalidationAndWifiOnlyDownloadPolicy() throws {
        let suite = "AuditR7Wave2Tests.DetailAndWiFi.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite) ?? .standard
        defer { UserDefaults.standard.removePersistentDomain(forName: suite) }

        let store = AppStore(preferenceDefaults: defaults)
        let detailA = try CoreJSON.decoder().decode(
            CoreDetail.self,
            from: Data(#"{"card":{"source":"hongguo","id":"1001","title":"剧A"},"resumeEpisodeIndex":0}"#.utf8)
        )
        let detailB = try CoreJSON.decoder().decode(
            CoreDetail.self,
            from: Data(#"{"card":{"source":"fanqie","id":"2002","title":"书B"},"resumeEpisodeIndex":1}"#.utf8)
        )
        store.cacheDetail(detailA)
        store.cacheDetail(detailB)
        #expect(store.cachedDetail(source: "hongguo", id: "1001") != nil)
        #expect(store.cachedDetail(source: "fanqie", id: "2002") != nil)

        // Invalidating one item leaves other cached details intact.
        store.invalidateDetailCache(source: "hongguo", id: "1001")
        #expect(store.cachedDetail(source: "hongguo", id: "1001") == nil)
        #expect(store.cachedDetail(source: "fanqie", id: "2002") != nil)

        // Closing reader clears that book's cached detail so returning to detail fetches latest progress.
        store.activeReaderCard = CoreMediaCard(source: "fanqie", id: "2002", title: "书B")
        store.activeReaderCard = nil
        #expect(store.cachedDetail(source: "fanqie", id: "2002") == nil)

        // Wi-Fi-only download gate applies uniformly to new downloads and retries.
        #expect(AppStore.allowsDownload(wifiOnly: true, isExpensive: false))
        #expect(!AppStore.allowsDownload(wifiOnly: true, isExpensive: true))
        #expect(AppStore.allowsDownload(wifiOnly: false, isExpensive: true))
        #expect(AppStore.allowsDownload(wifiOnly: false, isExpensive: false))
    }

    // MARK: - P2-2: LiveActivityBridge latest-wins coalescing

    @Test @MainActor func latestOpCoalescerDropsIntermediateBurstsAndRunsLatest() async {
        let gate = AsyncStream<Void>.makeStream()
        let firstStarted = AsyncStream<Void>.makeStream()
        let executed = Mutex<[Int]>([])

        let coalescer = LatestOpCoalescer<Int> { op in
            executed.withLock { $0.append(op) }
            if op == 1 {
                firstStarted.continuation.yield()
                firstStarted.continuation.finish()
                for await _ in gate.stream { break }
            }
        }

        coalescer.enqueue(1)
        for await _ in firstStarted.stream { break }

        // Burst updates 2..5 while op 1 is in flight -> only 5 should run after 1 completes.
        coalescer.enqueue(2)
        coalescer.enqueue(3)
        coalescer.enqueue(4)
        coalescer.enqueue(5)

        gate.continuation.yield()
        gate.continuation.finish()
        await coalescer.waitUntilIdle()

        let observed = executed.withLock { $0 }
        #expect(observed == [1, 5])
    }

    // MARK: - P2-5: CoreEpisode/CoreComment non-empty stableID & FeedPositionStore debounced flush

    @Test func episodeAndCommentStableIDsAreNeverEmpty() throws {
        let emptyEpisode = try CoreJSON.decoder().decode(
            CoreEpisode.self,
            from: Data(#"{"index":3,"id":"","title":"第四集","ref":0}"#.utf8)
        )
        #expect(!emptyEpisode.stableID.isEmpty)
        #expect(emptyEpisode.stableID == "ep:3:第四集")

        let refEpisode = try CoreJSON.decoder().decode(
            CoreEpisode.self,
            from: Data(#"{"index":1,"id":"","title":"","ref":98765}"#.utf8)
        )
        #expect(refEpisode.stableID == "ref:98765:1")

        let explicitEpisode = CoreEpisode(index: 0, id: "ep-explicit", title: "一")
        #expect(explicitEpisode.stableID == "ep-explicit")

        let emptyComment = try CoreJSON.decoder().decode(
            CoreComment.self,
            from: Data(#"{"id":"","author":"路人甲","timeText":"刚刚","text":"好看"}"#.utf8)
        )
        #expect(!emptyComment.stableID.isEmpty)
        #expect(emptyComment.stableID.contains("路人甲"))

        let emptyReply = try CoreJSON.decoder().decode(
            CoreCommentReply.self,
            from: Data(#"{"id":"","author":"路人乙","timeText":"1分钟前","text":"同感"}"#.utf8)
        )
        #expect(!emptyReply.stableID.isEmpty)
        #expect(emptyReply.stableID.contains("路人乙"))
    }

    @Test @MainActor func feedPositionStoreDebouncesWritesFlushesAndCancelsOnClear() async throws {
        let suite = "AuditR7Wave2Tests.FeedPos.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { UserDefaults.standard.removePersistentDomain(forName: suite) }

        let store = FeedPositionStore(defaults: defaults)
        let anchor = FeedAnchor(saved: Date(), digest: FeedAnchor.hash("card-9"), index: 9, width: 393, offset: 420)
        store.save(anchor, for: "bili::home")

        // In-memory read is immediate even before debounce fires.
        #expect(store.read("bili::home")?.index == 9)

        // Clearing immediately cancels pending debounced write so cleared data never resurrects.
        store.clear()
        try await Task.sleep(for: .milliseconds(350))
        #expect(defaults.data(forKey: "catalog.positions.v1") == nil)

        // Saving + explicit flush writes synchronously to UserDefaults.
        store.save(anchor, for: "bili::home")
        FeedPositionStore.flush(defaults: defaults)
        let persisted = try #require(defaults.data(forKey: "catalog.positions.v1"))
        let decoded = try JSONDecoder().decode([String: FeedAnchor].self, from: persisted)
        #expect(decoded["bili::home"]?.index == 9)
    }
}
