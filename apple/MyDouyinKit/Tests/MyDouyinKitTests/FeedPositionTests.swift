import Foundation
import Testing
@testable import MyDouyinKit

@Suite struct FeedPositionTests {
    @Test @MainActor func anchorMovesExpiresAndScopes() throws {
        let name = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: name))
        defer { defaults.removePersistentDomain(forName: name) }
        let storage = FeedPositionStore(defaults: defaults)
        let now = Date()
        let a = FeedAnchor(saved: now, digest: FeedAnchor.hash("b"), index: 1, width: 320, offset: 30)
        storage.save(a, for: "one")
        #expect(storage.read("other") == nil)
        let hit = try #require(FeedPositionStore(defaults: defaults).read("one"))
        #expect(hit.target(in: ["a","b"], now: now) == 1)
        #expect(hit.target(in: ["b","a"], now: now) == 0)
        #expect(hit.target(in: ["a"], now: now) == 0)
        #expect(hit.target(in: ["a"], now: now.addingTimeInterval(86400)) == nil)
        #expect(hit.target(in: [], now: now) == nil)
        #expect(hit.canUseOffset(in: ["a","b"], width: 320))
        #expect(!hit.canUseOffset(in: ["a","b"], width: 640))
        #expect(!hit.canUseOffset(in: ["b","a"], width: 320))
    }

    @Test func budgetOptions() {
        #expect(CoreSettings.cacheOptions.contains(CoreSettings.defaultCacheMiB))
        #expect(CoreSettings.cacheOptions.first == 256)
        #expect(CoreSettings.cacheOptions.last == 8192)
    }
}

@Test func restoredWindowRequiresContentBeyondTheSavedCard() {
    let phone = CGSize(width: 393, height: 852)
    let ids = (0..<18).map(String.init)
    let entry = FeedAnchor(saved: Date(), digest: FeedAnchor.hash("14"), index: 14, width: phone.width, offset: 2200)
    let first = entry.target(in: ids, now: Date()) ?? 0
    #expect(first == 14)
    #expect(CatalogWindow.launchTarget(mode: .hongguo, size: phone, screens: 3, anchor: first) == 32)
    #expect(CatalogWindow.launchTarget(mode: .hongguo, size: phone, screens: 3, anchor: 294) == 300)
    let books = CatalogWindow.launchTarget(mode: .fanqie, size: phone, screens: 3)
    #expect(CatalogWindow.launchTarget(mode: .fanqie, size: phone, screens: 3, anchor: first) == books + 14)
}

@Test func missingCardFallbackDoesNotChaseAppendedRows() {
    let now = Date()
    let entry = FeedAnchor(saved: now, digest: FeedAnchor.hash("missing"), index: 50, width: 393, offset: 3000)
    let initial = entry.target(in: (0..<17).map(String.init), now: now)
    let filled = (0..<35).map(String.init)
    #expect(initial == 16)
    #expect(entry.target(in: filled, now: now, fallbackIndex: 0) == 0)
    #expect(entry.target(in: filled, now: now, fallbackIndex: initial) == 16)
    #expect(entry.target(in: filled + ["missing"], now: now, fallbackIndex: initial) == 35)
}

@Test func incompleteGridRowDoesNotShrinkTheRefill() {
    var window = FeedLookahead()
    let start = ContinuousClock.now
    #expect(window.update(key: "grid", end: 6, total: 18, screen: 6, capacity: 6, now: start) == (12, false))
    #expect(window.update(key: "grid", end: 12, total: 18, screen: 4, capacity: 6,
                          now: start.advanced(by: .seconds(1))) == (12, true))
    #expect(window.update(key: "grid", end: 15, total: 15, screen: 1, capacity: 6,
                          now: start.advanced(by: .milliseconds(1200))) == (18, true))
    #expect(window.update(key: "grid", end: 20, total: 32, screen: 6, capacity: 6,
                          now: start.advanced(by: .seconds(3))) == (18, true))
}

@Test func scrollingRetainsAnOverlappingCoverAndReplacesTheRemainder() throws {
    let items = try JSONDecoder().decode([CoreMediaCard].self, from: Data(
        #"[{"source":"fanqie","id":"1","cover":"a"},{"source":"fanqie","id":"2","cover":"b"},{"source":"fanqie","id":"3","cover":"c"}]"#.utf8))
    var work = CoverTail()
    func replace(key: String, cards: [CoreMediaCard], visible: Set<String>) -> Bool {
        work.replace(key: key, cards: cards, visible: visible)
    }
    #expect(!replace(key: "books", cards: items, visible: []))
    #expect(work.next()?.cover == "a")
    #expect(replace(key: "books", cards: [items[0], items[2]], visible: []))
    #expect(work.next()?.cover == "c")
    #expect(replace(key: "books", cards: [], visible: [items[2].stableKey]))
    #expect(work.next() == nil)
    #expect(!replace(key: "books", cards: items, visible: []))
    #expect(work.next()?.cover == "a")
    #expect(!replace(key: "other", cards: items, visible: []))
    #expect(work.next()?.cover == "a")
    #expect(!replace(key: "other", cards: [items[1]], visible: []))
    #expect(work.next()?.cover == "b")
}

@Test @MainActor func catalogWindowRemainsEnabledInLowDataMode() {
    typealias Policy = AppStore.CatalogNetworkPolicy
    #expect(Policy(connected: false, constrained: false) == .offline)
    #expect(Policy(connected: false, constrained: true) == .offline)
    #expect(Policy(connected: true, constrained: true) == .ready)
    #expect(Policy(connected: true, constrained: false) == .ready)
}
