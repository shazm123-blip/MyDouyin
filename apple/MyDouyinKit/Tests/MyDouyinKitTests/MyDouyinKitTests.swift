import CoreGraphics
import Foundation
import Observation
import Synchronization
import Testing
@testable import MyDouyinKit

@Suite("MyDouyinKit Core & Engine Tests")
struct MyDouyinKitTests {
    @Test func automaticYouTubeFallback() {
        var session = CorePlaySession(source: "youtube", id: "sample")
        session.qualities = ["2160", "1440", "1080", "720"].map { height in
            var quality = CoreQuality()
            quality.id = height
            quality.active = height == "2160"
            return quality
        }
        #expect(session.lowerYouTubeQuality(excluding: []) == "1080")
        #expect(session.lowerYouTubeQuality(excluding: ["1080"]) == "720")
        session.qualities[0].active = false
        session.qualities[3].active = true
        #expect(session.lowerYouTubeQuality(excluding: []) == nil)
    }

    @Test @MainActor func youtubeOfficialResume() async throws {
        let engine = VideoPlaybackEngine()
        let client = try CoreClient(endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1"))
        let session = CorePlaySession(sessionId: "current", source: "youtube", id: "0SXVsOH_HLw",
                                      streamUrl: "http://127.0.0.1:1/")
        await engine.load(session: session, client: client, defaultSpeed: 1, preferBilingualSubtitles: false)
        engine.seek(to: 56)
        #expect(!engine.useYouTubePlayer(sessionID: "previous"))
        #expect(engine.useYouTubePlayer(sessionID: "current"))
        #expect(engine.player.currentItem == nil)
        var reports = 0
        engine.onPeriodicProgress = { reports += 1 }
        engine.youtubePlayerUpdate(sessionID: "current", state: 3, seconds: 0, duration: 824)
        engine.youtubePlayerUpdate(sessionID: "current", state: 1, seconds: 0, duration: 824)
        #expect(engine.currentTimeSec == 56)
        engine.youtubePlayerUpdate(sessionID: "current", state: 1, seconds: 68, duration: 824)
        engine.youtubePlayerUpdate(sessionID: "previous", state: 2, seconds: 15, duration: 824)
        #expect(engine.isPlaying && engine.currentTimeSec == 68)
        engine.youtubePlayerUpdate(sessionID: "current", state: 2, seconds: 69, duration: 824)
        #expect(!engine.isPlaying && engine.currentTimeSec == 69 && reports == 1)
        engine.teardown()
        engine.youtubePlayerUpdate(sessionID: "current", state: 1, seconds: 70, duration: 824)
        #expect(!engine.usingYouTubePlayer && !engine.isPlaying && engine.currentTimeSec == 0)
    }

    @Test @MainActor func youtubeBackwardSeekDoesNotFreezeClock() async throws {
        let engine = VideoPlaybackEngine()
        let client = try CoreClient(endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1"))
        var session = CorePlaySession(sessionId: "yt-seek", source: "youtube", id: "0SXVsOH_HLw",
                                      streamUrl: "http://127.0.0.1:1/")
        session.durationSec = 300
        await engine.load(session: session, client: client, defaultSpeed: 1, preferBilingualSubtitles: false)
        engine.seek(to: 100)
        #expect(engine.currentTimeSec == 100)
        // Simulate backward scrub (100 -> 10): pre-seek ticks are ignored while seeking,
        // and once seek settles, playback at 10.5s is accepted without freezing at 100s.
        engine.seek(to: 10)
        #expect(engine.currentTimeSec == 10)
        #expect(!engine.shouldApplyObservedTime(100.1))
        engine.player.replaceCurrentItem(with: nil)
        engine.seek(to: 10)
        #expect(engine.shouldApplyObservedTime(10.5))
        #expect(VideoPlaybackEngine.preferredForwardBufferDuration(isLive: true) == 0)
        #expect(VideoPlaybackEngine.preferredForwardBufferDuration(isLive: false) == 12)
        engine.teardown()
    }

    @Test func offlinePartsAndDramaTail() throws {
        let name = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: name))
        defer { defaults.removePersistentDomain(forName: name) }
        var session = CorePlaySession(source: "bili", id: "sample")
        session.currentEpisodeIndex = 1
        OfflineProgress.save(session, position: 43, duration: 100, defaults: defaults)
        #expect(OfflineProgress.start(for: session, history: nil, defaults: defaults) == 43)
        var history = session.asCard
        history.episode = 2
        history.progressSec = 10
        history.watchedAt = "2020-01-01T00:00:00Z"
        #expect(OfflineProgress.start(for: session, history: history, defaults: defaults) == 43)
        history.watchedAt = "2099-01-01T00:00:00.123Z"
        #expect(OfflineProgress.start(for: session, history: history, defaults: defaults) == 10)
        session.currentEpisodeIndex = 0
        #expect(OfflineProgress.start(for: session, history: nil, defaults: defaults) == 0)
        #expect(!CorePlaySession.didFinish(source: "hongguo", position: 138, duration: 150))
        #expect(!CorePlaySession.didFinish(source: "hongguo", position: 144, duration: 150))
        #expect(CorePlaySession.didFinish(source: "hongguo", position: 145, duration: 150))
    }

