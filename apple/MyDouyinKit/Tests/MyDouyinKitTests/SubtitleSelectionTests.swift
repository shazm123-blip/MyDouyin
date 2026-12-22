import Foundation
import Testing
@testable import MyDouyinKit

private final class SubtitleProtocol: URLProtocol, @unchecked Sendable {
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let url = request.url!
        let track = url.lastPathComponent
        let response = HTTPURLResponse(url: url, statusCode: track == "broken" ? 503 : 200,
                                       httpVersion: nil, headerFields: nil)!
        let body = track == "invalid" ? "not a subtitle" : "WEBVTT\n\n00:00.000 --> 00:05.000\n\(track)"
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}

@Suite(.serialized)
@MainActor
struct SubtitleSelectionTests {
    private func track(_ id: String) -> CoreSubtitle {
        var sub = CoreSubtitle()
        sub.id = id
        sub.label = id
        sub.url = "/subtitles/\(id)"
        return sub
    }

    private func makeClient() throws -> CoreClient {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [SubtitleProtocol.self]
        return try CoreClient(endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1"), configuration: config)
    }

    private func load(_ engine: VideoPlaybackEngine, _ client: CoreClient, _ id: String = "first") async {
        var session = CorePlaySession(sessionId: id, source: "bili", id: id, streamUrl: "http://127.0.0.1:1/")
        session.subtitles = ["A", "B", "broken", "invalid"].map(track)
        await engine.load(session: session, client: client, defaultSpeed: 1, preferBilingualSubtitles: false)
    }

    @Test func failedSwitchRetainsAppliedTrackAndCue() async throws {
        let engine = VideoPlaybackEngine()
        defer { engine.teardown() }
        let client = try makeClient()
        await load(engine, client)
        #expect(engine.selectedSubtitleID.isEmpty)
        await engine.selectSubtitle(track("A"), client: client)
        #expect(engine.activeSubtitle?.primaryText == "A")
        for id in ["broken", "invalid"] {
            await engine.selectSubtitle(track(id), client: client)
            #expect(engine.pendingSubtitleID == nil)
            #expect(engine.subtitleErrorMessage?.contains(id) == true)
            #expect(engine.selectedSubtitleID == "A")
            #expect(engine.activeSubtitle?.primaryText == "A")
        }
        await engine.selectSubtitle(nil, client: client)
        #expect(engine.subtitleErrorMessage == nil)
        #expect(engine.selectedSubtitleID.isEmpty)
        #expect(engine.activeSubtitle == nil)
    }

    @Test func newEpisodeAndTeardownClearSelection() async throws {
        let engine = VideoPlaybackEngine()
        defer { engine.teardown() }
        let client = try makeClient()
        await load(engine, client)
        await engine.selectSubtitle(track("A"), client: client)
        await load(engine, client, "second")
        #expect(engine.selectedSubtitleID.isEmpty)
        #expect(engine.activeSubtitle == nil)
        await engine.selectSubtitle(track("B"), client: client)
        engine.teardown(keepSessionMetadata: true)
        #expect(engine.selectedSubtitleID.isEmpty)
        #expect(engine.activeSubtitle == nil)
    }

    @Test func slowSwitchCannotOverwriteNewerChoiceEvenWithSameID() async throws {
        let engine = VideoPlaybackEngine()
        defer { engine.teardown() }
        let client = try makeClient()
        await load(engine, client)
        await engine.selectSubtitle(track("A"), client: client)
        let gate = AsyncStream<Void>.makeStream()
        let started = AsyncStream<Void>.makeStream()
        let old = try #require(engine.startSubtitleRequest(track("B")) {
            started.continuation.finish()
            for await _ in gate.stream {}
            return "00:00.000 --> 00:05.000\nlate"
        })
        for await _ in started.stream {}
        #expect(engine.pendingSubtitleID == "B")
        #expect(engine.selectedSubtitleID == "A")
        #expect(engine.activeSubtitle?.primaryText == "A")
        await engine.selectSubtitle(track("B"), client: client)
        gate.continuation.finish()
        await old.value
        #expect(old.isCancelled)
        #expect(engine.pendingSubtitleID == nil)
        #expect(engine.selectedSubtitleID == "B")
        #expect(engine.activeSubtitle?.primaryText == "B")
        #expect(engine.subtitleErrorMessage == nil)
    }

    @Test func closeOrResetInvalidatesPendingFailure() async throws {
        let engine = VideoPlaybackEngine()
        defer { engine.teardown() }
        let client = try makeClient()
        for reset in [false, true] {
            await load(engine, client)
            await engine.selectSubtitle(track("A"), client: client)
            let old = try #require(engine.startSubtitleRequest(track("B")) {
                throw URLError(.timedOut)
            })
            if reset {
                engine.teardown(keepSessionMetadata: true)
            } else {
                await engine.selectSubtitle(nil, client: client)
            }
            await old.value
            #expect(old.isCancelled)
            #expect(engine.pendingSubtitleID == nil)
            #expect(engine.selectedSubtitleID.isEmpty)
            #expect(engine.activeSubtitle == nil)
            #expect(engine.subtitleErrorMessage == nil)
        }
    }

    @Test func automaticBilingualSelectionAndAudioTranscriptUseValidCues() async throws {
        let client = try makeClient()
        var session = CorePlaySession(sessionId: "auto", source: "bili", id: "video", streamUrl: "http://127.0.0.1:1/")
        var bilingual = track("B")
        bilingual.bilingual = true
        session.subtitles = [track("A"), bilingual]
        let engine = VideoPlaybackEngine()
        defer { engine.teardown() }
        await engine.load(session: session, client: client, defaultSpeed: 1,
                          preferBilingualSubtitles: true, enableBiliSubtitles: true)
        #expect(engine.selectedSubtitleID == "B")
        #expect(engine.activeSubtitle?.primaryText == "B")
        let audio = AudioPlaybackEngine()
        defer { audio.stop() }
        await audio.load(session: session, client: client, albumRule: AlbumAudioRule())
        #expect(audio.transcriptCues.map(\.primaryText) == ["A"])
    }

    @Test func youtubeSubtitlesRespectGlobalToggleAndAllowManualSelection() async throws {
        let client = try makeClient()
        var session = CorePlaySession(sessionId: "yt-off", source: "youtube", id: "dQw4w9WgXcQ", streamUrl: "http://127.0.0.1:1/")
        var bilingual = track("zh-en")
        bilingual.bilingual = true
        session.subtitles = [track("en"), bilingual]

        let engine = VideoPlaybackEngine()
        defer { engine.teardown() }

        // Turning off YouTube subtitles in Settings must not auto-load any subtitle track.
        await engine.load(session: session, client: client, defaultSpeed: 1, preferBilingualSubtitles: false)
        #expect(engine.selectedSubtitleID.isEmpty)
        #expect(engine.activeSubtitle == nil)

        // Manual subtitle selection remains available when default subtitles are off.
        await engine.selectSubtitle(bilingual, client: client)
        #expect(engine.selectedSubtitleID == "zh-en")
        #expect(engine.activeSubtitle?.primaryText == "zh-en")

        // Turning YouTube subtitles back on auto-selects the bilingual track.
        session.sessionId = "yt-on"
        await engine.load(session: session, client: client, defaultSpeed: 1, preferBilingualSubtitles: true)
        #expect(engine.selectedSubtitleID == "zh-en")
        #expect(engine.activeSubtitle?.primaryText == "zh-en")
    }

    private nonisolated static func longSubtitle() -> String {
        #expect(!Thread.isMainThread)
        let cues = (0..<7_200).reversed().map { n in
            "\(n)\n\(n / 60):\(n % 60),000 --> \(n / 60):\(n % 60),900\nline \(n)"
        }
        return (["00:00,000 --> 00:NaN\nbad", "00:10,000 --> 00:05,000\nbackwards"] + cues)
            .joined(separator: "\n\n")
    }

    @Test func longSubtitleUsesPlaybackPositionAtCommit() async throws {
        let client = try makeClient()
        let engine = VideoPlaybackEngine()
        defer { engine.teardown() }
        await load(engine, client)
        let task = try #require(engine.startSubtitleRequest(track("A")) {
            Self.longSubtitle()
        })
        engine.seek(to: 7_199)
        await task.value
        #expect(engine.activeSubtitle?.primaryText == "line 7199")
        #expect(engine.activeSubtitle?.id == 0)
        engine.seek(to: 0)
        #expect(engine.activeSubtitle?.primaryText == "line 0")
    }
}
