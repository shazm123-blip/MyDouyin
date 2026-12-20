import Foundation
import Testing
@testable import MyDouyinKit

struct AuditR3Batch3Tests {
    @Test func fanqieAlignmentCacheTracksDiskUsageAndClearsAll() async {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("fq-align-b3-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: dir) }
        let cache = FanqieAlignmentCache(directory: dir)
        await cache.set([0: 0, 1: 1200, 2: 2400], bookId: "b1", itemId: "c1", toneId: 1)
        #expect(await cache.diskUsageBytes > 0)
        await cache.clearAll()
        #expect(await cache.diskUsageBytes == 0)
        #expect(await cache.get(bookId: "b1", itemId: "c1", toneId: 1) == nil)
    }

    @Test func offlineBookCacheNormalSaveSkipsIndexPendingAndCachesIDs() async {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("offline-b3-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: dir) }
        let cache = OfflineBookCache(rootDir: dir)
        let ch = CoreReadChapter(bookId: "book1", bookTitle: "Test", itemId: "item1", title: "Ch 1", index: 0, total: 2, paragraphs: ["hello"])
        #expect(await cache.saveChapter(ch, author: "Auth", cover: "", deferMeta: false))
        let pending = dir.appending(path: "book1/.index-pending")
        #expect(!FileManager.default.fileExists(atPath: pending.path))
        let ids = await cache.cachedItemIDs(bookId: "book1")
        #expect(ids == Set(["item1"]))
    }
}
