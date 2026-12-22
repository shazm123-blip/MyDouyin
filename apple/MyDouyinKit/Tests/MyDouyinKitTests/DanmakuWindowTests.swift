import Testing
@testable import MyDouyinKit

struct DanmakuWindowTests {
    private func item(_ time: Double, _ text: String) -> CoreDanmakuItem {
        CoreDanmakuItem(timeSec: time, text: text, color: "#123456", mode: 1)
    }

    @Test func twoHoursStayBoundedAndRewindCanReload() {
        var engine = DanmakuEngine()
        for segment in 0..<20 {
            let start = Double(segment * 360)
            engine.append((0..<1000).reversed().map { item(start + Double($0) / 10, "row-\($0)") })
            #expect(engine.items.count <= 3000)
        }
        var prefs = DanmakuPreferences()
        prefs.enabled = true
        #expect(engine.activeFrames(at: 1, prefs: prefs, maxLanes: 8).isEmpty)
        engine.append([item(1, "reloaded")])
        let frames = engine.activeFrames(at: 1, prefs: prefs, maxLanes: 8)
        #expect(frames.map(\.text) == ["reloaded"])
        #expect(frames.first?.colorHex == 0x123456)
    }

    @Test func segmentBoundaryKeepsTailAndSortsNewRows() {
        var prefs = DanmakuPreferences()
        prefs.enabled = true
        var engine = DanmakuEngine(items: [item(359, "tail")])
        engine.append([item(361, "second"), item(360, "first")])
        #expect(engine.activeFrames(at: 361, prefs: prefs, maxLanes: 8).map(\.text) == ["tail", "first", "second"])
        #expect(engine.activeFrames(at: 368, prefs: prefs, maxLanes: 8).map(\.text) == ["first", "second"])
    }

    @MainActor @Test func seekingEvictsOldPagesAndEmptyResultsAreCached() async {
        let engine = VideoPlaybackEngine()
        var requests: [Int] = []
        for index in [0, 1, 2, 1, 2, 19, 0, 19, 0] {
            engine.seek(to: Double(index * 360))
            await engine.loadDanmakuSegment { i in
                requests.append(i)
                return i == 1 ? [] : [item(Double(i * 360), "new")]
            }
            #expect(engine.danmakuEngine.contains(index))
            #expect(engine.danmakuEngine.items.allSatisfy { abs(Int($0.timeSec / 360) - index) <= 1 })
        }
        #expect(requests == [0, 1, 2, 19, 0, 19, 0])
        engine.teardown()
        #expect(!engine.danmakuEngine.contains(0))
    }

    @MainActor @Test func failedRequestsRetryAndStaleResponsesCannotReplaceNewSession() async {
        let engine = VideoPlaybackEngine()
        await engine.loadDanmakuSegment { _ in throw CancellationError() }
        #expect(!engine.danmakuEngine.contains(0))
        await engine.loadDanmakuSegment { _ in
            await engine.loadDanmakuSegment { _ in
                Issue.record("Duplicate in-flight request")
                return []
            }
            engine.teardown()
            await engine.loadDanmakuSegment { _ in [item(0, "new")] }
            return [item(0, "old")]
        }
        #expect(engine.danmakuEngine.items.map(\.text) == ["new"])
        engine.teardown()
    }

    @MainActor @Test func isEmptyTracksEmptySegmentsInstallEvictionAndTeardown() async {
        var danmaku = DanmakuEngine()
        #expect(danmaku.isEmpty)

        // Caching an empty segment must keep isEmpty == true so LiveDanmakuLayer stays idle.
        danmaku.install(DanmakuEngine.Segment([]), at: 0)
        #expect(danmaku.contains(0))
        #expect(danmaku.isEmpty)

        // Installing a non-empty segment flips isEmpty -> false.
        danmaku.install(DanmakuEngine.Segment([item(12, "hello")]), at: 0)
        #expect(!danmaku.isEmpty)

        // Evicting that segment by retaining around a distant index flips isEmpty back to true.
        danmaku.retain(around: 10)
        #expect(danmaku.isEmpty)

        // Replacing a non-empty segment with an empty segment flips isEmpty back to true.
        danmaku.append([item(3600, "later")])
        #expect(!danmaku.isEmpty)
        danmaku.install(DanmakuEngine.Segment([]), at: DanmakuEngine.segmentIndex(at: 3600))
        #expect(danmaku.isEmpty)

        // Full VideoPlaybackEngine lifecycle: empty fetch stays empty, non-empty flips false, teardown resets true.
        let player = VideoPlaybackEngine()
        #expect(player.danmakuEngine.isEmpty)
        await player.loadDanmakuSegment { _ in [] }
        #expect(player.danmakuEngine.contains(0))
        #expect(player.danmakuEngine.isEmpty)

        player.seek(to: 360)
        await player.loadDanmakuSegment { _ in [item(365, "active")] }
        #expect(!player.danmakuEngine.isEmpty)

        player.teardown()
        #expect(player.danmakuEngine.isEmpty)
    }

    @Test func activeFramesCheckAndNextEventTimeSkipEmptyGapsAndRespectFilters() {
        var engine = DanmakuEngine()
        let v0 = engine.version
        engine.append([
            CoreDanmakuItem(timeSec: 10, text: "scroll", color: "#FFFFFF", mode: 1),
            CoreDanmakuItem(timeSec: 40, text: "pinned", color: "#FF0000", mode: 5),
            CoreDanmakuItem(timeSec: 70, text: "colored", color: "#00FF00", mode: 1),
            CoreDanmakuItem(timeSec: 120, text: "white-later", color: "#FFFFFF", mode: 1),
        ])
        #expect(engine.version != v0)

        var prefs = DanmakuPreferences()
        prefs.enabled = true
        prefs.speedMultiplier = 1.0 // scrollDuration = 8s

        // Before first danmaku: empty gap, next event at 10s.
        #expect(!engine.hasActiveFrames(at: 2, prefs: prefs))
        #expect(engine.nextEventTime(after: 2, prefs: prefs) == 10)

        // During first danmaku window [10, 18]: active.
        #expect(engine.hasActiveFrames(at: 14, prefs: prefs))

        // Between 18s and 40s: empty gap, next event at 40s.
        #expect(!engine.hasActiveFrames(at: 25, prefs: prefs))
        #expect(engine.nextEventTime(after: 25, prefs: prefs) == 40)

        // Blocking pinned & colored skips both 40s and 70s, landing on 120s.
        prefs.blockTopBottom = true
        prefs.blockColored = true
        #expect(!engine.hasActiveFrames(at: 41, prefs: prefs))
        #expect(engine.nextEventTime(after: 25, prefs: prefs) == 120)
        #expect(engine.nextEventTime(after: 120, prefs: prefs) == nil)
    }
}
