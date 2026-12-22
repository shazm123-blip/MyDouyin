import CoreGraphics
import Darwin
import Foundation
import ImageIO
import Synchronization
import Testing
@testable import MyDouyinKit

// CFNetwork can still be writing Cache.db during atexit. Reap only our
// test directories whose owner has exited, even when suites run in parallel.
private enum CoverTestFiles {
    static let root: URL = {
        let files = FileManager.default
        let base = files.temporaryDirectory.appendingPathComponent("MyDouyinCoverTests", isDirectory: true)
        let previous = (try? files.contentsOfDirectory(at: base, includingPropertiesForKeys: nil)) ?? []
        for url in previous {
            let parts = url.lastPathComponent.split(separator: "-", maxSplits: 1)
            guard parts.count == 2, let pid = pid_t(parts[0]), pid > 0, UUID(uuidString: String(parts[1])) != nil,
                  kill(pid, 0) == -1, errno == ESRCH else { continue }
            try? files.removeItem(at: url)
        }
        return base.appendingPathComponent("\(getpid())-\(UUID().uuidString)", isDirectory: true)
    }()
}

func coverTestDirectory() throws -> URL {
    let dir = CoverTestFiles.root.appendingPathComponent(UUID().uuidString, isDirectory: true)
    try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    return dir
}

@Test func equalSizeReplacementAndClearGenerationAreIsolated() throws {
    func makeCache() throws -> CoverResponseCache {
        let cache = URLCache(memoryCapacity: 1024 * 1024, diskCapacity: 0, directory: try coverTestDirectory())
        return CoverResponseCache(urlCache: cache)
    }
    let first = try makeCache()
    let other = try makeCache()
    let gen = first.generation
    let key = String(repeating: "f", count: 64)
    let now = Date()
    let original = Data("first".utf8)
    let replacement = Data("other".utf8)
    first.store(original, key: key, now: now)
    other.store(original, key: key, now: now)
    first.store(replacement, key: key, now: now)
    #expect(first.data(key: key, now: now) == replacement)
    first.clear(now: now.addingTimeInterval(1))
    let later = now.addingTimeInterval(2)
    first.store(original, key: key, now: later, expectedClearGen: gen)
    #expect(first.data(key: key, now: later) == nil)
    #expect(other.data(key: key, now: later) == original)
    #expect(other.generation == gen)
    first.store(replacement, key: key, now: later, expectedClearGen: first.generation)
    #expect(first.data(key: key, now: later) == replacement)
}

