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

    func finish(status: Int = 200, itemID: String? = nil, nextCursor: String? = nil) {
        guard !lock.withLock({ stopped }), let url = request.url else { return }
        let filter = query("filter")
        let cursor = query("cursor")
        let item = itemID ?? (filter + "/" + cursor)
        let next = nextCursor ?? (cursor.isEmpty ? "next" : "")
        let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: nil)!
        let body: String
        if itemID == "no-preview" {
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
