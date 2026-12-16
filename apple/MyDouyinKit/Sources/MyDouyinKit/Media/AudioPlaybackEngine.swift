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

    private var timeObserver: Any?
    private var endObserver: (any NSObjectProtocol)?
    private var sleepTimerTask: Task<Void, Never>?
    private var skipOutroSec: Int = 0
    private var didTriggerOutroSkip = false

    public init() {
        installTimeObserver()
        installRemoteCommands()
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

        AudioSessionCoordinator.shared.onPauseRequested = { [weak self] in
            self?.pause()
        }
        AudioSessionCoordinator.shared.onResumeAfterInterruption = { [weak self] in
            self?.play()
        }
        AudioSessionCoordinator.shared.activate(.spokenAudio)

        guard let url = client.tokenizedURL(session.streamUrl) ?? URL(string: session.streamUrl) else {
            self.errorMessage = "无法解析音频地址"
            return
        }

        let asset = AVURLAsset(url: url, options: ["AVURLAssetUsesNoPersistentCacheKey": true])
        let item = AVPlayerItem(asset: asset)
        player.replaceCurrentItem(with: item)

        endObserver = NotificationCenter.default.addObserver(
            forName: .AVPlayerItemDidPlayToEndTime,
            object: item,
            queue: .main
        ) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                self.isPlaying = false
                if self.sleepTimerRemainingSec == -1 {
                    self.sleepTimerRemainingSec = nil
                    return
                }
                self.onNextTrackRequested?()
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
        player.pause()
        isPlaying = false
        updateNowPlaying()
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
        if let endObserver {
            NotificationCenter.default.removeObserver(endObserver)
            self.endObserver = nil
        }
        player.pause()
        player.replaceCurrentItem(with: nil)
        isPlaying = false
        if clearSession {
            session = nil
            currentTimeSec = 0
            durationSec = 0
            transcriptCues = []
            activeCueIndex = nil
            MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
            LiveActivityBridge.shared.endAudio()
            AudioSessionCoordinator.shared.activate(.idle)
        }
    }

    private func installTimeObserver() {
        let interval = CMTime(seconds: 0.5, preferredTimescale: 600)
        timeObserver = player.addPeriodicTimeObserver(forInterval: interval, queue: .main) { [weak self] time in
            let sec = time.seconds
            Task { @MainActor [weak self] in
                guard let self else { return }
                if sec.isFinite && sec >= 0 {
                    self.currentTimeSec = sec
                    self.updateActiveTranscript(at: sec)
                }
                if let dur = self.player.currentItem?.duration.seconds, dur.isFinite && dur > 0 {
                    self.durationSec = dur
                    if self.skipOutroSec > 0 && !self.didTriggerOutroSkip && self.isPlaying && sec > 10 && (dur - sec) <= Double(self.skipOutroSec) {
                        self.didTriggerOutroSkip = true
                        self.onNextTrackRequested?()
                    }
                }
            }
        }
    }

    private func updateActiveTranscript(at sec: Double) {
        guard !transcriptCues.isEmpty else { return }
        activeCueIndex = transcriptCues.lastIndex { $0.startSec <= sec && sec <= $0.endSec }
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
        let progress = durationSec > 0 ? min(1.0, max(0.0, currentTimeSec / durationSec)) : 0
        let remaining = max(0, Int(durationSec - currentTimeSec))
        let remMin = max(1, (remaining + 59) / 60)
        LiveActivityBridge.shared.updateAudio(
            source: session.source,
            title: session.title,
            subtitle: session.subtitle.isEmpty ? session.author : session.subtitle,
            progress: progress,
            isPlaying: isPlaying,
            trailingText: durationSec > 0 ? "\(remMin)m" : (isPlaying ? "播" : "停"),
            accentHex: AppleMode.ximalaya.darkAccentHex,
            force: true
        )
    }

    private func installRemoteCommands() {
        let center = MPRemoteCommandCenter.shared()
        center.playCommand.addTarget { [weak self] _ in
            Task { @MainActor in self?.play() }
            return .success
        }
        center.pauseCommand.addTarget { [weak self] _ in
            Task { @MainActor in self?.pause() }
            return .success
        }
        center.togglePlayPauseCommand.addTarget { [weak self] _ in
            Task { @MainActor in self?.togglePlayPause() }
            return .success
        }
        center.skipBackwardCommand.preferredIntervals = [15]
        center.skipBackwardCommand.addTarget { [weak self] _ in
            Task { @MainActor in self?.skip(by: -15) }
            return .success
        }
        center.skipForwardCommand.preferredIntervals = [30]
        center.skipForwardCommand.addTarget { [weak self] _ in
            Task { @MainActor in self?.skip(by: 30) }
            return .success
        }
        center.nextTrackCommand.addTarget { [weak self] _ in
            Task { @MainActor in self?.onNextTrackRequested?() }
            return .success
        }
        center.previousTrackCommand.addTarget { [weak self] _ in
            Task { @MainActor in self?.onPreviousTrackRequested?() }
            return .success
        }
    }
}
