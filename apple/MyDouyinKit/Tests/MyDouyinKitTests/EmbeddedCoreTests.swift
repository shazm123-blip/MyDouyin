#if os(macOS) && canImport(MyDouyinCore)
import Darwin
import Foundation
import MyDouyinCore
import Synchronization
import Testing
@testable import MyDouyinKit

/// Minimal stalling loopback TCP server used to verify end-to-end CGo request
/// cancellation (`MyDouyinCoreBeginRequest` / `RequestHandle` / `CancelRequest`).
private final class StallingLoopbackServer: @unchecked Sendable {
    let port: UInt16
    private let listenFD: Int32
    private let stopped = Atomic<Bool>(false)
    private let acceptedFD = Mutex<Int32>(-1)
    private let acceptedStream: AsyncStream<Void>
    private let acceptedContinuation: AsyncStream<Void>.Continuation
    private let disconnectedStream: AsyncStream<Void>
    private let disconnectedContinuation: AsyncStream<Void>.Continuation

    init() throws {
        let fd = Darwin.socket(AF_INET, SOCK_STREAM, 0)
        guard fd >= 0 else { throw POSIXError(.EIO) }
        var reuse: Int32 = 1
        _ = Darwin.setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &reuse, socklen_t(MemoryLayout<Int32>.size))

        var addr = sockaddr_in()
        addr.sin_len = UInt8(MemoryLayout<sockaddr_in>.size)
        addr.sin_family = sa_family_t(AF_INET)
        addr.sin_port = 0
        addr.sin_addr = in_addr(s_addr: inet_addr("127.0.0.1"))

        let bindResult = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                Darwin.bind(fd, $0, socklen_t(MemoryLayout<sockaddr_in>.size))
            }
        }
        guard bindResult == 0, Darwin.listen(fd, 8) == 0 else {
            Darwin.close(fd)
            throw POSIXError(.EADDRINUSE)
        }

        var bound = sockaddr_in()
        var boundLen = socklen_t(MemoryLayout<sockaddr_in>.size)
        let nameResult = withUnsafeMutablePointer(to: &bound) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                Darwin.getsockname(fd, $0, &boundLen)
            }
        }
        guard nameResult == 0 else {
            Darwin.close(fd)
            throw POSIXError(.EIO)
        }

        self.listenFD = fd
        self.port = UInt16(bigEndian: bound.sin_port)
        let acceptedPair = AsyncStream<Void>.makeStream()
        self.acceptedStream = acceptedPair.stream
        self.acceptedContinuation = acceptedPair.continuation
        let disconnectedPair = AsyncStream<Void>.makeStream()
        self.disconnectedStream = disconnectedPair.stream
        self.disconnectedContinuation = disconnectedPair.continuation

        let thread = Thread { [weak self] in
            self?.serveLoop()
        }
        thread.start()
    }

    private func serveLoop() {
        var clientAddr = sockaddr_in()
        var clientLen = socklen_t(MemoryLayout<sockaddr_in>.size)
        let clientFD = withUnsafeMutablePointer(to: &clientAddr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                Darwin.accept(listenFD, $0, &clientLen)
            }
        }
        guard clientFD >= 0 else {
            acceptedContinuation.finish()
            disconnectedContinuation.finish()
            return
        }
        acceptedFD.withLock { $0 = clientFD }
        var buf = [UInt8](repeating: 0, count: 1024)
        // Read initial HTTP request bytes from Go Core, then stall until EOF (cancel) or shutdown.
        let initial = Darwin.read(clientFD, &buf, buf.count)
        if initial > 0 {
            acceptedContinuation.yield()
            acceptedContinuation.finish()
            while !stopped.load(ordering: .acquiring) {
                let n = Darwin.read(clientFD, &buf, buf.count)
                if n <= 0 {
                    disconnectedContinuation.yield()
                    disconnectedContinuation.finish()
                    break
                }
            }
        } else {
            acceptedContinuation.finish()
            disconnectedContinuation.yield()
            disconnectedContinuation.finish()
        }
        acceptedFD.withLock { current in
            if current >= 0 {
                Darwin.close(current)
                current = -1
            }
        }
    }

    func waitUntilAccepted(timeoutSeconds: Double = 5.0) async -> Bool {
        await waitForStream(acceptedStream, timeoutSeconds: timeoutSeconds)
    }

    func waitUntilClientDisconnected(timeoutSeconds: Double = 5.0) async -> Bool {
        await waitForStream(disconnectedStream, timeoutSeconds: timeoutSeconds)
    }

    private func waitForStream(_ stream: AsyncStream<Void>, timeoutSeconds: Double) async -> Bool {
        await withTaskGroup(of: Bool.self) { group in
            group.addTask {
                for await _ in stream { return true }
                return false
            }
            group.addTask {
                try? await Task.sleep(for: .seconds(timeoutSeconds))
                return false
            }
            let first = await group.next() ?? false
            group.cancelAll()
            return first
        }
    }

    func close() {
        stopped.store(true, ordering: .releasing)
        acceptedFD.withLock { fd in
            if fd >= 0 {
                Darwin.shutdown(fd, SHUT_RDWR)
                Darwin.close(fd)
                fd = -1
            }
        }
        Darwin.shutdown(listenFD, SHUT_RDWR)
        Darwin.close(listenFD)
    }

    deinit {
        close()
    }
}

