import AVFoundation
import Foundation
import MediaPlayer
import Observation

/// Cross-mode background audio playback engine for Ximalaya audiobooks.
/// Integrates AirPods spoken-audio routing, album skip-intro/outro & rate memory,
/// sleep timer, transcript/subtitle sync, and MPRemoteCommandCenter + NowPlaying.
@Observable
@MainActor
public final class AudioPlaybackEngine {
    public let player = AVPlayer()

    public private(set) var session: CorePlaySession?
    public private(set) var isPlaying: Bool = false
    public private(set) var currentTimeSec: Double = 0
    public private(set) var durationSec: Double = 0
    public private(set) var playbackRate: Double = 1.0
    public private(set) var sleepTimerRemainingSec: Int? = nil
    public private(set) var transcriptCues: [SubtitleCue] = []
    public private(set) var activeCueIndex: Int? = nil
    public private(set) var errorMessage: String?

    public var onNextTrackRequested: (() -> Void)?
    public var onPreviousTrackRequested: (() -> Void)?
    public var onPeriodicProgress: (() -> Void)?
    public var onPauseProgressFlush: (() -> Void)?

    private final class CleanupBox: @unchecked Sendable {
        let player: AVPlayer
        var timeObserver: Any?
        var endObserver: (any NSObjectProtocol)?
        var failedObserver: (any NSObjectProtocol)?
        var statusObservation: NSKeyValueObservation?

        init(player: AVPlayer) {
            self.player = player
        }

        func removeItemObservers() {
            if let obs = endObserver {
                NotificationCenter.default.removeObserver(obs)
                endObserver = nil
            }
            if let obs = failedObserver {
                NotificationCenter.default.removeObserver(obs)
                failedObserver = nil
            }
            statusObservation?.invalidate()
            statusObservation = nil
        }

        func cleanup() {
            removeItemObservers()
            if let obs = timeObserver {
                player.removeTimeObserver(obs)
                timeObserver = nil
            }
        }
    }

    private let cleanupBox: CleanupBox
    private var sleepTimerTask: Task<Void, Never>?
    private var skipOutroSec: Int = 0
    private var didTriggerOutroSkip = false
    private var progressReportCounter = 0

    public init() {
        player.preventsDisplaySleepDuringVideoPlayback = false
        self.cleanupBox = CleanupBox(player: player)
        installTimeObserver()
    }

    deinit {
        cleanupBox.cleanup()
    }

    public var hasActiveSession: Bool {
        session != nil
    }

    public func load(session: CorePlaySession, client: CoreClient, albumRule: AlbumAudioRule) async {
        stop(clearSession: false)
        self.session = session
        self.durationSec = Double(max(session.durationSec, 0))
        self.currentTimeSec = Double(max(session.resumePositionSec, 0))
        self.playbackRate = max(0.75, min(3.0, albumRule.playbackRate))
        self.skipOutroSec = max(0, albumRule.skipOutroSec)
        self.didTriggerOutroSkip = false
        self.errorMessage = nil
        self.transcriptCues = []
        self.activeCueIndex = nil

        AudioSessionCoordinator.shared.activate(.spokenAudio)

        guard let url = client.tokenizedURL(session.streamUrl) ?? URL(string: session.streamUrl) else {
            self.errorMessage = "无法解析音频地址"
            return
        }

        let asset = AVURLAsset(url: url, options: ["AVURLAssetUsesNoPersistentCacheKey": true])
        let item = AVPlayerItem(asset: asset)
        item.preferredForwardBufferDuration = 60
        player.replaceCurrentItem(with: item)

        let itemID = ObjectIdentifier(item)
        cleanupBox.statusObservation = item.observe(\.status, options: [.new]) { [weak self] observedItem, _ in
            guard observedItem.status == .failed else { return }
            let observedID = ObjectIdentifier(observedItem)
            let msg = observedItem.error?.localizedDescription ?? "音频流加载失败"
            Task { @MainActor [weak self] in
                guard let self,
                      let current = self.player.currentItem,
                      ObjectIdentifier(current) == observedID else { return }
                self.isPlaying = false
                self.errorMessage = msg
                self.updateNowPlaying()
            }
        }

        cleanupBox.endObserver = NotificationCenter.default.addObserver(
            forName: .AVPlayerItemDidPlayToEndTime,
            object: item,
            queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self,
                      let current = self.player.currentItem,
                      ObjectIdentifier(current) == itemID else { return }
                self.isPlaying = false
                if self.sleepTimerRemainingSec == -1 {
                    self.sleepTimerRemainingSec = nil
                    return
                }
                self.onNextTrackRequested?()
            }
        }

