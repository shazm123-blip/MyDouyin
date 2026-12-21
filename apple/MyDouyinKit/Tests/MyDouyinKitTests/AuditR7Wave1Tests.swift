import Foundation
import MyDouyinActivityShared
import Synchronization
import Testing
@testable import MyDouyinKit

private final class RecordingLoopbackProtocol: URLProtocol, @unchecked Sendable {
    private static let recordedLock = Mutex<[(method: String, path: String, auth: String)]>([])

    static func reset() {
        recordedLock.withLock { $0.removeAll() }
    }

    static func recordedRequests() -> [(method: String, path: String, auth: String)] {
        recordedLock.withLock { $0 }
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let method = request.httpMethod ?? "GET"
        let path = request.url?.path ?? ""
        let auth = request.value(forHTTPHeaderField: "Authorization") ?? ""
        Self.recordedLock.withLock {
            $0.append((method: method, path: path, auth: auth))
        }
        guard let url = request.url,
              let response = HTTPURLResponse(url: url, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"]) else {
            client?.urlProtocol(self, didFailWithError: URLError(.badServerResponse))
            return
        }
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(#"{"ok":true}"#.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}

private func r7Luminance(_ hex: UInt32) -> Double {
    func linear(_ c: UInt32) -> Double {
        let v = Double(c) / 255.0
        return v <= 0.04045 ? v / 12.92 : pow((v + 0.055) / 1.055, 2.4)
    }
    return 0.2126 * linear((hex >> 16) & 0xFF)
        + 0.7152 * linear((hex >> 8) & 0xFF)
        + 0.0722 * linear(hex & 0xFF)
}

private func r7Blend(fg: UInt32, alpha: Double, bg: UInt32) -> UInt32 {
    func ch(_ c: UInt32, _ shift: UInt32) -> Double { Double((c >> shift) & 0xFF) }
    let r = UInt32(round(ch(fg, 16) * alpha + ch(bg, 16) * (1 - alpha)))
    let g = UInt32(round(ch(fg, 8) * alpha + ch(bg, 8) * (1 - alpha)))
    let b = UInt32(round(ch(fg, 0) * alpha + ch(bg, 0) * (1 - alpha)))
    return (r << 16) | (g << 8) | b
}

private func r7Contrast(_ a: UInt32, _ b: UInt32) -> Double {
    let la = r7Luminance(a)
    let lb = r7Luminance(b)
    return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

struct AuditR7Wave1Tests {
    @Test func coreClientSeparatesLocalFastPathsFromRemoteSlowPaths() throws {
        func makeRequest(_ method: String, _ urlString: String) throws -> URLRequest {
            var req = URLRequest(url: try #require(URL(string: urlString)))
            req.httpMethod = method
            return req
        }

        let localRequests: [(String, String)] = [
            ("GET", "http://127.0.0.1:42100/api/v1/health"),
            ("GET", "http://127.0.0.1:42100/api/v1/modes"),
            ("GET", "http://127.0.0.1:42100/api/v1/hub/history?limit=60"),
            ("DELETE", "http://127.0.0.1:42100/api/v1/hub/history?source=bili&id=BV1xx411c7mD"),
            ("GET", "http://127.0.0.1:42100/api/v1/settings"),
            ("PUT", "http://127.0.0.1:42100/api/v1/settings"),
            ("GET", "http://127.0.0.1:42100/api/v1/webdav"),
            ("GET", "http://127.0.0.1:42100/api/v1/cache/usage"),
            ("DELETE", "http://127.0.0.1:42100/api/v1/cache?scope=all"),
            ("GET", "http://127.0.0.1:42100/api/v1/downloads"),
            ("GET", "http://127.0.0.1:42100/api/v1/auth/status"),
            ("GET", "http://127.0.0.1:42100/api/v1/auth/bili/accounts"),
            ("GET", "http://127.0.0.1:42100/api/v1/fanqie/bookmarks?book=123"),
            ("POST", "http://127.0.0.1:42100/api/v1/fanqie/bookmarks?book=123"),
            ("DELETE", "http://127.0.0.1:42100/api/v1/fanqie/bookmarks?book=123&id=bm1"),
            ("POST", "http://127.0.0.1:42100/api/v1/fanqie/progress"),
            ("DELETE", "http://127.0.0.1:42100/api/v1/search/recent"),
            ("DELETE", "http://127.0.0.1:42100/api/v1/play/session-123"),
            ("GET", "http://127.0.0.1:42100/api/v1/modes/bili/feed?channel=home&preview=read&cache=display"),
            ("GET", "http://127.0.0.1:42100/api/v1/modes/hongguo/feed?channel=discover&preview=read"),
        ]
        for (method, url) in localRequests {
            #expect(CoreClient.isLocalFastPath(try makeRequest(method, url)), "Expected local fast path for \(method) \(url)")
        }

        let remoteRequests: [(String, String)] = [
            ("POST", "http://127.0.0.1:42100/api/v1/play"),
            ("GET", "http://127.0.0.1:42100/api/v1/modes/bili/feed?channel=home&cache=prefer"),
            ("GET", "http://127.0.0.1:42100/api/v1/modes/bili/feed?channel=home&preview=save"),
            ("GET", "http://127.0.0.1:42100/api/v1/modes/fanqie/feed?channel=discover&preview=public"),
            ("GET", "http://127.0.0.1:42100/api/v1/modes/bili/detail?id=BV1xx411c7mD"),
            ("GET", "http://127.0.0.1:42100/api/v1/search?q=test&mode=all"),
            ("GET", "http://127.0.0.1:42100/api/v1/fanqie/chapter?book=123&item=456"),
            ("POST", "http://127.0.0.1:42100/api/v1/webdav/upload"),
            ("POST", "http://127.0.0.1:42100/api/v1/webdav/restore"),
            ("POST", "http://127.0.0.1:42100/api/v1/webdav/test"),
            ("POST", "http://127.0.0.1:42100/api/v1/downloads"),
            ("POST", "http://127.0.0.1:42100/api/v1/auth/bili/qr/start"),
        ]
        for (method, url) in remoteRequests {
            #expect(!CoreClient.isLocalFastPath(try makeRequest(method, url)), "Expected remote slow path for \(method) \(url)")
        }
    }

    @Test func cancelledPlayClosesLateReturnedSessionImmediately() async throws {
        RecordingLoopbackProtocol.reset()
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [RecordingLoopbackProtocol.self]
        let client = try CoreClient(
            endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1:42999", token: "tok-cancel-test"),
            configuration: config,
            embedded: false
        )
        defer { client.invalidate() }

        let started = AsyncStream<Void>.makeStream()
        let releaseLateResponse = AsyncStream<Void>.makeStream()

        let playTask = Task<CorePlaySession, Error> {
            try await client.play(request: CorePlayRequest(source: "bili", id: "BV1xx411c7mD")) { _ in
                started.continuation.yield()
                started.continuation.finish()
                for await _ in releaseLateResponse.stream { break }
                // Simulate a late-arriving 200 play response after Swift Task cancellation.
                return Data(#"{"sessionId":"sess-late-42","source":"bili","id":"BV1xx411c7mD","title":"Late","danmaku":{}}"#.utf8)
            }
        }

        for await _ in started.stream { break }
        playTask.cancel()
        releaseLateResponse.continuation.yield()
        releaseLateResponse.continuation.finish()

        await #expect(throws: CancellationError.self) {
            _ = try await playTask.value
        }

        // Wait briefly for the detached cleanup request to hit RecordingLoopbackProtocol.
        var closed = false
        for _ in 0..<50 {
            if RecordingLoopbackProtocol.recordedRequests().contains(where: {
                $0.method == "DELETE" && $0.path == "/api/v1/play/sess-late-42" && $0.auth == "Bearer tok-cancel-test"
            }) {
                closed = true
                break
            }
            try await Task.sleep(for: .milliseconds(20))
        }
        #expect(closed, "Expected cancelled play() to asynchronously DELETE /api/v1/play/sess-late-42")

        // A pre-cancelled task must throw CancellationError before invoking transport.
        let invoked = Atomic<Bool>(false)
        let preCancelled = Task<CorePlaySession, Error> {
            try await withTaskCancellationHandler {
                while !Task.isCancelled { try await Task.sleep(for: .milliseconds(1)) }
                return try await client.play(request: CorePlayRequest(source: "bili", id: "BV1xx411c7mD")) { _ in
                    invoked.store(true, ordering: .releasing)
                    return Data()
                }
            } onCancel: {}
        }
        preCancelled.cancel()
        await #expect(throws: CancellationError.self) {
            _ = try await preCancelled.value
        }
        let wasInvoked = invoked.load(ordering: .acquiring)
        #expect(!wasInvoked)
    }

    @Test func darkModeAccentsAndTintedPillsOn2C2C2EMeetWCAGAA() {
        for mode in AppleMode.allCases {
            let fg = mode.darkAccentHex
            let bg2C: UInt32 = 0x2C2C2E
            let tint14 = r7Blend(fg: fg, alpha: 0.14, bg: bg2C)
            let tint16 = r7Blend(fg: fg, alpha: 0.16, bg: bg2C)

            #expect(r7Contrast(fg, bg2C) >= 4.7, "\(mode) dark on #2C2C2E < 4.7")
            #expect(r7Contrast(fg, tint14) >= 4.7, "\(mode) dark on 14% #2C2C2E pill < 4.7")
            #expect(r7Contrast(fg, tint16) >= 4.7, "\(mode) dark on 16% #2C2C2E pill < 4.7")
            #expect(r7Contrast(mode.onAccentHex(isDark: true), fg) >= 4.5, "\(mode) onAccent dark < 4.5")

            let lightMapped = ActivityColorMath.accessibleHex(darkHex: fg, isDark: false)
            #expect(r7Contrast(lightMapped, 0xFFFFFF) >= 4.5, "\(mode) Live Activity light mapping < 4.5")
        }

        let accentDark: UInt32 = 0x5EB6FF
        let accentDarkHC: UInt32 = 0x80C9FF
        #expect(r7Contrast(accentDark, r7Blend(fg: accentDark, alpha: 0.16, bg: 0x2C2C2E)) >= 4.7)
        #expect(r7Contrast(accentDarkHC, r7Blend(fg: accentDarkHC, alpha: 0.16, bg: 0x2C2C2E)) >= 5.0)
        #expect(r7Contrast(0x121214, accentDark) >= 4.5)
        let accentLightMapped = ActivityColorMath.accessibleHex(darkHex: accentDark, isDark: false)
        #expect(r7Contrast(accentLightMapped, 0xFFFFFF) >= 4.5)
    }

    @MainActor @Test func openActiveTTSReaderAndAudioDeepLinkReturnToFanqieReader() async {
        let suiteName = "AuditR7Wave1Tests.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName) ?? .standard
        defer { UserDefaults.standard.removePersistentDomain(forName: suiteName) }

        let store = AppStore(preferenceDefaults: defaults)
        store.preferences.reader.ttsEngine = .appleSystem
        defer { store.ttsEngine.stop() }

        // Idle state must not open a reader card.
        #expect(!store.openActiveTTSReader())
        #expect(store.activeReaderCard == nil)

        // Start TTS with full chapter metadata, then dismiss the reader overlay.
        let chapter = CoreReadChapter(
            bookId: "book-77",
            bookTitle: "诡秘之主",
            itemId: "chap-12",
            title: "第十二章 占卜俱乐部",
            index: 11,
            total: 100,
            paragraphs: ["测试朗读段落一。"]
        )
        store.startFanqieTTS(bookID: "book-77", chapter: chapter, fromParagraph: 0)
        #expect(store.ttsEngine.isSpeaking)
        #expect(store.activeTTSBookTitle == "诡秘之主")
        store.activeReaderCard = nil
        store.activeReaderInitialItemID = ""

        // Direct openActiveTTSReader() reopens the reader directly on the speaking chapter.
        #expect(store.openActiveTTSReader())
        #expect(store.activeReaderCard?.source == AppleMode.fanqie.rawValue)
        #expect(store.activeReaderCard?.id == "book-77")
        #expect(store.activeReaderCard?.title == "诡秘之主")
        #expect(store.activeReaderInitialItemID == "chap-12")

        // Deep link mydouyin://audio/open from Live Activity reopens the reader when TTS is speaking.
        store.activeReaderCard = nil
        store.activeReaderInitialItemID = ""
        await store.handleDeepLink(URL(string: "mydouyin://audio/open")!)
        #expect(store.activeReaderCard?.id == "book-77")
        #expect(store.activeReaderCard?.title == "诡秘之主")
        #expect(store.activeReaderInitialItemID == "chap-12")

        // Deep link mydouyin://audio/toggle pauses/resumes TTS.
        let wasPaused = store.ttsEngine.isPaused
        await store.handleDeepLink(URL(string: "mydouyin://audio/toggle")!)
        #expect(store.ttsEngine.isPaused != wasPaused)

        // Fallback title from activeReaderCard survives reader dismissal when chapter.bookTitle is empty.
        store.activeReaderCard = CoreMediaCard(source: AppleMode.fanqie.rawValue, id: "book-88", title: "星辰变")
        let untitledChapter = CoreReadChapter(
            bookId: "book-88",
            bookTitle: "",
            itemId: "chap-3",
            title: "第三章",
            paragraphs: ["段落正文。"]
        )
        store.startFanqieTTS(bookID: "book-88", chapter: untitledChapter, fromParagraph: 0)
        store.activeReaderCard = nil
        store.activeReaderInitialItemID = ""
        #expect(store.openActiveTTSReader())
        #expect(store.activeReaderCard?.id == "book-88")
        #expect(store.activeReaderCard?.title == "星辰变")
        #expect(store.activeReaderInitialItemID == "chap-3")
    }
}
