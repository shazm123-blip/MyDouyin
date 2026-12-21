import CoreGraphics
import Foundation
import Testing
@testable import MyDouyinKit

@Suite(.serialized)
struct Wave2ApplePerfTests {

    @MainActor
    @Test func playbackCountdownBackgroundModeSleepsOnceAndResumesCleanly() {
        let countdown = PlaybackCountdown()
        var expiredCount = 0
        countdown.set(minutes: 10) { expiredCount += 1 }
        let initialStarts = countdown.sleepLoopStarts
        #expect(!countdown.isBackgroundMode)
        #expect(countdown.selection == 10)
        #expect(countdown.remaining == 600)

        countdown.setBackgroundMode(true)
        #expect(countdown.isBackgroundMode)
        #expect(countdown.sleepLoopStarts == initialStarts + 1)
        #expect(countdown.selection == 10)

        // Idempotent repeat does not respawn sleep task.
        countdown.setBackgroundMode(true)
        #expect(countdown.sleepLoopStarts == initialStarts + 1)

        // Returning to foreground resumes 1 Hz ticks when not yet expired.
        countdown.setBackgroundMode(false)
        #expect(!countdown.isBackgroundMode)
        #expect(countdown.sleepLoopStarts == initialStarts + 2)
        #expect(expiredCount == 0)

        // Overdue expiration fires exactly once.
        let future = ContinuousClock.now + .seconds(605)
        #expect(countdown.expireIfDue(now: future))
        #expect(expiredCount == 1)
        #expect(countdown.selection == 0)
        #expect(countdown.remaining == nil)
    }

    @MainActor
    @Test func videoPlaybackEngineAdaptiveCadenceAndBackgroundMode() {
        let engine = VideoPlaybackEngine()
        defer { engine.teardown() }

        #expect(VideoPlaybackEngine.foregroundObserverInterval(hudVisible: true, hasSubtitles: false) == 0.25)
        #expect(VideoPlaybackEngine.foregroundObserverInterval(hudVisible: false, hasSubtitles: false) == 1.0)
        #expect(VideoPlaybackEngine.foregroundObserverInterval(hudVisible: false, hasSubtitles: true) == 0.25)
        #expect(VideoPlaybackEngine.foregroundObserverInterval(hudVisible: true, hasSubtitles: true) == 0.25)

        // Starts in foreground with HUD visible -> 0.25s observer.
        #expect(!engine.isInBackgroundMode)
        #expect(engine.activeObserverIntervalSec == 0.25)

        // Hiding HUD with no subtitles drops to 1.0s observer.
        engine.setHUDVisible(false)
        #expect(engine.activeObserverIntervalSec == 1.0)

        // Entering background removes periodic time observer and propagates to countdown.
        engine.setSleepTimer(minutes: 15)
        engine.setBackgroundMode(true)
        #expect(engine.isInBackgroundMode)
        #expect(engine.activeObserverIntervalSec == 0)
        #expect(engine.countdown.isBackgroundMode)

        // Returning to foreground restores adaptive 1.0s observer (HUD still hidden) and countdown.
        engine.setBackgroundMode(false)
        #expect(!engine.isInBackgroundMode)
        #expect(engine.activeObserverIntervalSec == 1.0)
        #expect(!engine.countdown.isBackgroundMode)

        // Showing HUD restores 0.25s observer.
        engine.setHUDVisible(true)
        #expect(engine.activeObserverIntervalSec == 0.25)
    }

    @Test func dualEngineTTSSweepRemovesOnlyStaleChapterFiles() throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("tts-sweep-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }

        let stale1 = dir.appendingPathComponent("fq-chapter-abc.mp4")
        let stale2 = dir.appendingPathComponent("fq-chapter-xyz.mp3")
        let keep = dir.appendingPathComponent("other-temp-file.txt")
        try Data("a".utf8).write(to: stale1)
        try Data("b".utf8).write(to: stale2)
        try Data("c".utf8).write(to: keep)

        DualEngineTTS.sweepStaleChapterTempFiles(in: dir)

        #expect(!FileManager.default.fileExists(atPath: stale1.path))
        #expect(!FileManager.default.fileExists(atPath: stale2.path))
        #expect(FileManager.default.fileExists(atPath: keep.path))
    }

    @Test func coreTextPaginatorSupportsFontFamiliesTitleLengthAndDetachedExecution() async {
        let paragraphs = (0..<12).map { i in
            "第\(i + 1)段：这是一段用于测试多字体排版的中文小说正文内容，包含足够多的字符以触发多页分页并验证首行缩进与段落间距。"
        }
        let size = CGSize(width: 340, height: 480)
        let title = "第一章 字体与分页测试"

        let results = await Task.detached(priority: .userInitiated) {
            ReaderFontFamily.allCases.map { family in
                CoreTextPaginator.paginate(
                    chapterTitle: title,
                    paragraphs: paragraphs,
                    pageSize: size,
                    fontSize: 19,
                    lineSpacingMultiplier: 1.55,
                    paragraphSpacing: 14,
                    fontFamily: family
                )
            }
        }.value

        for pages in results {
            #expect(pages.count >= 2)
            #expect(pages[0].titleUTF16Length == (title as NSString).length)
            #expect(pages[0].text.hasPrefix(title))
            for page in pages.dropFirst() {
                #expect(page.titleUTF16Length == 0)
            }
        }
    }

