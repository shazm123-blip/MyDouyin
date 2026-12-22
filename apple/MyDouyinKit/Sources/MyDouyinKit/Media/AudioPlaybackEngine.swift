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
    public private(set) var isPlaying: Bool = false {
        didSet {
            if oldValue != isPlaying { syncBackgroundPlayback() }
        }
    }
    public private(set) var currentTimeSec: Double = 0
    public private(set) var durationSec: Double = 0
    public private(set) var playbackRate: Double = 1.0
    let countdown = PlaybackCountdown()
    public var sleepTimerRemainingSec: Int? { countdown.remaining }
    public var sleepTimerMode: Int { countdown.selection }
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
        var outroBoundaryObserver: Any?
        var durationObservation: NSKeyValueObservation?
        var endObserver: (any NSObjectProtocol)?
        var failedObserver: (any NSObjectProtocol)?
        var statusObservation: NSKeyValueObservation?

        init(player: AVPlayer) {
            self.player = player
        }

        func removeOutroObservers() {
            durationObservation?.invalidate()
            durationObservation = nil
            if let obs = outroBoundaryObserver {
                player.removeTimeObserver(obs)
                outroBoundaryObserver = nil
            }
        }

        func removeItemObservers() {
            removeOutroObservers()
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

    @ObservationIgnored private let cleanupBox: CleanupBox
    @ObservationIgnored private var skipOutroSec: Int = 0
    @ObservationIgnored private var finishHandled = false
    @ObservationIgnored private var progressReportCounter = 0
    @ObservationIgnored private var inBackground = false
    @ObservationIgnored private var isTimelineVisible = false
    @ObservationIgnored private var currentObserverInterval: Double = 0
    @ObservationIgnored private var pendingSeek: UUID?
    @ObservationIgnored private var outroGeneration: UInt64 = 0
    @ObservationIgnored private var backgroundProgressTask: Task<Void, Never>?

    public static func foregroundObserverInterval(timelineVisible: Bool, hasTranscript: Bool) -> Double {
        (timelineVisible || hasTranscript) ? 0.5 : 2.0
    }

    var activeObserverIntervalSec: Double { currentObserverInterval }

    public init() {
        player.preventsDisplaySleepDuringVideoPlayback = false
        self.cleanupBox = CleanupBox(player: player)
        updateForegroundTimeObserver()
    }

    deinit {
        backgroundProgressTask?.cancel()
        cleanupBox.cleanup()
    }

    // AVPlayer may still expose the old position between consecutive seeks.
    // Keep the most recent requested position until that seek completes.
    @discardableResult
    func samplePosition() -> Double {
        guard let item = player.currentItem else { return currentTimeSec }
        let duration = item.duration.seconds
        if duration.isFinite && duration > 0 { durationSec = duration }
        guard pendingSeek == nil else { return currentTimeSec }
        let sec = player.currentTime().seconds
        if sec.isFinite && sec >= 0 { currentTimeSec = sec }
        return currentTimeSec
    }

    public func setBackgroundMode(_ background: Bool) {
        guard inBackground != background else { return }
        inBackground = background
        countdown.setBackgroundMode(background)
        if background {
            if let obs = cleanupBox.timeObserver {
                player.removeTimeObserver(obs)
                cleanupBox.timeObserver = nil
                currentObserverInterval = 0
            }
        } else {
            updateForegroundTimeObserver()
            updateActiveTranscript(at: samplePosition())
        }
        syncBackgroundPlayback()
    }

    /// Lowers foreground periodic observer cadence from 2 Hz to 0.5 Hz when the
    /// expanded audio player timeline is collapsed and no transcript is displayed.
    public func setTimelineVisible(_ visible: Bool) {
        guard isTimelineVisible != visible else { return }
        isTimelineVisible = visible
        updateForegroundTimeObserver()
    }

    private func syncBackgroundPlayback() {
        backgroundProgressTask?.cancel()
        backgroundProgressTask = nil
        bindBackgroundOutro()
        guard inBackground, isPlaying, session != nil else { return }
        backgroundProgressTask = Task { [weak self] in
            while !Task.isCancelled {
                // Match AVPlayerItem's 60s preferredForwardBufferDuration so iOS Audio Offload can sleep.
                do { try await Task.sleep(for: .seconds(60)) } catch { return }
                guard !Task.isCancelled, let self, self.inBackground, self.isPlaying,
                      self.session != nil else { return }
                self.samplePosition()
                self.onPeriodicProgress?()
            }
        }
    }

    func setSkipOutro(_ seconds: Int) {
        let value = max(0, seconds)
        guard value != skipOutroSec else { return }
        skipOutroSec = value
        bindBackgroundOutro()
    }

    private func bindBackgroundOutro() {
        outroGeneration &+= 1
        cleanupBox.removeOutroObservers()
        guard isPlaying, skipOutroSec > 0, let item = player.currentItem else { return }
        let generation = outroGeneration
        let itemID = ObjectIdentifier(item)
        // Duration is often indefinite when playback starts, especially on
        // automatic track changes while the screen remains locked.
        cleanupBox.durationObservation = item.observe(\.duration, options: [.initial, .new]) { [weak self] _, _ in
            Task { @MainActor [weak self] in
                guard let self, self.outroGeneration == generation,
                      let current = self.player.currentItem, ObjectIdentifier(current) == itemID else { return }
                self.installOutroBoundary(for: current, generation: generation)
            }
        }
    }

    private func installOutroBoundary(for item: AVPlayerItem, generation: UInt64) {
        if let obs = cleanupBox.outroBoundaryObserver {
            player.removeTimeObserver(obs)
            cleanupBox.outroBoundaryObserver = nil
        }
        let duration = item.duration.seconds
        guard duration.isFinite, duration > Double(skipOutroSec) + 10 else { return }
        let trigger = duration - Double(skipOutroSec)
        if samplePosition() >= trigger {
            finishPlayback()
            return
        }
        let itemID = ObjectIdentifier(item)
        let time = CMTime(seconds: trigger, preferredTimescale: 600)
        cleanupBox.outroBoundaryObserver = player.addBoundaryTimeObserver(forTimes: [NSValue(time: time)], queue: .main) { [weak self] in
            MainActor.assumeIsolated {
                guard let self, self.outroGeneration == generation, self.isPlaying,
                      let current = self.player.currentItem, ObjectIdentifier(current) == itemID else { return }
                self.finishPlayback()
            }
        }
    }

    public var hasActiveSession: Bool {
        session != nil
    }

    @ObservationIgnored private var loadID = UUID()
    func cancelPendingLoad() { loadID = UUID() }

    public func load(session: CorePlaySession, client: CoreClient, albumRule: AlbumAudioRule) async {
        if countdown.selection == -1 { countdown.cancel() }
        stop(clearSession: false)
        let ticket = loadID
        self.session = session
        self.durationSec = Double(max(session.durationSec, 0))
        self.currentTimeSec = Double(max(session.resumePositionSec, 0))
        self.playbackRate = max(0.75, min(3.0, albumRule.playbackRate))
        self.skipOutroSec = max(0, albumRule.skipOutroSec)
        self.finishHandled = false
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
                self.finishPlayback()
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
            let seekID = UUID()
            pendingSeek = seekID
            currentTimeSec = Double(startAt)
            await player.seek(to: CMTime(seconds: Double(startAt), preferredTimescale: 600))
            if pendingSeek == seekID { pendingSeek = nil }
        }
        guard ticket == loadID, !Task.isCancelled, !countdown.expireIfDue() else { return }
        play()
        updateNowPlaying()

        // Load transcript/subtitle if available on this track.
        if let firstSub = session.subtitles.first,
           let transcript = try? await SubtitleEngine.load(fetch: { try await client.subtitleText(url: firstSub.url) }),
           ticket == loadID, !Task.isCancelled {
            transcriptCues = transcript.cues
        }
    }

    func finishPlayback() {
        guard !finishHandled else { return }
        finishHandled = true
        pause()
        if !countdown.stopAtEnd() { onNextTrackRequested?() }
    }

    public func play() {
        finishHandled = false
        AudioSessionCoordinator.shared.activate(.spokenAudio)
        player.playImmediately(atRate: Float(playbackRate))
        isPlaying = true
        updateNowPlaying()
    }

    public func pause() {
        let wasPlaying = isPlaying
        player.pause()
        samplePosition()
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
        finishHandled = false
        let clamped = max(0, min(seconds, durationSec > 0 ? durationSec : seconds))
        currentTimeSec = clamped
        if player.currentItem != nil {
            let ticket = UUID()
            pendingSeek = ticket
            player.seek(to: CMTime(seconds: clamped, preferredTimescale: 600)) { [weak self] _ in
                Task { @MainActor [weak self] in
                    guard self?.pendingSeek == ticket else { return }
                    self?.pendingSeek = nil
                }
            }
        }
        updateNowPlaying()
    }

    public func skip(by delta: Double) {
        seek(to: samplePosition() + delta)
    }

    public func setRate(_ rate: Double) {
        samplePosition()
        playbackRate = max(0.75, min(3.0, rate))
        if isPlaying {
            player.rate = Float(playbackRate)
        }
        updateNowPlaying()
    }

    public func setSleepTimer(minutes: Int) {
        countdown.set(minutes: minutes) { [weak self] in
            self?.cancelPendingLoad()
            self?.finishHandled = true
            self?.pause()
        }
    }

    public func stop(clearSession: Bool = true) {
        cancelPendingLoad()
        if clearSession { countdown.cancel() }
        pendingSeek = nil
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

    private func updateForegroundTimeObserver() {
        guard !inBackground else { return }
        let target = Self.foregroundObserverInterval(
            timelineVisible: isTimelineVisible,
            hasTranscript: !transcriptCues.isEmpty
        )
        if cleanupBox.timeObserver != nil && currentObserverInterval == target {
            return
        }
        if let obs = cleanupBox.timeObserver {
            player.removeTimeObserver(obs)
            cleanupBox.timeObserver = nil
        }
        currentObserverInterval = target
        let ticksPerReport = max(1, Int((15.0 / target).rounded()))
        let interval = CMTime(seconds: target, preferredTimescale: 600)
        cleanupBox.timeObserver = player.addPeriodicTimeObserver(forInterval: interval, queue: .main) { [weak self] time in
            let sec = time.seconds
            MainActor.assumeIsolated {
                guard let self, !self.inBackground, self.pendingSeek == nil, self.player.currentItem != nil else { return }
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
                    if self.skipOutroSec > 0 && !self.finishHandled && self.isPlaying && sec > 10 && (dur - sec) <= Double(self.skipOutroSec) {
                        self.finishPlayback()
                    }
                }
                if self.isPlaying && self.session != nil {
                    self.progressReportCounter += 1
                    if self.progressReportCounter >= ticksPerReport {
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