@Test func cacheUsageAcceptsOlderAndInstrumentedCores() throws {
    func usage(_ json: String) throws -> CoreClient.CacheUsage {
        try JSONDecoder().decode(CoreClient.CacheUsage.self, from: Data(json.utf8))
    }
    let legacy = try usage(#"{"usedBytes":28}"#)
    #expect(legacy.usedBytes == 28)
    #expect(legacy.thumbnailPrefetchWrites == 0)
    #expect(legacy.thumbnailPrefetchConsumed == 0)
    #expect(legacy.thumbnailPrefetchQuotaSkips == 0)
    let current = try usage(#"{"thumbnailPrefetchWrites":5,"thumbnailPrefetchConsumed":3,"thumbnailPrefetchQuotaSkips":2}"#)
    #expect(current.thumbnailPrefetchWrites == 5)
    #expect(current.thumbnailPrefetchConsumed == 3)
    #expect(current.thumbnailPrefetchQuotaSkips == 2)
}

@Test func coverCacheSurvivesCoreRestartAndExpires() throws {
    let digest = String(repeating: "b", count: 64)
    let url = try #require(URL(string: "http://127.0.0.1:4321/api/v1/image?cover=42&ck=\(digest)&token=secret"))
    let next = try #require(URL(string: "http://127.0.0.1:9999/api/v1/image?cover=42&ck=\(digest)&token=new"))
    let key = try #require(ImagePipeline.coverKey(url))
    #expect(ImagePipeline.coverKey(next) == key)
    #expect(ImagePipeline.coverKey(URL(string: "https://example.com/api/v1/image?ck=\(digest)")!) == nil)
    #expect(ImagePipeline.coverKey(URL(string: "http://127.0.0.1/api/v1/image?ck=secret")!) == nil)
    let dir = try coverTestDirectory()
    let cache = CoverResponseCache(urlCache: URLCache(memoryCapacity: 1024 * 1024, diskCapacity: 1024 * 1024, directory: dir))
    let bytes = Data("encoded cover".utf8)
    let now = Date()
    cache.store(bytes, key: key, now: now)
    #expect(cache.data(key: key, now: now) == bytes)
    // A duplicate completion must not move the original expiry.
    cache.store(bytes, key: key, now: now.addingTimeInterval(10))
    #expect(cache.data(key: key, now: now.addingTimeInterval(86_401)) == nil)
    #expect(cache.data(key: key, now: now) == nil)
}

@Test func sharedThumbnailsHaveOneDiskOwnerAndLocalOnlyPreview() throws {
    let key = String(repeating: "d", count: 64)
    let live = "http://127.0.0.1:8111/api/v1/image?cache=thumb-v1&ck=\(key)&token=new"
    let preview = live + "&preview=1"
    let url = try #require(URL(string: live))
    let local = try #require(URL(string: preview))
    #expect(ImagePipeline.thumbnailMode(url) == .live)
    #expect(ImagePipeline.thumbnailMode(local) == .preview)
    #expect(ImagePipeline.coverKey(url) == ImagePipeline.coverKey(local))
    #expect(ImagePipeline.thumbnailMode(URL(string: "https://cdn.test/api/v1/image?cache=thumb-v1&ck=\(key)")!) == nil)
    for raw in [preview, "cached-cover:\(key)"] {
        #expect(ImagePipeline.coverCandidates(raw, source: "youtube", mediaID: "0SXVsOH_HLw", previous: live) == [raw])
    }
    #expect(ImagePipeline.coverCandidates(live, source: "youtube", mediaID: "0SXVsOH_HLw", previous: "").count == 3)
}

@Test func youtubeDigestOnlyPreviewRepairsWhenAdoptedOrCarriedIntoLiveFeed() throws {
    let id = "0SXVsOH_HLw"
    let key = String(repeating: "a", count: 64)
    let raw = "http://127.0.0.1:8111/api/v1/image?cache=thumb-v1&ck=\(key)&preview=1&token=test"
    let card = CoreMediaCard(source: "youtube", id: id, cover: raw)
    var preview = CoreFeedPage()
    preview.positionKey = "home"
    preview.items = [card]
    var live = CoreFeedPage()
    live.positionKey = preview.positionKey
    live.items = [CoreMediaCard(source: "youtube", id: "M7lc1UVf-VE")]

    let promoted = preview.upgradingPreviewCovers()
    let display = try #require(promoted.items.first?.cover)
    let items = try #require(URLComponents(string: display)?.queryItems)
    #expect(items.contains(URLQueryItem(name: "source", value: "youtube")))
    #expect(items.contains(URLQueryItem(name: "cover", value: id)))
    #expect(items.contains(URLQueryItem(name: "repair", value: "1")))
    #expect(items.contains(URLQueryItem(name: "ck", value: key)))
    #expect(items.contains(URLQueryItem(name: "preview", value: "1")))
    #expect(promoted.upgradingPreviewCovers().items.first?.cover == display)
    #expect(live.preservingOrder(of: preview, keepRows: true).items.first?.cover == display)
    #expect(live.recoveringCatalogTail(from: preview)?.items.last?.cover == display)
    #expect(preview.items.first?.cover == raw)
    let local = try #require(ImagePipeline.localCover(display))
    #expect(!local.contains("repair="))
    #expect(ImagePipeline.coverCandidates(local, source: "youtube", mediaID: id, previous: "") == [local])

    func visible(_ url: String, video: String = id) -> [String] {
        ImagePipeline.coverCandidates(url, source: "youtube", mediaID: video, previous: "obsolete",
                                      displayEndpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1:8111"))
    }
    #expect(visible(raw + "&prefetch=1&url=https%3A%2F%2Fexample.org") == [display])
    #expect(visible(raw, video: "../bad/path") == [raw])
    let mismatched = raw + "&source=youtube&cover=M7lc1UVf-VE"
    #expect(visible(mismatched) == [mismatched])
    let legacy = "cached-cover:" + key
    #expect(visible(legacy) == [legacy, "https://i.ytimg.com/vi/\(id)/hqdefault.jpg", "https://i.ytimg.com/vi/\(id)/mqdefault.jpg"])
    #expect(visible("cached-cover:bad") == ["cached-cover:bad"])
}

@Test func displayedPreviewRepairsByProviderWithoutChangingLocalReads() throws {
    let key = String(repeating: "b", count: 64)
    let base = "http://127.0.0.1:8111"
    let preview = "\(base)/api/v1/image?cache=thumb-v1&ck=\(key)&preview=1&token=test"
    let endpoint = CoreEndpoint(apiBaseUrl: base, token: "test")
    func display(_ raw: String, _ source: String, _ id: String) throws -> String {
        try #require(ImagePipeline.coverCandidates(raw, source: source, mediaID: id, previous: "",
                                                   displayEndpoint: endpoint).first)
    }
    let bili = try display(preview, "bili", "BV1xx411c7mD")
    #expect(bili.contains("repair=1") && bili.contains("cover=BV1xx411c7mD") && bili.contains("preview=1"))
    let biliSeason = try display(preview, "bili", "ss12345")
    #expect(biliSeason.contains("repair=1") && biliSeason.contains("source=bili") && biliSeason.contains("cover=ss12345") && biliSeason.contains("preview=1"))
    let biliEpisode = try display(preview, "bili", "ep67890")
    #expect(biliEpisode.contains("repair=1") && biliEpisode.contains("source=bili") && biliEpisode.contains("cover=ep67890") && biliEpisode.contains("preview=1"))
    for invalid in ["live:123", "ss0", "ep0", "ss-1", "ss+1", "ssabc", "ep"] {
        #expect(try display(preview, "bili", invalid) == preview)
    }
    var pgcPreviewPage = CoreFeedPage()
    pgcPreviewPage.items = [
        CoreMediaCard(source: "bili", id: "ss12345", title: "番剧季", cover: preview),
        CoreMediaCard(source: "bili", id: "ep67890", title: "番剧集", cover: preview),
    ]
    let upgradedPGC = pgcPreviewPage.upgradingPreviewCovers()
    #expect(upgradedPGC.items[0].cover == biliSeason)
    #expect(upgradedPGC.items[1].cover == biliEpisode)
    #expect(ImagePipeline.localCover(biliSeason)?.contains("repair=") == false)
    #expect(ImagePipeline.localCover(biliEpisode)?.contains("repair=") == false)
    for source in ["hongguo", "fanqie", "ximalaya"] {
        let local = preview + "&source=\(source)&cover=123&legacy=\(key)"
        let url = try display(local, source, "123")
        #expect(!url.contains("preview=") && url.contains("legacy=" + key))
        #expect(try display(local, source, "124") == local)
        #expect(ImagePipeline.coverCandidates(local, source: source, mediaID: "123", previous: "") == [local])
    }
}

@Test func biliSeasonSnapshotKeepsItsNativeCacheKeyDuringRepair() async throws {
    let key = String(repeating: "f", count: 64)
    let local = "cached-cover:" + key
    let endpoint = CoreEndpoint(apiBaseUrl: "http://127.0.0.1:8111", token: "test")
    let binding = try #require(ImagePipeline.coverCandidates(local, source: "bili", mediaID: "ss123", previous: "",
                                                            displayEndpoint: endpoint).first)
    let components = try #require(URLComponents(string: binding))
    #expect(components.path == "/api/v1/image")
    #expect(components.queryItems?.contains(URLQueryItem(name: "repair", value: "1")) == true)
    #expect(ImagePipeline.localCover(binding) == local)
    #expect(ImagePipeline.coverCandidates(local, source: "bili", mediaID: "ss123", previous: "") == [local])
    let images = ImagePipeline(cacheDirectory: try coverTestDirectory())
    await images.configure(endpoint: endpoint)
    await images.storeEncodedCover(try makeSamplePNG(), key: key)
    let image = await images.loadCover(rawURL: local, source: "bili", mediaID: "ss123", previous: "", maxPixels: 640,
                                       allowSnapshotRepair: true)
    #expect(image != nil)
    #expect(images.memoryCover(rawURL: local, source: "bili", maxPixels: 640) === image)
}

