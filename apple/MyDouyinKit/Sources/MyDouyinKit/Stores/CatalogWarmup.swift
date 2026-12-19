import Foundation

struct CatalogJob: Decodable, Equatable, Sendable {
    let mode: AppleMode
    let channel: String
    let secondary: Bool
    let filter: [String: String]?
}

struct WarmBooks: Decodable, Sendable {
    let warmed: Bool
    let items: [CoreMediaCard]?
    let paused: Bool?
}

struct CatalogWindow {
    static func count(mode: AppleMode, size: CGSize, list: Bool = false, light: Bool = false) -> Int {
        let minimum: CGFloat = switch mode {
        case .bili, .youtube: 244
        case .hongguo: 128
        case .fanqie: 98
        case .ximalaya: 148
        }
        let width = max(minimum, size.width - 36)
        let columns = list ? 1 : max(1, Int((width + 16) / (minimum + 16)))
        let cardWidth = (width + 16) / CGFloat(columns) - 16
        let height = list ? 112 : cardWidth / mode.defaultAspectRatio + 84
        let rows = max(1, Int(ceil(max(1, size.height) / height)))
        return min(60, columns * rows * (light ? 1 : 2))
    }

    static func cards(_ page: CoreFeedPage, count: Int, anchor: Int = 0) -> [CoreMediaCard] {
        var seen = Set<String>()
        var result: [CoreMediaCard] = []
        func append(_ card: CoreMediaCard) {
            guard result.count < count, !card.isLive, !card.cover.isEmpty,
                  seen.insert(card.cover).inserted else { return }
            result.append(card)
        }
        if let hero = page.hero { append(hero) }
        let shelves = page.shelves.filter { !$0.items.isEmpty }
        // Take visible columns across rows before filling a long horizontal shelf.
        for column in 0..<count where result.count < count {
            for shelf in shelves.prefix(6) where column < shelf.items.count { append(shelf.items[column]) }
        }
        for item in page.items.dropFirst(max(0, anchor)) {
            if result.count == count { break }
            append(item)
        }
        return result
    }
}

// Pull the next job when a slot is released, without a barrier between
// fast and slow providers. A stop decision drains only the active requests.
enum CatalogBatch {
    // Preserve the preferred platform and each provider's original ordering.
    static func lanes(_ jobs: [CatalogJob]) -> [[CatalogJob]] {
        var seen = Set<AppleMode>()
        return jobs.compactMap { next in
            guard seen.insert(next.mode).inserted else { return nil }
            return jobs.filter { $0.mode == next.mode }
        }
    }

    static func run<Item: Sendable>(_ items: [Item], limit: Int,
                                    _ action: @escaping @MainActor @Sendable (Item) async -> Bool) async {
        guard limit > 0, !Task.isCancelled else { return }
        await withTaskGroup(of: Bool.self) { group in
            var pending = items.makeIterator()
            for _ in 0..<min(items.count, limit) {
                guard let item = pending.next() else { break }
                group.addTask { await action(item) }
            }
            while let keepGoing = await group.next() {
                guard keepGoing, !Task.isCancelled else { break }
                if let next = pending.next() {
                    group.addTask { await action(next) }
                }
            }
        }
    }
}
