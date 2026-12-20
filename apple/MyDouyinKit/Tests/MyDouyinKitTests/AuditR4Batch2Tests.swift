import XCTest
@testable import MyDouyinKit

final class AuditR4Batch2Tests: XCTestCase {
    func testOfflineBookCacheHasChapterMatchesDiskWithoutDecodingBody() async throws {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("offline-cache-r4-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: dir) }

        let cache = OfflineBookCache(rootDir: dir)
        let chapter = CoreReadChapter(
            bookId: "b100",
            bookTitle: "测试书",
            itemId: "ch1",
            title: "第一章",
            index: 0,
            total: 2,
            prevId: "",
            nextId: "ch2",
            paragraphs: ["第一段"]
        )
        let before = await cache.hasChapter(bookId: "b100", itemId: "ch1")
        XCTAssertFalse(before)

        let saved = await cache.saveChapter(chapter, author: "作者")
        XCTAssertTrue(saved)
        let after = await cache.hasChapter(bookId: "b100", itemId: "ch1")
        XCTAssertTrue(after)

        let books = await cache.listBooks()
        XCTAssertEqual(books.count, 1)
        XCTAssertEqual(books.first?.bookId, "b100")

        await cache.clearAll()
        let afterClear = await cache.listBooks()
        XCTAssertTrue(afterClear.isEmpty)
    }

    func testImagePipelinePublicCoverDigestStripsEphemeralLoopbackPortAndToken() throws {
        let a = try XCTUnwrap(URL(string: "http://127.0.0.1:41234/api/v1/image?source=hongguo&cover=12345&token=aaa"))
        let b = try XCTUnwrap(URL(string: "http://127.0.0.1:59876/api/v1/image?source=hongguo&cover=12345&token=bbb"))
        let keyA = ImagePipeline.publicCoverDigest(a, source: "hongguo")
        let keyB = ImagePipeline.publicCoverDigest(b, source: "hongguo")
        XCTAssertNotNil(keyA)
        XCTAssertEqual(keyA, keyB)
    }
}