@Test func prefetchedPostersSurvivePipelineReplacementWithoutDisplay() async throws {
    let dir = try coverTestDirectory()
    let key = String(repeating: "e", count: 64)
    let first = ImagePipeline(cacheDirectory: dir)
    await first.storeEncodedCover(try makeSamplePNG(), key: key)
    await first.clearMemory()
    // URLCache can report disk usage before another reader can see
    // the transaction. Wait on that independent reader, never the writer.
    let restarted = ImagePipeline(cacheDirectory: dir)
    for _ in 0..<100 {
        if await restarted.hasLocalCovers(["cached-cover:" + key]) { break }
        try await Task.sleep(for: .milliseconds(20))
    }
    #expect(await restarted.loadImage(rawURL: "cached-cover:" + key, source: "hongguo") != nil)
    let huge = String(repeating: "d", count: 64)
    await first.storeEncodedCover(Data(count: 2 * 1024 * 1024 + 1), key: huge)
    #expect(await restarted.hasLocalCovers(["cached-cover:" + huge]) == false)
}

@Test func pixelBucketQuantizesStandardSizes() {
    #expect(ImagePipeline.pixelBucket(100) == 128)
    #expect(ImagePipeline.pixelBucket(128) == 128)
    #expect(ImagePipeline.pixelBucket(129) == 256)
    #expect(ImagePipeline.pixelBucket(240) == 256)
    #expect(ImagePipeline.pixelBucket(360) == 520)
    #expect(ImagePipeline.pixelBucket(520) == 520)
    #expect(ImagePipeline.pixelBucket(800) == 1024)
    #expect(ImagePipeline.pixelBucket(1600) == 1440)
}