@Suite("Embedded Apple Core Bridge", .serialized)
struct EmbeddedCoreBridgeTests {
@Test("Embedded Apple bridge preserves authorization, JSON and error status")
func embeddedBridge() async throws {
    let directory = try coverTestDirectory()
    let config = CoreStartConfig(deviceId: "test", deviceName: "Test", appVersion: "test-macos")
    let json = String(decoding: try CoreJSON.encoder().encode(config), as: UTF8.self)
    let started = ProcessInfo.processInfo.systemUptime
    if let root = ProcessInfo.processInfo.environment["MYDOUYIN_POSTER_SAMPLE"] {
        try await replayPosters(root: URL(fileURLWithPath: root), config: json)
        return
    }
    if let sample = ProcessInfo.processInfo.environment["MYDOUYIN_CATEGORY_REOPEN"] {
        try await probeCategoryReopen(URL(fileURLWithPath: sample), config: json)
        return
    }
    let info = try #require(MyDouyinCoreStart(directory.path, directory.appendingPathComponent("Cache").path, json))
    defer {
        MyDouyinCoreFreeString(info)
        MyDouyinCoreStop()
    }
    var endpoint = try CoreJSON.decoder().decode(CoreEndpoint.self, from: Data(String(cString: info).utf8))
    #expect(endpoint.error.isEmpty)
    let client = try CoreClient(endpoint: endpoint, embedded: true)
    if ProcessInfo.processInfo.environment["MYDOUYIN_SNAPSHOT_PROBE"] == "1" {
        let images = ImagePipeline(cacheDirectory: directory.appendingPathComponent("NativeCovers"))
        await images.configure(endpoint: endpoint, embedded: true)
        for (mode, channel) in [(AppleMode.bili, "home"), (.bili, "pgc"), (.youtube, "home"),
                                (.hongguo, "discover"), (.fanqie, "discover"), (.ximalaya, "home")] {
            do {
                try await probeMissingCovers(mode, channel, client: client, images: images)
            } catch {
                Issue.record("Snapshot probe unavailable for \(mode.rawValue) \(channel)")
            }
        }
        return
    }
    if ProcessInfo.processInfo.environment["MYDOUYIN_MOBILE_BOOK_PROBE"] == "1" {
        try await probeMobileBookDirectories(client)
        return
    }
    if ProcessInfo.processInfo.environment["MYDOUYIN_BATCH_PROBE"] == "1" {
        try await probeCatalogBatches(client)
        return
    }
    if let delay = Int(ProcessInfo.processInfo.environment["MYDOUYIN_CATEGORY_DELAY"] ?? "") {
        try await probeCategory(client, directory: directory, config: json, delay: delay)
        return
    }
    if ProcessInfo.processInfo.environment["MYDOUYIN_GUEST_SWEEP"] == "1",
       ProcessInfo.processInfo.environment["MYDOUYIN_GUEST_ACTIONS"] == "1" {
        let elapsed = (ProcessInfo.processInfo.systemUptime - started) * 1000
        print("NATIVE\tcore\tstart\tfirst\t\(String(format: "%.2f", elapsed))\t1")
        let statusURL = try #require(URL(string: endpoint.apiBaseUrl + "/api/v1/companion/status"))
        var req = URLRequest(url: statusURL)
        req.setValue("Bearer \(endpoint.token)", forHTTPHeaderField: "Authorization")
        let then = ProcessInfo.processInfo.systemUptime
        let response = try? await CoreClient.embeddedData(for: req)
        let duration = (ProcessInfo.processInfo.systemUptime - then) * 1000
        print("NATIVE\tcore\tcompanion/status\tfirst\t\(String(format: "%.2f", duration))\t\(response?.1 == 200 ? 1 : -1)")
    }
    if ProcessInfo.processInfo.environment["MYDOUYIN_GUEST_SWEEP"] == "1" { await probeGuestCatalog(client) }
    if ProcessInfo.processInfo.environment["MYDOUYIN_HG_RANK_REOPEN"] == "1" {
        try await probeRankReopen(client, directory: directory, config: json)
        return
    }
    if ProcessInfo.processInfo.environment["MYDOUYIN_HG_CACHE_REOPEN"] == "1" {
        try await probeDramaReopen(client, directory: directory, config: json)
        return
    }
    if ProcessInfo.processInfo.environment["MYDOUYIN_HG_FIRST"] == "1" {
        try await probeHongguoFirstPage(client)
    }
    if ProcessInfo.processInfo.environment["MYDOUYIN_HG_REFILL"] == "1" {
        try await probeHongguoRefill(client)
    }
    if ProcessInfo.processInfo.environment["MYDOUYIN_HG_WARM"] == "1" {
        try await probeDramaWarmup(client)
    }
    if let target = ProcessInfo.processInfo.environment["MYDOUYIN_LAUNCH_TARGET"] {
        try await probeLaunch(client, target: target)
    }
    // Exercise the image-only C entry point without making external requests.
    let imageURL = try #require(URL(string: endpoint.apiBaseUrl + "/api/v1/image"))
    var imageRequest = URLRequest(url: imageURL)
    imageRequest.setValue("Bearer \(endpoint.token)", forHTTPHeaderField: "Authorization")
    let (errorData, imageStatus) = try await CoreClient.embeddedData(for: imageRequest)
    #expect(imageStatus == 400)
    #expect(!errorData.isEmpty)
    let canceledID = MyDouyinCoreBeginImage()
    #expect(canceledID != 0)
    MyDouyinCoreCancelImage(canceledID)
    var status: Int32 = 0
    var length: Int32 = 0
    let canceled = MyDouyinCoreImage(canceledID, imageURL.absoluteString, "", &status, &length)
    #expect(canceled == nil)
    #expect(status == 0)
    let health = try await client.health()
    #expect(health.ok)
    #expect(try await client.cacheUsageBytes() >= 0)
    let channels = try await client.channels(mode: .fanqie)
    #expect(!channels.isEmpty)
    let history = try await client.history(limit: 1)
    #expect(history.isEmpty)
    let book = "7200000000000000001"
    let mark = ReaderBookmark(itemID: "7200000000000000101", paragraph: 4, title: "第一章", snippet: "风起")
    let saved = try await client.addBookmark(book: book, mark: mark)
    let first = try #require(saved.first)
    #expect(first.paragraph == 4 && first.title == mark.title)
    let reopened = try await client.bookmarks(book: book)
    #expect(reopened.first?.id == first.id)
    try await client.deleteBookmark(book: book, id: first.id)
    let empty = try await client.bookmarks(book: book)
    #expect(empty.isEmpty)
    if ProcessInfo.processInfo.environment["MYDOUYIN_TEST_YOUTUBE_COVERS"] == "1" {
        let images = ImagePipeline()
        await images.configure(endpoint: endpoint, embedded: true)
        for id in ["LXb3EKWsInQ", "dQw4w9WgXcQ"] {
            let detail = try await client.detail(card: CoreMediaCard(source: "youtube", id: id, title: ""))
            let cover = await images.loadCover(rawURL: detail.card.cover, source: detail.card.source,
                                               mediaID: id, previous: "", maxPixels: 1200)
            let decoded = try #require(cover)
            #expect(decoded.width >= 320)
            print("YouTube thumbnail", id, decoded.width, decoded.height)
        }
    }
    if ProcessInfo.processInfo.environment["MYDOUYIN_THUMB_PROBE"] == "1" {
        let images = ImagePipeline(cacheDirectory: directory.appendingPathComponent("NativeCovers"))
        await images.configure(endpoint: endpoint, embedded: true)
        for mode in [AppleMode.bili, .youtube] {
            let live = try await client.recommendations(mode: mode, channel: "home", filter: [:], previewOnly: false)
            let preview = try await client.recommendations(mode: mode, channel: "home", filter: [:], previewOnly: true)
            let local = try #require(preview.items.first { $0.cover.contains("cache=thumb-v1") })
            let card = try #require(live.items.first { $0.id == local.id })
            let first = await images.loadCover(rawURL: card.cover, source: mode.rawValue, mediaID: card.id,
                                               previous: "", maxPixels: 480)
            #expect(first != nil)
            await images.clearMemory()
            let start = ContinuousClock.now
            let cached = await images.loadCover(rawURL: local.cover, source: mode.rawValue, mediaID: card.id,
                                                previous: "", maxPixels: 240)
            let duration = start.duration(to: .now)
            let decoded = try #require(cached)
            #expect(max(decoded.width, decoded.height) <= 240)
            print("thumbnail preview", mode.rawValue, decoded.width, decoded.height, duration)
        }
    }
    endpoint.token = "wrong"
    let invalid = try CoreClient(endpoint: endpoint, embedded: true)
    do {
        _ = try await invalid.health()
        Issue.record("An invalid token was accepted")
    } catch CoreClientError.server(let status, _) {
        #expect(status == 401)
    }
}

@Test("Embedded request handle cancels queued and in-flight requests without blocking local fast paths")
func embeddedRequestHandleCancellation() async throws {
    let directory = try coverTestDirectory()
    let config = CoreStartConfig(deviceId: "cancel-test", deviceName: "CancelTest", appVersion: "test-macos")
    let json = String(decoding: try CoreJSON.encoder().encode(config), as: UTF8.self)
    let info = try #require(MyDouyinCoreStart(directory.path, directory.appendingPathComponent("Cache").path, json))
    defer {
        MyDouyinCoreFreeString(info)
        MyDouyinCoreStop()
    }
    let endpoint = try CoreJSON.decoder().decode(CoreEndpoint.self, from: Data(String(cString: info).utf8))
    #expect(endpoint.error.isEmpty)
    let client = try CoreClient(endpoint: endpoint, embedded: true)

    // 1. Pre-queued C handle cancellation (idempotent double-cancel) never executes in Go.
    let queuedID = MyDouyinCoreBeginRequest()
    #expect(queuedID != 0)
    MyDouyinCoreCancelRequest(queuedID)
    MyDouyinCoreCancelRequest(queuedID)
    let webdavURL = endpoint.apiBaseUrl + "/api/v1/webdav"
    let authHeader = "Bearer \(endpoint.token)"
    let payload = Data(#"{"user":"canceled-queued"}"#.utf8)
    var status: Int32 = 0
    var length: Int32 = 0
    let queuedRaw = payload.withUnsafeBytes { bytes in
        MyDouyinCoreRequestHandle(queuedID, "PUT", webdavURL, authHeader, bytes.baseAddress, Int32(payload.count), &status, &length)
    }
    #expect(queuedRaw == nil)
    #expect(status == 0)
    #expect(try await client.webdav().user != "canceled-queued")

    // 2. Pre-cancelled Swift Task throws CancellationError before sending mutation to Go Core.
    let preCancelled = Task<CoreWebDAVView, Error> {
        while !Task.isCancelled { try await Task.sleep(for: .milliseconds(1)) }
        return try await client.updateWebDAV(CoreWebDAVPatch(user: "pre-cancelled-user"))
    }
    preCancelled.cancel()
    await #expect(throws: CancellationError.self) {
        _ = try await preCancelled.value
    }
    #expect(try await client.webdav().user != "pre-cancelled-user")

    // 3. In-flight remote request cancellation interrupts Go context immediately while local fast paths stay responsive.
    let server = try StallingLoopbackServer()
    defer { server.close() }
    _ = try await client.updateWebDAV(CoreWebDAVPatch(url: "http://127.0.0.1:\(server.port)"))

    let inFlight = Task<CoreOK, Error> {
        try await client.testWebDAV()
    }
    let reachedUpstream = await server.waitUntilAccepted(timeoutSeconds: 5.0)
    #expect(reachedUpstream, "Expected embedded POST /api/v1/webdav/test to reach loopback upstream")

    // Local fast-path reads must remain responsive while remote request is stalled in flight.
    let fastHealth = try await client.health()
    #expect(fastHealth.ok)
    let fastHistory = try await client.history(limit: 1)
    #expect(fastHistory.isEmpty)

    let cancelStart = ContinuousClock.now
    inFlight.cancel()
    await #expect(throws: CancellationError.self) {
        _ = try await inFlight.value
    }
    let elapsed = cancelStart.duration(to: .now)
    #expect(elapsed < .seconds(3), "In-flight CGo request did not unwind promptly after cancel: \(elapsed)")

