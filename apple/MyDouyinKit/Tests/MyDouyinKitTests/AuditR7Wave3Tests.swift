import Foundation
import Testing
@testable import MyDouyinKit

private final class Wave3BookstoreProtocol: URLProtocol, @unchecked Sendable {
    private static let lock = NSLock()
    private nonisolated(unsafe) static var handlerStorage: (@Sendable (URLRequest) -> (Int, String))?

    static func setHandler(_ handler: (@Sendable (URLRequest) -> (Int, String))?) {
        lock.withLock { handlerStorage = handler }
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let handler = Self.lock.withLock { Self.handlerStorage }
        let (status, body) = handler?(request) ?? (200, "{}")
        guard let url = request.url else { return }
        let resp = HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: nil)!
        client?.urlProtocol(self, didReceive: resp, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}

@Suite(.serialized)
@MainActor
struct AuditR7Wave3Tests {
    private static func makeStore(
        handler: @escaping @Sendable (URLRequest) -> (Int, String)
    ) throws -> (AppStore, String) {
        let suite = "AuditR7Wave3Tests.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite) ?? .standard
        let store = AppStore(preferenceDefaults: defaults)
        Wave3BookstoreProtocol.setHandler(handler)
        let cfg = URLSessionConfiguration.ephemeral
        cfg.protocolClasses = [Wave3BookstoreProtocol.self]
        let client = try CoreClient(endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1"), configuration: cfg)
        store.replaceClient(client)
        return (store, suite)
    }

    private nonisolated static func query(_ request: URLRequest, _ name: String) -> String {
        guard let url = request.url,
              let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems else {
            return ""
        }
        return items.first { $0.name == name }?.value ?? ""
    }

    @Test func fanqieChartsPreservesFilterGroupsAndDisplayPageAvoidsStaleFilterFlash() async throws {
        let (store, suite) = try Self.makeStore { req in
            let channel = Self.query(req, "channel")
            let filter = Self.query(req, "filter")
            let preview = Self.query(req, "preview")
            if preview == "read" { return (200, "{}") }
            if channel == "charts" && filter.isEmpty {
                return (200, """
                {"items":[{"source":"fanqie","id":"top-1","title":"总榜第一"}],
                 "filters":[{"key":"1","label":"男频","options":[{"value":"42","label":"都市"}]}],
                 "nextCursor":"c1","hasMore":true}
                """)
            }
            if channel == "charts" && filter.contains("board=1_2_42") {
                // Sub-board responses omit top-level chart filter groups.
                return (200, """
                {"items":[{"source":"fanqie","id":"sub-1","title":"都市榜第一"}],
                 "filters":[],
                 "nextCursor":"","hasMore":false}
                """)
            }
            return (200, "{}")
        }
        defer {
            Wave3BookstoreProtocol.setHandler(nil)
            UserDefaults.standard.removePersistentDomain(forName: suite)
        }

        let key = store.feedKey(mode: .fanqie, channel: "charts")
        await store.enterFeed(mode: .fanqie, channel: "charts", filters: [:])?.value
        #expect(store.feedState(for: key).filterGroups.count == 1)
        #expect(store.displayPage(for: key, matching: [:])?.items.first?.id == "top-1")

        // Before entering a new board filter, displayPage must NOT flash the old board's items.
        #expect(store.displayPage(for: key, matching: ["board": "1_2_42"]) == nil)

        // Switching to a sub-board preserves top-level chart menu groups even when response filters are empty.
        await store.enterFeed(mode: .fanqie, channel: "charts", filters: ["board": "1_2_42"])?.value
        #expect(store.feedState(for: key).filterGroups.count == 1)
        #expect(store.displayPage(for: key, matching: ["board": "1_2_42"])?.items.first?.id == "sub-1")

        // Cached head for the top-level board is immediately available via displayPage before re-entry.
        #expect(store.displayPage(for: key, matching: [:])?.items.first?.id == "top-1")
    }

    @Test func fanqieCategoryFiltersAndPaginationShareAppStoreDeduplication() async throws {
        let (store, suite) = try Self.makeStore { req in
            let channel = Self.query(req, "channel")
            let filter = Self.query(req, "filter")
            let cursor = Self.query(req, "cursor")
            let preview = Self.query(req, "preview")
            if preview == "read" { return (200, "{}") }
            if channel == "category" && !filter.contains("category=") {
                return (200, """
                {"filters":[{"key":"category","label":"分类","options":[{"value":"1014","label":"都市高武"}]}]}
                """)
            }
            if channel == "category" && cursor.isEmpty {
                return (200, """
                {"items":[{"source":"fanqie","id":"b1","title":"一"},{"source":"fanqie","id":"b2","title":"二"}],
                 "nextCursor":"p2","hasMore":true}
                """)
            }
            if channel == "category" && cursor == "p2" {
                return (200, """
                {"items":[{"source":"fanqie","id":"b2","title":"二"},{"source":"fanqie","id":"b3","title":"三"}],
                 "nextCursor":"","hasMore":false}
                """)
            }
            return (200, "{}")
        }
        defer {
            Wave3BookstoreProtocol.setHandler(nil)
            UserDefaults.standard.removePersistentDomain(forName: suite)
        }

        let key = store.feedKey(mode: .fanqie, channel: "category")
        await store.enterFeed(mode: .fanqie, channel: "category", filters: ["gender": "-1"])?.value
        #expect(store.displayPage(for: key, matching: ["gender": "-1"])?.filters.first?.options.first?.value == "1014")

        let catFilters = ["gender": "-1", "category": "1014", "status": "-1", "words": "-1", "sort": "0"]
        await store.enterFeed(mode: .fanqie, channel: "category", filters: catFilters)?.value
        #expect(store.displayPage(for: key, matching: catFilters)?.items.map(\.id) == ["b1", "b2"])

        await store.loadMoreFeed(mode: .fanqie, channel: "category", retry: true)
        #expect(store.displayPage(for: key, matching: catFilters)?.items.map(\.id) == ["b1", "b2", "b3"])
        #expect(store.displayPage(for: key, matching: catFilters)?.hasMore == false)
    }

    @Test func playbackCommandsWorkCrossPlatformIncludingNextCard() {
        // Unified MacPlaybackCommand is available across both macOS and iOS/iPadOS.
        let singleWithNextCard = MacPlaybackCommand.Target.video(live: false, position: 0, count: 2, danmaku: true)
        #expect(MacPlaybackCommand.next.enabled(for: singleWithNextCard))
        #expect(!MacPlaybackCommand.previous.enabled(for: singleWithNextCard))
        #expect(MacPlaybackCommand.danmaku.enabled(for: singleWithNextCard))
        #expect(MacPlaybackCommand.toggle.enabled(for: .narration))
        #expect(!MacPlaybackCommand.forward.enabled(for: .narration))
        #expect(MacPlaybackCommand.forward.enabled(for: .audio))
    }
}