func makeSamplePNG(width: Int = 8, height: Int = 8) throws -> Data {
    let cs = CGColorSpaceCreateDeviceRGB()
    let ctx = try #require(CGContext(
        data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: width * 4,
        space: cs, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
    ))
    ctx.setFillColor(CGColor(red: 0.2, green: 0.6, blue: 0.9, alpha: 1))
    ctx.fill(CGRect(x: 0, y: 0, width: width, height: height))
    let img = try #require(ctx.makeImage())
    let out = NSMutableData()
    let dest = try #require(CGImageDestinationCreateWithData(out, "public.png" as CFString, 1, nil))
    CGImageDestinationAddImage(dest, img, nil)
    #expect(CGImageDestinationFinalize(dest))
    return out as Data
}

@Test func cachedCoverPopulatesMemoryCacheAndSharesPixelBucket() async throws {
    let dir = try coverTestDirectory()
    let pipeline = ImagePipeline(cacheDirectory: dir)
    let key = String(repeating: "c", count: 64)
    let png = try makeSamplePNG()
    await pipeline.storeEncodedCover(png, key: key)

    let first = await pipeline.loadImage(rawURL: "cached-cover:\(key)", source: "hongguo", maxPixelDimension: 360)
    #expect(first != nil)

    let small = await pipeline.loadImage(rawURL: "cached-cover:\(key)", source: "hongguo", maxPixelDimension: 200)
    #expect(small === first)
    let larger = await pipeline.loadImage(rawURL: "cached-cover:\(key)", source: "hongguo", maxPixelDimension: 800)
    #expect(larger != nil && larger !== first)

    // Remove encoded disk/URLCache copy: subsequent load in same pixel bucket (520) must hit NSCache.
    await pipeline.clearEncodedCache()
    let second = await pipeline.loadImage(rawURL: "cached-cover:\(key)", source: "hongguo", maxPixelDimension: 520)
    #expect(second === first)
}

@Test func offlineBookCacheIncrementalMetaTracksOverwriteAndDeferredBatch() async {
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    defer { try? FileManager.default.removeItem(at: dir) }
    let cache = OfflineBookCache(rootDir: dir)
    func chapter(_ item: String, text: String) -> CoreReadChapter {
        CoreReadChapter(bookId: "b1", bookTitle: "TestBook", itemId: item, title: "Ch \(item)", index: 0, total: 10, paragraphs: [text])
    }

    #expect(await cache.saveChapter(chapter("1", text: "short"), author: "A"))
    #expect(await cache.saveChapter(chapter("2", text: "second"), author: "A"))
    let afterTwo = await cache.listBooks()
    #expect(afterTwo.count == 1)
    #expect(afterTwo[0].cachedChapterCount == 2)
    let sizeBeforeOverwrite = afterTwo[0].sizeBytes

    // Overwrite chapter 2 with larger content -> count stays 2, size increases accurately.
    #expect(await cache.saveChapter(chapter("2", text: String(repeating: "long", count: 100)), author: "A"))
    let afterOverwrite = await cache.listBooks()
    #expect(afterOverwrite[0].cachedChapterCount == 2)
    #expect(afterOverwrite[0].sizeBytes > sizeBeforeOverwrite)

    // Deferred batch followed by non-deferred save must reconcile via full scan cleanly.
    #expect(await cache.saveChapter(chapter("3", text: "third"), deferMeta: true))
    #expect(await cache.saveChapter(chapter("4", text: "fourth"), deferMeta: false))
    let afterDeferred = await cache.listBooks()
    #expect(afterDeferred[0].cachedChapterCount == 4)
}

