// Compiled inside cold_batch.py's disposable Swift package only.
import Foundation

@MainActor
func checkYouTubeHome(_ store: AppStore, _ client: CoreClient) async throws {
    let key = store.feedKey(mode: .youtube, channel: "home")
    func measure(_ phase: String) async throws {
        let live = store.feedByModeChannel[key]?.items.count ?? 0
        let saved = store.feedPreviews[key]?.items.count ?? 0
        print("YT_HOME", phase, "live", live, "snapshot", saved)
        _ = try await client.warmPlan(preferred: nil, light: false, stage: "measure")
        guard phase == "start" || live + saved > 0 else { throw CoreClientError.invalidResponse }
    }
    try await measure("start")
    await store.beginLaunchFeed(.youtube, channel: "home")?.value
    try await measure("warm")
    await store.ensureFeedLoaded(mode: .youtube, channel: "home")
    try await measure("open")
}

@MainActor
func checkYouTubeWindows(_ store: AppStore, _ client: CoreClient, mobile: Bool) async throws {
    guard store.canPrepareYouTube else { throw CoreClientError.invalidResponse }
    func meter(_ label: String) async throws {
        _ = try await client.warmPlan(preferred: nil, light: false, stage: "measure")
        print("YT_PHASE", label)
    }
    try await meter("start")
    var authors = [String: String]()
    var video: CoreMediaCard?
    for route in ["home", "music", "news", "courses", "sports", "live", "author", "author_news", "author_courses"] {
        if route.hasPrefix("author") && authors[route] == nil {
            print("YT_MISSING", route)
            continue
        }
        let channel = authors[route].map { "author:" + $0 } ?? route
        let key = store.feedKey(mode: .youtube, channel: channel)
        await store.ensureFeedLoaded(mode: .youtube, channel: channel)
        guard let initial = store.feedByModeChannel[key], !initial.items.isEmpty else {
            print("YT_MISSING", route)
            try await meter(route + "_missing")
            continue
        }
        if ["home", "news", "courses"].contains(route) {
            authors[route == "home" ? "author" : "author_" + route] = initial.items.first {
                $0.authorId.hasPrefix("UC") && $0.authorId.count == 24 && !$0.isLive && !authors.values.contains($0.authorId)
            }?.authorId
        }
        if video == nil { video = initial.items.first { !$0.isLive } }
        let layout = mobile ? CGSize(width: 390, height: 844) : CGSize(width: 940, height: 700)
        let size = CatalogWindow.count(mode: .youtube, size: layout, light: true)
        print("YT_OPEN", route, initial.items.count, initial.hasMore, size)
        try await meter(route + "_open")
        store.leaveCatalogWindow()
        for phase in ["0", "1", "fast", "2"] {
            guard let page = store.feedByModeChannel[key] else { throw CoreClientError.invalidResponse }
            if phase == "fast" || phase == "2" { store.leaveCatalogWindow() }
            if phase == "fast" {
                let ids = Set(page.items.prefix(size).map(\.stableKey))
                store.prepareVisibleCards(page.items, visible: ids, mode: .youtube, pageKey: key)
            }
            let start = phase == "2" ? max(0, page.items.count - 2 * size) : (phase == "fast" ? size : 0)
            let hits = ProbeImages.hits["youtube"] ?? 0
            let attempts = ProbeImages.attempts["youtube"] ?? 0
            var requests = 0
            // A continuation can slide the 300-card buffer. Track the same
            // visible item IDs instead of indexing the old absolute offset.
            let anchor = page.items.dropFirst(start).first?.stableKey
            let goal = size * (phase == "fast" ? 4 : 3)
            while let current = store.feedByModeChannel[key] {
                let index = current.items.firstIndex { $0.stableKey == anchor } ?? current.items.count
                let visible = Set(current.items.dropFirst(index).prefix(size).map(\.stableKey))
                let fill = store.prepareVisibleCards(current.items, visible: visible, mode: .youtube, pageKey: key)
                if fill && current.hasMore {
                    store.prepareContinuation(mode: .youtube, channel: channel, cursor: current.nextCursor,
                                              visible: visible, fillingWindow: true)
                    if store.loadingFeedKeys.contains(key) { requests += 1 }
                }
                await store.windowTask?.value
                while store.loadingFeedKeys.contains(key) { try await Task.sleep(for: .milliseconds(20)) }
                if current.nextCursor == store.feedByModeChannel[key]?.nextCursor { break }
                guard requests <= goal else { throw CoreClientError.invalidResponse }
            }
            guard let after = store.feedByModeChannel[key] else { throw CoreClientError.invalidResponse }
            let index = after.items.firstIndex { $0.stableKey == anchor } ?? after.items.count
            if after.hasMore && after.items.count - index < goal {
                print("YT_INCOMPLETE", route, phase, after.items.count - index, goal)
            }
            let fresh = Set(after.items.map(\.stableKey)).subtracting(page.items.map(\.stableKey)).count
            print("YT_STEP", route, phase, requests, fresh, (ProbeImages.hits["youtube"] ?? 0) - hits,
                  (ProbeImages.attempts["youtube"] ?? 0) - attempts, store.loadMoreErrors[key] == nil, after.hasMore)
            try await meter(route + "_" + phase)
        }
    }
    if let result = try? await client.search(query: "nature", mode: .youtube).sections.first {
        let next = result.nextCursor.isEmpty ? nil : try? await client.search(query: "nature", mode: .youtube,
                                                                           cursor: result.nextCursor, prefetch: true).sections.first
        print("YT_SEARCH", result.items.count, !result.nextCursor.isEmpty, next?.items.count ?? 0)
    }
    try await meter("search")
    if let video, let detail = try? await client.detail(card: video) {
        print("YT_RELATED", detail.related.count)
        if let comments = try? await client.comments(mode: .youtube, id: video.id) {
            let next = comments.nextCursor.isEmpty ? nil : try? await client.comments(mode: .youtube, id: video.id,
                                                                                      cursor: comments.nextCursor, prefetch: true)
            print("YT_COMMENTS", comments.items.count, !comments.nextCursor.isEmpty, next?.items.count ?? 0)
        }
    }
    try await meter("detail")
}
