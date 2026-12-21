import Foundation
import Testing
@testable import MyDouyinKit

@MainActor
struct BackgroundCleanupTests {
    @Test func cancelledVisitsNeverTrimAfterUploadOrCancelProgress() async {
        var writes = 0
        var trims = 0
        var suspends = 0
        for _ in 0..<20 {
            let (gate, release) = AsyncStream<Void>.makeStream()
            let (started, signal) = AsyncStream<Void>.makeStream()
            let upload = Task {
                for await _ in gate { break }
                if !Task.isCancelled { writes += 1 }
            }
            let oldVisit = AppStore.scheduleBackgroundTrim(
                after: {
                    signal.finish()
                    await upload.value
                }, whileIdle: { true },
                steps: [{ trims += 1 }, { suspends += 1 }]
            )
            for await _ in started {}
            oldVisit.cancel()
            release.finish()
            // The next visit can already be idle when the older upload ends.
            await oldVisit.value
            await upload.value
        }
        #expect(writes == 20)
        #expect(trims == 0)
        #expect(suspends == 0)
    }

    @Test func activityIsRecheckedBetweenEveryStep() async {
        for stopBefore in 0...5 {
            var steps = [Int]()
            let work: [@MainActor () async -> Void] = (0..<5).map { index in
                { @MainActor in
                    steps.append(index)
                    await Task.yield()
                }
            }
            let trim = AppStore.scheduleBackgroundTrim(
                after: { await Task.yield() }, whileIdle: { steps.count < stopBefore }, steps: work
            )
            await trim.value
            #expect(steps == Array(0..<stopBefore))
        }
    }

    @Test func expirationWhileClearingImagesStopsTrimAndSuspend() async {
        var effects: [String] = []
        let old = AppStore.scheduleBackgroundTrim(after: {}, whileIdle: { true }, steps: [
            {
                effects.append("images")
                withUnsafeCurrentTask { $0?.cancel() }
                await Task.yield()
            },
            { effects.append("trim") },
            { effects.append("suspend") }
        ])
        let current = AppStore.scheduleBackgroundTrim(after: { await old.value }, whileIdle: { true },
                                                      steps: [{ effects.append("current") }])
        await current.value
        #expect(effects == ["images", "current"])
    }

    @Test func backgroundEligibilityRejectsEachActiveWorkload() {
        for mask in 0..<16 {
            let idle = VideoPlaybackEngine.shouldTrimResourcesInBackground(
                isPlayingVideo: mask & 1 != 0, isPlayingAudio: mask & 2 != 0,
                isSpeakingTTS: mask & 4 != 0, hasActiveDownloads: mask & 8 != 0
            )
            #expect(idle == (mask == 0))
        }
    }

    @Test func posterWarmupRequiresAnExactStorageReceipt() {
        #expect(PosterWarmResult(status: 200, body: Data("ok".utf8)) == .stored)
        #expect(PosterWarmResult(status: 200, body: Data()) == .failed)
        #expect(PosterWarmResult(status: 202, body: Data("ok".utf8)) == .failed)
        #expect(PosterWarmResult(status: 202, body: Data("refreshing".utf8)) == .refreshing)
        #expect(PosterWarmResult(status: 429, body: Data("quota".utf8)) == .quota)
        #expect(PosterWarmResult(status: 409, body: Data("not-stored".utf8)) == .failed)
    }
}