@Test func dramaPosterAtThirdAndTenthUsesSameImage() async throws {
    let dir = try coverTestDirectory()
    let images = ImagePipeline(cacheDirectory: dir)
    let key = String(repeating: "f", count: 64)
    let endpoint = CoreEndpoint(apiBaseUrl: "http://127.0.0.1:42101")
    await images.configure(endpoint: endpoint, embedded: true)
    await images.storeEncodedCover(try makeSamplePNG(), key: key)
    let third = await images.loadImage(rawURL: "cached-cover:\(key)", source: "hongguo")
    #expect(third != nil)
    await images.clearEncodedCache()
    let live = endpoint.apiBaseUrl + "/api/v1/image?cover=3&source=hongguo&ck=\(key)&token=renewed"
    let tenth = await images.loadImage(rawURL: live, source: "hongguo")
    #expect(tenth != nil && third === tenth)
}

@Test func offlineBookCacheStripsEphemeralLoopbackTokenURLs() async {
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    defer { try? FileManager.default.removeItem(at: dir) }
    let cache = OfflineBookCache(rootDir: dir)
    let ch = CoreReadChapter(bookId: "b2", bookTitle: "Book", itemId: "c1", title: "Ch 1", index: 0, total: 5, paragraphs: ["hi"])
    let loopbackCover = "http://127.0.0.1:51234/api/v1/image?cache=thumb-v1&ck=\(String(repeating: "a", count: 64))&cover=b2&source=fanqie&token=secret-token"
    #expect(await cache.saveChapter(ch, author: "Author", cover: loopbackCover))
    let books = await cache.listBooks()
    #expect(books.count == 1)
    #expect(books[0].cover.isEmpty)

    let cdnCover = "https://p3-novel.byteimg.com/origin/book-b2.jpg"
    #expect(await cache.refreshMeta(bookId: "b2", cover: "http://127.0.0.1:51234/api/v1/image?url=\(cdnCover)&source=fanqie&token=secret"))
    let updated = await cache.listBooks()
    #expect(updated.first?.cover == cdnCover)
}

@Test func clearMemoryCancelsPrefetchWithoutKillingActiveForegroundLoad() async throws {
    let dir = try coverTestDirectory()
    let images = ImagePipeline(cacheDirectory: dir)
    let key = String(repeating: "e", count: 64)
    await images.storeEncodedCover(try makeSamplePNG(), key: key)
    let loaded = await images.loadImage(rawURL: "cached-cover:\(key)", source: "hongguo", maxPixelDimension: 256)
    #expect(loaded != nil)
    #expect(images.memoryCover(rawURL: "cached-cover:\(key)", source: "hongguo", maxPixels: 256) != nil)
    await images.clearMemory()
    #expect(images.memoryCover(rawURL: "cached-cover:\(key)", source: "hongguo", maxPixels: 256) == nil)
}

@Test func offlineBookCacheExcludesRootDirectoryFromICloudBackup() async throws {
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    defer { try? FileManager.default.removeItem(at: dir) }
    let cache = OfflineBookCache(rootDir: dir)
    _ = await cache.listBooks()
    let excluded = try dir.resourceValues(forKeys: [.isExcludedFromBackupKey]).isExcludedFromBackup
    #expect(excluded == true)
    await cache.clearAll()
    let stillExcluded = try dir.resourceValues(forKeys: [.isExcludedFromBackupKey]).isExcludedFromBackup
    #expect(stillExcluded == true)
}

@Test func imagePipelineClearDiskCacheRemovesBothMemoryAndURLCache() async throws {
    let dir = try coverTestDirectory()
    let images = ImagePipeline(cacheDirectory: dir)
    let key = String(repeating: "d", count: 64)
    await images.storeEncodedCover(try makeSamplePNG(), key: key)
    #expect(await images.loadImage(rawURL: "cached-cover:\(key)", source: "hongguo", maxPixelDimension: 256) != nil)
    await images.clearDiskCache()
    #expect(await images.diskUsageBytes == 0)
    #expect(images.memoryCover(rawURL: "cached-cover:\(key)", source: "hongguo", maxPixels: 256) == nil)
    #expect(await images.loadImage(rawURL: "cached-cover:\(key)", source: "hongguo", maxPixelDimension: 256) == nil)
}

