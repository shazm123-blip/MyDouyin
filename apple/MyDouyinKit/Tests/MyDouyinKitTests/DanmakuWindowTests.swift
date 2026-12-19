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
}