    let upstreamSawCancel = await server.waitUntilClientDisconnected(timeoutSeconds: 3.0)
    #expect(upstreamSawCancel, "Expected Go upstream HTTP connection to close when MyDouyinCoreCancelRequest fired")

    // Core remains healthy for subsequent committed requests after cancellation.
    let afterHealth = try await client.health()
    #expect(afterHealth.ok)
}
}

// Use a guest directory. Keep the page but discard artwork before each pass.
// Exercise both a promoted page and a warmup that reaches the view first.
private func probeMissingCovers(_ mode: AppleMode, _ channel: String, client: CoreClient, images: ImagePipeline) async throws {
    _ = try await client.recommendations(mode: mode, channel: channel, filter: [:], previewOnly: false)
    let page = try await client.recommendations(mode: mode, channel: channel, filter: [:],
                                                previewOnly: true, prefetch: true)
    for (phase, snapshot) in [("promoted", page.upgradingPreviewCovers()), ("direct", page)] {
        let cards = (snapshot.items + snapshot.shelves.flatMap(\.items)).filter { !$0.cover.isEmpty }.prefix(3)
        guard !cards.isEmpty else { throw CoreClientError.invalidResponse }
        await images.clearDiskCache()
        _ = try await client.clearCache(scope: "covers")
        var count = 0
        for card in cards {
            let local = try #require(ImagePipeline.localCover(card.cover))
            #expect(await images.loadImage(rawURL: local, source: card.source, prefetch: true) == nil)
            let image = await images.loadCover(rawURL: card.cover, source: card.source, mediaID: card.id,
                                               previous: "", maxPixels: 640, allowSnapshotRepair: true)
            if image != nil { count += 1 }
        }
        print("SNAPSHOT", mode.rawValue, channel, phase, count, "/", cards.count, "legacy", cards.filter { $0.cover.hasPrefix("cached-cover:") }.count)
        #expect(count == cards.count)
    }
}