@Test func nonEmbeddedLoopbackCoverAlignsMemoryKeyAndSharesBuckets() async throws {
    let dir = try coverTestDirectory()
    let images = ImagePipeline(cacheDirectory: dir)
    let endpoint = CoreEndpoint(apiBaseUrl: "http://127.0.0.1:42109", token: "secret-tok")
    await images.configure(endpoint: endpoint, embedded: false)

    let key = String(repeating: "a", count: 64)
    await images.storeEncodedCover(try makeSamplePNG(width: 64, height: 64), key: key)

    let liveURL = "\(endpoint.apiBaseUrl)/api/v1/image?cover=99&source=hongguo&ck=\(key)&token=\(endpoint.token)"
    let decoded = await images.loadImage(rawURL: liveURL, source: "hongguo", maxPixelDimension: 520)
    #expect(decoded != nil)
    // memoryCover must hit under the same digest key in non-embedded loopback mode and share down-buckets.
    let exactHit = images.memoryCover(rawURL: liveURL, source: "hongguo", maxPixels: 520)
    let smallerHit = images.memoryCover(rawURL: liveURL, source: "hongguo", maxPixels: 256)
    let previewHit = images.memoryCover(rawURL: "cached-cover:\(key)", source: "hongguo", maxPixels: 256)
    #expect(exactHit === decoded)
    #expect(smallerHit === decoded)
    #expect(previewHit === decoded)
}

@Test func clearDiskCacheBlocksStalePreClearStoreAndAllowsFreshSameURL() async throws {
    let dir = try coverTestDirectory()
    let images = ImagePipeline(cacheDirectory: dir)
    let png = try makeSamplePNG(width: 32, height: 32)
    let key = String(repeating: "f", count: 64)
    await images.storeEncodedCover(png, key: key)
    #expect(await images.diskUsageBytes > 0)

    await images.clearDiskCache()
    #expect(await images.diskUsageBytes == 0)
    #expect(await images.loadImage(rawURL: "cached-cover:\(key)", source: "hongguo", maxPixelDimension: 256) == nil)

    // Re-storing the exact same key after clear must NOT be blocked by stale pre-clear dedup metadata.
    await images.storeEncodedCover(png, key: key)
    #expect(await images.loadImage(rawURL: "cached-cover:\(key)", source: "hongguo", maxPixelDimension: 256) != nil)
}

@Test func resolveURLPreservesCoverDigestAcrossStaleLoopbackPort() async throws {
    let dir = try coverTestDirectory()
    let images = ImagePipeline(cacheDirectory: dir)
    let endpoint = CoreEndpoint(apiBaseUrl: "http://127.0.0.1:42111", token: "fresh-tok")
    await images.configure(endpoint: endpoint, embedded: false)

    let key = String(repeating: "c", count: 64)
    await images.storeEncodedCover(try makeSamplePNG(width: 48, height: 48), key: key)

    // Simulate a card serialized before a port/token restart.
    let staleURL = "http://127.0.0.1:39999/api/v1/image?cover=42&source=hongguo&ck=\(key)&token=old-tok"
    let decoded = await images.loadImage(rawURL: staleURL, source: "hongguo", maxPixelDimension: 256)
    #expect(decoded != nil)
    #expect(images.memoryCover(rawURL: staleURL, source: "hongguo", maxPixels: 256) === decoded)
}

@Test func offlineBookCacheSanitizesTraversalAndReservedMetaComponents() async {
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    defer { try? FileManager.default.removeItem(at: dir) }
    let cache = OfflineBookCache(rootDir: dir)
    let ch = CoreReadChapter(bookId: "../escape", bookTitle: "Sneaky", itemId: "_meta", title: "Ch", index: 0, total: 1, paragraphs: ["body"])
    #expect(await cache.saveChapter(ch, author: "Author", cover: ""))
    // Must never escape rootDir and must not collide with _meta.json.
    let parentEscape = dir.deletingLastPathComponent().appendingPathComponent("escape")
    #expect(!FileManager.default.fileExists(atPath: parentEscape.path))
    let loaded = await cache.chapter(bookId: "../escape", itemId: "_meta")
    #expect(loaded?.paragraphs == ["body"])
    let books = await cache.listBooks()
    #expect(books.count == 1)
    #expect(books[0].bookId == "../escape")
}

