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