// Exercise the same authenticated event transport and page decoder as the app.
private func probeHongguoFirstPage(_ client: CoreClient) async throws {
    let socket = try client.eventsWebSocket()
    let id = UUID()
    let start = ProcessInfo.processInfo.systemUptime
    let deadline = Task {
        try await Task.sleep(for: .seconds(12))
        socket.cancel(with: .goingAway, reason: nil)
    }
    defer {
        deadline.cancel()
        socket.cancel(with: .goingAway, reason: nil)
    }
    let measureTab = ProcessInfo.processInfo.environment["MYDOUYIN_HG_STAGES"] == "1"
    let observed = Task { () throws -> (CoreFeedPage, Double, String) in
        var initial: (CoreFeedPage, Double, String)?
        while !Task.isCancelled {
            let data: Data
            switch try await socket.receive() {
            case .string(let text): data = Data(text.utf8)
            case .data(let bytes): data = bytes
            @unknown default: continue
            }
            guard let event = try? CoreJSON.decoder().decode(CoreEvent.self, from: data),
                  event.type == "hongguo.preview", event.payload["requestId"]?.stringValue == id.uuidString,
                  event.payload["channel"]?.stringValue == "recommend" else { continue }
            let payload = try CoreJSON.encoder().encode(event.payload)
            let page = try CoreJSON.decoder().decode(CoreFeedPage.self, from: payload)
            let ms = (ProcessInfo.processInfo.systemUptime - start) * 1000
            let stage = event.payload["stage"]?.stringValue ?? ""
            if let initial {
                #expect(stage == "tab" && page.extendsHongguoPreview(initial.0))
                #expect(!page.hasMore && page.nextCursor.isEmpty)
                print("HG_TAB", page.items.count, ms)
                return initial
            }
            if !measureTab || stage == "tab" { return (page, ms, stage) }
            initial = (page, ms, stage)
        }
        throw CancellationError()
    }
    defer { observed.cancel() }
    let page = try await client.recommendations(mode: .hongguo, channel: "recommend", filter: [:],
                                                previewOnly: false, batch: id)
    let finalMS = (ProcessInfo.processInfo.systemUptime - start) * 1000
    let (preview, ms, stage) = try await observed.value
    #expect(ms < finalMS && !preview.items.isEmpty && !preview.hasMore && preview.nextCursor.isEmpty)
    if stage == "catalog" || stage == "home" {
        #expect(page.items.prefix(preview.items.count).map(\.id) == preview.items.map(\.id))
    }
    #expect(Set(page.items.map(\.id)).count == page.items.count)
    print("HG_FIRST", stage, preview.items.count, ms, page.items.count, finalMS)
    if measureTab { #expect(ms < 1000) }
}
// Opt-in integration check against an isolated copy of an existing catalog.
@MainActor
private func probeCategoryReopen(_ root: URL, config: String) async throws {
    let cache = root.appendingPathComponent("Cache")
    let channel = ProcessInfo.processInfo.environment["MYDOUYIN_CATEGORY_NAME"] ?? "comic"
    var saved: [String] = []
    for pass in 0...1 {
        let info = try #require(MyDouyinCoreStart(root.path, cache.path, config))
        defer { MyDouyinCoreFreeString(info); MyDouyinCoreStop() }
        let endpoint = try CoreJSON.decoder().decode(CoreEndpoint.self, from: Data(String(cString: info).utf8))
        let client = try CoreClient(endpoint: endpoint, embedded: true)
        let images = ImagePipeline(cacheDirectory: root.appendingPathComponent("Native"))
        await images.configure(endpoint: endpoint, embedded: true)
        let store = AppStore(catalogImages: images)
        store.replaceClient(client)
        defer { store.replaceClient(nil) }
        let key = store.feedKey(mode: .hongguo, channel: channel)
        let preview = try await client.recommendations(mode: .hongguo, channel: channel, filter: [:], previewOnly: true)
        let ids = preview.items.map(\.id)
        print("RESTORE", channel, pass, ids.count, preview.warmFresh, preview.needsCursor)
        await store.enterFeed(mode: .hongguo, channel: channel)?.value
        if pass == 1 {
            print("COLD", channel, ids == saved, Set(ids) == Set(saved), store.feedPreviews[key]?.items.count ?? 0)
            #expect(store.feedPreviews[key]?.items.map(\.id) == saved)
            return
        }
        try #require(!ids.isEmpty)
        if preview.warmFresh {
            try #require(preview.needsCursor)
            await store.reachFeedTail(mode: .hongguo, channel: channel, cursor: "")?.value
        }
        for attempt in 0..<3 {
            let page = try #require(store.feedByModeChannel[key])
            print("LEVEL", channel, attempt, page.items.count, page.hasMore, store.pausedForDuplicates(key))
            guard page.hasMore else { break }
            await store.reachFeedTail(mode: .hongguo, channel: channel, cursor: page.nextCursor, userScroll: true)?.value
            #expect(store.loadMoreErrors[key] == nil)
        }
        saved = try #require(store.feedByModeChannel[key]?.items.map(\.id))
        #expect(saved.starts(with: ids))
        #expect(saved.count > ids.count)
        #expect(Set(saved).count == saved.count)
        print("EXTENDED", channel, ids.count, saved.count)
    }
}

// Exercise the same selector transitions as the native grid without
// interacting with an installed profile or the user's foreground window.
@MainActor
private func probeRankReopen(_ client: CoreClient, directory: URL, config: String) async throws {
    let key = "hongguo::rank"
    let store = AppStore()
    store.replaceClient(client)
    await store.setFeedFilter(mode: .hongguo, channel: "rank", key: "content", value: "ai_playlet")
    for _ in 0..<5 {
        guard store.feedByModeChannel[key]?.hasMore == true else { break }
        await store.loadMoreFeed(mode: .hongguo, channel: "rank")
    }
    let ids = try #require(store.feedByModeChannel[key]?.items.map(\.id))
    try #require(ids.count > 10)
    await store.setFeedFilter(mode: .hongguo, channel: "rank", key: "content", value: "all")
    await store.setFeedFilter(mode: .hongguo, channel: "rank", key: "board", value: "ranklist_hot_sc")
    await store.setFeedFilter(mode: .hongguo, channel: "rank", key: "content", value: "ai_playlet")
    let returned = try #require(store.feedPreviews[key])
    #expect(returned.items.map(\.id) == ids)
    store.replaceClient(nil)
    MyDouyinCoreStop()
    let info = try #require(MyDouyinCoreStart(directory.path, directory.appendingPathComponent("Cache").path, config))
    defer { MyDouyinCoreFreeString(info) }
    let endpoint = try CoreJSON.decoder().decode(CoreEndpoint.self, from: Data(String(cString: info).utf8))
    let restarted = try CoreClient(endpoint: endpoint, embedded: true)
    let fresh = AppStore()
    fresh.replaceClient(restarted)
    await fresh.setFeedFilter(mode: .hongguo, channel: "rank", key: "content", value: "ai_playlet")
    let cold = try #require(fresh.feedPreviews[key])
    #expect(cold.items.map(\.id) == ids)
    await fresh.setFeedFilter(mode: .hongguo, channel: "rank", key: "board", value: "ai_playlet_hot_sc")
    let explicit = try #require(fresh.feedPreviews[key])
    #expect(explicit.items.map(\.id) == ids)
    print("HG_AI_RANK", ids.count, returned.items.count, cold.items.count, explicit.items.count)
    if cold.needsCursor {
        await fresh.continuePreview(mode: .hongguo, channel: "rank")?.value
        await fresh.loadMoreFeed(mode: .hongguo, channel: "rank")
        let next = try #require(fresh.feedByModeChannel[key])
        #expect(next.items.prefix(ids.count).map(\.id) == ids)
        #expect(next.items.count > ids.count || !next.hasMore)
        print("HG_AI_NEXT", next.items.count, next.items.dropFirst(ids.count).first?.badge ?? "end")
    }
    fresh.replaceClient(nil)
}

// Run twice in separate processes against an isolated fixture. The verify
// pass can only use the native cache and the core's read-only image endpoint.
private func replayPosters(root: URL, config: String) async throws {
    let pages = try JSONDecoder().decode([[[String]]].self, from: Data(contentsOf: root.appendingPathComponent("input.json")))
    let info = try #require(MyDouyinCoreStart(root.path, root.appendingPathComponent("Cache").path, config))
    defer { MyDouyinCoreFreeString(info); MyDouyinCoreStop() }
    let endpoint = try CoreJSON.decoder().decode(CoreEndpoint.self, from: Data(String(cString: info).utf8))
    let images = ImagePipeline(cacheDirectory: root.appendingPathComponent("Legacy"))
    await images.configure(endpoint: endpoint, embedded: true)
    let seed = ProcessInfo.processInfo.environment["MYDOUYIN_POSTER_ACTION"] == "seed"
    for (index, page) in pages.enumerated() {
        await images.clearMemory()
        var success = 0
        let start = ProcessInfo.processInfo.systemUptime
        for row in page {
            try #require(row.count == 3)
            let url = endpoint.apiBaseUrl + "/api/v1/image?source=hongguo&cache=thumb-v1&cover=" + row[0]
                + "&ck=" + row[1] + "&legacy=" + row[2] + "&token=" + endpoint.token
            let card = CoreMediaCard(source: "hongguo", id: row[0], cover: url)
            if seed {
                if await images.warmPublicPoster(card) == .stored { success += 1 }
            } else {
                let local = try #require(ImagePipeline.localCover(url))
                if let result = await images.loadImage(rawURL: local, source: card.source, maxPixelDimension: 480),
                   images.memoryCover(rawURL: url, source: card.source, maxPixels: 480) === result { success += 1 }
            }
        }
        print("APPLE_POSTERS", seed ? "seed" : "read", index, success, page.count, Int((ProcessInfo.processInfo.systemUptime - start)*1000), "ms")
        #expect(success == page.count)
    }
}

// Opt-in guest probe. Fetch a real first page and continuation, then restart
// the embedded core and recreate both the store and URLCache in the same profile.
@MainActor
private func probeDramaReopen(_ client: CoreClient, directory: URL, config: String) async throws {
    let covers = directory.appendingPathComponent("Covers", isDirectory: true)
    let key = "hongguo::discover"
    let ids: [String]
    do {
        let images = ImagePipeline(cacheDirectory: covers)
        await images.configure(endpoint: client.endpoint, embedded: true)
        let store = AppStore(catalogImages: images)
        store.replaceClient(client)
        await store.ensureChannelsLoaded(for: .hongguo)
        let head = try #require(store.feedByModeChannel[key])
        try #require(head.items.count >= 2)
        let next = try #require(store.startHongguoRefill(channel: "recommend", cursor: head.nextCursor,
                                                         visible: [head.items[head.items.count - 2].stableKey]))
        await next.value
        let page = try #require(store.feedByModeChannel[key])
        try #require(page.items.count > head.items.count)
        ids = page.items.map(\.id)
        for card in page.items {
            let prefetched = await images.loadImage(rawURL: card.cover, source: card.source, prefetch: true)
            try #require(prefetched != nil)
        }
        await store.visitChannel(mode: .hongguo, channelID: "discover")?.value
        #expect(store.feedByModeChannel[key]?.items.map(\.id) == ids)
        for _ in 0..<3 {
            await store.enterFeed(mode: .hongguo, channel: "recommend", keepFilters: true, forceRefresh: true)?.value
            #expect(store.feedByModeChannel[key]?.items.map(\.id) == ids)
            #expect(store.feedByModeChannel[key]?.nextCursor == page.nextCursor)
        }
        print("HG_DISK_SEED", head.items.count, ids.count, "3 refreshes", store.feedByModeChannel[key]?.items.count ?? 0)
        store.replaceClient(nil)
        await images.clearMemory()
    }
    MyDouyinCoreStop()
    let info = try #require(MyDouyinCoreStart(directory.path, directory.appendingPathComponent("Cache").path, config))
    defer { MyDouyinCoreFreeString(info) }
    let endpoint = try CoreJSON.decoder().decode(CoreEndpoint.self, from: Data(String(cString: info).utf8))
    let restarted = try CoreClient(endpoint: endpoint, embedded: true)
    let images = ImagePipeline(cacheDirectory: covers)
    await images.configure(endpoint: endpoint, embedded: true)
    let store = AppStore(catalogImages: images)
    store.updateCatalogSize(CGSize(width: 1500, height: 820))
    store.replaceClient(restarted)
    let start = ProcessInfo.processInfo.systemUptime
    await store.ensureChannelsLoaded(for: .hongguo)
    let duration = (ProcessInfo.processInfo.systemUptime - start) * 1000
    let preview = try #require(store.feedPreviews[key])
    #expect(preview.warmFresh && preview.nextCursor.isEmpty && store.feedByModeChannel[key] == nil)
    #expect(preview.items.map(\.id) == ids)
    let ready = preview.items.prefix(30).filter {
        images.memoryCover(rawURL: $0.cover, source: $0.source, maxPixels: 480) != nil
    }.count
    #expect(ready == min(30, ids.count))
    print("HG_FIRST_RENDER", ready)
    var hits = 0
    for card in preview.items {
        let local = try #require(ImagePipeline.localCover(card.cover))
        try #require(URL(string: local).flatMap(ImagePipeline.thumbnailMode) == .preview)
        if await images.loadImage(rawURL: local, source: card.source) != nil { hits += 1 }
    }
    #expect(hits == ids.count)
    print("HG_DISK_REOPEN", preview.items.count, hits, "ms", duration)
}