    @Test func offlineBookCacheRefreshMetaIsO1WhenIndexedAndScansOnColdRecovery() async throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("o1-meta-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let cache = OfflineBookCache(rootDir: dir)

        func makeChapter(_ n: Int) -> CoreReadChapter {
            CoreReadChapter(
                bookId: "book-o1",
                bookTitle: "O1 测试书",
                itemId: "ch-\(n)",
                title: "第 \(n) 章",
                index: n - 1,
                total: 20,
                paragraphs: ["正文段落 \(n) " + String(repeating: "字", count: n * 10)]
            )
        }

        // Batch save with deferMeta: true on a brand-new book followed by refreshMeta:
        // should use in-memory incremental index with 0 directory scans.
        for i in 1...5 {
            #expect(await cache.saveChapter(makeChapter(i), author: "作者", deferMeta: true))
        }
        #expect(await cache.refreshMeta(bookId: "book-o1", title: "O1 测试书", author: "作者", totalChapters: 20))
        #expect(await cache.directoryScanCount == 0)

        let books = await cache.listBooks()
        #expect(books.count == 1)
        #expect(books[0].cachedChapterCount == 5)
        #expect(books[0].sizeBytes > 0)

        // Additional deferred saves + refreshMeta stay O(1) (still 0 directory scans).
        for i in 6...8 {
            #expect(await cache.saveChapter(makeChapter(i), author: "作者", deferMeta: true))
        }
        #expect(await cache.refreshMeta(bookId: "book-o1", title: "O1 测试书", author: "作者", totalChapters: 20))
        #expect(await cache.directoryScanCount == 0)
        let afterMore = await cache.listBooks()
        #expect(afterMore[0].cachedChapterCount == 8)

        // Simulate crash with .index-pending on disk and a cold actor instance.
        #expect(await cache.saveChapter(makeChapter(9), author: "作者", deferMeta: true))
        let coldCache = OfflineBookCache(rootDir: dir)
        let recovered = await coldCache.listBooks()
        #expect(recovered.count == 1)
        #expect(recovered[0].cachedChapterCount == 9)
        #expect(await coldCache.directoryScanCount == 1)
    }

    @Test func imagePipeline128BucketAndPortIndependentSignedMemoryDigest() {
        #expect(ImagePipeline.pixelBucket(64) == 128)
        #expect(ImagePipeline.pixelBucket(120) == 128)
        #expect(ImagePipeline.pixelBucket(128) == 128)
        #expect(ImagePipeline.pixelBucket(129) == 256)
        #expect(ImagePipeline.pixelBucket(256) == 256)

        // Signed upstream URL (staticCDNDigest returns nil due to x-signature / x-expires).
        let signedUpstream = "https://cdn.example.com/avatar.jpg?x-signature=abc123&x-expires=1999999999"
        func proxyURL(port: Int, token: String) -> String {
            var comps = URLComponents()
            comps.scheme = "http"
            comps.host = "127.0.0.1"
            comps.port = port
            comps.path = "/api/v1/image"
            comps.queryItems = [
                URLQueryItem(name: "url", value: signedUpstream),
                URLQueryItem(name: "source", value: "bili"),
                URLQueryItem(name: "token", value: token),
            ]
            return comps.url!.absoluteString
        }
        let beforeRebind = proxyURL(port: 41001, token: "tok-old")
        let afterRebind = proxyURL(port: 58999, token: "tok-new")

        let d1 = ImagePipeline.memoryDigest(rawURL: beforeRebind, source: "bili")
        let d2 = ImagePipeline.memoryDigest(rawURL: afterRebind, source: "bili")
        #expect(d1 == d2)
        #expect(d1 == signedUpstream)
        #expect(!d1.contains("41001"))
        #expect(!d1.contains("tok-old"))
    }

    @MainActor
    @Test func appStoreDetailCacheRespectsBoundsTTLAndLRU() {
        let store = AppStore()
        var clock = Date(timeIntervalSince1970: 10_000)
        store.feedNow = { clock }

        #expect(AppStore.viewportPrimeLimit(isMacOS: false) == 12)
        #expect(AppStore.viewportPrimeLimit(isMacOS: true) == 16)

        func makeDetail(_ id: String) -> CoreDetail {
            CoreDetail(card: CoreMediaCard(source: "fanqie", id: id, title: "Book \(id)"))
        }

        // Fill 8 entries.
        for i in 1...8 {
            store.cacheDetail(makeDetail("b\(i)"))
        }
        // Touch b1 so it becomes MRU; b2 is now LRU.
        #expect(store.cachedDetail(source: "fanqie", id: "b1")?.card.title == "Book b1")

        // Insert 9th entry -> b2 should be evicted, b1 retained.
        store.cacheDetail(makeDetail("b9"))
        #expect(store.cachedDetail(source: "fanqie", id: "b2") == nil)
        #expect(store.cachedDetail(source: "fanqie", id: "b1") != nil)
        #expect(store.cachedDetail(source: "fanqie", id: "b9") != nil)

        // Advance 59s -> still valid.
        clock = clock.addingTimeInterval(59)
        #expect(store.cachedDetail(source: "fanqie", id: "b9") != nil)

        // Advance past 60s -> expired.
        clock = clock.addingTimeInterval(2)
        #expect(store.cachedDetail(source: "fanqie", id: "b9") == nil)

        // evictInactiveFeeds clears detailCache.
        store.cacheDetail(makeDetail("b10"))
        #expect(store.cachedDetail(source: "fanqie", id: "b10") != nil)
        store.evictInactiveFeeds()
        #expect(store.cachedDetail(source: "fanqie", id: "b10") == nil)
    }
}
