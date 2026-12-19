import Foundation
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