@Test func rebindLocalImageURLPreservesPublicPosterParamsWithoutDoubleWrapping() throws {
    let ck = String(repeating: "a", count: 64)
    let legacy = String(repeating: "b", count: 64)
    let staleSnapshot = try #require(URL(string: "http://127.0.0.1:41001/api/v1/image?cache=thumb-v1&ck=\(ck)&cover=7276384138653862966&legacy=\(legacy)&source=fanqie&token=old-tok"))
    let endpoint = CoreEndpoint(apiBaseUrl: "http://127.0.0.1:52002", token: "new-tok")
    let base = try #require(URL(string: endpoint.apiBaseUrl))

    let rebound = try #require(ImagePipeline.rebindLocalImageURL(staleSnapshot, to: endpoint, base: base))
    #expect(rebound.port == 52002)
    #expect(rebound.path == "/api/v1/image")
    let query = Dictionary(uniqueKeysWithValues: (URLComponents(url: rebound, resolvingAgainstBaseURL: false)?.queryItems ?? []).map { ($0.name, $0.value ?? "") })
    #expect(query["token"] == "new-tok")
    #expect(query["cache"] == "thumb-v1")
    #expect(query["ck"] == ck)
    #expect(query["cover"] == "7276384138653862966")
    #expect(query["legacy"] == legacy)
    #expect(query["source"] == "fanqie")
    #expect(query["url"] == nil)
}

@Test func preservingOrderAndUpgradingPreviewCoversStripPreviewFlagFromPublicPosters() {
    let ck1 = String(repeating: "1", count: 64)
    let ck2 = String(repeating: "2", count: 64)
    let previewURL1 = "http://127.0.0.1:50000/api/v1/image?cache=thumb-v1&ck=\(ck1)&cover=1001&preview=1&source=fanqie&token=tok"
    let previewURL2 = "http://127.0.0.1:50000/api/v1/image?cache=thumb-v1&ck=\(ck2)&cover=1002&preview=1&source=fanqie&token=tok"
    let liveURL2 = "http://127.0.0.1:50000/api/v1/image?cache=thumb-v1&ck=\(ck2)&cover=1002&source=fanqie&token=tok&url=https%3A%2F%2Fcdn.example%2F2.heic"
    let previewCard1 = CoreMediaCard(source: "fanqie", id: "1001", title: "旧书一", cover: previewURL1)
    let previewCard2 = CoreMediaCard(source: "fanqie", id: "1002", title: "旧书二", cover: previewURL2)
    let liveCard2 = CoreMediaCard(source: "fanqie", id: "1002", title: "旧书二", cover: liveURL2)
    let liveCard3 = CoreMediaCard(source: "fanqie", id: "1003", title: "新书三", cover: "http://127.0.0.1:50000/api/v1/image?cache=thumb-v1&ck=\(String(repeating: "3", count: 64))&cover=1003&source=fanqie&token=tok")

    var previewPage = CoreFeedPage()
    previewPage.items = [previewCard1, previewCard2]
    previewPage.positionKey = "fanqie-discover-key"
    var livePage = CoreFeedPage()
    livePage.items = [liveCard2, liveCard3]
    livePage.positionKey = "fanqie-discover-key"

    let merged = livePage.preservingOrder(of: previewPage, keepRows: true)
    #expect(merged.items.count == 3)
    // Carried-over previewCard1 (absent from randomized live discover) must NOT retain preview=1.
    #expect(merged.items[0].id == "1001")
    #expect(!merged.items[0].cover.contains("preview=1"))
    #expect(merged.items[0].cover.contains("cache=thumb-v1"))
    #expect(merged.items[0].cover.contains("cover=1001"))
    // Matching card uses live URL directly.
    #expect(merged.items[1].cover == liveURL2)

    let promoted = previewPage.upgradingPreviewCovers(from: livePage)
    #expect(!promoted.items[0].cover.contains("preview=1"))
    #expect(promoted.items[1].cover == liveURL2)

    // Bili preview=1 gains repair=1 when upgraded.
    let biliPreview = "http://127.0.0.1:50000/api/v1/image?cache=thumb-v1&ck=\(ck1)&cover=BV1xx411c7mD&preview=1&source=bili&token=tok"
    let upgradedBili = ImagePipeline.displayCoverURL(biliPreview)
    #expect(upgradedBili.contains("repair=1"))
    #expect(upgradedBili.contains("preview=1"))
}