    @Test("Apple profile strictly contains 5 native modes with 0 WebView and 0 plugins")
    func appleProfileConstraints() throws {
        #expect(AppleMode.allCases == [.bili, .youtube, .hongguo, .fanqie, .ximalaya])
        let cfg = CoreStartConfig(deviceId: "test-dev", deviceName: "Mac", appVersion: "1.0.0-macos")
        #expect(cfg.enabledModes == ["bili", "youtube", "hongguo", "fanqie", "ximalaya"])
        #expect(cfg.disableWebView == true)
        #expect(cfg.disablePlugins == true)

        let encoded = try CoreJSON.encoder().encode(cfg)
        let decoded = try CoreJSON.decoder().decode(CoreStartConfig.self, from: encoded)
        #expect(decoded == cfg)
    }

    @Test("Lenient wire models tolerate Go null slices and maps")
    func lenientDecoding() throws {
        let json = """
        {
          "source": "hongguo",
          "id": "hg-1",
          "title": "持械入宋：第一季",
          "extra": {
            "adaptationKind": "season",
            "fanqieBookId": "fq-9988"
          },
          "tags": null
        }
        """
        let card = try CoreJSON.decoder().decode(CoreMediaCard.self, from: Data(json.utf8))
        #expect(card.appleMode == .hongguo)
        #expect(card.isHongguoSameWork == true)
        #expect(card.fanqieOriginalBookID == "fq-9988")

        let recJSON = """
        {"source":"hongguo","id":"hg-2","title":"无关推荐","extra":{"adaptationKind":"recommend"}}
        """
        let recCard = try CoreJSON.decoder().decode(CoreMediaCard.self, from: Data(recJSON.utf8))
        #expect(recCard.isHongguoSameWork == false)
    }

    @Test("SubtitleEngine parses bilingual WebVTT and resolves active cue")
    func bilingualWebVTTParsing() {
        let vtt = """
        WEBVTT

        00:00:01.000 --> 00:00:04.500
        It is pronounced GIF.
        它的发音是 GIF。

        00:00:05.000 --> 00:00:08.000
        Second line
        """
        let engine = SubtitleEngine.parse(vtt)
        #expect(engine.cues.count == 2)
        let active = engine.activeCue(at: 2.5)
        #expect(active?.primaryText == "It is pronounced GIF.")
        #expect(active?.secondaryText == "它的发音是 GIF。")
        #expect(engine.activeCue(at: 4.8) == nil)
    }

    @Test("Danmaku is OFF by default and filters top/bottom/colored when enabled")
    func danmakuDefaultsAndFiltering() {
        let prefs = DanmakuPreferences()
        #expect(prefs.enabled == false)

        let engine = DanmakuEngine(items: [
            CoreDanmakuItem(timeSec: 10.0, text: "普通弹幕", color: "#FFFFFF", mode: 1),
            CoreDanmakuItem(timeSec: 10.5, text: "顶部彩色", color: "#FF0000", mode: 5),
        ])
        #expect(engine.activeFrames(at: 11.0, prefs: prefs, maxLanes: 6).isEmpty)

        var filtered = prefs
        filtered.enabled = true
        filtered.blockTopBottom = true
        let frames = engine.activeFrames(at: 11.0, prefs: filtered, maxLanes: 6)
        #expect(frames.count == 1)
        #expect(frames[0].text == "普通弹幕")
    }

