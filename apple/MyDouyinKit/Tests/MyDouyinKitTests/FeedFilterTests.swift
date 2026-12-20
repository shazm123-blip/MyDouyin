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

    func finish(status: Int = 200, prefix: String = "") {
        guard !lock.withLock({ stopped }), let url = request.url else { return }
        let filter = query("filter")
        let cursor = query("cursor")
        let item = prefix + filter + "/" + cursor
        let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: nil)!
        let body = url.lastPathComponent == "channels"
            ? #"{"channels":[{"id":"home"},{"id":"popular"},{"id":"subs"}]}"#
            : """
        {"items":[{"source":"bili","id":"\(item)"}],
         "filters":[{"key":"sort","label":"\(filter)","options":[{"value":"A"},{"value":"B"}]}],
         "nextCursor":"\(cursor.isEmpty ? "next" : "")","hasMore":\(cursor.isEmpty)}
        """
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

        init() throws {
            store.replaceClient(try Self.client())
            FeedProtocol.handle = { [weak self] request in
                guard let self else { return }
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

    @Test func freshVisitStartsAtCachedHeadAndDefersReplacementAfterInteraction() async throws {
        let f = try Fixture()
        await f.store.ensureFeedLoaded(mode: .bili, channel: "home")
        await f.store.loadMoreFeed(mode: .bili, channel: "home")
        #expect(f.store.feedByModeChannel[f.key]?.items.count == 2)
        f.holdNext = true
        let task = try #require(f.store.enterFeed(mode: .bili, channel: "home"))
        let visit = f.store.feedVisits[f.key]
        #expect(f.store.feedByModeChannel[f.key]?.items.count == 1)
        try await f.waitForRequest()
        f.store.didBrowse(f.key)
        f.held?.finish(prefix: "new")
        await task.value
        #expect(f.store.feedByModeChannel[f.key]?.items.first?.id == "/")
        await f.store.loadMoreFeed(mode: .bili, channel: "home")
        #expect(f.store.feedByModeChannel[f.key]?.items.map(\.id) == ["/", "/next"])
        f.failNext = true
        let next = try #require(f.store.enterFeed(mode: .bili, channel: "home"))
        #expect(f.store.feedVisits[f.key] != visit)
        #expect(f.store.feedByModeChannel[f.key]?.items.first?.id == "new/")
        await next.value
        #expect(f.store.feedByModeChannel[f.key]?.items.first?.id == "new/")
        #expect(f.store.browseErrors[f.key] != nil)
    }

    @Test func explicitSwitchClearsFiltersButRepeatTapRetainsThem() async throws {
        let f = try Fixture()
        f.store.selectChannel(mode: .bili, channelID: "home")
        await f.choose("B")
        let first = f.store.feedVisits[f.key]
        f.store.selectChannel(mode: .bili, channelID: "home")
        #expect(first != f.store.feedVisits[f.key])
        #expect(f.store.activeFiltersByFeed[f.key] == ["sort": "B"])
        #expect(f.store.feedByModeChannel[f.key]?.items.first?.id == "sort=B/")
        f.store.selectChannel(mode: .bili, channelID: "other")
        f.store.selectChannel(mode: .bili, channelID: "home")
        #expect(f.store.activeFiltersByFeed[f.key] == [:])
        #expect(f.store.feedByModeChannel[f.key] == nil)
        f.store.replaceClient(nil)
        #expect(f.store.cachedHead(feed: f.key, filters: ["sort": "B"]) == nil)
    }

    @Test func enteringPlatformResetsToFirstChannelEvenWhenThatChannelHadFilters() async throws {
        let f = try Fixture()
        await f.store.ensureChannelsLoaded(for: .bili)
        await f.choose("B")
        f.store.enterMode(.bili, reselect: true)
        #expect(f.store.activeFiltersByFeed[f.key] == ["sort": "B"])
        f.store.selectChannel(mode: .bili, channelID: "popular")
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
        f.store.selectChannel(mode: .youtube, channelID: "subs")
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
        #expect(f.store.loadingFeedKeys.contains(selected))
        f.store.enterMode(.youtube)
        #expect(f.store.subscriptionID.isEmpty)
        #expect(f.store.activeChannelByMode[.youtube] == "home")
        f.store.replaceClient(nil)
    }
}