private final class CountingURLCache: URLCache, @unchecked Sendable {
    private let lookupCounter = Atomic<Int>(0)

    var cachedResponseLookupCount: Int {
        lookupCounter.load(ordering: .acquiring)
    }

    override func cachedResponse(for request: URLRequest) -> CachedURLResponse? {
        lookupCounter.add(1, ordering: .relaxed)
        return super.cachedResponse(for: request)
    }
}

@Test func coverResponseCacheFastSkipsEmptyLookupsAndTracksTransitions() throws {
    let dir = try coverTestDirectory()
    let spy = CountingURLCache(memoryCapacity: 1024 * 1024, diskCapacity: 1024 * 1024, directory: dir)
    let cache = CoverResponseCache(urlCache: spy, directory: dir)
    let key = String(repeating: "7", count: 64)
    let now = Date()
    let payload = Data("poster-bytes".utf8)

    // Empty cache initializes as empty and fast-skips URLCache/SQLite lookups completely.
    #expect(cache.isEmpty == true)
    #expect(cache.data(key: key, now: now) == nil)
    #expect(cache.data(key: key, now: now) == nil)
    #expect(spy.cachedResponseLookupCount == 0)

    // Storing an entry flips isEmpty -> false and serves the stored bytes.
    let preClearGen = cache.generation
    cache.store(payload, key: key, now: now)
    #expect(cache.isEmpty == false)
    #expect(cache.data(key: key, now: now) == payload)
    #expect(spy.cachedResponseLookupCount == 1)

    // Clearing flips isEmpty -> true and subsequent misses skip URLCache completely.
    cache.clear(now: now.addingTimeInterval(1))
    #expect(cache.isEmpty == true)
    let afterClear = now.addingTimeInterval(2)
    #expect(cache.data(key: key, now: afterClear) == nil)
    #expect(spy.cachedResponseLookupCount == 1)

    // A stale pre-clear store is rejected without flipping isEmpty back to false.
    cache.store(payload, key: key, now: afterClear, expectedClearGen: preClearGen)
    #expect(cache.isEmpty == true)
    #expect(cache.data(key: key, now: afterClear) == nil)
    #expect(spy.cachedResponseLookupCount == 1)

    // A fresh store with the current generation flips isEmpty -> false again.
    cache.store(payload, key: key, now: afterClear, expectedClearGen: cache.generation)
    #expect(cache.isEmpty == false)
    #expect(cache.data(key: key, now: afterClear) == payload)
    #expect(spy.cachedResponseLookupCount == 2)
}

private final class ZeroDiskUsageURLCache: URLCache, @unchecked Sendable {
    override var currentDiskUsage: Int { 0 }
    override var currentMemoryUsage: Int { 0 }
}

@Test func coverResponseCacheColdStartWithExistingDatabaseDoesNotLatchEmpty() throws {
    let dir = try coverTestDirectory()
    // Simulate a pre-existing Cache.db from a previous launch whose SQLite
    // diskUsage has not finished reporting > 0 yet on cold start.
    try Data("sqlite".utf8).write(to: dir.appendingPathComponent("Cache.db"))
    let spy = ZeroDiskUsageURLCache(memoryCapacity: 1024 * 1024, diskCapacity: 1024 * 1024, directory: dir)
    let key = String(repeating: "8", count: 64)
    let now = Date()
    let payload = Data("preexisting-cover".utf8)
    let url = try #require(URL(string: "https://covers.invalid/\(key)"))
    let resp = try #require(HTTPURLResponse(
        url: url, statusCode: 200, httpVersion: nil,
        headerFields: ["X-Cover-Time": String(now.timeIntervalSince1970)]
    ))
    spy.storeCachedResponse(CachedURLResponse(response: resp, data: payload), for: URLRequest(url: url))

    let coldCache = CoverResponseCache(urlCache: spy, directory: dir)
    // Must not latch .empty merely because currentDiskUsage == 0 while Cache.db exists.
    #expect(coldCache.isEmpty == false)
    #expect(coldCache.data(key: key, now: now) == payload)
}

@Test func imagePipelineDirectSessionDoesNotDoubleWriteURLCache() async throws {
    let images = ImagePipeline(cacheDirectory: try coverTestDirectory())
    #expect(await images.directSessionUsesURLCache == false)
}
