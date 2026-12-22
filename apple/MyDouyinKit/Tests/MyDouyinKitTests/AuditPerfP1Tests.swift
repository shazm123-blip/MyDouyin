import Testing
@testable import MyDouyinKit

struct AuditPerfP1Tests {
    @MainActor @Test func audioPlaybackEngineThrottlesObserverWhenTimelineCollapsed() {
        let engine = AudioPlaybackEngine()
        defer { engine.stop() }

        #expect(AudioPlaybackEngine.foregroundObserverInterval(timelineVisible: false, hasTranscript: false) == 2.0)
        #expect(AudioPlaybackEngine.foregroundObserverInterval(timelineVisible: true, hasTranscript: false) == 0.5)
        #expect(AudioPlaybackEngine.foregroundObserverInterval(timelineVisible: false, hasTranscript: true) == 0.5)

        // Starts collapsed with no transcript -> 2.0s cadence.
        #expect(engine.activeObserverIntervalSec == 2.0)

        // Expanding player timeline raises cadence to 0.5s.
        engine.setTimelineVisible(true)
        #expect(engine.activeObserverIntervalSec == 0.5)

        // Collapsing drops back to 2.0s.
        engine.setTimelineVisible(false)
        #expect(engine.activeObserverIntervalSec == 2.0)

        // Background removes periodic observer completely.
        engine.setBackgroundMode(true)
        #expect(engine.activeObserverIntervalSec == 0)

        // Foreground restores collapsed 2.0s observer.
        engine.setBackgroundMode(false)
        #expect(engine.activeObserverIntervalSec == 2.0)
    }

    @Test func dualEngineTTSSkipsDuplicateDownloadAlignmentForLargeOrUnknownChapters() {
        // Large (>4 MiB) or unknown-size streaming chapter must NOT download a second time for alignment.
        #expect(!DualEngineTTS.shouldRunAudioAlignment(
            hasDenseExact: false,
            spokenParaCount: 10,
            predownloaded: false,
            sizeBytes: 6 * 1024 * 1024,
            lowPowerMode: false
        ))
        #expect(!DualEngineTTS.shouldRunAudioAlignment(
            hasDenseExact: false,
            spokenParaCount: 10,
            predownloaded: false,
            sizeBytes: 0,
            lowPowerMode: false
        ))
        // Compact predownloaded chapter still runs alignment in normal power mode.
        #expect(DualEngineTTS.shouldRunAudioAlignment(
            hasDenseExact: false,
            spokenParaCount: 10,
            predownloaded: true,
            sizeBytes: 2 * 1024 * 1024,
            lowPowerMode: false
        ))
        // Low Power Mode skips heavy AVAssetReader + Viterbi alignment.
        #expect(!DualEngineTTS.shouldRunAudioAlignment(
            hasDenseExact: false,
            spokenParaCount: 10,
            predownloaded: true,
            sizeBytes: 2 * 1024 * 1024,
            lowPowerMode: true
        ))
    }

    @Test func dualEngineTTSStreamPollBacksOffWhenBufferAheadIsHealthy() {
        #expect(DualEngineTTS.streamPollDelayMs(baseGapMs: 800, bufferedAhead: 1, inBackground: false) == 800)
        #expect(DualEngineTTS.streamPollDelayMs(baseGapMs: 800, bufferedAhead: 5, inBackground: false) >= 1_600)
        #expect(DualEngineTTS.streamPollDelayMs(baseGapMs: 800, bufferedAhead: 9, inBackground: false) >= 2_500)
        #expect(DualEngineTTS.streamPollDelayMs(baseGapMs: 800, bufferedAhead: 9, inBackground: true) >= 5_000)
    }

    @MainActor @Test func appStoreBoundsWarmupLanesAndEvictsInactiveFeedStates() {
        #expect(AppStore.launchWarmupLaneLimit(expensiveNetwork: true) == 1)
        #expect(AppStore.launchWarmupLaneLimit(expensiveNetwork: false) == 2)

        let store = AppStore()
        _ = store.feedState(for: "youtube::author:ch1")
        _ = store.feedState(for: "youtube::author:ch2")
        #expect(store.feedStateCountForTesting >= 2)

        // Evicting inactive feeds removes unpinned FeedChannelState instances from feedStates.
        store.evictInactiveFeeds()
        #expect(store.feedStateCountForTesting == 0)
    }
}