    @Test("CoreTextPaginator splits long chapters cleanly across pages")
    func coreTextPagination() {
        let paragraphs = (1...40).map { "第 \($0) 段测试正文内容，用于验证苹果原生 CoreText 预分页引擎在 iPad 与 Mac 上的准确排版。" }
        let pages = CoreTextPaginator.paginate(
            chapterTitle: "第一章 测试",
            paragraphs: paragraphs,
            pageSize: CGSize(width: 360, height: 540),
            fontSize: 19,
            lineSpacingMultiplier: 1.55,
            paragraphSpacing: 14
        )
        #expect(pages.count >= 2)
        #expect(pages.first?.firstParagraphIndex == 0)
        #expect(pages.last?.paragraphIndices.contains(39) == true)
    }

    @Test("OfflineBookCache stores and lists offline Fanqie chapters")
    func offlineBookCacheRoundtrip() async throws {
        let tmpDir = FileManager.default.temporaryDirectory.appending(path: "MyDouyinKitTest-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: tmpDir) }

        let cache = OfflineBookCache(rootDir: tmpDir)
        let ch = CoreReadChapter(
            bookId: "b-1",
            bookTitle: "凡人修仙传",
            itemId: "c-1",
            title: "第一章 山边小村",
            index: 0,
            total: 100,
            paragraphs: ["第一段", "第二段"]
        )
        let blocked = tmpDir.appending(path: "blocked")
        try Data().write(to: blocked)
        let unwritable = OfflineBookCache(rootDir: blocked)
        #expect(await unwritable.saveChapter(ch) == false)
        #expect(await cache.saveChapter(ch, author: "忘语", cover: "", deferMeta: true))
        let restored = await cache.chapter(bookId: "b-1", itemId: "c-1")
        #expect(restored?.paragraphs == ["第一段", "第二段"])

        let books = await cache.listBooks()
        #expect(books.count == 1)
        #expect(books[0].cachedChapterCount == 1)
        #expect(books[0].bookTitle == "凡人修仙传")
        var second = ch
        second.itemId = "c-2"
        #expect(await cache.saveChapter(second, deferMeta: true))
        let reopened = OfflineBookCache(rootDir: tmpDir)
        #expect(await reopened.listBooks().first?.cachedChapterCount == 2)
    }

    @Test("HandoffCoordinator round-trips watch/read/listen NSUserActivity")
    @MainActor
    func handoffRoundTrip() {
        let activity = NSUserActivity(activityType: HandoffPayload.Kind.watch.rawValue)
        activity.title = "测试视频"
        activity.userInfo = [
            "source": "bili",
            "id": "BV1xx",
            "title": "测试视频",
            "episodeIndex": 2,
            "positionSec": 125,
        ]
        let parsed = HandoffCoordinator.parse(activity)
        #expect(parsed?.kind == .watch)
        #expect(parsed?.source == "bili")
        #expect(parsed?.id == "BV1xx")
        #expect(parsed?.episodeIndex == 2)
        #expect(parsed?.positionSec == 125)
    }

    @Test("CoreClient constructs /api/v1 routes from bare loopback apiBaseUrl")
    func coreClientAPIPrefix() throws {
        let ep = CoreEndpoint(apiBaseUrl: "http://127.0.0.1:41234", token: "secret")
        let client = try CoreClient(endpoint: ep)
        let img = client.imageURL(for: "https://example.com/a.jpg", source: "bili")
        #expect(img?.path == "/api/v1/image")
    }

    @Test("Fanqie official AI audio wire models decode cleanly and default to fanqieOfficial TTS")
    func fanqieOfficialAudioModels() throws {
        let tonesJSON = """
        {
          "bookId": "7123456",
          "defaultToneId": 74,
          "ttsStatus": "ok",
          "tones": [
            {"id": 74, "title": "成熟大叔", "displayName": "成熟大叔音", "badge": "官方AI", "multiTone": true, "gender": 1}
          ]
        }
        """
        let tones = try CoreJSON.decoder().decode(CoreFanqieAudioTones.self, from: Data(tonesJSON.utf8))
        #expect(tones.bookId == "7123456")
        #expect(tones.defaultToneId == 74)
        #expect(tones.tones.count == 1)
        #expect(tones.tones[0].label == "成熟大叔音 · 官方AI")

        let playJSON = """
        {
          "sessionId": "sess-9",
          "bookId": "7123456",
          "itemId": "ch-1",
          "toneId": 74,
          "toneTitle": "成熟大叔",
          "streamUrl": "/api/v1/media/s/1",
          "durationMs": 124000,
          "codec": "mp3"
        }
        """
        let play = try CoreJSON.decoder().decode(CoreFanqieAudioPlay.self, from: Data(playJSON.utf8))
        #expect(play.sessionId == "sess-9")
        #expect(play.toneId == 74)
        #expect(play.durationMs == 124000)

        let legacySettingsJSON = """
        {"fontSize": 22, "paperTheme": "charcoal"}
        """
        let decodedSettings = try CoreJSON.decoder().decode(ReaderSettings.self, from: Data(legacySettingsJSON.utf8))
        #expect(decodedSettings.fontSize == 22)
        #expect(decodedSettings.ttsEngine == .fanqieOfficial)
        #expect(decodedSettings.fanqiePlaybackRate == 1.0)
    }

    @Test func filterEncodingUsesQueryStringAndTokenizedURLProtectsExternalHosts() throws {
        #expect(CoreClient.encodeFilter(["kind": "comic", "sort": "hot"]) == "kind=comic&sort=hot")
        #expect(CoreClient.encodeFilter(["empty": "", "kind": "novel"]) == "kind=novel")
        #expect(CoreClient.encodeFilter([:]) == "")

        let endpoint = CoreEndpoint(apiBaseUrl: "http://127.0.0.1:41234", token: "secret-tok")
        let client = try CoreClient(endpoint: endpoint)
        let local = client.tokenizedURL("/api/v1/media/s/1")
        #expect(local?.absoluteString == "http://127.0.0.1:41234/api/v1/media/s/1?token=secret-tok")
        let external = client.tokenizedURL("https://cdn.example.com/video.mp4?sig=abc")
        #expect(external?.absoluteString == "https://cdn.example.com/video.mp4?sig=abc")
    }

    @Test @MainActor func danmakuSegmentIsZeroBased() {
        let engine = VideoPlaybackEngine()
        #expect(engine.currentDanmakuSegment == 0)
    }

    @Test func downloadItemUsesJobIdAndProxyCoverUnwrapsCleanly() throws {
        let json = """
        {"jobId": "job-ep2", "source": "bili", "id": "BV1xx411c7mD", "episodeIndex": 1, "title": "P2"}
        """
        let item = try CoreJSON.decoder().decode(CoreDownloadItem.self, from: Data(json.utf8))
        #expect(item.id == "job-ep2")
        #expect(item.mediaId == "BV1xx411c7mD")

        let proxy = "http://127.0.0.1:49999/api/v1/image?url=https%3A%2F%2Fcdn.example.com%2Fbook.jpg&source=fanqie&token=old"
        #expect(ImagePipeline.unwrapProxyURL(proxy) == "https://cdn.example.com/book.jpg")
        #expect(ImagePipeline.unwrapProxyURL("https://cdn.example.com/book.jpg") == "https://cdn.example.com/book.jpg")

        let dupToneJSON = """
        {"id": 80, "title": "升级版", "displayName": "多角色 · 升级版", "badge": "多角色"}
        """
        let dupTone = try CoreJSON.decoder().decode(CoreFanqieAudioTone.self, from: Data(dupToneJSON.utf8))
        #expect(dupTone.label == "多角色 · 升级版")

        let report = CoreProgressReport(
            sessionId: "s1",
            source: "hongguo",
            id: "drama-1",
            episodeIndex: 2,
            episodeId: "ep-7003",
            positionSec: 45,
            durationSec: 90,
            card: CoreMediaCard(source: "hongguo", id: "drama-1")
        )
        let encoded = try CoreJSON.encoder().encode(report)
        let text = String(decoding: encoded, as: UTF8.self)
        #expect(text.contains("\"episodeId\":\"ep-7003\""))
    }

    @Test("Hongguo unreleased season cards are flagged as reservationOnly and blocked before playback")
    @MainActor
    func hongguoReservationOnlyGuard() async {
        let unreleasedByBadge = CoreMediaCard(source: "hongguo", id: "hg-s3", title: "守庙结缘3", badge: "待上线")
        let unreleasedBySubtitle = CoreMediaCard(source: "hongguo", id: "hg-s4", title: "守庙结缘4", subtitle: "同系列 · 待上线")
        let unreleasedByExtra = CoreMediaCard(source: "hongguo", id: "hg-s5", title: "守庙结缘5", extra: ["reservationOnly": .bool(true)])
        let releasedSeason = CoreMediaCard(source: "hongguo", id: "hg-s2", title: "守庙结缘2", badge: "第2季", totalEpisodes: 324)

        #expect(unreleasedByBadge.isReservationOnly == true)
        #expect(unreleasedBySubtitle.isReservationOnly == true)
        #expect(unreleasedByExtra.isReservationOnly == true)
        #expect(releasedSeason.isReservationOnly == false)

        let store = AppStore()
        await store.openCardForPlayback(unreleasedByBadge)
        #expect(store.activeVideoSession == nil)
        #expect(store.toastMessage == "这部短剧还未上线")
    }

    @Test("Adaptive player aspect detection distinguishes 16:9 Hongguo anime from 9:16 vertical dramas")
    func adaptiveAspectRatioAndCanvasPolicy() {
        // Real decoded 16:9 presentationSize overrides isVertical=true metadata on Hongguo landscape anime.
        #expect(VideoPlaybackEngine.isPortraitVideo(naturalAspectRatio: 16.0 / 9.0, sessionAspectRatio: 9.0 / 16.0, isVerticalFallback: true) == false)
        // True 9:16 vertical short drama stays portrait.
        #expect(VideoPlaybackEngine.isPortraitVideo(naturalAspectRatio: 9.0 / 16.0, sessionAspectRatio: 0, isVerticalFallback: true) == true)
        // Before first frame, falls back cleanly to sessionAspectRatio / isVertical.
        #expect(VideoPlaybackEngine.isPortraitVideo(naturalAspectRatio: 0, sessionAspectRatio: 0, isVerticalFallback: true) == true)
        #expect(VideoPlaybackEngine.isPortraitVideo(naturalAspectRatio: 0, sessionAspectRatio: 0, isVerticalFallback: false) == false)

        // Wide split canvas excludes iPhone Portrait & iPhone Landscape (height < 540), allows iPad Landscape & macOS.
        #expect(VideoPlaybackEngine.isWideSplitCanvas(width: 402, height: 874) == false)   // iPhone 17 Portrait
        #expect(VideoPlaybackEngine.isWideSplitCanvas(width: 874, height: 402) == false)   // iPhone 17 Landscape
        #expect(VideoPlaybackEngine.isWideSplitCanvas(width: 744, height: 1133) == false)  // iPad mini Portrait
        #expect(VideoPlaybackEngine.isWideSplitCanvas(width: 1133, height: 744) == true)   // iPad mini Landscape
        #expect(VideoPlaybackEngine.isWideSplitCanvas(width: 1180, height: 760) == true)   // macOS window
    }

    @Test("30-episode grouping and episode stepping handle 216-episode dramas and boundary guards")
    func episodeGroupingAndStepping() {
        // 216 episodes -> 8 groups (0..7), last group is 210..<216 (Ep 211..216).
        #expect(VideoPlaybackEngine.episodeGroupIndex(forPosition: 0, totalCount: 216) == 0)
        #expect(VideoPlaybackEngine.episodeGroupIndex(forPosition: 29, totalCount: 216) == 0)
        #expect(VideoPlaybackEngine.episodeGroupIndex(forPosition: 30, totalCount: 216) == 1)
        #expect(VideoPlaybackEngine.episodeGroupIndex(forPosition: 215, totalCount: 216) == 7)
        #expect(VideoPlaybackEngine.episodeGroupIndex(forPosition: 999, totalCount: 216) == 7)

        #expect(VideoPlaybackEngine.episodeGroupSlice(totalCount: 216, groupIndex: 0) == 0..<30)
        #expect(VideoPlaybackEngine.episodeGroupSlice(totalCount: 216, groupIndex: 7) == 210..<216)
        #expect(VideoPlaybackEngine.episodeGroupSlice(totalCount: 216, groupIndex: 99) == 210..<216)
        #expect(VideoPlaybackEngine.episodeGroupSlice(totalCount: 0, groupIndex: 0) == 0..<0)

        // Episode stepping respects bounds cleanly.
        #expect(VideoPlaybackEngine.stepEpisodePosition(currentPos: 0, totalCount: 216, delta: -1) == nil)
        #expect(VideoPlaybackEngine.stepEpisodePosition(currentPos: 0, totalCount: 216, delta: 1) == 1)
        #expect(VideoPlaybackEngine.stepEpisodePosition(currentPos: 215, totalCount: 216, delta: 1) == nil)
        #expect(VideoPlaybackEngine.stepEpisodePosition(currentPos: 215, totalCount: 216, delta: -1) == 214)
        #expect(VideoPlaybackEngine.stepEpisodePosition(currentPos: 0, totalCount: 1, delta: 1) == nil)
    }

    @Test("AppStore togglePlayerSidePane increments nonce for keyboard ⇧⌘B sync")
    @MainActor
    func sidePaneToggleNonce() {
        let store = AppStore()
        let before = store.playerSidePaneToggleNonce
        store.togglePlayerSidePane()
        #expect(store.playerSidePaneToggleNonce == before &+ 1)
    }

    @Test func readerPageTurnsPreserveSavedChoices() throws {
        let decoder = JSONDecoder()
        let defaults = try decoder.decode(ReaderSettings.self, from: Data("{}".utf8))
        #if os(iOS)
        #expect(defaults.pageTurnMode == .curl)
        #else
        #expect(defaults.pageTurnMode == .slide)
        #endif
        for mode in ReaderPageTurnMode.allCases {
            var settings = ReaderSettings()
            settings.pageTurnMode = mode
            let encoded = try JSONEncoder().encode(settings)
            let decoded = try decoder.decode(ReaderSettings.self, from: encoded)
            #expect(decoded.pageTurnMode == mode)
        }
    }

    @Test func youtubeDetailCoverFallback() {
        let id = "LXb3EKWsInQ"
        let listing = "https://i.ytimg.com/vi/LXb3EKWsInQ/hqdefault.jpg"
        let small = "https://i.ytimg.com/vi/LXb3EKWsInQ/mqdefault.jpg"
        #expect(ImagePipeline.coverCandidates("", source: "youtube", mediaID: id, previous: listing) == [listing, small])
        #expect(ImagePipeline.coverCandidates("expired", source: "youtube", mediaID: id, previous: "feed") == ["expired", "feed", listing, small])
        #expect(ImagePipeline.coverCandidates("", source: "youtube", mediaID: "../bad/path", previous: "").isEmpty)
        #expect(ImagePipeline.coverCandidates("", source: "bili", mediaID: id, previous: "").isEmpty)
    }

    @Test("Bilibili global subtitle toggle defaults OFF and decodes legacy preferences safely")
    func biliSubtitlesToggleDefaultsOffAndDecodesLegacy() throws {
        #expect(AppLocalPreferences().biliSubtitlesEnabled == false)
        let legacyLocal = try JSONDecoder().decode(AppLocalPreferences.self, from: Data("{}".utf8))
        #expect(legacyLocal.biliSubtitlesEnabled == false)
        #expect(legacyLocal.youtubeBilingualSubtitles == true)

        var enabledLocal = AppLocalPreferences()
        enabledLocal.biliSubtitlesEnabled = true
        let encoded = try JSONEncoder().encode(enabledLocal)
        let decoded = try JSONDecoder().decode(AppLocalPreferences.self, from: encoded)
        #expect(decoded.biliSubtitlesEnabled == true)

        let legacyCore = try CoreJSON.decoder().decode(CoreSettings.self, from: Data(#"{"subtitles":true}"#.utf8))
        #expect(legacyCore.subtitles == true)
        #expect(legacyCore.biliSubtitles == false)

        let enabledCore = try CoreJSON.decoder().decode(CoreSettings.self, from: Data(#"{"biliSubtitles":true}"#.utf8))
        #expect(enabledCore.biliSubtitles == true)
    }

    @Test("macOS multi-monitor theater window never hides on deactivate and preserves video playback in background")
    @MainActor
    func macMultiMonitorAndVolumePolicies() {
        #expect(VideoPlaybackEngine.macTheaterWindowHidesOnDeactivate() == false)
        #expect(VideoPlaybackEngine.macTheaterShouldCoverMenuBar(appActive: true, windowIsKey: true) == true)
        #expect(VideoPlaybackEngine.macTheaterShouldCoverMenuBar(appActive: false, windowIsKey: true, otherAppActiveOnSameScreen: true) == false)
        #expect(VideoPlaybackEngine.macTheaterShouldCoverMenuBar(appActive: false, windowIsKey: false, otherAppActiveOnSameScreen: false) == true)
        #expect(VideoPlaybackEngine.macTheaterShouldCoverMenuBar(appActive: true, windowIsKey: false) == false)

        #expect(VideoPlaybackEngine.shouldTrimResourcesInBackground(
            isPlayingVideo: true, isPlayingAudio: false, isSpeakingTTS: false, hasActiveDownloads: false
        ) == false)
        #expect(VideoPlaybackEngine.shouldTrimResourcesInBackground(
            isPlayingVideo: false, isPlayingAudio: false, isSpeakingTTS: false, hasActiveDownloads: false
        ) == true)

        let engine = VideoPlaybackEngine()
        engine.setVolume(0.65)
        #expect(abs(engine.volume - 0.65) < 0.001 && !engine.isMuted)
        engine.adjustVolume(by: 0.5)
        #expect(engine.volume == 1.0)
        engine.toggleMute()
        #expect(engine.isMuted && engine.player.isMuted)
        engine.adjustVolume(by: 0.25)
        #expect(!engine.isMuted && abs(engine.volume - 0.25) < 0.001)
        engine.teardown(keepSessionMetadata: true)
        #expect(abs(engine.player.volume - 0.25) < 0.001)
    }

    @Test("FeedChannelState isolates @Observable invalidation per channel and ignores toast/other-platform writes")
    @MainActor
    func feedChannelStateObservationIsolation() {
        let store = AppStore()
        let biliKey = store.feedKey(mode: .bili, channel: "recommend")
        let hongguoKey = store.feedKey(mode: .hongguo, channel: "discover")

        let biliState = store.feedState(for: biliKey)
        let hongguoState = store.feedState(for: hongguoKey)
        #expect(store.feedState(for: biliKey) === biliState)
        #expect(biliState !== hongguoState)

        let biliInvalidated = Atomic<Bool>(false)
        withObservationTracking {
            _ = biliState.displayPage
            _ = biliState.isLoading
            _ = biliState.browseError
            _ = biliState.loadMoreError
            _ = biliState.filters
            _ = biliState.filterGroups
            _ = biliState.visit
            _ = biliState.pausedForDuplicates
        } onChange: {
            biliInvalidated.store(true, ordering: .releasing)
        }

        // Mutating another platform's feed state or showing a toast must NOT invalidate biliState.
        store.enterFeed(mode: .hongguo, channel: "discover")
        store.showToast("Toast message")
        #expect(biliInvalidated.load(ordering: .acquiring) == false)
        #expect(hongguoState.visit != nil)
        #expect(store.feedVisits[hongguoKey] == hongguoState.visit)

        // Mutating biliState itself DOES invalidate its observer.
        store.enterFeed(mode: .bili, channel: "recommend")
        #expect(biliInvalidated.load(ordering: .acquiring) == true)
        #expect(biliState.visit != nil)
        #expect(store.feedVisits[biliKey] == biliState.visit)
    }
}
