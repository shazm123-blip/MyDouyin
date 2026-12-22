import Foundation
import Testing
@testable import MyDouyinKit

struct AuditPerfP2P3Tests {
    @Test func offlineProgressEvictsOldestEntriesBeyondLimit() throws {
        let suiteName = "audit-p3-offline-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suiteName))
        defer { defaults.removePersistentDomain(forName: suiteName) }

        let total = OfflineProgress.maxStoredEntries + 10
        for idx in 0..<total {
            let session = CorePlaySession(
                sessionId: "s-\(idx)",
                source: "bili",
                id: "BV\(idx)",
                title: "Video \(idx)",
                streamUrl: "http://127.0.0.1/v.mp4",
                durationSec: 300
            )
            OfflineProgress.save(session, position: 60, duration: 300, defaults: defaults)
        }

        // Oldest keys beyond maxStoredEntries must have been pruned.
        let oldestKey = OfflineProgress.key("bili", "BV0")
        let newestKey = OfflineProgress.key("bili", "BV\(total - 1)")
        #expect(defaults.dictionary(forKey: oldestKey) == nil)
        #expect(defaults.dictionary(forKey: newestKey) != nil)
    }

    @Test func ximalayaAlbumRulesPrunesBeyondLimitWhilePreservingActiveAlbum() {
        var prefs = AppLocalPreferences()
        let total = AppLocalPreferences.maxXimalayaAlbumRules + 15
        for idx in 0..<total {
            prefs.ximalayaAlbumRules["album-\(idx)"] = AlbumAudioRule(skipIntroSec: 10, skipOutroSec: 5, playbackRate: 1.25)
        }
        prefs.pruneXimalayaAlbumRules(keeping: "album-0")
        #expect(prefs.ximalayaAlbumRules.count == AppLocalPreferences.maxXimalayaAlbumRules)
        #expect(prefs.ximalayaAlbumRules["album-0"] != nil)
    }

    @Test func imagePipelineMemoryDigestCachesRepeatedLookupsConsistently() {
        let url = "https://i.ytimg.com/vi/dQw4w9WgXcQ/hqdefault.jpg"
        let d1 = ImagePipeline.memoryDigest(rawURL: url, source: "youtube")
        let d2 = ImagePipeline.memoryDigest(rawURL: url, source: "youtube")
        #expect(!d1.isEmpty)
        #expect(d1 == d2)
    }
}
