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
    static func launchTarget(mode: AppleMode, size: CGSize, screens: Int, anchor: Int = 0) -> Int {
        min(300, max(0, anchor) + screens * count(mode: mode, size: size, light: true))
    }

    static func count(mode: AppleMode, size: CGSize, list: Bool = false, light: Bool = false) -> Int {
        let minimum: CGFloat = switch mode {
        case .bili, .youtube: 244
        case .hongguo: 128
        case .fanqie: AppStore.mobileBookDirectory ? 98 : 128
        case .ximalaya: 148
        }
        let width = max(minimum, size.width - 36)
        let columns = list ? 1 : max(1, Int((width + 16) / (minimum + 16)))
        let cardWidth = (width + 16) / CGFloat(columns) - 16
        let height = list ? 112 : cardWidth / mode.defaultAspectRatio + 84
        let rows = max(1, Int(ceil(max(1, size.height) / height)))
        let limit = (mode == .hongguo || mode == .fanqie) ? 300 : 60
        return min(limit, columns * rows * (light ? 1 : 2))
    }

    static func cards(_ page: CoreFeedPage, count: Int, anchor: Int = 0) -> [CoreMediaCard] {
        guard count > 0 else { return [] }
        let items = page.items.dropFirst(max(0, anchor))
        // Bound both allocations by the actual page, even for a 300-card target.
        let capacity = min(count, items.count)
        var seen = Set<String>(minimumCapacity: capacity)
        var result: [CoreMediaCard] = []
        result.reserveCapacity(capacity)
        func append(_ card: CoreMediaCard) {
            guard result.count < count, !card.isLive, !card.cover.isEmpty,
                  seen.insert(card.cover).inserted else { return }
            result.append(card)
        }
        if let hero = page.hero { append(hero) }
        // Visit at most six visible rows, one column at a time.
        if result.count == count { return result }
        let shelves = Array(page.shelves.lazy.filter { !$0.items.isEmpty }.prefix(6))
        let columns = shelves.reduce(0) { max($0, $1.items.count) }
        for column in 0..<min(count, columns) {
            for shelf in shelves where column < shelf.items.count {
                append(shelf.items[column])
                if result.count == count { return result }
            }
        }
        for item in items {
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

// Keep one in-flight cover when a new visibility callback still needs it.
// Replace the rest of the work instead of finishing a stale scroll window.
struct CoverTail {
    private var key = ""
    private var current: CoreMediaCard?
    private var pending: ArraySlice<CoreMediaCard> = []

    mutating func replace(key: String, cards: [CoreMediaCard], visible: Set<String>) -> Bool {
        pending = cards[...]
        if key == self.key, let current,
           visible.contains(current.stableKey) || cards.contains(where: { $0.cover == current.cover }) {
            pending.removeAll { $0.cover == current.cover }
            return true
        }
        self.key = key
        current = nil
        return false
    }

    mutating func next() -> CoreMediaCard? {
        current = pending.popFirst()
        return current
    }
}

// Drive replenishment from actual visible rows, independent of provider page sizes.
struct FeedLookahead {
    private var identity = ""
    private var sample: (index: Int, time: ContinuousClock.Instant)?
    private var fastUntil: ContinuousClock.Instant?
    private var filling = false
    private var fastTarget: Int?
    private var previousViewport: (first: Int, screen: Int)?

    mutating func update(key: String, end: Int, total: Int, screen visible: Int, capacity: Int = 0,
                         now: ContinuousClock.Instant = .now) -> (count: Int, needsPage: Bool) {
        // New rows can expand a short first screen without a scroll.
        let first = end - visible
        let screen = max(visible, capacity)
        let entering = identity != key || sample == nil
        if let last = previousViewport, first == last.first, screen > last.screen { filling = true }
        previousViewport = (first, screen)
        if entering {
            identity = key
            fastUntil = nil
            fastTarget = nil
            filling = true
            sample = (first, now)
        }
        if let old = sample {
            let elapsed = old.time.duration(to: now)
            if first < old.index || elapsed > .milliseconds(450) {
                sample = (first, now)
            } else if first - old.index >= screen {
                fastUntil = now.advanced(by: .milliseconds(600))
                sample = (first, now)
            }
        }
        let fast = fastUntil.map { now < $0 } ?? false
        // A slow cursor must not shrink an outstanding three-screen refill.
        if fast { fastTarget = first }
        else if first != fastTarget { fastTarget = nil }
        let ahead = min(max(0, 300 - screen), screen * (fast || fastTarget != nil ? 3 : 2))
        let remaining = total - end
        if remaining <= screen || fast { filling = true }
        if remaining >= ahead {
            filling = false
            fastTarget = nil
        }
        return (ahead, filling)
    }
}

extension AppleMode {
    public var usesScreenWindow: Bool { self == .youtube || self == .hongguo || self == .fanqie }

    // Match pageTTL in the core. The display snapshot may live for 24 hours
    // even when the online list must be checked much sooner.
    public func catalogLifetime(_ channel: String, filter: [String: String]) -> TimeInterval {
        if self == .fanqie && channel == "category" {
            return (filter["category"] ?? "").isEmpty ? 86_400 : 1_800
        }
        switch channel {
        case "home", "recommend", "discover", "rank", "charts", "hot": return 900
        case "live": return 10
        default: return 300
        }
    }
}

extension CoreFeedPage {
    public func isEmptyCatalog(mode: AppleMode, channel: String, filter: [String: String]) -> Bool {
        if !items.isEmpty || shelves.contains(where: { !$0.items.isEmpty }) { return false }
        // Directories can consist entirely of navigation controls.
        if mode == .fanqie && channel == "category" && (filter["category"] ?? "").isEmpty {
            return !filters.contains { $0.key == "category" && !$0.options.isEmpty }
        }
        if mode == .fanqie && channel == "charts" && (filter["board"] ?? "").isEmpty {
            return !filters.contains { !$0.options.isEmpty }
        }
        return true
    }
}