// Model a two-second pause before reaching the end. Use the live continuation
// once, with the same store and merge path as a scroll from the UI.
@MainActor
private func probeHongguoRefill(_ client: CoreClient) async throws {
    let store = AppStore()
    store.replaceClient(client)
    let key = store.feedKey(mode: .hongguo, channel: "recommend")
    await store.selectChannel(mode: .hongguo, channelID: "recommend")
    let first = try #require(store.feedByModeChannel[key])
    let card = try #require(first.items.dropLast(3).last)
    let start = ProcessInfo.processInfo.systemUptime
    let refill = try #require(store.startHongguoRefill(channel: "recommend", cursor: first.nextCursor,
                                                      visible: [card.stableKey]))
    let finished = Task {
        await refill.value
        return ProcessInfo.processInfo.systemUptime
    }
    try await Task.sleep(for: .seconds(2))
    let boundary = ProcessInfo.processInfo.systemUptime
    let end = await finished.value
    let page = try #require(store.feedByModeChannel[key])
    #expect(page.items.count > first.items.count)
    #expect(page.items.starts(with: first.items))
    #expect(Set(page.items.map(\.stableKey)).count == page.items.count)
    print("HG_REFILL", first.items.count, page.items.count, (end-start)*1000,
          (boundary-start)*1000, max(0, end-boundary)*1000)
}

