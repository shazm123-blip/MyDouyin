import Foundation
#if SWIFT_PACKAGE && !DEVICE_PROBE
@testable import MyDouyinKit
#endif

// Opt-in only. Print static route identifiers and timings, never content or credentials.
func probeGuestCatalog(_ client: CoreClient) async {
    @Sendable func report(_ line: String) {
        FileHandle.standardOutput.write(Data((line + "\n").utf8))
    }
    report("NATIVE-BEGIN")
    if ProcessInfo.processInfo.environment["MYDOUYIN_GUEST_ACTIONS"] == "1" {
        await probeActions(client, report: report)
        report("NATIVE-END")
        return
    }
    if ProcessInfo.processInfo.environment["MYDOUYIN_GUEST_FILTERS"] == "1" {
        await probeFilters(client, report: report)
        report("NATIVE-END")
        return
    }
    for mode in AppleMode.allCases {
        do {
            let tabs = try await client.channels(mode: mode)
            for tab in tabs {
                func sample<T>(_ stage: String, _ work: () async throws -> T, count: (T) -> Int) async -> T? {
                    let start = ProcessInfo.processInfo.systemUptime
                    let value = try? await work()
                    let ms = (ProcessInfo.processInfo.systemUptime - start) * 1000
                    report("NATIVE\t\(mode.rawValue)\t\(tab.id)\t\(stage)\t\(String(format: "%.2f", ms))\t\(value.map(count) ?? -1)")
                    return value
                }
                func size(_ p: CoreFeedPage) -> Int {
                    p.items.count + p.shelves.reduce(0) { $0 + $1.items.count } + p.filters.count + (p.hero == nil ? 0 : 1)
                }
                let load = { try await client.feed(mode: mode, channel: tab.id) }
                let first = await sample("first", load, count: size)
                _ = await sample("repeat", load, count: size)
                _ = await sample("preview", {
                    try await client.recommendations(mode: mode, channel: tab.id, filter: [:], previewOnly: true)
                }, count: size)
                if let first, first.hasMore && !first.nextCursor.isEmpty {
                    _ = await sample("next", {
                        try await client.feed(mode: mode, channel: tab.id, cursor: first.nextCursor)
                    }, count: size)
                }
                if let card = first?.items.first ?? first?.shelves.first?.items.first ?? first?.hero {
                    _ = await sample("detail", { try await client.detail(card: card) }, count: { $0.card.id.isEmpty ? 0 : 1 })
                }
            }
        } catch { report("NATIVE\t\(mode.rawValue)\t-\tchannels\t0\t-1") }
    }
    report("NATIVE-END")
}

