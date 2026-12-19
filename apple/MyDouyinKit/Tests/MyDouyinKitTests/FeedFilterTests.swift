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

    func finish(status: Int = 200, itemID: String? = nil, nextCursor: String? = nil, dramaIDs: [String]? = nil) {
        guard !lock.withLock({ stopped }), let url = request.url else { return }
        let filter = query("filter")
        let cursor = query("cursor")
        let item = itemID ?? (filter + "/" + cursor)
        let next = nextCursor ?? (cursor.isEmpty ? "next" : "")
        let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: nil)!
        let body: String
        if query("stage") == "filters" {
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
        let store = AppStore()
        let key = "bili::home"
        var held: FeedProtocol?
        var holdNext = false
        var failNext = false
        var requests: [String] = []
        var previews: [String] = []

        init() throws {
            store.replaceClient(try Self.client())
            FeedProtocol.handle = { [weak self] request in
                guard let self else { return }
                if request.query("preview") == "read" {
                    previews.append(request.query("channel"))
                    request.finish()
                    return
                }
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

    @Test func duplicateOnlyPagesWithChangingCursorsStop() async throws {
        let f = try Fixture()
        await f.choose("A")
        var calls = 0
        FeedProtocol.handle = { request in
            calls += 1
            request.finish(itemID: "sort=A/", nextCursor: "more-\(calls)")
        }
        await f.store.loadMoreFeed(mode: .bili, channel: "home")
        await f.store.loadMoreFeed(mode: .bili, channel: "home")
        #expect(calls == 3)
        #expect(f.store.feedByModeChannel[f.key]?.items.count == 1)
        #expect(f.store.feedByModeChannel[f.key]?.hasMore == false)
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

    @Test func twoScreensFollowTheViewportAndRestoredAnchor() {
        let size = CGSize(width: 940, height: 700)
        let one = CatalogWindow.count(mode: .bili, size: size, light: true)
        #expect(one == 9)
        #expect(CatalogWindow.count(mode: .bili, size: size) == one * 2)
        #expect(CatalogWindow.count(mode: .fanqie, size: size, list: true) == 14)
        #expect(CatalogWindow.count(mode: .hongguo, size: CGSize(width: 4000, height: 3000)) == 60)
        func card(_ id: String) -> CoreMediaCard { CoreMediaCard(source: "bili", id: id, title: "", cover: id) }
        var live = card("live")
        live.isLive = true
        var page = CoreFeedPage()
        page.hero = card("hero")
        page.items = [card("skip"), card(""), live, card("hero"), card("b"), card("c")]
        #expect(CatalogWindow.cards(page, count: 2, anchor: 1).map(\.id) == ["hero", "b"])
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
        #expect(f.store.browseErrors.isEmpty && f.store.feedPreviews.isEmpty)
        await f.store.selectChannel(mode: .hongguo, channelID: "live_action")
        #expect(f.requests.count == 2)
        #expect(f.store.feedByModeChannel["hongguo::live_action"] != nil)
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

    @Test func sameFilterRefreshCancelsPaginationButOtherChannelsRemainIndependent() async throws {
        let f = try Fixture()
        await f.choose("B")
        f.holdNext = true
        let more = Task { await f.store.loadMoreFeed(mode: .bili, channel: "home") }
        try await f.waitForRequest()
        await f.store.setFeedFilter(mode: .bili, channel: "other", key: "sort", value: "A")
        #expect(f.store.loadingFeedKeys.contains(f.key))
        await f.store.ensureFeedLoaded(mode: .bili, channel: "home", forceRefresh: true)
        f.held?.finish()
        await more.value
        f.expectB()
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
