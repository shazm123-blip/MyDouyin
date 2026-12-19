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
