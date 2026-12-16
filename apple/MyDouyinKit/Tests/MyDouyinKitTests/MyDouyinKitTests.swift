import CoreGraphics
import Foundation
import Testing
@testable import MyDouyinKit

@Suite("MyDouyinKit Core & Engine Tests")
struct MyDouyinKitTests {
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
    func offlineBookCacheRoundtrip() async {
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
        await cache.saveChapter(ch, author: "忘语", cover: "")
        let restored = await cache.chapter(bookId: "b-1", itemId: "c-1")
        #expect(restored?.paragraphs == ["第一段", "第二段"])

        let books = await cache.listBooks()
        #expect(books.count == 1)
        #expect(books[0].cachedChapterCount == 1)
        #expect(books[0].bookTitle == "凡人修仙传")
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
}