// Opt-in dynamic visitor catalog. Serial within each provider, using
// public labels only. Never include a server cursor or ID in diagnostics.
private func probeFilters(_ client: CoreClient, report: @escaping @Sendable (String) -> Void) async {
    await withTaskGroup(of: Void.self) { group in
        for mode in AppleMode.allCases {
            group.addTask {
                func visit(_ channel: String, _ route: String, _ filter: [String: String] = [:],
                           cursor: String = "") async -> CoreFeedPage? {
                    guard !Task.isCancelled else { return nil }
                    try? await Task.sleep(for: .milliseconds(200))
                    var first: CoreFeedPage?
                    for stage in cursor.isEmpty ? ["first", "repeat", "preview"] : ["first", "repeat"] {
                        let start = ProcessInfo.processInfo.systemUptime
                        let page: CoreFeedPage?
                        if cursor.isEmpty {
                            page = try? await client.recommendations(mode: mode, channel: channel, filter: filter,
                                                                    previewOnly: stage == "preview")
                        } else {
                            page = try? await client.feed(mode: mode, channel: channel, cursor: cursor, filter: filter)
                        }
                        let ms = (ProcessInfo.processInfo.systemUptime - start) * 1000
                        let count = page.map { p in
                            p.items.count + p.shelves.reduce(0) { $0 + $1.items.count } + p.filters.count
                        } ?? -1
                        let name = route.components(separatedBy: .newlines).joined().replacingOccurrences(of: "\t", with: "")
                        report("NATIVE\t\(mode.rawValue)\t\(name)\t\(stage)\t\(String(format: "%.2f", ms))\t\(count)")
                        if stage == "first" { first = page }
                        if page == nil { break }
                    }
                    return first
                }
                if mode == .fanqie {
                    for (gender, label) in [("-1","全部"), ("0","女频"), ("1","男频")] {
                        let path = "category/" + label
                        guard let root = await visit("category", path, ["gender":gender]) else { continue }
                        for item in root.filters.flatMap(\.options) {
                            let filters = ["gender":gender, "category":item.value, "status":"-1", "words":"-1", "sort":"0"]
                            let name = path + "/" + item.label
                            var page = await visit("category", name, filters)
                            if gender == "-1" && item.label == "都市高武" {
                                for i in 2...4 {
                                    guard let cursor = page?.nextCursor, !cursor.isEmpty else { break }
                                    page = await visit("category", name + "/page\(i)", filters, cursor: cursor)
                                }
                                for (key, options) in [("sort", [1,2]), ("words", [0,1,2,3]), ("status", [0,1])] {
                                    for value in options {
                                        var updated = filters
                                        updated[key] = String(value)
                                        _ = await visit("category", name + "/\(key)=\(value)", updated)
                                    }
                                }
                            }
                        }
                    }
                    if let boards = await visit("charts", "charts") {
                        for g in boards.filters {
                            for item in g.options {
                                for k in ["2","1"] {
                                    let board = (g.key == "1" ? "1" : "0") + "_" + k + "_" + item.value
                                    _ = await visit("charts", "charts/\(g.label)/\(k)/\(item.label)", ["board":board])
                                }
                            }
                        }
                    }
                    _ = await visit("shelf", "shelf/comic", ["kind":"comic"])
                    return
                }
                guard let tabs = try? await client.channels(mode: mode) else { return }
                for tab in tabs where mode.supportsPreview(tab.id) {
                    guard let first = try? await client.feed(mode: mode, channel: tab.id) else { continue }
                    for g in first.filters {
                        for (index, item) in g.options.enumerated() where !item.value.isEmpty {
                            let name = "\(tab.id)/filter/\(g.key)/\(index)/\(item.label)"
                            guard let sub = await visit(tab.id, name, [g.key:item.value]), index > 0,
                                  (mode == .bili && tab.id == "pgc" && g.key == "type") ||
                                  (mode == .hongguo && tab.id == "rank" && g.key == "content") else { continue }
                            for child in sub.filters where child.key != g.key {
                                for option in child.options where !option.value.isEmpty {
                                    _ = await visit(tab.id, name + "/\(child.key)/\(option.label)",
                                                    [g.key:item.value, child.key:option.value])
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

// Read-only provider calls. Do not publish, like, download or change accounts.
private func probeActions(_ client: CoreClient, report: @escaping @Sendable (String) -> Void) async {
    func measure<T>(_ site: String, _ route: String, _ work: () async throws -> T,
                    count: (T) -> Int = { _ in 1 }) async -> T? {
        let start = ProcessInfo.processInfo.systemUptime
        let result = try? await work()
        let ms = (ProcessInfo.processInfo.systemUptime - start) * 1000
        report("NATIVE\t\(site)\t\(route)\tfirst\t\(String(format: "%.2f", ms))\t\(result.map(count) ?? -1)")
        return result
    }
    _ = await measure("core", "health", { try await client.health() })
    _ = await measure("core", "modes", { try await client.modes() }, count: { $0.count })
    _ = await measure("core", "auth/status", { try await client.authStatus() })
    _ = await measure("core", "downloads", { try await client.downloads() }, count: { $0.count })
    _ = await measure("core", "hub/history", { try await client.history() }, count: { $0.count })
    _ = await measure("core", "settings", { try await client.settings() })
    _ = await measure("core", "webdav", { try await client.webdav() })
    for mode in AppleMode.allCases {
        let site = mode.rawValue
        let q = "三体"
        _ = await measure(site, "accounts", { try await client.accounts(mode: mode) }, count: { $0.count })
        _ = await measure(site, "suggest", { try await client.suggest(query: q, mode: mode) }, count: { $0.suggestions.count })
        func count(_ p: CoreSearchResponse) -> Int {
            guard p.sections.contains(where: { $0.error.isEmpty }) else { return -1 }
            return p.sections.reduce(0) { $0 + $1.items.count }
        }
        let matches = await measure(site, "search", { try await client.search(query: q, mode: mode) }, count: count)
        if let cursor = matches?.sections.first?.nextCursor, !cursor.isEmpty {
            _ = await measure(site, "search/next", { try await client.search(query: q, mode: mode, cursor: cursor) }, count: count)
        }
        _ = await measure(site, "search/global", { try await client.globalSearchPart(query: q, mode: mode) }, count: count)
        let tabs = await measure(site, "channels", { try await client.channels(mode: mode) }, count: { $0.count })
        guard let tab = tabs?.first, let p = try? await client.feed(mode: mode, channel: tab.id),
              let card = p.items.first ?? p.shelves.first?.items.first ?? p.hero else { continue }
        if mode == .hongguo, let track = try? await client.feed(mode: mode, channel: "track") {
            for g in track.filters {
                for (i, item) in g.options.enumerated() where !item.value.isEmpty {
                    _ = await measure(site, "track/filter/\(g.key)/\(i)/\(item.label)", {
                        try await client.feed(mode: mode, channel: "track", filter: [g.key:item.value])
                    }, count: { $0.items.count })
                }
            }
        }
        let detail = await measure(site, "detail", { try await client.detail(card: card) })
        _ = await measure(site, "detail/revisit", { try await client.detail(card: card) })
        if (mode == .bili || mode == .youtube) && !card.authorId.isEmpty {
            _ = await measure(site, "author", { try await client.feed(mode: mode, channel: "author:" + card.authorId) },
                              count: { $0.items.count + $0.shelves.count })
        }
        let comments = await measure(site, "comments", { try await client.comments(mode: mode, id: card.id) }, count: { $0.items.count })
        if let cursor = comments?.nextCursor, !cursor.isEmpty {
            _ = await measure(site, "comments/next", { try await client.comments(mode: mode, id: card.id, cursor: cursor) },
                              count: { $0.items.count })
        }
        if let top = comments?.items.first(where: { $0.replyCount > 0 }) {
            _ = await measure(site, "comments/replies", { try await client.comments(mode: mode, id: card.id, replyId: top.id) },
                              count: { $0.items.count })
        }
        if mode == .fanqie {
            _ = await measure(site, "audio/tones", { try await client.fanqieAudioTones(bookId: card.id) }, count: { $0.tones.count })
            _ = await measure(site, "bookmarks", { try await client.bookmarks(book: card.id) }, count: { $0.count })
            if let item = detail?.routes.first?.episodes.first?.id, !item.isEmpty {
                _ = await measure(site, "chapter", { try await client.fanqieChapter(bookId: card.id, itemId: item) })
                _ = await measure(site, "paragraph/comments", {
                    try await client.comments(mode: mode, id: card.id, item: item, paragraph: 0)
                }, count: { $0.items.count })
                _ = await measure(site, "chapter/comments", { try await client.comments(mode: mode, id: card.id, item: item) },
                                  count: { $0.items.count })
            }
        }
    }
}