@MainActor
private func probeDramaWarmup(_ client: CoreClient) async throws {
    let store = AppStore()
    store.replaceClient(client)
    func now() -> Double { ProcessInfo.processInfo.systemUptime * 1000 }
    let start = now()
    let first = Task { await store.ensureChannelsLoaded(for: .hongguo) }
    defer { first.cancel() }
    await store.prepareDramaCategories()
    if ProcessInfo.processInfo.environment["MYDOUYIN_HG_EARLY"] != "1" {
        try await Task.sleep(for: .milliseconds(2300))
    }
    for ch in ["live_action", "comic"] {
        let key = store.feedKey(mode: .hongguo, channel: ch)
        let ready = store.feedByModeChannel[key] != nil
        let tap = now()
        await store.selectChannel(mode: .hongguo, channelID: ch)
        while store.loadingFeedKeys.contains(key) && now() - tap < 10000 {
            try await Task.sleep(for: .milliseconds(5))
        }
        let page = try #require(store.feedByModeChannel[key])
        print("HG_SWITCH", ch, ready, page.items.count, tap - start, now() - tap)
        #expect(!page.items.isEmpty && page.hasMore)
    }
    await first.value
    let channel = "recommend"
    await store.selectChannel(mode: .hongguo, channelID: channel)
    let page = try #require(store.feedByModeChannel[store.feedKey(mode: .hongguo, channel: channel)])
    let current = try #require(page.items.first)
    let next = try #require(page.nextDrama(after: current))
    let before = now()
    await store.prepareNextDrama(after: current)
    let tap = now()
    let result = try await client.detail(card: next)
    #expect(result.card.id == next.id && !result.routes.isEmpty)
    print("HG_WARM_NEXT", tap - before, now() - tap)
}

