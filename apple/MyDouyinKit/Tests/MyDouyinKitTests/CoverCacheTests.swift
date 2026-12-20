import CoreGraphics
import Foundation
import ImageIO
import Testing
@testable import MyDouyinKit

@Test func coverCacheSurvivesCoreRestartAndExpires() throws {
    let digest = String(repeating: "b", count: 64)
    let url = try #require(URL(string: "http://127.0.0.1:4321/api/v1/image?cover=42&ck=\(digest)&token=secret"))
    let next = try #require(URL(string: "http://127.0.0.1:9999/api/v1/image?cover=42&ck=\(digest)&token=new"))
    let key = try #require(ImagePipeline.coverKey(url))
    #expect(ImagePipeline.coverKey(next) == key)
    #expect(ImagePipeline.coverKey(URL(string: "https://example.com/api/v1/image?ck=\(digest)")!) == nil)
    #expect(ImagePipeline.coverKey(URL(string: "http://127.0.0.1/api/v1/image?ck=secret")!) == nil)
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    defer { try? FileManager.default.removeItem(at: dir) }
    let cache = URLCache(memoryCapacity: 1024 * 1024, diskCapacity: 1024 * 1024, directory: dir)
    let bytes = Data("encoded cover".utf8)
    let now = Date()
    ImagePipeline.storeCover(bytes, key: key, cache: cache, now: now)
    #expect(ImagePipeline.cachedCover(key: key, cache: cache, now: now) == bytes)
    #expect(ImagePipeline.cachedCover(key: key, cache: cache, now: now.addingTimeInterval(86_401)) == nil)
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

@Test func compressedWindowReusesOnlyRecentSmallCovers() {
    let warm = ImagePipeline.WarmCovers()
    let data = Data(repeating: 7, count: 32_768)
    let start = ContinuousClock.now
    warm.insert(data, key: "cover", now: start)
    #expect(warm.value("other") == nil)
    #expect(warm.value("cover", now: start.advanced(by: .seconds(899))) == data)
    #expect(warm.value("cover", now: start.advanced(by: .seconds(900))) == nil)
    warm.insert(Data(count: 512 * 1024 + 1), key: "large")
    #expect(warm.value("large") == nil)
}

@Test func pixelBucketQuantizesStandardSizes() {
    #expect(ImagePipeline.pixelBucket(100) == 256)
    #expect(ImagePipeline.pixelBucket(240) == 256)
    #expect(ImagePipeline.pixelBucket(360) == 520)
    #expect(ImagePipeline.pixelBucket(520) == 520)
    #expect(ImagePipeline.pixelBucket(800) == 1024)
    #expect(ImagePipeline.pixelBucket(1600) == 1440)
}

private func makeSamplePNG(width: Int = 8, height: Int = 8) throws -> Data {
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
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    defer { try? FileManager.default.removeItem(at: dir) }
    let pipeline = ImagePipeline(cacheDirectory: dir)
    let key = String(repeating: "c", count: 64)
    let png = try makeSamplePNG()
    await pipeline.storeEncodedCover(png, key: key)

    let first = await pipeline.loadImage(rawURL: "cached-cover:\(key)", source: "hongguo", maxPixelDimension: 360)
    #expect(first != nil)

    // Remove encoded disk/URLCache copy: subsequent load in same pixel bucket (520) must hit NSCache.
    await pipeline.clearEncodedCache()
    let second = await pipeline.loadImage(rawURL: "cached-cover:\(key)", source: "hongguo", maxPixelDimension: 520)
    #expect(second != nil)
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
