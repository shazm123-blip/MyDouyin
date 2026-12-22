import Foundation
import Observation

// Keep the measurement and cancellation lifetime local to a grid. A sidebar
// and a shelf may both be visible without resetting the main feed's velocity.
@MainActor
public final class YouTubeWindow {
    private var ahead = FeedLookahead()
    private var images: Task<Void, Never>?
    public init() {}

    public func reset() {
        images?.cancel()
        images = nil
        ahead = FeedLookahead()
    }

    func plan(key: String, ids: [String], visible: Set<String>, now: ContinuousClock.Instant = .now)
        -> (tail: Range<Int>, needsPage: Bool)? {
        let indices = ids.indices.filter { visible.contains(ids[$0]) }
        guard let last = indices.last else { return nil }
        let end = last + 1
        let target = ahead.update(key: key, end: end, total: ids.count, screen: indices.count, now: now)
        return (end..<min(ids.count, end + target.count), target.needsPage)
    }

    @discardableResult
    public func update(_ store: AppStore, key: String, items: [CoreMediaCard], visible: Set<String>,
                       authors: Bool = false, localOnly: Bool = false) -> Bool {
        images?.cancel()
        guard store.canPrepareYouTube,
              let plan = plan(key: key, ids: items.map(\.stableKey), visible: visible) else { return false }
        let tail = Array(items[plan.tail])
        let authorsInView = authors ? items.filter { visible.contains($0.stableKey) } + tail : []
        images = Task(priority: .utility) { [weak store] in
            // Debounce rapid scrolling so transient card visibility changes do not churn tasks.
            do { try await Task.sleep(for: .milliseconds(120)) } catch { return }
            guard let store else { return }
            await store.runCatalogRequest(prefetch: true) {
                await store.prepareYouTubeImages(tail, authors: authorsInView, localOnly: localOnly)
            }
        }
        return !localOnly && plan.needsPage
    }

    public func needsComments(_ store: AppStore, video: String, ids: [String], visible: Set<String>) -> Bool {
        store.canPrepareYouTube && plan(key: video, ids: ids, visible: visible)?.needsPage == true
    }
}

// A mixed view must not keep pushing the next shelf below the fold. Hold
// its new rows in memory until the user asks to expand that particular shelf.
@Observable @MainActor
public final class YouTubeShelfWindow {
    public private(set) var items: [CoreMediaCard]
    public private(set) var cursor: String
    public private(set) var shown: Int
    public private(set) var loading = false
    public private(set) var failed = false
    public let id: String
    public let window = YouTubeWindow()
    private var sourceShelf: CoreShelf
    private var reveal = false
    private var task: Task<Void, Never>?
    private var taskID: UUID?
    public var hasMore: Bool { !cursor.isEmpty || items.count > shown }
    public var history: Bool { id == "FEhistory" }

    public init(_ shelf: CoreShelf) {
        id = shelf.id
        sourceShelf = shelf
        items = shelf.items
        shown = shelf.items.count
        cursor = shelf.hasMore ? shelf.cursor : ""
    }

    /// Replaces the shelf snapshot when the underlying feed refreshes or promotes
    /// from a local preview to a live page, without disturbing local pagination.
    public func sync(with shelf: CoreShelf) {
        guard shelf != sourceShelf else { return }
        stop()
        sourceShelf = shelf
        items = shelf.items
        shown = shelf.items.count
        cursor = shelf.hasMore ? shelf.cursor : ""
        failed = false
    }

    public func stop() {
        window.reset()
        task?.cancel()
        task = nil
        taskID = nil
        loading = false
        reveal = false
    }

    public func update(_ store: AppStore, visible: Set<String>) {
        let fill = window.update(store, key: id, items: items, visible: visible, localOnly: history)
        if fill && !failed { load(store, prefetch: true) }
    }

    private func revealBufferedItems() {
        // Preserve the visible anchors until the user expands the shelf.
        if items.count > 300 { items.removeFirst(items.count - 300) }
        shown = items.count
    }

    public func expand(_ store: AppStore) {
        if shown < items.count { revealBufferedItems(); return }
        if task?.isCancelled == true { stop() }
        if let taskID { store.releasePrefetch(taskID) }
        reveal = true
        load(store, prefetch: false)
    }

    @discardableResult
    func load(_ store: AppStore, prefetch: Bool) -> Task<Void, Never>? {
        guard !prefetch || (!history && store.allowsWindowPrefetch) else { return nil }
        guard let client = store.client, !loading, !cursor.isEmpty else { return task }
        let requestID = UUID()
        taskID = requestID
        let token = cursor
        let revision = store.recommendationRevision[.youtube]
        loading = true
        failed = false
        task = Task(priority: prefetch ? .utility : nil) { [weak self] in
            defer {
                if prefetch { store.releasePrefetch(requestID) }
                if self?.taskID == requestID {
                    self?.loading = false
                    self?.task = nil
                    self?.taskID = nil
                    self?.reveal = false
                }
            }
            guard !Task.isCancelled else { return }
            do {
                let page = try await client.feed(mode: .youtube, channel: "library", cursor: token, prefetch: prefetch)
                guard let self, !Task.isCancelled, store.client === client,
                      revision == store.recommendationRevision[.youtube], cursor == token else { return }
                var seen = Set(items.map(\.stableKey))
                let fresh = page.items.filter { seen.insert($0.stableKey).inserted }
                items.append(contentsOf: fresh)
                cursor = page.hasMore && !fresh.isEmpty && page.nextCursor != token &&
                    page.nextCursor.hasPrefix(id + "|") ? page.nextCursor : ""
                if reveal || !prefetch { revealBufferedItems() }
            } catch {
                if !Task.isCancelled { self?.failed = true }
            }
        }
        if prefetch, let task { store.trackPrefetch(task, id: requestID) }
        return task
    }
}