// One target per temporary profile. An in-flight page is not a cache hit.
@MainActor
private func probeLaunch(_ client: CoreClient, target: String) async throws {
    let store = AppStore()
    store.replaceClient(client)
    defer { store.replaceClient(nil) }
    func now() -> Double { ProcessInfo.processInfo.systemUptime * 1000 }
    let delay = Int(ProcessInfo.processInfo.environment["MYDOUYIN_LAUNCH_DELAY"] ?? "0") ?? 0
    let start = now()
    if delay > 0 && ProcessInfo.processInfo.environment["MYDOUYIN_LAUNCH_CONTROL"] != "1" { store.scheduleLaunchWarmup() }
    let setup = now() - start
    if delay > 0 { try await Task.sleep(for: .milliseconds(delay)) }
    let tap = now()
    if target == "category" {
        let page = try await client.recommendations(mode: .fanqie, channel: target, filter: ["gender": "-1"], previewOnly: false)
        let count = page.filters.first?.options.count ?? 0
        print("LAUNCH", target, delay, setup, tap - start, "directory", now() - tap, count)
        #expect(count > 1)
        return
    }
    let mode: AppleMode = target == "discover" ? .fanqie : .hongguo
    let key = store.feedKey(mode: mode, channel: target)
    let state = store.feedByModeChannel[key] != nil ? "ready" : (store.loadingFeedKeys.contains(key) ? "joining" : "cold")
    let preview = store.feedPreviews[key]?.items.count ?? 0
    await store.selectChannel(mode: mode, channelID: target)
    while store.loadingFeedKeys.contains(key) && now() - tap < 18000 {
        try await Task.sleep(for: .milliseconds(5))
    }
    let count = store.feedByModeChannel[key]?.items.count ?? 0
    print("LAUNCH", target, delay, setup, tap - start, state, now() - tap, count, preview)
    #expect(count > 0)
}

