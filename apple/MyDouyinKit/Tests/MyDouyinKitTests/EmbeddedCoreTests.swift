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
    let started = ProcessInfo.processInfo.systemUptime
    let info = try #require(MyDouyinCoreStart(directory.path, directory.appendingPathComponent("Cache").path, json))
    defer {
        MyDouyinCoreFreeString(info)
        MyDouyinCoreStop()
    }
    var endpoint = try CoreJSON.decoder().decode(CoreEndpoint.self, from: Data(String(cString: info).utf8))
    #expect(endpoint.error.isEmpty)
    let client = try CoreClient(endpoint: endpoint, embedded: true)
    if ProcessInfo.processInfo.environment["MYDOUYIN_GUEST_SWEEP"] == "1",
       ProcessInfo.processInfo.environment["MYDOUYIN_GUEST_ACTIONS"] == "1" {
        let elapsed = (ProcessInfo.processInfo.systemUptime - started) * 1000
        print("NATIVE\tcore\tstart\tfirst\t\(String(format: "%.2f", elapsed))\t1")
        let statusURL = try #require(URL(string: endpoint.apiBaseUrl + "/api/v1/companion/status"))
        var req = URLRequest(url: statusURL)
        req.setValue("Bearer \(endpoint.token)", forHTTPHeaderField: "Authorization")
        let then = ProcessInfo.processInfo.systemUptime
        let response = try? await CoreClient.embeddedData(for: req)
        let duration = (ProcessInfo.processInfo.systemUptime - then) * 1000
        print("NATIVE\tcore\tcompanion/status\tfirst\t\(String(format: "%.2f", duration))\t\(response?.1 == 200 ? 1 : -1)")
    }
    if ProcessInfo.processInfo.environment["MYDOUYIN_GUEST_SWEEP"] == "1" { await probeGuestCatalog(client) }
    if ProcessInfo.processInfo.environment["MYDOUYIN_HG_FIRST"] == "1" {
        try await probeHongguoFirstPage(client)
    }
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
    if ProcessInfo.processInfo.environment["MYDOUYIN_THUMB_PROBE"] == "1" {
        let images = ImagePipeline(cacheDirectory: directory.appendingPathComponent("NativeCovers"))
        await images.configure(endpoint: endpoint, embedded: true)
        for mode in [AppleMode.bili, .youtube] {
            let live = try await client.recommendations(mode: mode, channel: "home", filter: [:], previewOnly: false)
            let preview = try await client.recommendations(mode: mode, channel: "home", filter: [:], previewOnly: true)
            let local = try #require(preview.items.first { $0.cover.contains("cache=thumb-v1") })
            let card = try #require(live.items.first { $0.id == local.id })
            let first = await images.loadCover(rawURL: card.cover, source: mode.rawValue, mediaID: card.id,
                                               previous: "", maxPixels: 480)
            #expect(first != nil)
            await images.clearMemory()
            let start = ContinuousClock.now
            let cached = await images.loadCover(rawURL: local.cover, source: mode.rawValue, mediaID: card.id,
                                                previous: "", maxPixels: 240)
            let duration = start.duration(to: .now)
            let decoded = try #require(cached)
            #expect(max(decoded.width, decoded.height) <= 240)
            print("thumbnail preview", mode.rawValue, decoded.width, decoded.height, duration)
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

// Exercise the same authenticated event transport and page decoder as the app.
private func probeHongguoFirstPage(_ client: CoreClient) async throws {
    let socket = try client.eventsWebSocket()
    let id = UUID()
    let start = ProcessInfo.processInfo.systemUptime
    let deadline = Task {
        try await Task.sleep(for: .seconds(12))
        socket.cancel(with: .goingAway, reason: nil)
    }
    defer {
        deadline.cancel()
        socket.cancel(with: .goingAway, reason: nil)
    }
    let measureTab = ProcessInfo.processInfo.environment["MYDOUYIN_HG_STAGES"] == "1"
    let observed = Task { () throws -> (CoreFeedPage, Double, String) in
        var initial: (CoreFeedPage, Double, String)?
        while !Task.isCancelled {
            let data: Data
            switch try await socket.receive() {
            case .string(let text): data = Data(text.utf8)
            case .data(let bytes): data = bytes
            @unknown default: continue
            }
            guard let event = try? CoreJSON.decoder().decode(CoreEvent.self, from: data),
                  event.type == "hongguo.preview", event.payload["requestId"]?.stringValue == id.uuidString,
                  event.payload["channel"]?.stringValue == "recommend" else { continue }
            let payload = try CoreJSON.encoder().encode(event.payload)
            let page = try CoreJSON.decoder().decode(CoreFeedPage.self, from: payload)
            let ms = (ProcessInfo.processInfo.systemUptime - start) * 1000
            let stage = event.payload["stage"]?.stringValue ?? ""
            if let initial {
                #expect(stage == "tab" && page.extendsHongguoPreview(initial.0))
                #expect(!page.hasMore && page.nextCursor.isEmpty)
                print("HG_TAB", page.items.count, ms)
                return initial
            }
            if !measureTab || stage == "tab" { return (page, ms, stage) }
            initial = (page, ms, stage)
        }
        throw CancellationError()
    }
    defer { observed.cancel() }
    let page = try await client.recommendations(mode: .hongguo, channel: "recommend", filter: [:],
                                                previewOnly: false, batch: id)
    let finalMS = (ProcessInfo.processInfo.systemUptime - start) * 1000
    let (preview, ms, stage) = try await observed.value
    #expect(ms < finalMS && !preview.items.isEmpty && !preview.hasMore && preview.nextCursor.isEmpty)
    if stage == "catalog" || stage == "home" {
        #expect(page.items.prefix(preview.items.count).map(\.id) == preview.items.map(\.id))
    }
    #expect(Set(page.items.map(\.id)).count == page.items.count)
    print("HG_FIRST", stage, preview.items.count, ms, page.items.count, finalMS)
    if measureTab { #expect(ms < 1000) }
}
#endif
