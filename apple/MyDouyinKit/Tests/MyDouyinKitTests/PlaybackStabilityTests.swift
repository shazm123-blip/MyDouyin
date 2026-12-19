import AVFoundation
import Foundation
import Testing
@testable import MyDouyinKit

@Suite(.serialized)
@MainActor
struct PlaybackStabilityTests {
    private func session(_ token: String) -> CorePlaySession {
        CorePlaySession(sessionId: token, source: "youtube", id: "0SXVsOH_HLw",
                        streamUrl: "http://127.0.0.1:1/")
    }

    @Test func deadlineDoesNotRestartAndSelectionStaysFixed() {
        let timer = PlaybackCountdown()
        var calls = 0
        timer.set(minutes: 15) { calls += 1 }
        let now = ContinuousClock.now
        #expect(!timer.expireIfDue(now: now + .seconds(60)))
        #expect(timer.selection == 15)
        #expect(timer.remaining == 840)
        #expect(!timer.stopAtEnd())
        #expect(timer.expireIfDue(now: now + .seconds(900)))
        #expect(!timer.expireIfDue(now: now + .seconds(901)))
        #expect(calls == 1)
        #expect(timer.selection == 0)
    }

    @Test func outroSkipAndNativeEndShareOneDecision() async throws {
        let engine = AudioPlaybackEngine()
        let client = try CoreClient(endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1"))
        var advances = 0
        engine.onNextTrackRequested = { advances += 1 }
        for id in ["stop", "advance"] {
            await engine.load(session: session(id), client: client, albumRule: AlbumAudioRule())
            if id == "stop" { engine.setSleepTimer(minutes: -1) }
            let item = try #require(engine.player.currentItem)
            engine.finishPlayback()
            NotificationCenter.default.post(name: .AVPlayerItemDidPlayToEndTime, object: item)
            #expect(!engine.isPlaying)
            #expect(advances == (id == "stop" ? 0 : 1))
        }
        engine.stop()
    }

    @Test func videoTimerSurvivesEpisodesButNotDismissal() async throws {
        let engine = VideoPlaybackEngine()
        let client = try CoreClient(endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1"))
        for id in ["first", "second", "third"] {
            await engine.load(session: session(id), client: client, defaultSpeed: 1, preferBilingualSubtitles: false)
            if id == "first" { engine.setSleepTimer(minutes: 15) }
            #expect(engine.sleepTimerRemainingSec == 900)
        }
        engine.teardown()
        #expect(engine.sleepTimerRemainingSec == nil)
    }

    @Test func audioTimerSurvivesTrackAndStopsAtEnd() async throws {
        let engine = AudioPlaybackEngine()
        let client = try CoreClient(endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1"))
        await engine.load(session: session("first"), client: client, albumRule: AlbumAudioRule())
        engine.setSleepTimer(minutes: 15)
        await engine.load(session: session("second"), client: client, albumRule: AlbumAudioRule())
        #expect(engine.sleepTimerRemainingSec == 900)
        var advances = 0
        engine.onNextTrackRequested = { advances += 1 }
        engine.setSleepTimer(minutes: -1)
        let item = try #require(engine.player.currentItem)
        for _ in 0..<2 {
            NotificationCenter.default.post(name: .AVPlayerItemDidPlayToEndTime, object: item)
        }
        #expect(advances == 0)
        #expect(engine.sleepTimerRemainingSec == nil)
        engine.stop()
    }

    @Test func embeddedEndHonorsTimerAndDeduplicates() async throws {
        let engine = VideoPlaybackEngine()
        let client = try CoreClient(endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1"))
        var advances = 0
        engine.onEpisodeFinished = { advances += 1 }
        for id in ["stop", "advance"] {
            await engine.load(session: session(id), client: client, defaultSpeed: 1, preferBilingualSubtitles: false)
            #expect(engine.useYouTubePlayer(sessionID: id))
            if id == "stop" { engine.setSleepTimer(minutes: -1) }
            engine.youtubePlayerUpdate(sessionID: id, state: 1, seconds: 10, duration: 11)
            for _ in 0..<2 {
                engine.youtubePlayerUpdate(sessionID: id, state: 0, seconds: 11, duration: 11)
            }
            #expect(advances == (id == "stop" ? 0 : 1))
            #expect(engine.sleepTimerRemainingSec == nil)
        }
        engine.teardown()
    }

    @Test func hundredSwitchesIgnoreRetiredNativeAndEmbeddedCallbacks() async throws {
        let engine = VideoPlaybackEngine()
        defer { engine.teardown() }
        let client = try CoreClient(endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1"))
        var advances = 0
        engine.onEpisodeFinished = { advances += 1 }
        var previous: AVPlayerItem?
        for index in 0...100 {
            let token = "switch-\(index)"
            let old = "switch-\(index - 1)"
            await engine.load(session: session(token), client: client, defaultSpeed: 1,
                              preferBilingualSubtitles: false)
            let current = try #require(engine.player.currentItem)
            if let previous {
                NotificationCenter.default.post(name: .AVPlayerItemDidPlayToEndTime, object: previous)
                NotificationCenter.default.post(name: .AVPlayerItemFailedToPlayToEndTime, object: previous)
                #expect(engine.player.currentItem === current)
                #expect(engine.errorMessage == nil)
                #expect(!engine.useYouTubePlayer(sessionID: old))
            }
            try #require(engine.useYouTubePlayer(sessionID: token))
            #expect(engine.player.currentItem == nil)
            engine.youtubePlayerUpdate(sessionID: token, state: 1, seconds: 15, duration: 120)
            if previous != nil {
                engine.youtubePlayerUpdate(sessionID: old, state: 0, seconds: 90, duration: 90)
                #expect(engine.isPlaying)
                #expect(engine.currentTimeSec == 15)
                #expect(engine.durationSec == 120)
                #expect(advances == 0)
            }
            previous = current
        }
        engine.youtubePlayerUpdate(sessionID: "switch-100", state: 0, seconds: 120, duration: 120)
        #expect(advances == 1)
        engine.teardown()
        engine.youtubePlayerUpdate(sessionID: "switch-100", state: 1, seconds: 10, duration: 120)
        #expect(engine.session == nil)
        #expect(!engine.isPlaying)
        #expect(engine.currentTimeSec == 0)
    }

    @Test func sameEpisodeReloadPreservesPauseAndSpeed() async throws {
        let engine = VideoPlaybackEngine()
        let client = try CoreClient(endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1"))
        await engine.load(session: session("first"), client: client, defaultSpeed: 1, preferBilingualSubtitles: false)
        engine.setRate(1.5)
        engine.setTemporaryRate(3)
        #expect(engine.playbackRate == 3)
        engine.pause()
        engine.setSleepTimer(minutes: -1)
        await engine.load(session: session("other-quality"), client: client, defaultSpeed: 1,
                          preferBilingualSubtitles: false, overrideStartAtSec: 0)
        #expect(!engine.isPlaying)
        #expect(engine.playbackRate == 1.5)
        #expect(engine.sleepTimerRemainingSec == -1)
        var next = session("next")
        next.currentEpisodeIndex = 1
        await engine.load(session: next, client: client, defaultSpeed: 1, preferBilingualSubtitles: false)
        #expect(engine.playbackRate == 1)
        #expect(engine.sleepTimerRemainingSec == nil)
        engine.teardown()
    }
}