// Opt-in network probe. Keep the same temporary profile across two visits and a measured restart.
@MainActor
private func probeCategory(_ initial: CoreClient, directory: URL, config: String, delay: Int) async throws {
    let filter = ["category": "1014", "gender": "-1", "status": "-1", "words": "-1", "sort": "0"]
    let cache = directory.appendingPathComponent("Cache")
    func restart() throws -> CoreClient {
        MyDouyinCoreStop()
        let info = try #require(MyDouyinCoreStart(directory.path, cache.path, config))
        defer { MyDouyinCoreFreeString(info) }
        let endpoint = try CoreJSON.decoder().decode(CoreEndpoint.self, from: Data(String(cString: info).utf8))
        return try CoreClient(endpoint: endpoint, embedded: true)
    }
    func charge() throws -> Int {
        let files = try FileManager.default.contentsOfDirectory(at: cache.appendingPathComponent("catalog-v2"),
                                                                includingPropertiesForKeys: [.fileSizeKey])
        return try files.reduce(0) { total, file in
            let size = try file.resourceValues(forKeys: [.fileSizeKey]).fileSize ?? 0
            return total + ((size + 4095) / 4096) * 4096
        }
    }
    func now() -> Double { ProcessInfo.processInfo.systemUptime * 1000 }
    var client = initial
    for visit in 1...2 {
        let start = now()
        let page = try await client.recommendations(mode: .fanqie, channel: "category", filter: filter, previewOnly: false)
        let elapsed = now() - start
        try #require(!page.items.isEmpty)
        print("PREDICT_SEED", visit, elapsed, page.items.count, try charge())
        client = try restart()
    }
    let store = AppStore()
    store.replaceClient(client)
    defer { store.replaceClient(nil) }
    let start = now()
    store.scheduleLaunchWarmup()
    try await Task.sleep(for: .milliseconds(delay))
    let tap = now()
    let ready = store.launchCategoryReady
    let preview = try await client.recommendations(mode: .fanqie, channel: "category", filter: filter, previewOnly: true)
    let first = now() - tap
    let page = try await client.recommendations(mode: .fanqie, channel: "category", filter: filter, previewOnly: false)
    let full = now() - tap
    print("PREDICT_TAP", delay, tap - start, first, preview.items.count, full, page.items.count, !page.nextCursor.isEmpty, ready)
    #expect(!page.items.isEmpty)
}

// Exercise the iOS filters against the embedded guest core on the build host.
@MainActor
private func probeMobileBookDirectories(_ client: CoreClient) async throws {
    let store = AppStore()
    store.replaceClient(client)
    defer { store.replaceClient(nil) }
    try await Task.sleep(for: .milliseconds(250))
    let start = ProcessInfo.processInfo.systemUptime
    await store.fillBookCategories(client, enabled: true, mobile: true)
    print("MOBILE_BATCH", (ProcessInfo.processInfo.systemUptime - start) * 1000, store.warmBookCount)
    for gender in ["-1", "1", "0"] {
        let directory = try await client.recommendations(mode: .fanqie, channel: "category", filter: ["gender": gender], previewOnly: true)
        let options = try #require(directory.filters.first?.options)
        var available = 0
        for option in options {
            let filter = AppStore.bookFilter(option.value, gender: gender, mobile: true)
            let page = try await client.recommendations(mode: .fanqie, channel: "category", filter: filter, previewOnly: true)
            if !page.items.isEmpty { available += 1 }
        }
        print("MOBILE_BOOKS", gender, available, options.count)
        #expect(!options.isEmpty && available == options.count)
    }
}

// Opt-in real network check. Apps use the shared pipeline configured by CoreRuntime;
// the embedded test owns a temporary guest endpoint and configures it explicitly.
@MainActor
private func probeCatalogBatches(_ client: CoreClient) async throws {
    let store = AppStore()
    store.replaceClient(client)
    store.updateCatalogSize(CGSize(width: 940, height: 700))
    await ImagePipeline.shared.configure(endpoint: client.endpoint, embedded: true)
    defer { store.replaceClient(nil) }
    let plan = try await client.warmPlan(preferred: nil, light: false)
    #expect(Set(plan.map(\.mode)) == Set(AppleMode.allCases))
    func now() -> Double { ProcessInfo.processInfo.systemUptime * 1000 }
    let start = now()
    store.scheduleLaunchWarmup()
    var seen = Set<String>()
    while !store.finishedCatalogBatch && now() - start < 180_000 {
        for job in plan where !job.secondary && job.channel != "category" {
            let key = store.feedKey(mode: job.mode, channel: job.channel)
            if let page = store.feedByModeChannel[key], seen.insert(key).inserted {
                print("BATCH_PAGE", key, now() - start, page.items.count, page.shelves.count)
            }
        }
        try await Task.sleep(for: .milliseconds(50))
    }
    print("BATCH_END", now() - start, store.finishedCatalogBatch, store.warmBookCount)
    #expect(store.finishedCatalogBatch)
    for job in plan {
        let filter = job.channel == "category" ? ["gender": "-1"] : [:]
        let begin = now()
        let page = try await client.recommendations(mode: job.mode, channel: job.channel, filter: filter, previewOnly: true)
        let elapsed = now() - begin
        #expect(!page.items.isEmpty || !page.shelves.isEmpty || !page.filters.isEmpty)
        let count = CatalogWindow.count(mode: job.mode, size: CGSize(width: 940, height: 700))
        let cards = CatalogWindow.cards(page, count: count)
        var hits = 0
        let images = now()
        for card in cards where card.cover.contains("thumb-v1") {
            if await ImagePipeline.shared.loadImage(rawURL: card.cover, source: card.source, maxPixelDimension: 640) != nil { hits += 1 }
        }
        print("BATCH_LOCAL", job.mode.rawValue, job.channel, elapsed, page.items.count, page.shelves.count, cards.count, hits, now() - images)
        if job.channel == "category" {
            let options = page.filters.first?.options ?? []
            var available = 0
            for option in options {
                let filter = AppStore.bookFilter(option.value, gender: "-1")
                let preview = try await client.recommendations(mode: .fanqie, channel: "category", filter: filter, previewOnly: true)
                if !preview.items.isEmpty { available += 1 }
            }
            print("BATCH_BOOKS", available, options.count)
            #expect(!options.isEmpty && available == options.count)
        }
    }
    await ImagePipeline.shared.configure(endpoint: nil)
}
#endif
