import Foundation
import Testing
@testable import MyDouyinKit

/// Hold one response without blocking URLSession's delegate queue. Other requests can finish first.
private final class FeedProtocol: URLProtocol, @unchecked Sendable {
    @MainActor static var handle: ((FeedProtocol) -> Void)?
    private let lock = NSLock()
    private var stopped = false

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func startLoading() {
        Task { @MainActor in Self.handle?(self) }
    }
    override func stopLoading() {
        lock.withLock { stopped = true }
    }

    func query(_ key: String) -> String {
        let components = request.url.flatMap { URLComponents(url: $0, resolvingAgainstBaseURL: false) }
        return components?.queryItems?.first { $0.name == key }?.value ?? ""
    }

    func finish(status: Int = 200, itemID: String? = nil, nextCursor: String? = nil, dramaIDs: [String]? = nil, payload: String? = nil) {
        guard !lock.withLock({ stopped }), let url = request.url else { return }
        let filter = query("filter")
        let cursor = query("cursor")
        let item = itemID ?? (filter + "/" + cursor)
        let next = nextCursor ?? (cursor.isEmpty ? "next" : "")
        let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: nil)!
        let body: String
        if let payload { body = payload }
        else if url.lastPathComponent == "channels" {
            body = #"{"channels":[{"id":"home"},{"id":"popular"},{"id":"subs"}]}"#
        }
        else if query("stage") == "filters" {
            body = #"[{"mode":"bili","channel":"hot","secondary":true,"filter":{"rid":"0"}},{"mode":"fanqie","channel":"charts","secondary":true,"filter":{"board":"1_2_42"}}]"#
        } else if query("stage") == "channels" {
            body = #"[{"mode":"ximalaya","channel":"hc:22","secondary":true}]"#
        } else if let dramaIDs {
            let cards = dramaIDs.map { #"{"source":"hongguo","id":"\#($0)"}"# }.joined(separator: ",")
            body = #"{"items":[\#(cards)],"hasMore":\#(!next.isEmpty),"nextCursor":"\#(next)"}"#
        } else if itemID == "fresh-preview" {
            body = #"{"items":[{"source":"bili","id":"saved"}],"warmFresh":true}"#
        } else if itemID == "no-preview" {
            body = "{}"
        } else if query("channel") == "category" {
            body = filter.isEmpty
                ? #"{"filters":[{"key":"category","options":[{"label":"都市高武","value":"1014"}]}]}"#
                : #"{"items":[{"source":"fanqie","id":"100"}]}"#
        } else {
            body = """
        {"items":[{"source":"bili","id":"\(item)"}],
         "filters":[{"key":"sort","label":"\(filter)","options":[{"value":"A"},{"value":"B"}]}],
         "nextCursor":"\(next)","hasMore":\(!next.isEmpty)}
        """
        }
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }
}

@Suite(.serialized)
@MainActor
struct FeedFilterTests {
    @MainActor private final class Fixture {
        let store: AppStore
        let key = "bili::home"
        var held: FeedProtocol?
        var holdNext = false
        var failNext = false
        var requests: [String] = []
        var previews: [String] = []
        var cachePolicies: [String] = []

        init(defaults: UserDefaults = .standard) throws {
            store = AppStore(preferenceDefaults: defaults)
            store.replaceClient(try Self.client())
            FeedProtocol.handle = { [weak self] request in
                guard let self else { return }
                if request.query("preview") == "read" {
                    previews.append(request.query("channel"))
                    request.finish()
                    return
                }
                if request.request.url?.lastPathComponent == "feed" { cachePolicies.append(request.query("cache")) }
                requests.append(request.query("filter") + "/" + request.query("cursor"))
                if holdNext {
                    holdNext = false
                    held = request
                } else {
                    request.finish(status: failNext ? 503 : 200)
                    failNext = false
                }
            }
        }

        static func client() throws -> CoreClient {
            let config = URLSessionConfiguration.ephemeral
            config.protocolClasses = [FeedProtocol.self]
            return try CoreClient(endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1"), configuration: config)
        }

        func waitForRequest() async throws {
            let deadline = ContinuousClock.now + .seconds(3)
            while held == nil && ContinuousClock.now < deadline {
                try await Task.sleep(for: .milliseconds(5))
            }
            try #require(held != nil)
        }

        func choose(_ value: String) async {
            await store.setFeedFilter(mode: .bili, channel: "home", key: "sort", value: value)
        }

        func expectB() {
            #expect(store.activeFiltersByFeed[key] == ["sort": "B"])
            #expect(store.feedByModeChannel[key]?.items.map(\.id) == ["sort=B/"])
            #expect(store.feedByModeChannel[key]?.filters.first?.label == "sort=B")
            #expect(!store.loadingFeedKeys.contains(key))
            #expect(store.browseErrors[key] == nil)
            #expect(store.loadMoreErrors[key] == nil)
            #expect(store.toastMessage == nil)
        }
    }

    @Test func stagedJobsDecodeDirectoryAndExactNavigationFilters() async throws {
        let client = try Fixture.client()
        FeedProtocol.handle = { request in
            #expect(request.query("light") == "0")
            request.finish()
        }
        defer { FeedProtocol.handle = nil }
        let tabs = try await client.warmPlan(preferred: nil, light: false, stage: "channels")
        #expect(tabs.first?.channel == "hc:22")
        #expect(tabs.first?.filter == nil)
        let jobs = try await client.warmPlan(preferred: .bili, light: false, stage: "filters")
        #expect(jobs.count == 2)
        #expect(jobs.allSatisfy { $0.secondary && $0.mode.supportsPreview($0.channel) })
        #expect(jobs.first?.filter == ["rid": "0"])
        #expect(jobs.last?.filter == ["board": "1_2_42"])
    }