        cleanupBox.failedObserver = NotificationCenter.default.addObserver(
            forName: .AVPlayerItemFailedToPlayToEndTime,
            object: item,
            queue: .main
        ) { [weak self] note in
            let err = note.userInfo?[AVPlayerItemFailedToPlayToEndTimeErrorKey] as? NSError
            let msg = err?.localizedDescription ?? "音频播放中断"
            MainActor.assumeIsolated {
                guard let self,
                      let current = self.player.currentItem,
                      ObjectIdentifier(current) == itemID else { return }
                self.isPlaying = false
                self.errorMessage = msg
                self.updateNowPlaying()
            }
        }

        let startAt = max(session.resumePositionSec, albumRule.skipIntroSec, session.skipIntroSec)
        if startAt > 0 {
            await player.seek(to: CMTime(seconds: Double(startAt), preferredTimescale: 600))
        }
        play()
        updateNowPlaying()

        // Load transcript/subtitle if available on this track.
        if let firstSub = session.subtitles.first,
           let raw = try? await client.subtitleText(url: firstSub.url) {
            transcriptCues = SubtitleEngine.parse(raw).cues
        }
    }

    public func play() {
        AudioSessionCoordinator.shared.activate(.spokenAudio)
        player.playImmediately(atRate: Float(playbackRate))
        isPlaying = true
        updateNowPlaying()
    }

    public func pause() {
        let wasPlaying = isPlaying
        player.pause()
        isPlaying = false
        updateNowPlaying()
        if wasPlaying {
            onPauseProgressFlush?()
        }
    }

    public func togglePlayPause() {
        isPlaying ? pause() : play()
    }

    public func seek(to seconds: Double) {
        let clamped = max(0, min(seconds, durationSec > 0 ? durationSec : seconds))
        currentTimeSec = clamped
        player.seek(to: CMTime(seconds: clamped, preferredTimescale: 600))
        updateNowPlaying()
    }

    public func skip(by delta: Double) {
        seek(to: currentTimeSec + delta)
    }

    public func setRate(_ rate: Double) {
        playbackRate = max(0.75, min(3.0, rate))
        if isPlaying {
            player.rate = Float(playbackRate)
        }
        updateNowPlaying()
    }

    public func setSleepTimer(minutes: Int) {
        sleepTimerTask?.cancel()
        sleepTimerTask = nil
        if minutes == 0 {
            sleepTimerRemainingSec = nil
            return
        }
        if minutes < 0 {
            sleepTimerRemainingSec = -1
            return
        }
        sleepTimerRemainingSec = minutes * 60
        sleepTimerTask = Task { @MainActor [weak self] in
            while let self, let rem = self.sleepTimerRemainingSec, rem > 0, !Task.isCancelled {
                try? await Task.sleep(for: .seconds(1))
                if let current = self.sleepTimerRemainingSec, current > 0 {
                    self.sleepTimerRemainingSec = current - 1
                    if current - 1 == 0 {
                        self.pause()
                        self.sleepTimerRemainingSec = nil
                    }
                }
            }
        }
    }

    public func stop(clearSession: Bool = true) {
        sleepTimerTask?.cancel()
        sleepTimerTask = nil
        sleepTimerRemainingSec = nil
        cleanupBox.removeItemObservers()
        player.pause()
        player.replaceCurrentItem(with: nil)
        isPlaying = false
        progressReportCounter = 0
        if clearSession {
            session = nil
            currentTimeSec = 0
            durationSec = 0
            transcriptCues = []
            activeCueIndex = nil
            errorMessage = nil
            MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
            LiveActivityBridge.shared.endAudio()
            AudioSessionCoordinator.shared.activate(.idle)
        }
    }

    private func installTimeObserver() {
        let interval = CMTime(seconds: 0.5, preferredTimescale: 600)
        cleanupBox.timeObserver = player.addPeriodicTimeObserver(forInterval: interval, queue: .main) { [weak self] time in
            let sec = time.seconds
            MainActor.assumeIsolated {
                guard let self else { return }
                if sec.isFinite && sec >= 0 {
                    if abs(sec - self.currentTimeSec) >= 0.1 {
                        self.currentTimeSec = sec
                    }
                    self.updateActiveTranscript(at: sec)
                }
                if let dur = self.player.currentItem?.duration.seconds, dur.isFinite && dur > 0 {
                    let durationChanged = abs(dur - self.durationSec) > 1.0
                    if abs(dur - self.durationSec) > 0.5 {
                        self.durationSec = dur
                    }
                    if durationChanged && self.isPlaying {
                        self.updateNowPlaying()
                    }
                    if self.skipOutroSec > 0 && !self.didTriggerOutroSkip && self.isPlaying && sec > 10 && (dur - sec) <= Double(self.skipOutroSec) {
                        self.didTriggerOutroSkip = true
                        self.onNextTrackRequested?()
                    }
                }
                if self.isPlaying && self.session != nil {
                    self.progressReportCounter += 1
                    if self.progressReportCounter >= 30 {
                        self.progressReportCounter = 0
                        self.onPeriodicProgress?()
                    }
                }
            }
        }
    }

    private func updateActiveTranscript(at sec: Double) {
        guard !transcriptCues.isEmpty else { return }
        // Binary search last cue with startSec <= sec (cues are sorted by startSec).
        var lo = 0
        var hi = transcriptCues.count
        while lo < hi {
            let mid = (lo + hi) / 2
            if transcriptCues[mid].startSec <= sec {
                lo = mid + 1
            } else {
                hi = mid
            }
        }
        var found: Int? = nil
        var idx = lo - 1
        while idx >= 0 {
            let cue = transcriptCues[idx]
            if sec <= cue.endSec {
                found = idx
                break
            }
            if sec - cue.startSec > 30 { break }
            idx -= 1
        }
        if found != activeCueIndex {
            activeCueIndex = found
        }
    }

    private func updateNowPlaying() {
        guard let session else { return }
        var info: [String: Any] = [
            MPMediaItemPropertyTitle: session.subtitle.isEmpty ? session.title : session.subtitle,
            MPMediaItemPropertyAlbumTitle: session.title,
            MPMediaItemPropertyArtist: session.author,
            MPNowPlayingInfoPropertyElapsedPlaybackTime: currentTimeSec,
            MPNowPlayingInfoPropertyPlaybackRate: isPlaying ? playbackRate : 0.0,
        ]
        if durationSec > 0 {
            info[MPMediaItemPropertyPlaybackDuration] = durationSec
        }
        MPNowPlayingInfoCenter.default().nowPlayingInfo = info
        updateLiveActivity(force: true)
    }

    private func updateLiveActivity(force: Bool) {
        guard let session else { return }
        let progress = durationSec > 0 ? min(1.0, max(0.0, currentTimeSec / durationSec)) : 0
        let remaining = max(0, Int(durationSec - currentTimeSec))
        let remMin = max(1, (remaining + 59) / 60)
        var timerStart: Date?
        var timerEnd: Date?
        if isPlaying && durationSec > 0 && playbackRate > 0 {
            let now = Date()
            let scaledElapsed = max(0, currentTimeSec) / playbackRate
            let scaledRemaining = max(1, (durationSec - currentTimeSec) / playbackRate)
            timerStart = now.addingTimeInterval(-scaledElapsed)
            timerEnd = now.addingTimeInterval(scaledRemaining)
        }
        LiveActivityBridge.shared.updateAudio(
            source: session.source,
            title: session.title,
            subtitle: session.subtitle.isEmpty ? session.author : session.subtitle,
            progress: progress,
            isPlaying: isPlaying,
            trailingText: durationSec > 0 ? "\(remMin)m" : (isPlaying ? "播" : "停"),
            accentHex: AppleMode.ximalaya.darkAccentHex,
            timerStartDate: timerStart,
            timerEndDate: timerEnd,
            force: force
        )
    }
}
