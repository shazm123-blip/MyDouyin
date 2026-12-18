#if os(macOS) && canImport(MyDouyinCore)
import Foundation
import MyDouyinCore
import Testing
@testable import MyDouyinKit

@Test("Embedded Apple bridge preserves authorization, JSON and error status")
func embeddedBridge() async throws {
    let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
    defer { try? FileManager.default.removeItem(at: directory) }
    let config = CoreStartConfig(deviceId: "test", deviceName: "Test", appVersion: "test-macos")
    let json = String(decoding: try CoreJSON.encoder().encode(config), as: UTF8.self)
    let info = try #require(MyDouyinCoreStart(directory.path, directory.appendingPathComponent("Cache").path, json))
    defer {
        MyDouyinCoreFreeString(info)
        MyDouyinCoreStop()
    }
    var endpoint = try CoreJSON.decoder().decode(CoreEndpoint.self, from: Data(String(cString: info).utf8))
    #expect(endpoint.error.isEmpty)
    let client = try CoreClient(endpoint: endpoint, embedded: true)
    // Exercise the image-only C entry point without making external requests.
    let imageURL = try #require(URL(string: endpoint.apiBaseUrl + "/api/v1/image"))
    var imageRequest = URLRequest(url: imageURL)
    imageRequest.setValue("Bearer \(endpoint.token)", forHTTPHeaderField: "Authorization")
    let (errorData, imageStatus) = try await CoreClient.embeddedData(for: imageRequest)
    #expect(imageStatus == 400)
    #expect(!errorData.isEmpty)
    let canceledID = MyDouyinCoreBeginImage()
    #expect(canceledID != 0)
    MyDouyinCoreCancelImage(canceledID)
    var status: Int32 = 0
    var length: Int32 = 0
    let canceled = MyDouyinCoreImage(canceledID, imageURL.absoluteString, "", &status, &length)
    #expect(canceled == nil)
    #expect(status == 0)
    let health = try await client.health()
    #expect(health.ok)
    let channels = try await client.channels(mode: .fanqie)
    #expect(!channels.isEmpty)
    let history = try await client.history(limit: 1)
    #expect(history.isEmpty)
    let book = "7200000000000000001"
    let mark = ReaderBookmark(itemID: "7200000000000000101", paragraph: 4, title: "第一章", snippet: "风起")
    let saved = try await client.addBookmark(book: book, mark: mark)
    let first = try #require(saved.first)
    #expect(first.paragraph == 4 && first.title == mark.title)
    let reopened = try await client.bookmarks(book: book)
    #expect(reopened.first?.id == first.id)
    try await client.deleteBookmark(book: book, id: first.id)
    let empty = try await client.bookmarks(book: book)
    #expect(empty.isEmpty)
    if ProcessInfo.processInfo.environment["MYDOUYIN_TEST_YOUTUBE_COVERS"] == "1" {
        let images = ImagePipeline()
        await images.configure(endpoint: endpoint, embedded: true)
        for id in ["LXb3EKWsInQ", "dQw4w9WgXcQ"] {
            let detail = try await client.detail(card: CoreMediaCard(source: "youtube", id: id, title: ""))
            let cover = await images.loadCover(rawURL: detail.card.cover, source: detail.card.source,
                                               mediaID: id, previous: "", maxPixels: 1200)
            let decoded = try #require(cover)
            #expect(decoded.width >= 320)
            print("YouTube thumbnail", id, decoded.width, decoded.height)
        }
    }
    endpoint.token = "wrong"
    let invalid = try CoreClient(endpoint: endpoint, embedded: true)
    do {
        _ = try await invalid.health()
        Issue.record("An invalid token was accepted")
    } catch CoreClientError.server(let status, _) {
        #expect(status == 401)
    }
}
#endif