    @Test(arguments: ["home", "music", "news", "courses", "sports", "live", "subs", "author:UC1",
                      "rail", "allAuthors", "VLWL", "VLLL", "FEhistory", "search", "global", "related", "comments"])
    func youtubeWindowByEntry(_ key: String) throws {
        let ids = (0..<150).map(String.init)
        for n in [3, 9, 12] {
            let w = YouTubeWindow()
            let start = ContinuousClock.now
            func step(_ end: Int, _ total: Int, _ ms: Int) throws -> (tail: Range<Int>, needsPage: Bool) {
                try #require(w.plan(key: key, ids: Array(ids.prefix(total)), visible: Set(ids[(end-n)..<end]),
                                    now: start.advanced(by: .milliseconds(ms))))
            }
            let initial = try step(n, 5*n, 0)
            #expect(initial.tail == n..<(3*n) && !initial.needsPage)
            #expect(try !step(3*n, 5*n, 600).needsPage)
            #expect(try step(4*n, 5*n, 1200).needsPage)
            #expect(try step(4*n, 6*n - 1, 1210).needsPage)
            #expect(try !step(4*n, 6*n, 1220).needsPage)
            #expect(try step(5*n, 7*n, 1400).needsPage)
            #expect(try step(5*n, 9*n, 1410).tail.count == 3*n)
            #expect(try step(5*n, 9*n, 2100).tail.count == 2*n)
            #expect(w.plan(key: key, ids: ids, visible: []) == nil)
            w.reset()
            #expect(try step(n, 3*n - 1, 3000).needsPage)
        }
    }

    @Test func youtubeShelfBuffersAreIsolatedAndHistoryIsManual() async throws {
        let f = try Fixture()
        var calls = [String]()
        FeedProtocol.handle = { request in
            let cursor = request.query("cursor")
            calls.append(cursor)
            #expect(request.query("prefetch") == (cursor.hasPrefix("FEhistory|") ? "" : "1"))
            request.finish(payload: #"{"items":[{"source":"youtube","id":"1"},{"source":"youtube","id":"2"}],"hasMore":true,"nextCursor":"wrong|3"}"#)
        }
        defer { FeedProtocol.handle = nil }
        for id in ["VLWL", "VLLL", "FEhistory"] {
            let data = Data(#"{"id":"\#(id)","items":[{"source":"youtube","id":"1"}],"cursor":"\#(id)|next","hasMore":true}"#.utf8)
            let buffer = YouTubeShelfWindow(try JSONDecoder().decode(CoreShelf.self, from: data))
            let first = buffer.load(f.store, prefetch: true)
            if id == "FEhistory" {
                #expect(first == nil)
                #expect(!calls.contains(id + "|next"))
                buffer.expand(f.store)
                await buffer.load(f.store, prefetch: false)?.value
            } else {
                let pending = try #require(first)
                _ = buffer.load(f.store, prefetch: true)
                await pending.value
                #expect(buffer.shown == 1)
                #expect(buffer.items.count == 2)
                buffer.expand(f.store)
            }
            #expect(buffer.shown == 2 && !buffer.hasMore)
            #expect(buffer.items.map(\.id) == ["1", "2"])
            #expect(calls.filter { $0 == id + "|next" }.count == 1)
        }
    }

    @Test(arguments: [false, true])
    func shelfOptOutCancelsOnlyUnclaimedPages(lowData: Bool) async throws {
        for adopt in [false, true] {
            let suite = "ShelfOptOut-" + UUID().uuidString
            let defaults = try #require(UserDefaults(suiteName: suite))
            defer { defaults.removePersistentDomain(forName: suite) }
            let f = try Fixture(defaults: defaults)
            let data = Data(#"{"id":"VLWL","items":[{"source":"youtube","id":"1"}],"cursor":"VLWL|next","hasMore":true}"#.utf8)
            let buffer = YouTubeShelfWindow(try JSONDecoder().decode(CoreShelf.self, from: data))
            f.holdNext = true
            let first = try #require(buffer.load(f.store, prefetch: true))
            try await f.waitForRequest()
            if adopt { buffer.expand(f.store) }
            if lowData {
                f.store.updateCatalogNetwork(.paused)
            } else {
                f.store.preferences.warmCatalogsOnLaunch = false
            }
            #expect(!f.store.allowsWindowPrefetch)
            #expect(first.isCancelled == !adopt)
            f.held?.finish(payload: #"{"items":[{"source":"youtube","id":"2"}],"hasMore":false}"#)
            await first.value
            #expect(!buffer.failed && !buffer.loading)
            #expect(buffer.items.count == (adopt ? 2 : 1))
            #expect(buffer.shown == buffer.items.count)
            #expect(f.requests.count == 1)
            if !adopt {
                if lowData { f.store.updateCatalogNetwork(.paused) }
                #expect(buffer.load(f.store, prefetch: true) == nil)
                buffer.expand(f.store)
                await buffer.load(f.store, prefetch: false)?.value
                #expect(f.requests.count == 2 && buffer.shown == 2)
            }
        }
    }

    @Test func youtubeShelfTrimsOnlyAfterExpansion() async throws {
        let f = try Fixture()
        FeedProtocol.handle = { r in
            r.finish(payload: #"{"items":[{"source":"youtube","id":"300"}],"hasMore":false}"#)
        }
        defer { FeedProtocol.handle = nil }
        let rows = (0..<300).map { #"{"source":"youtube","id":"\#($0)"}"# }.joined(separator: ",")
        let data = Data(#"{"id":"VLWL","items":[\#(rows)],"cursor":"VLWL|next","hasMore":true}"#.utf8)
        let buffer = YouTubeShelfWindow(try JSONDecoder().decode(CoreShelf.self, from: data))
        await buffer.load(f.store, prefetch: true)?.value
        #expect(buffer.shown == 300 && buffer.items.count == 301)
        #expect(buffer.items.first?.id == "0")
        buffer.expand(f.store)
        #expect(buffer.shown == 300 && buffer.items.count == 300)
        #expect(buffer.items.first?.id == "1" && buffer.items.last?.id == "300")
    }

    @Test func youtubeSearchAndCommentsUseQueuedContinuations() async throws {
        let client = try Fixture.client()
        var calls = [String]()
        FeedProtocol.handle = { r in
            #expect(r.query("prefetch") == "1")
            calls.append(r.query("cursor"))
            r.finish(payload: #"{"sections":[],"items":[]}"#)
        }
        defer { FeedProtocol.handle = nil }
        _ = try await client.search(query: "test", mode: .youtube, cursor: "s", prefetch: true)
        _ = try await client.comments(mode: .youtube, id: "v", cursor: "c", prefetch: true)
        #expect(calls == ["s", "c"])
    }

    @Test func speculativeContinuationUsesThePlatformQueue() async throws {
        let client = try Fixture.client()
        FeedProtocol.handle = { request in
            #expect(request.query("prefetch") == (request.query("cursor") == "auto" ? "1" : ""))
            request.finish()
        }
        defer { FeedProtocol.handle = nil }
        _ = try await client.feed(mode: .bili, channel: "home", cursor: "auto", prefetch: true)
        _ = try await client.feed(mode: .bili, channel: "home", cursor: "manual")
    }

    @Test func repeatedEndSignalsShareOnePageAndStopAtEnd() async throws {
        let f = try Fixture()
        await f.choose("A")
        f.holdNext = true
        let first = Task { await f.store.loadMoreFeed(mode: .bili, channel: "home") }
        try await f.waitForRequest()
        await f.store.loadMoreFeed(mode: .bili, channel: "home")
        f.held?.finish(nextCursor: "next")
        await first.value
        await f.store.loadMoreFeed(mode: .bili, channel: "home")
        #expect(f.requests == ["sort=A/", "sort=A/next"])
        #expect(f.store.feedByModeChannel[f.key]?.items.count == 2)
        #expect(f.store.feedByModeChannel[f.key]?.hasMore == false)
        #expect(f.store.feedByModeChannel[f.key]?.nextCursor == "")
    }

    @Test func duplicateOnlyPagesPauseUntilUserScroll() async throws {
        let f = try Fixture()
        await f.choose("A")
        var calls = 0
        FeedProtocol.handle = { request in
            calls += 1
            request.finish(itemID: "sort=A/", nextCursor: "more-\(calls)")
        }
        await f.store.loadMoreFeed(mode: .bili, channel: "home")
        #expect(f.store.reachFeedTail(mode: .bili, channel: "home", cursor: "more-3") == nil)
        #expect(calls == 3)
        #expect(f.store.feedByModeChannel[f.key]?.items.count == 1)
        #expect(f.store.pausedForDuplicates(f.key))
        FeedProtocol.handle = { r in
            #expect(r.query("cursor") == "more-3")
            r.finish(itemID: "new", nextCursor: "")
        }
        await f.store.reachFeedTail(mode: .bili, channel: "home", cursor: "more-3", userScroll: true)?.value
        #expect(f.store.feedByModeChannel[f.key]?.items.count == 2)
        #expect(f.store.feedByModeChannel[f.key]?.hasMore == false)
    }

    @Test func comicScrollKeepsCachedRowsAcrossLongDuplicateRunAndRetry() async throws {
        let f = try Fixture()
        let key = f.store.feedKey(mode: .hongguo, channel: "comic")
        let ids = (1...45).map(String.init)
        var attempts = [Int]()
        FeedProtocol.handle = { r in
            if r.query("preview") == "read" { r.finish(payload: "{}"); return }
            let n = Int(r.query("cursor")) ?? 0
            attempts.append(n)
            if n == 9 && attempts.count == 10 { r.finish(status: 503); return }
            r.finish(nextCursor: String(n + 1), dramaIDs: n == 0 ? ids : n < 9 ? ["2", "3"] : ["3","46"])
        }
        defer { FeedProtocol.handle = nil }
        await f.store.enterFeed(mode: .hongguo, channel: "comic")?.value
        await f.store.reachFeedTail(mode: .hongguo, channel: "comic", cursor: "1")?.value
        #expect(attempts == Array(0...9))
        #expect(f.store.loadMoreErrors[key] != nil)
        #expect(f.store.feedByModeChannel[key]?.nextCursor == "9")
        await f.store.loadMoreFeed(mode: .hongguo, channel: "comic", retry: true)
        #expect(attempts == Array(0...9) + [9])
        #expect(f.store.feedByModeChannel[key]?.items.map(\.id) == ids + ["46"])
    }

    @Test func scrollingDuringDiskRestoreAdoptsLiveCursor() async throws {
        let f = try Fixture()
        let key = f.store.feedKey(mode: .hongguo, channel: "comic")
        FeedProtocol.handle = { r in
            if r.query("preview") == "read" {
                r.finish(payload: #"{"positionKey":"scope","items":[{"source":"hongguo","id":"old"}]}"#)
            } else { f.held = r }
        }
        defer { FeedProtocol.handle = nil }
        let task = f.store.enterFeed(mode: .hongguo, channel: "comic")
        try await f.waitForRequest()
        f.store.didBrowse(key)
        f.held?.finish(payload: #"{"positionKey":"scope","items":[{"source":"hongguo","id":"new"}],"hasMore":true,"nextCursor":"live"}"#)
        await task?.value
        #expect(f.store.feedByModeChannel[key]?.items.map(\.id) == ["old","new"])
        #expect(f.store.feedByModeChannel[key]?.nextCursor == "live")
    }

    @Test func protectedDiskPreviewOnNonCatalogFeedRetainsLiveCursor() async throws {
        let f = try Fixture()
        let key = f.store.feedKey(mode: .bili, channel: "home")
        FeedProtocol.handle = { r in
            if r.query("preview") == "read" {
                r.finish(payload: #"{"items":[{"source":"bili","id":"cached-1"}]}"#)
            } else { f.held = r }
        }
        defer { FeedProtocol.handle = nil }
        let task = f.store.enterFeed(mode: .bili, channel: "home")
        try await f.waitForRequest()
        // User scrolls/interacts on the disk preview before the live response arrives.
        f.store.didBrowse(key)
        f.held?.finish(payload: #"{"items":[{"source":"bili","id":"live-1"}],"hasMore":true,"nextCursor":"page-2"}"#)
        await task?.value
        // Visible preview item is preserved without jump, AND pagination cursor is retained.
        #expect(f.store.feedByModeChannel[key]?.items.map(\.id) == ["cached-1"])
        #expect(f.store.feedByModeChannel[key]?.hasMore == true)
        #expect(f.store.feedByModeChannel[key]?.nextCursor == "page-2")
    }

    @Test func failedPageWaitsForExplicitRetry() async throws {
        let f = try Fixture()
        await f.choose("A")
        f.failNext = true
        await f.store.loadMoreFeed(mode: .bili, channel: "home")
        await f.store.loadMoreFeed(mode: .bili, channel: "home")
        #expect(f.requests == ["sort=A/", "sort=A/next"])
        #expect(f.store.loadMoreErrors[f.key] != nil)
        await f.store.loadMoreFeed(mode: .bili, channel: "home", retry: true)
        #expect(f.store.loadMoreErrors[f.key] == nil)
        #expect(f.store.feedByModeChannel[f.key]?.items.count == 2)
    }

    @Test func hongguoSharesPreviewRequestPageAndCursorAcrossPresentations() async throws {
        let f = try Fixture()
        let key = f.store.feedKey(mode: .hongguo, channel: "discover")
        f.holdNext = true
        let first = Task { await f.store.selectChannel(mode: .hongguo, channelID: "recommend") }
        try await f.waitForRequest()
        await f.store.selectChannel(mode: .hongguo, channelID: "discover")
        #expect(f.store.activeChannelByMode[.hongguo] == "discover")
        #expect(f.store.feedPreviews[key]?.items.count == 1)
        #expect(f.store.feedByModeChannel[key] == nil)
        #expect(f.held?.query("preview") == "save")
        f.held?.finish()
        await first.value
        #expect(f.store.feedPreviews[key] == nil)
        await f.store.loadMoreFeed(mode: .hongguo, channel: "discover")
        await f.store.selectChannel(mode: .hongguo, channelID: "recommend")
        #expect(f.store.feedByModeChannel[key]?.items.count == 2)
        #expect(f.previews == ["recommend"])
        #expect(f.requests == ["/", "/next"])
    }

    @Test func lookaheadOnlyRefillsAtLowWaterAndTemporarilyExpands() {
        var window = FeedLookahead()
        let start = ContinuousClock.now
        func step(_ end: Int, _ total: Int, _ ms: Int) -> (count: Int, needsPage: Bool) {
            window.update(key: "home", end: end, total: total, screen: 5, now: start.advanced(by: .milliseconds(ms)))
        }
        #expect(step(5, 12, 0).needsPage)
        #expect(!step(5, 20, 5).needsPage)
        #expect(!step(12, 20, 1000).needsPage)
        #expect(step(15, 20, 2000).needsPage)
        #expect(!step(15, 100, 2010).needsPage)
        #expect(step(20, 100, 2200).count == 15)
        #expect(step(21, 100, 3000).count == 10)
        #expect(!step(22, 100, 3300).needsPage)
        #expect(window.update(key: "other", end: 5, total: 13, screen: 5).needsPage)
    }

    @Test func twoScreensFollowTheViewportAndRestoredAnchor() {
        let size = CGSize(width: 940, height: 700)
        let one = CatalogWindow.count(mode: .bili, size: size, light: true)
        #expect(one == 9)
        #expect(CatalogWindow.count(mode: .bili, size: size) == one * 2)
        #expect(CatalogWindow.count(mode: .fanqie, size: size, list: true) == 14)
        #expect(CatalogWindow.count(mode: .hongguo, size: CGSize(width: 4000, height: 3000)) == 300)
        func card(_ id: String) -> CoreMediaCard { CoreMediaCard(source: "bili", id: id, title: "", cover: id) }
        var live = card("live")
        live.isLive = true
        var page = CoreFeedPage()
        page.hero = card("hero")
        page.items = [card("skip"), card(""), live, card("hero"), card("b"), card("c")]
        #expect(CatalogWindow.cards(page, count: 2, anchor: 1).map(\.id) == ["hero", "b"])
    }

    @Test func launchWindowStopsAtVisibleRowsAndRespectsFirstScreenOrder() {
        func card(_ id: String) -> CoreMediaCard { CoreMediaCard(source: "bili", id: id, title: "", cover: id) }
        var page = CoreFeedPage()
        page.hero = card("hero")
        page.shelves = [CoreShelf()]
        for i in 1...7 {
            var shelf = CoreShelf()
            shelf.items = [card("row\(i)"), card("hero"), card("next\(i)")]
            page.shelves.append(shelf)
        }
        page.items = [card("tail")]
        #expect(CatalogWindow.cards(page, count: 0).isEmpty)
        #expect(CatalogWindow.cards(page, count: 4).map(\.id) == ["hero", "row1", "row2", "row3"])
        let expected = ["hero"] + (1...6).map { "row\($0)" } + (1...6).map { "next\($0)" } + ["tail"]
        #expect(CatalogWindow.cards(page, count: 300).map(\.id) == expected)
    }

    @Test func reopeningFeedWarmsNewFirstScreenWithoutFollowingOldTail() async throws {
        let f = try Fixture()
        let size = CGSize(width: 390, height: 844)
        f.store.updateCatalogSize(size)
        let key = f.store.feedKey(mode: .hongguo, channel: "recommend")
        let count = CatalogWindow.launchTarget(mode: .hongguo, size: size, screens: 1)
        defer { FeedProtocol.handle = nil }
        for prefix in ["old", "new"] {
            let client = try Fixture.client()
            f.store.replaceClient(client)
            #expect(f.store.launchFallback(for: .hongguo, key: "scope") == nil)
            var cursors = [String]()
            let digest = String(repeating: "a", count: 63)
            FeedProtocol.handle = { r in
                if r.query("preview") == "read" { r.finish(payload: "{}"); return }
                cursors.append(r.query("cursor"))
                let cards = (0..<count).map { i in
                    #"{"source":"hongguo","id":"\#(prefix)\#(i)","cover":"cached-cover:\#(digest)\#(i)"}"#
                }.joined(separator: ",")
                r.finish(payload: #"{"positionKey":"scope","items":[\#(cards)],"hasMore":true,"nextCursor":"more"}"#)
            }
            await f.store.beginLaunchFeed(.hongguo, channel: "recommend")?.value
            await f.store.fillLaunchWindow(client, mode: .hongguo, channel: "recommend", screens: 1)
            let page = try #require(f.store.feedByModeChannel[key])
            #expect(CatalogWindow.cards(page, count: count).map(\.id) == (0..<count).map { prefix + String($0) })
            #expect(f.store.launchFallback(for: .hongguo, key: "scope") == count - 1)
            #expect(cursors == [""])
        }
    }

    @Test func catalogLanesPreservePriorityAndKeepEachPlatformTogether() {
        let first = CatalogJob(mode: .youtube, channel: "home", secondary: false, filter: nil)
        let second = CatalogJob(mode: .bili, channel: "home", secondary: false, filter: nil)
        let last = CatalogJob(mode: .youtube, channel: "music", secondary: true, filter: nil)
        #expect(CatalogBatch.lanes([first, second, last]) == [[first, last], [second]])
        #expect(CatalogBatch.lanes([]).isEmpty)
    }

    @Test func batchHasBoundedParallelismAndStopsDispatching() async {
        var running = 0, peak = 0, visited = [Int]()
        await CatalogBatch.run(Array(0..<10), limit: 3) { item in
            running += 1
            peak = max(peak, running)
            try? await Task.sleep(for: .milliseconds(5))
            visited.append(item)
            running -= 1
            return true
        }
        #expect(peak == 3)
        #expect(visited.sorted() == Array(0..<10))
        visited.removeAll()
        await CatalogBatch.run(Array(0..<10), limit: 2) { visited.append($0); return false }
        #expect(visited.sorted() == [0, 1])
    }

    @Test(arguments: [AppleMode.bili, .youtube, .hongguo, .fanqie, .ximalaya])
    func freshCatalogOpensLocallyAndRetainsLiveWindow(_ mode: AppleMode) async throws {
        let f = try Fixture()
        let channel = mode == .hongguo ? "comic" : mode == .fanqie ? "hot" : "home"
        let key = f.store.feedKey(mode: mode, channel: channel)
        var calls = [String]()
        FeedProtocol.handle = { r in
            calls.append(r.query("cache"))
            if r.query("preview") == "read" {
                r.finish(payload: #"{"warmFresh":true,"needsCursor":true,"positionKey":"scope","items":[{"source":"\#(mode.rawValue)","id":"local"}]}"#)
            } else {
                r.finish(payload: #"{"positionKey":"scope","items":[{"source":"\#(mode.rawValue)","id":"new"}],"hasMore":true,"nextCursor":"next"}"#)
            }
        }
        defer { FeedProtocol.handle = nil }
        await f.store.enterFeed(mode: mode, channel: channel)?.value
        #expect(calls == ["display"])
        #expect(f.store.feedPreviews[key]?.items.first?.id == "local")
        await f.store.continuePreview(mode: mode, channel: channel)?.value
        #expect(f.store.feedByModeChannel[key]?.items.map(\.id) == ["local", "new"])
        await f.store.enterFeed(mode: mode, channel: channel)?.value
        #expect(calls == ["display", "prefer"])
        await f.store.enterFeed(mode: mode, channel: channel, forceRefresh: true)?.value
        #expect(calls == ["display", "prefer", "refresh"])
    }

    @Test func dramaRefreshReusesDiskThenKeepsAllPagesAndCursor() async throws {
        let dir = try coverTestDirectory()
        let images = ImagePipeline(cacheDirectory: dir)
        let digest = String(repeating: "a", count: 64)
        let missing = String(repeating: "b", count: 64)
        await images.storeEncodedCover(try makeSamplePNG(), key: digest)
        let store = AppStore(catalogImages: images)
        store.replaceClient(try Fixture.client())
        let key = store.feedKey(mode: .hongguo, channel: "recommend")
        var calls = [String]()
        FeedProtocol.handle = { r in
            if r.request.url?.lastPathComponent == "channels" {
                r.finish(payload: #"{"channels":[{"id":"recommend"},{"id":"discover"}]}"#)
            } else if r.query("preview") == "read" {
                calls.append("disk")
                r.finish(payload: #"{"warmFresh":true,"positionKey":"scope","items":[{"source":"hongguo","id":"saved","cover":"cached-cover:\#(digest)"},{"source":"hongguo","id":"123","cover":"cached-cover:\#(missing)"}]}"#)
            } else {
                calls.append(r.query("cache") + "/" + r.query("cursor"))
                if r.query("cursor").isEmpty {
                    r.finish(nextCursor: "next", dramaIDs: ["saved","new"])
                } else {
                    r.finish(nextCursor: "later", dramaIDs: ["page2"])
                }
            }
        }
        defer { FeedProtocol.handle = nil }
        await store.ensureChannelsLoaded(for: .hongguo)
        #expect(calls == ["disk"])
        let items = try #require(store.feedPreviews[key]?.items)
        #expect(items.first?.cover == "cached-cover:" + digest)
        let repair = try #require(URL(string: items.last?.cover ?? ""))
        #expect(repair.host == "127.0.0.1" && ImagePipeline.coverKey(repair) == missing)
        #expect(URLComponents(url: repair, resolvingAgainstBaseURL: false)?.queryItems?.contains(URLQueryItem(name: "cover", value: "123")) == true)
        #expect(!store.prepareVisibleCards(items, visible: [items[0].stableKey], mode: .hongguo, pageKey: key))
        await store.enterFeed(mode: .hongguo, channel: "recommend", keepFilters: true)?.value
        #expect(calls == ["disk","disk"])
        calls.removeLast()
        await store.continueDramaPreview(channel: "recommend")?.value
        await store.loadMoreFeed(mode: .hongguo, channel: "recommend")
        #expect(calls == ["disk", "prefer/", "prefer/next"])
        await store.visitChannel(mode: .hongguo, channelID: "discover")?.value
        #expect(store.feedByModeChannel[key]?.items.map(\.id) == ["saved","new","page2"])
        #expect(store.feedByModeChannel[key]?.nextCursor == "later")
        #expect(calls.count == 3)
        // Repeated non-forced visits reuse the live window without hitting network.
        await store.enterFeed(mode: .hongguo, channel: "discover", keepFilters: true)?.value
        #expect(store.feedByModeChannel[key]?.items.map(\.id) == ["saved","new","page2"])
        #expect(store.feedByModeChannel[key]?.nextCursor == "later")
        #expect(calls == ["disk", "prefer/", "prefer/next"])
        let visit = store.feedVisits[key]
        // Explicit forceRefresh penetrates the cache while keeping the scroll view identity stable.
        await store.enterFeed(mode: .hongguo, channel: "discover", keepFilters: true, forceRefresh: true)?.value
        #expect(store.feedVisits[key] == visit)
        #expect(calls == ["disk", "prefer/", "prefer/next", "refresh/"])
    }

    @Test func dramaLoadMoreRecoversLocalTailBeforeSpendingCursor() async throws {
        let f = try Fixture()
        let key = f.store.feedKey(mode: .hongguo, channel: "recommend")
        var attempts = [String]()
        var reads = 0
        FeedProtocol.handle = { r in
            if r.query("preview") == "read" {
                reads += 1
                if reads == 1 { r.finish(payload: "{}"); return }
                let cards = (1...45).map { #"{"source":"hongguo","id":"\#($0)"}"# }.joined(separator: ",")
                r.finish(payload: #"{"positionKey":"A","items":[\#(cards)],"warmFresh":true}"#)
            } else if r.query("cursor").isEmpty {
                let cards = [1,2,4,5,6,7,8,9,10].map { #"{"source":"hongguo","id":"\#($0)"}"# }.joined(separator: ",")
                r.finish(payload: #"{"positionKey":"A","items":[\#(cards)],"hasMore":true,"nextCursor":"one-use"}"#)
            } else {
                attempts.append(r.query("cursor"))
                r.finish(status: 503)
            }
        }
        defer { FeedProtocol.handle = nil }
        await f.store.enterFeed(mode: .hongguo, channel: "recommend")?.value
        #expect(f.store.feedByModeChannel[key]?.items.count == 9)
        await f.store.loadMoreFeed(mode: .hongguo, channel: "discover")
        let full = try #require(f.store.feedByModeChannel[key])
        #expect(attempts.isEmpty && reads == 2)
        #expect(full.items.count == 45 && full.items[9].id == "3")
        #expect(full.nextCursor == "one-use" && full.hasMore)
        var another = full
        another.positionKey = "B"
        #expect(full.recoveringCatalogTail(from: another, limit: 300) == nil)
        await f.store.loadMoreFeed(mode: .hongguo, channel: "recommend")
        #expect(attempts == ["one-use"] && reads == 2)
        #expect(f.store.feedByModeChannel[key]?.items == full.items)
    }

    @Test func dramaRefreshRetainsNineCardPagesDuringExpiryFailureAndRenewal() async throws {
        let f = try Fixture()
        let store = f.store
        let key = store.feedKey(mode: .hongguo, channel: "recommend")
        let now = Date()
        store.feedNow = { now }
        var held: FeedProtocol?
        var loads = 0
        func reply(_ r: FeedProtocol, offset: Int) {
            let cards = (offset..<(offset + 9)).map { #"{"source":"hongguo","id":"\#($0)"}"# }.joined(separator: ",")
            r.finish(payload: #"{"positionKey":"guest","items":[\#(cards)],"hasMore":true,"nextCursor":"\#(offset + 9)"}"#)
        }
        FeedProtocol.handle = { r in
            if r.query("preview") == "read" { r.finish(payload: "{}"); return }
            loads += 1
            if r.query("cache") == "refresh" { held = r }
            else { reply(r, offset: Int(r.query("cursor")) ?? 0) }
        }
        defer { FeedProtocol.handle = nil }
        func refresh() -> Task<Void, Never>? {
            store.enterFeed(mode: .hongguo, channel: "recommend", keepFilters: true, forceRefresh: true)
        }
        await store.enterFeed(mode: .hongguo, channel: "recommend")?.value
        for _ in 0..<4 { await store.loadMoreFeed(mode: .hongguo, channel: "recommend") }
        let expected = (0..<45).map(String.init)
        // Non-forced re-entry within TTL reuses the 45-item window without hitting network.
        await store.enterFeed(mode: .hongguo, channel: "recommend", keepFilters: true)?.value
        #expect(loads == 5)
        #expect(store.feedByModeChannel[key]?.items.map(\.id) == expected)
        #expect(store.feedByModeChannel[key]?.nextCursor == "45")
        // Explicit refresh always hits network even before TTL expiry, keeping rows during failure/renewal.
        for fail in [true,false] {
            held = nil
            let task = try #require(refresh())
            for _ in 0..<1000 where held == nil { try await Task.sleep(for: .milliseconds(1)) }
            let pending = try #require(held)
            #expect(store.feedByModeChannel[key]?.items.map(\.id) == expected)
            if fail { pending.finish(status: 503) } else { reply(pending, offset: 42) }
            await task.value
            #expect(store.feedByModeChannel[key]?.items.map(\.id) == (fail ? expected : (Array(42..<51) + Array(0..<42)).map(String.init)))
            #expect(store.feedByModeChannel[key]?.nextCursor == (fail ? "45" : "51"))
        }
        #expect(loads == 7)
    }

    @Test func freshLaunchPreviewDefersTheLiveCursorUntilOpen() async throws {
        let f = try Fixture()
        FeedProtocol.handle = { request in
            if request.query("preview") == "read" {
                request.finish(itemID: "fresh-preview")
            } else {
                f.requests.append(request.query("channel"))
                request.finish(itemID: "live-page")
            }
        }
        defer { FeedProtocol.handle = nil }
        let task = try #require(f.store.beginLaunchFeed(.bili, channel: "home"))
        await task.value
        #expect(f.requests.isEmpty)
        #expect(f.store.feedPreviews[f.key]?.items.first?.id == "saved")
        await f.store.ensureFeedLoaded(mode: .bili, channel: "home")
        #expect(f.requests == ["home"])
        #expect(f.store.feedByModeChannel[f.key]?.nextCursor == "next")
    }

    @Test(arguments: [AppleMode.youtube, .hongguo, .fanqie])
    func emptyWarmupCannotBlockOpeningHome(_ mode: AppleMode) async throws {
        let f = try Fixture()
        let channel = mode == .youtube ? "home" : (mode == .hongguo ? "recommend" : "discover")
        let key = f.store.feedKey(mode: mode, channel: channel)
        var flags = [String]()
        FeedProtocol.handle = { r in
            if r.query("preview") == "public" { r.finish(payload: "{}"); return }
            if r.query("preview") == "read" { r.finish(payload: "{}"); return }
            flags.append(r.query("prefetch"))
            r.finish(payload: flags.count == 1 ? "{}" : #"{"items":[{"source":"\#(mode.rawValue)","id":"live"}]}"#)
        }
        defer { FeedProtocol.handle = nil }
        await f.store.beginLaunchFeed(mode, channel: channel)?.value
        #expect(f.store.feedByModeChannel[key] == nil && f.store.browseErrors[key] == nil)
        await f.store.ensureFeedLoaded(mode: mode, channel: channel)
        await f.store.ensureFeedLoaded(mode: mode, channel: channel)
        #expect(flags == ["1", ""])
        #expect(f.store.feedByModeChannel[key]?.items.first?.id == "live")
    }

    @Test(arguments: [AppleMode.youtube, .hongguo, .fanqie], [200, 503])
    func openingDuringFailedWarmupRetriesOnce(mode: AppleMode, status: Int) async throws {
        let f = try Fixture()
        let channel = mode == .youtube ? "home" : (mode == .hongguo ? "recommend" : "discover")
        let key = f.store.feedKey(mode: mode, channel: channel)
        var flags = [String]()
        FeedProtocol.handle = { r in
            if r.query("preview") == "public" { r.finish(payload: "{}"); return }
            if r.query("preview") == "read" { r.finish(payload: "{}"); return }
            flags.append(r.query("prefetch"))
            if flags.count == 1 { f.held = r }
            else { r.finish(payload: #"{"items":[{"source":"\#(mode.rawValue)","id":"updated"}]}"#) }
        }
        defer { FeedProtocol.handle = nil }
        let task = try #require(f.store.beginLaunchFeed(mode, channel: channel))
        try await f.waitForRequest()
        await f.store.selectChannel(mode: mode, channelID: channel)
        f.held?.finish(status: status, payload: "{}")
        await task.value
        #expect(flags == ["1", ""])
        #expect(f.store.feedByModeChannel[key]?.items.first?.id == "updated")
    }

    @Test(arguments: [AppleMode.youtube, .hongguo, .fanqie], [200, 503])
    func homeKeepsSnapshotOnFailedWarmup(mode: AppleMode, status: Int) async throws {
        let f = try Fixture()
        let channel = mode == .youtube ? "home" : (mode == .hongguo ? "recommend" : "discover")
        let key = f.store.feedKey(mode: mode, channel: channel)
        FeedProtocol.handle = { r in
            if r.query("preview") == "public" { r.finish(payload: "{}"); return }
            if r.query("preview") == "read" {
                r.finish(payload: #"{"items":[{"source":"\#(mode.rawValue)","id":"saved"}]}"#)
            } else { r.finish(status: status, payload: "{}") }
        }
        defer { FeedProtocol.handle = nil }
        await f.store.beginLaunchFeed(mode, channel: channel)?.value
        #expect(f.store.feedPreviews[key]?.items.first?.id == "saved")
        await f.store.ensureFeedLoaded(mode: mode, channel: channel)
        #expect(f.store.feedPreviews[key]?.items.first?.id == "saved")
        #expect(f.store.feedByModeChannel[key] == nil)
    }

    @Test(arguments: [AppleMode.youtube, .hongguo, .fanqie])
    func emptyForegroundHomeHasBoundedRecovery(_ mode: AppleMode) async throws {
        let f = try Fixture()
        let channel = mode == .youtube ? "home" : (mode == .hongguo ? "recommend" : "discover")
        let key = f.store.feedKey(mode: mode, channel: channel)
        var attempts = 0
        FeedProtocol.handle = { r in
            if r.query("preview") == "public" { r.finish(payload: "{}"); return }
            if r.query("preview") != "read" { attempts += 1 }
            r.finish(payload: "{}")
        }
        defer { FeedProtocol.handle = nil }
        await f.store.ensureFeedLoaded(mode: mode, channel: channel)
        #expect(attempts == 2)
        #expect(f.store.feedByModeChannel[key] == nil && f.store.browseErrors[key] != nil)
    }

    @Test(arguments: [AppleMode.hongguo, .fanqie])
    func discoveryWindowIgnoresOldHalfwayTrigger(_ mode: AppleMode) async throws {
        let f = try Fixture()
        let channel = "discover"
        let key = f.store.feedKey(mode: mode, channel: channel)
        let rows = (0..<100).map { #"{"source":"\#(mode.rawValue)","id":"\#($0)"}"# }.joined(separator: ",")
        FeedProtocol.handle = { r in
            if r.query("preview") == "save" {
                r.finish(payload: #"{"items":[\#(rows)],"hasMore":true,"nextCursor":"next"}"#)
            } else {
                if !r.query("cursor").isEmpty { f.requests.append(r.query("cursor")) }
                r.finish(payload: "{}")
            }
        }
        defer { FeedProtocol.handle = nil }
        await f.store.ensureFeedLoaded(mode: mode, channel: channel)
        let page = try #require(f.store.feedByModeChannel[key])
        let visible = Set(page.items[45..<55].map(\.stableKey))
        #expect(!f.store.prepareVisibleCards(page.items, visible: visible, mode: mode, pageKey: key))
        f.store.prepareContinuation(mode: mode, channel: channel, cursor: "next", visible: visible)
        #expect(!f.store.loadingFeedKeys.contains(key))
        var w = FeedLookahead()
        let start = ContinuousClock.now
        #expect(w.update(key: key, end: 55, total: 100, screen: 10, now: start) == (20, false))
        #expect(w.update(key: key, end: 90, total: 100, screen: 10, now: start.advanced(by: .seconds(1))) == (20, true))
        #expect(w.update(key: key, end: 100, total: 120, screen: 10, now: start.advanced(by: .milliseconds(1100))) == (30, true))
    }

    @Test(arguments: [AppleMode.hongguo, .fanqie])
    func discoveryRefreshesAtFifteenMinutesAndKeepsRows(_ mode: AppleMode) async throws {
        let f = try Fixture()
        let key = f.store.feedKey(mode: mode, channel: "discover")
        let start = Date()
        f.store.feedNow = { start }
        var policies = [String]()
        FeedProtocol.handle = { r in
            guard r.query("preview") == "save" else { r.finish(payload: "{}"); return }
            policies.append(r.query("cache"))
            if policies.count == 2 { r.finish(payload: "{}") }
            else { r.finish(itemID: String(policies.count)) }
        }
        defer { FeedProtocol.handle = nil }
        await f.store.ensureFeedLoaded(mode: mode, channel: "discover")
        f.store.feedNow = { start.addingTimeInterval(899) }
        await f.store.ensureFeedLoaded(mode: mode, channel: "discover")
        #expect(policies == ["prefer"])
        f.store.feedNow = { start.addingTimeInterval(900) }
        await f.store.ensureFeedLoaded(mode: mode, channel: "discover")
        #expect(policies == ["prefer", "prefer"])
        #expect(f.store.feedByModeChannel[key]?.items.first?.id == "1")
        await f.store.ensureFeedLoaded(mode: mode, channel: "discover")
        #expect(f.store.feedByModeChannel[key]?.items.first?.id == "3")
        await f.store.ensureFeedLoaded(mode: mode, channel: "discover", forceRefresh: true)
        #expect(policies == ["prefer", "prefer", "prefer", "refresh"])
        #expect(f.store.feedByModeChannel[key]?.items.first?.id == "4")
    }

    @Test func widerGridRecalculatesWithoutAScroll() {
        var window = FeedLookahead()
        #expect(!window.update(key: "grid", end: 6, total: 25, screen: 6).needsPage)
        #expect(window.update(key: "grid", end: 10, total: 25, screen: 10) == (20, true))
        #expect(window.update(key: "grid", end: 10, total: 30, screen: 10) == (20, false))
    }

    @Test(arguments: [1, 18]) func missingArtworkDoesNotInvalidateAWarmList(count: Int) async throws {
        let f = try Fixture()
        f.store.updateCatalogSize(CGSize(width: 390, height: 844))
        FeedProtocol.handle = { r in
            if r.query("preview") == "read" {
                let cover = "cached-cover:" + String(repeating: "0", count: 64)
                let items = (0..<count).map { i in
                    #"{"source":"hongguo","id":"\#(i)","cover":"\#(cover)"}"#
                }.joined(separator: ",")
                r.finish(payload: #"{"items":[\#(items)],"warmFresh":true}"#)
            } else {
                f.requests.append(r.query("prefetch"))
                r.finish(nextCursor: "next", dramaIDs: ["seen", "added"])
            }
        }
        defer { FeedProtocol.handle = nil }
        await f.store.beginLaunchFeed(.hongguo, channel: "recommend")?.value
        let key = f.store.feedKey(mode: .hongguo, channel: "discover")
        #expect(f.requests.isEmpty)
        #expect(f.store.feedPreviews[key]?.items.count == count)
        await f.store.selectChannel(mode: .hongguo, channelID: "discover")
        #expect(f.requests.isEmpty)
        let page = try #require(f.store.feedPreviews[key])
        #expect(page.items.count == count)
        #expect(page.items.allSatisfy { $0.cover.contains("cover=") })
        await f.store.continuePreview(mode: .hongguo, channel: "discover")?.value
        #expect(f.requests == [""])
        #expect(f.store.feedByModeChannel[key]?.nextCursor == "next")
    }

    @Test func wideDramaScreenFillsShortPagesAndStops() {
        let size = CGSize(width: 1500, height: 820)
        #expect(CatalogWindow.launchTarget(mode: .hongguo, size: size, screens: 1) == 30)
        #expect(CatalogWindow.launchTarget(mode: .hongguo, size: CGSize(width: 390, height: 844), screens: 1) == 6)
        #expect(CatalogWindow.launchTarget(mode: .hongguo, size: CGSize(width: 2400, height: 1800), screens: 1) > 30)
        var window = FeedLookahead()
        let key = "hongguo::discover"
        // The viewport grows as the first rows arrive, even before scrolling.
        for total in stride(from: 13, through: 91, by: 6) {
            let visible = min(total, 30)
            let plan = window.update(key: key, end: visible, total: total, screen: visible)
            #expect(plan.needsPage == (total < 90))
        }
        #expect(!window.update(key: key, end: 30, total: 91, screen: 30).needsPage)
    }

    @Test(arguments: [6, 12, 18, 30, 40])
    func shortResponsesCannotShrinkWindow(_ screen: Int) {
        var window = FeedLookahead()
        let start = ContinuousClock.now
        func step(_ first: Int, _ total: Int, _ ms: Int) -> (count: Int, needsPage: Bool) {
            window.update(key: "grid", end: first + screen, total: total, screen: screen, now: start.advanced(by: .milliseconds(ms)))
        }
        #expect(step(0, 3 * screen, 0) == (2 * screen, false))
        #expect(step(screen, 3 * screen, 150) == (3 * screen, true))
        #expect(step(screen, 4 * screen, 2400) == (3 * screen, true))
        #expect(step(screen, 5 * screen, 4600) == (3 * screen, false))
        #expect(step(screen, 5 * screen, 5500) == (2 * screen, false))
    }

    @Test func catalogAgesAndDirectoryOnlyResponses() throws {
        for mode in [AppleMode.hongguo, .fanqie] {
            #expect(mode.catalogLifetime("rank", filter: [:]) == 900)
        }
        #expect(AppleMode.fanqie.catalogLifetime("charts", filter: ["board": "1"]) == 900)
        #expect(AppleMode.fanqie.catalogLifetime("category", filter: [:]) == 86400)
        #expect(AppleMode.fanqie.catalogLifetime("category", filter: ["category": "1014"]) == 1800)
        #expect(AppleMode.hongguo.catalogLifetime("comic", filter: [:]) == 300)
        let json = #"{"filters":[{"key":"category","options":[{"value":"1014","label":"都市高武"}]}]}"#
        let directory = try JSONDecoder().decode(CoreFeedPage.self, from: Data(json.utf8))
        #expect(!directory.isEmptyCatalog(mode: .fanqie, channel: "category", filter: [:]))
        #expect(directory.isEmptyCatalog(mode: .fanqie, channel: "category", filter: ["category": "1014"]))
        #expect(directory.isEmptyCatalog(mode: .hongguo, channel: "recommend", filter: [:]))
    }

    @Test func youtubePersonalPreviewPrecedesOnlineResult() async throws {
        for channel in ["subs", "library", "author:UCtest"] {
            let f = try Fixture()
            let key = f.store.feedKey(mode: .youtube, channel: channel)
            #expect(!AppleMode.youtube.supportsPreview(channel))
            if channel != "author:UCtest" {
                let client = try #require(f.store.client)
                await f.store.restoreAccountSnapshot(client, channel: channel)
                #expect(f.previews == [channel] && f.requests.isEmpty)
            }
            f.holdNext = true
            let open = Task { await f.store.selectChannel(mode: .youtube, channelID: channel) }
            try await f.waitForRequest()
            #expect(f.previews == [channel])
            #expect(f.store.feedPreviews[key] != nil && f.store.feedByModeChannel[key] == nil)
            #expect(f.held?.query("preview") == "save" && f.held?.query("prefetch") == "")
            f.held?.finish(itemID: "updated")
            await open.value
            #expect(f.store.feedPreviews[key] == nil && f.store.feedByModeChannel[key]?.items.first?.id == "updated")
        }
    }

    @Test func launchWarmupSharesAnAdoptedRequestAndStopsUnusedWork() async throws {
        let f = try Fixture()
        f.holdNext = true
        let work = try #require(f.store.beginLaunchFeed(.hongguo, channel: "comic"))
        try await f.waitForRequest()
        #expect(f.held?.query("prefetch") == "1")
        #expect(f.store.beginLaunchFeed(.hongguo, channel: "comic") == nil)
        await f.store.selectChannel(mode: .hongguo, channelID: "comic")
        f.store.stopLaunchWarmup()
        #expect(!work.isCancelled)
        f.held?.finish()
        await work.value
        #expect(f.requests.count == 1)
        #expect(f.store.feedByModeChannel["hongguo::comic"]?.items.count == 1)
        f.holdNext = true
        f.held = nil
        let idle = try #require(f.store.beginLaunchFeed(.fanqie, channel: "discover"))
        try await f.waitForRequest()
        f.store.stopLaunchWarmup()
        await idle.value
        #expect(idle.isCancelled)
        #expect(f.store.feedPreviews["fanqie::discover"] == nil)
        #expect(f.store.browseErrors.isEmpty && f.store.loadingFeedKeys.isEmpty)
    }

    @Test func failedLaunchWarmupDoesNotBlockAnInteractiveRetry() async throws {
        let f = try Fixture()
        f.failNext = true
        let task = try #require(f.store.beginLaunchFeed(.hongguo, channel: "live_action"))
        await task.value
        #expect(f.store.browseErrors.isEmpty)
        #expect(f.store.feedPreviews["hongguo::live_action"]?.items.count == 1)
        #expect(f.store.feedByModeChannel["hongguo::live_action"] == nil)
        await f.store.selectChannel(mode: .hongguo, channelID: "live_action")
        #expect(f.requests.count == 2)
        #expect(f.store.feedPreviews["hongguo::live_action"] == nil)
        #expect(f.store.feedByModeChannel["hongguo::live_action"] != nil)
    }

    @Test func optOutPreservesAnAdoptedFeedRequest() async throws {
        let suite = "WarmupTests-" + UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let f = try Fixture(defaults: defaults)
        f.holdNext = true
        let work = try #require(f.store.beginLaunchFeed(.hongguo, channel: "comic"))
        try await f.waitForRequest()
        await f.store.selectChannel(mode: .hongguo, channelID: "comic")
        f.store.preferences.warmCatalogsOnLaunch = false
        #expect(!work.isCancelled)
        f.held?.finish()
        await work.value
        #expect(f.requests.count == 1)
        #expect(f.store.feedByModeChannel["hongguo::comic"]?.items.count == 1)
    }

    @Test func optOutStopsUnclaimedWorkButAllowsForegroundAndPaging() async throws {
        let suite = "WarmupTests-" + UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let f = try Fixture(defaults: defaults)
        f.holdNext = true
        let unused = try #require(f.store.beginLaunchFeed(.fanqie, channel: "discover"))
        try await f.waitForRequest()
        f.store.preferences.warmCatalogsOnLaunch = false
        await unused.value
        #expect(unused.isCancelled)
        #expect(f.store.catalogPreloadStatus == "已关闭")
        var started: [String] = []
        await f.store.runCatalogRequest(prefetch: true) { started.append("prefetch") }
        await f.store.runCatalogRequest(prefetch: false) { started.append("manual") }
        #expect(started == ["manual"])
        let count = f.requests.count
        f.store.prepareRecommendations(entering: .bili)
        await f.store.prepareBookCategories()
        await f.store.prepareDramaCategories()
        #expect(f.store.beginLaunchFeed(.hongguo, channel: "comic") == nil)
        #expect(f.store.loadingFeedKeys.isEmpty && f.requests.count == count)
        await f.store.ensureFeedLoaded(mode: .bili, channel: "home")
        await f.store.loadMoreFeed(mode: .bili, channel: "home")
        #expect(f.requests.count == count + 2)
    }

    @Test func launchWarmupPreferenceMigratesAndKeepsOptOut() throws {
        var p = try JSONDecoder().decode(AppLocalPreferences.self, from: Data("{}".utf8))
        #expect(p.warmCatalogsOnLaunch)
        p.warmCatalogsOnLaunch = false
        let data = try JSONEncoder().encode(p)
        #expect(try !JSONDecoder().decode(AppLocalPreferences.self, from: data).warmCatalogsOnLaunch)
    }

    @Test func nextDramaFollowsTheActiveListWithoutWrapping() {
        var page = CoreFeedPage()
        let first = CoreMediaCard(source: "hongguo", id: "one", title: "甲")
        let second = CoreMediaCard(source: "hongguo", id: "two", title: "乙")
        page.items = [first, first, CoreMediaCard(source: "bili", id: "other", title: "其他"),
                      CoreMediaCard(source: "hongguo", id: "later", title: "未开播", badge: "待上线"), second]
        #expect(page.nextDrama(after: first) == second)
        #expect(page.nextDrama(after: second) == nil)
        #expect(page.nextDrama(after: page.items[2]) == nil)
    }

    @Test func hongguoRefillUsesOneCursorAcrossBothPresentations() async throws {
        let f = try Fixture()
        let key = f.store.feedKey(mode: .hongguo, channel: "recommend")
        let ids = ["1", "2", "3", "4", "5"]
        FeedProtocol.handle = { req in
            if req.query("preview") == "read" { req.finish(itemID: "no-preview") }
            else if req.query("cursor").isEmpty { req.finish(dramaIDs: ids) }
            else { f.requests.append(req.query("cursor")); f.held = req }
        }
        defer { FeedProtocol.handle = nil }
        await f.store.selectChannel(mode: .hongguo, channelID: "recommend")
        func refill(_ visible: Set<String>, cursor: String = "next") -> Task<Void, Never>? {
            f.store.startHongguoRefill(channel: "recommend", cursor: cursor, visible: visible)
        }
        #expect(refill(["hongguo::1"]) == nil)
        #expect(refill(["hongguo::4", "hongguo::5"]) == nil)
        #expect(refill(["hongguo::2"], cursor: "stale") == nil)
        let pending = try #require(refill(["hongguo::2"]))
        try await f.waitForRequest()
        #expect(refill(["hongguo::4"]) == nil)
        await f.store.loadMoreFeed(mode: .hongguo, channel: "discover")
        #expect(f.requests == ["next"])
        f.held?.finish(nextCursor: "later", dramaIDs: ["5", "6", "7"])
        await pending.value
        #expect(f.store.feedByModeChannel[key]?.items.map(\.id) == ids + ["6", "7"])
        #expect(refill(["hongguo::6"]) == nil)
        f.held = nil
        let second = try #require(refill(["hongguo::6"], cursor: "later"))
        try await f.waitForRequest()
        f.held?.finish(status: 503)
        await second.value
        #expect(f.store.toastMessage == nil)
        #expect(f.store.feedByModeChannel[key]?.nextCursor == "later")
        #expect(f.store.loadMoreErrors[key] != nil)
        #expect(refill(["hongguo::6"], cursor: "later") == nil)
        #expect(f.requests == ["next", "later"])
    }

    @Test func fanqieDirectorySurvivesFailedRefreshAndBookSelection() async throws {
        let f = try Fixture()
        let key = f.store.feedKey(mode: .fanqie, channel: "category")
        f.failNext = true
        await f.store.selectChannel(mode: .fanqie, channelID: "category")
        #expect(f.store.feedPreviews[key]?.filters.first?.options.first?.value == "1014")
        #expect(f.store.browseErrors[key] != nil)
        await f.store.setFeedFilter(mode: .fanqie, channel: "category", key: "category", value: "1014")
        #expect(f.store.feedByModeChannel[key]?.items.first?.id == "100")
        #expect(f.store.filterGroupsByFeed[key]?.first?.options.first?.value == "1014")
        #expect(f.store.feedPreviews[key] == nil)
        #expect(f.previews == ["category", "category"])
    }

    @Test func publicShelfArrivesBeforeLiveRecommendationsWithoutPaging() async throws {
        let f = try Fixture()
        let key = f.store.feedKey(mode: .fanqie, channel: "discover")
        FeedProtocol.handle = { [weak f] request in
            switch request.query("preview") {
            case "read": request.finish(itemID: "no-preview")
            case "public": request.finish(itemID: "public", nextCursor: "")
            case "save": f?.held = request
            default: Issue.record("unexpected pagination request")
            }
        }
        let load = Task { await f.store.selectChannel(mode: .fanqie, channelID: "discover") }
        try await f.waitForRequest()
        let deadline = ContinuousClock.now + .seconds(3)
        while f.store.feedPreviews[key] == nil && ContinuousClock.now < deadline {
            try await Task.sleep(for: .milliseconds(5))
        }
        #expect(f.store.feedPreviews[key]?.items.first?.id == "public")
        #expect(f.store.feedByModeChannel[key] == nil)
        await f.store.loadMoreFeed(mode: .fanqie, channel: "discover")
        f.held?.finish(itemID: "live")
        await load.value
        #expect(f.store.feedPreviews[key] == nil)
        #expect(f.store.feedByModeChannel[key]?.items.first?.id == "live")
        #expect(f.store.feedByModeChannel[key]?.hasMore == true)
    }

    @Test func fanqieFailedRefreshKeepsPreviewAndCanRetry() async throws {
        let f = try Fixture()
        let key = f.store.feedKey(mode: .fanqie, channel: "discover")
        f.failNext = true
        await f.store.selectChannel(mode: .fanqie, channelID: "discover")
        #expect(f.store.feedPreviews[key]?.items.count == 1)
        #expect(f.store.browseErrors[key] != nil)
        await f.store.loadMoreFeed(mode: .fanqie, channel: "discover")
        #expect(f.requests.count == 1)
        await f.store.selectChannel(mode: .fanqie, channelID: "discover")
        #expect(f.store.feedPreviews[key] == nil)
        #expect(f.store.feedByModeChannel[key]?.items.count == 1)
        await f.store.selectChannel(mode: .fanqie, channelID: "discover")
        #expect(f.requests.count == 2)
        await f.store.ensureFeedLoaded(mode: .fanqie, channel: "discover", forceRefresh: true)
        #expect(f.requests.count == 3)
        #expect(f.previews == ["discover"])
    }

    @Test func latestFilterWinsAgainstSlowFirstPage() async throws {
        let f = try Fixture()
        f.holdNext = true
        let slow = Task { await f.choose("A") }
        try await f.waitForRequest()
        await f.choose("B")
        f.held?.finish()
        await slow.value
        #expect(f.requests == ["sort=A/", "sort=B/"])
        f.expectB()
    }

    @Test(arguments: [200, 503])
    func changingFilterSupersedesPagination(status: Int) async throws {
        let f = try Fixture()
        await f.choose("A")
        f.holdNext = true
        let more = Task { await f.store.loadMoreFeed(mode: .bili, channel: "home") }
        try await f.waitForRequest()
        await f.choose("B")
        f.held?.finish(status: status)
        await more.value
        #expect(f.requests == ["sort=A/", "sort=A/next", "sort=B/"])
        f.expectB()
    }

    @Test func staleCleanupCannotClearNewLoadingState() async throws {
        let f = try Fixture()
        await f.choose("A")
        f.holdNext = true
        let first = Task { await f.store.loadMoreFeed(mode: .bili, channel: "home") }
        try await f.waitForRequest()
        let old = f.held
        f.held = nil
        f.holdNext = true
        let latest = try #require(f.store.requestFeedFilter(mode: .bili, channel: "home", key: "sort", value: "B"))
        try await f.waitForRequest()
        old?.finish(status: 503)
        await first.value
        #expect(f.store.loadingFeedKeys.contains(f.key))
        #expect(f.store.filterGroupsByFeed[f.key]?.first?.options.map(\.value) == ["A", "B"])
        #expect(f.store.feedByModeChannel[f.key] == nil)
        await f.store.ensureFeedLoaded(mode: .bili, channel: "home")
        await f.store.loadMoreFeed(mode: .bili, channel: "home")
        #expect(f.requests.count == 3)
        f.held?.finish()
        await latest.value
        f.expectB()
    }

    @Test func failedFilterCannotPageUsingPreviousCursorAndCanRetry() async throws {
        let f = try Fixture()
        await f.choose("A")
        f.failNext = true
        await f.choose("B")
        #expect(f.store.browseErrors[f.key] != nil)
        #expect(f.store.feedByModeChannel[f.key] == nil)
        #expect(f.store.filterGroupsByFeed[f.key]?.first?.options.count == 2)
        await f.store.loadMoreFeed(mode: .bili, channel: "home", retry: true)
        await f.store.ensureFeedLoaded(mode: .bili, channel: "home", forceRefresh: true)
        #expect(f.requests == ["sort=A/", "sort=B/", "sort=B/"])
        f.expectB()
    }

    @Test func clientReplacementReleasesInFlightRequest() async throws {
        let f = try Fixture()
        f.holdNext = true
        let old = Task { await f.choose("B") }
        try await f.waitForRequest()
        f.store.replaceClient(try Fixture.client())
        #expect(f.store.loadingFeedKeys.isEmpty)
        await f.store.ensureFeedLoaded(mode: .bili, channel: "home")
        f.held?.finish(status: 503)
        await old.value
        #expect(f.requests == ["sort=B/", "sort=B/"])
        f.expectB()
    }

    @Test func sameFilterRefreshKeepsPaginationAndOtherChannelsRemainIndependent() async throws {
        let f = try Fixture()
        await f.choose("B")
        f.holdNext = true
        let more = Task { await f.store.loadMoreFeed(mode: .bili, channel: "home") }
        try await f.waitForRequest()
        await f.store.setFeedFilter(mode: .bili, channel: "other", key: "sort", value: "A")
        #expect(f.store.loadingFeedKeys.contains(f.key))
        await f.store.ensureFeedLoaded(mode: .bili, channel: "home")
        f.held?.finish()
        await more.value
        #expect(f.store.feedByModeChannel[f.key]?.items.map(\.id) == ["sort=B/", "sort=B/next"])
        #expect(f.requests.filter { $0 == "sort=B/next" }.count == 1)
        #expect(f.store.feedByModeChannel["bili::other"]?.items.first?.id == "sort=A/")
        await f.store.loadMoreFeed(mode: .bili, channel: "home")
        #expect(f.store.feedByModeChannel[f.key]?.items.map(\.id) == ["sort=B/", "sort=B/next"])
    }

    @Test func successiveTapsComposeFiltersAndClearOnlyTheirOwnGroup() async throws {
        let f = try Fixture()
        let a = try #require(f.store.requestFeedFilter(mode: .bili, channel: "home", key: "sort", value: "A"))
        let b = try #require(f.store.requestFeedFilter(mode: .bili, channel: "home", key: "year", value: "2025"))
        let c = try #require(f.store.requestFeedFilter(mode: .bili, channel: "home", key: "sort", value: "B"))
        #expect(a.isCancelled && b.isCancelled)
        #expect(f.store.activeFiltersByFeed[f.key] == ["sort": "B", "year": "2025"])
        await c.value
        #expect(f.requests == ["sort=B&year=2025/"])
        await f.store.setFeedFilter(mode: .bili, channel: "home", key: "year", value: "")
        f.expectB()
    }

    @Test func expiredRefreshKeepsPagesAndDefersReplacementAfterInteraction() async throws {
        let f = try Fixture()
        await f.store.ensureFeedLoaded(mode: .bili, channel: "home")
        await f.store.loadMoreFeed(mode: .bili, channel: "home")
        #expect(f.store.feedByModeChannel[f.key]?.items.count == 2)
        let now = Date().addingTimeInterval(901)
        f.store.feedNow = { now }
        f.holdNext = true
        let task = try #require(f.store.enterFeed(mode: .bili, channel: "home", forceRefresh: true))
        let visit = f.store.feedVisits[f.key]
        #expect(f.store.feedByModeChannel[f.key]?.items.count == 2)
        try await f.waitForRequest()
        #expect(f.cachePolicies.last == "refresh")
        f.store.didBrowse(f.key)
        f.held?.finish(itemID: "new/")
        await task.value
        #expect(f.store.feedByModeChannel[f.key]?.items.first?.id == "/")
        await f.store.loadMoreFeed(mode: .bili, channel: "home")
        #expect(f.store.feedByModeChannel[f.key]?.items.map(\.id) == ["/", "/next"])
        f.failNext = true
        let next = try #require(f.store.enterFeed(mode: .bili, channel: "home", forceRefresh: true))
        #expect(f.store.feedVisits[f.key] == visit)
        #expect(f.store.feedByModeChannel[f.key]?.items.first?.id == "/")
        await next.value
        #expect(f.store.feedByModeChannel[f.key]?.items.first?.id == "/")
        #expect(f.store.browseErrors[f.key] != nil)
    }

    @Test func scopedRankKeepsSelectionAndDropsPreviousParentBoard() async throws {
        let f = try Fixture()
        let key = f.store.feedKey(mode: .hongguo, channel: "rank")
        var firstPages = [String]()
        FeedProtocol.handle = { request in
            if request.query("preview") == "read" {
                request.finish(payload: "{}")
            } else {
                let filter = request.query("filter")
                firstPages.append(filter)
                request.finish(payload: #"{"positionKey":"rank-\#(filter)","items":[{"source":"hongguo","id":"1","badge":"TOP 1"}]}"#)
            }
        }
        defer { FeedProtocol.handle = nil }
        await f.store.setFeedFilter(mode: .hongguo, channel: "rank", key: "board", value: "ranklist_hot_sc")
        await f.store.setFeedFilter(mode: .hongguo, channel: "rank", key: "content", value: "ai_playlet")
        #expect(firstPages == ["board=ranklist_hot_sc", "content=ai_playlet"])
        await f.store.visitChannel(mode: .hongguo, channelID: "comic")?.value
        let before = firstPages.count
        await f.store.visitChannel(mode: .hongguo, channelID: "rank")?.value
        #expect(firstPages.count == before)
        #expect(f.store.activeFiltersByFeed[key] == ["content": "ai_playlet"])
    }

    @Test func explicitSwitchClearsFiltersButRepeatTapRetainsThem() async throws {
        let f = try Fixture()
        f.store.visitChannel(mode: .bili, channelID: "home")
        await f.choose("B")
        let first = f.store.feedVisits[f.key]
        f.store.visitChannel(mode: .bili, channelID: "home")
        #expect(first != f.store.feedVisits[f.key])
        #expect(f.store.activeFiltersByFeed[f.key] == ["sort": "B"])
        #expect(f.store.feedByModeChannel[f.key]?.items.first?.id == "sort=B/")
        f.store.visitChannel(mode: .bili, channelID: "other")
        f.store.visitChannel(mode: .bili, channelID: "home")
        #expect(f.store.activeFiltersByFeed[f.key] == [:])
        #expect(f.store.feedByModeChannel[f.key] == nil)
        f.store.replaceClient(nil)
        #expect(f.store.cachedHead(feed: f.key, filters: ["sort": "B"]) == nil)
    }

    @Test func enteringPlatformResetsToFirstChannelEvenWhenThatChannelHadFilters() async throws {
        let f = try Fixture()
        await f.store.ensureChannelsLoaded(for: .bili)
        #expect(f.cachePolicies.first == "prefer")
        await f.choose("B")
        f.store.enterMode(.bili, reselect: true)
        #expect(f.store.activeFiltersByFeed[f.key] == ["sort": "B"])
        f.store.visitChannel(mode: .bili, channelID: "popular")
        f.store.enterMode(.bili)
        #expect(f.store.activeChannelByMode[.bili] == "home")
        #expect(f.store.activeFiltersByFeed[f.key] == [:])
        #expect(f.store.feedByModeChannel[f.key]?.items.first?.id == "/")
        #expect(f.store.loadingFeedKeys.contains(f.key))
        f.store.replaceClient(nil)
    }

    @Test func subscriptionRailAndCurrentGridSurviveEvictionAndBackgroundTrim() async throws {
        let f = try Fixture()
        await f.store.ensureChannelsLoaded(for: .youtube)
        f.store.visitChannel(mode: .youtube, channelID: "subs")
        await f.store.selectSubscription("")?.value
        for author in 1...18 {
            await f.store.selectSubscription(String(author))?.value
        }
        #expect(f.store.feedByModeChannel.count <= 8)
        #expect(f.store.feedByModeChannel["youtube::author:1"] == nil)
        let selected = "youtube::author:18"
        let old = f.store.feedVisits[selected]
        f.store.evictInactiveFeeds()
        #expect(Set(f.store.feedByModeChannel.keys) == ["youtube::subs", selected])
        f.store.enterMode(.youtube, reselect: true)
        #expect(f.store.subscriptionID == "18")
        #expect(f.store.feedVisits[selected] != old)
        #expect(!f.store.loadingFeedKeys.contains(selected))
        #expect(f.store.feedByModeChannel[selected] != nil)
        f.store.enterMode(.youtube)
        #expect(f.store.subscriptionID.isEmpty)
        #expect(f.store.activeChannelByMode[.youtube] == "home")
        f.store.replaceClient(nil)
    }

    @Test func clearAllCachesCancelsActiveFeedAndBumpsNonceWithoutBumpingAccountEpoch() async throws {
        let f = try Fixture()
        let key = f.store.feedKey(mode: .bili, channel: "home")
        let initialEpoch = f.store.accountEpoch
        let initialNonce = f.store.cacheClearedNonce
        f.holdNext = true
        let inflight = f.store.enterFeed(mode: .bili, channel: "home")
        try await f.waitForRequest()
        FeedProtocol.handle = { r in
            r.finish(payload: #"{"ok":true}"#)
        }
        defer { FeedProtocol.handle = nil }
        try await f.store.clearAllCaches()
        f.held?.finish(payload: #"{"items":[{"source":"bili","id":"stale-after-clear"}]}"#)
        await inflight?.value

        #expect(f.store.accountEpoch == initialEpoch)
        #expect(f.store.cacheClearedNonce == initialNonce + 1)
        #expect(f.store.feedByModeChannel[key] == nil)
        #expect(f.store.feedPreviews[key] == nil)
    }

    @Test func feedLoadedAtAdoptsCachedAtFromGoCore() async throws {
        let f = try Fixture()
        let key = f.store.feedKey(mode: .bili, channel: "home")
        let expiredTimestamp = Int64(Date().timeIntervalSince1970) - 3600
        var liveCalls = 0
        FeedProtocol.handle = { r in
            if r.query("preview") == "read" {
                r.finish(payload: #"{"items":[]}"#)
            } else {
                liveCalls += 1
                r.finish(payload: #"{"items":[{"source":"bili","id":"v\#(liveCalls)"}],"cachedAt":\#(expiredTimestamp)}"#)
            }
        }
        defer { FeedProtocol.handle = nil }
        await f.store.enterFeed(mode: .bili, channel: "home")?.value
        #expect(liveCalls == 1)
        #expect(f.store.feedByModeChannel[key]?.items.map(\.id) == ["v1"])
        // Because Go reported cachedAt 1 hour ago, re-entering immediately treats the entry as expired instead of resetting TTL to now.
        await f.store.enterFeed(mode: .bili, channel: "home")?.value
        #expect(liveCalls == 2)
    }
}

@Test func catalogOrderUpdatesOnlySurvivingCardsAndKeepsLiveCursor() {
    func card(_ id: String, _ title: String? = nil) -> CoreMediaCard {
        CoreMediaCard(source: "fanqie", id: id, title: title ?? id)
    }
    var old = CoreFeedPage()
    old.items = [card("two"), card("one"), card("removed")]
    var live = CoreFeedPage()
    live.items = [card("new"), card("one"), card("two", "updated")]
    live.hasMore = true
    live.nextCursor = "app:17"
    let merged = live.preservingOrder(of: old)
    #expect(merged.items.map(\.title) == ["updated", "one", "new"])
    #expect(merged.hasMore && merged.nextCursor == "app:17")
    #expect(live.preservingOrder(of: nil) == live)
    live.positionKey = "A"
    old.positionKey = "B"
    #expect(live.preservingOrder(of: old, keepRows: true).items == merged.items)
    old.positionKey = "A"
    let stable = live.preservingOrder(of: old, keepRows: true)
    #expect(stable.items.map(\.title) == ["updated", "one", "removed", "new"])
    #expect(stable.nextCursor == live.nextCursor)
}

@Test func hongguoTabOnlyAppendsToItsVisiblePrefix() {
    func card(_ id: String) -> CoreMediaCard {
        CoreMediaCard(source: "hongguo", id: id, title: id)
    }
    var old = CoreFeedPage()
    old.items = [card("A"), card("B")]
    var tab = CoreFeedPage()
    tab.items = old.items + [card("C")]
    #expect(tab.extendsHongguoPreview(old))
    #expect(!old.extendsHongguoPreview(old))
    #expect(!old.extendsHongguoPreview(tab))
    old.items.reverse()
    #expect(!tab.extendsHongguoPreview(old))
    old.items.reverse()
    old.positionKey = "restored"
    #expect(!tab.extendsHongguoPreview(old))
}

@Test func updatedChartReusesCardsWithoutDuplicatingRanks() {
    var old = CoreFeedPage()
    old.positionKey = "chart"
    old.items = (1...20).map { CoreMediaCard(source: "hongguo", id: String($0), title: "剧", badge: "TOP \($0)") }
    var fresh = old
    fresh.items = Array(old.items.prefix(10))
    fresh.items[2].id = "21"
    fresh.items[9].id = "3"
    let merged = fresh.preservingOrder(of: old, keepRows: true)
    #expect(merged.items.map(\.badge) == old.items.map(\.badge))
    #expect(merged.items[9].id == "3")
    #expect(merged.items[2].id == "21")
    fresh.items[9].id = "13"
    let overlap = fresh.preservingOrder(of: old, keepRows: true)
    #expect(overlap.items.map(\.badge) == (1...19).map { "TOP \($0)" })
    #expect(overlap.items[9].id == "13")
}
