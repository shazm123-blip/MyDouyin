import AVFoundation
import Foundation
import Observation

/// Zero-disk-cache AVFoundation video playback engine for Bilibili, YouTube, and Hongguo.
/// Releases the hardware decode pipeline immediately when `teardown()` is called (e.g. entering Fanqie/Ximalaya).
@Observable
@MainActor
public final class VideoPlaybackEngine {
    public let player = AVPlayer()
    #if os(macOS)
    public static let spatializeStereoKey = "video.spatializeStereo"
    #endif

    public private(set) var session: CorePlaySession?
    public private(set) var isPlaying: Bool = false
    public private(set) var isBuffering: Bool = false
    public private(set) var currentTimeSec: Double = 0
    public private(set) var durationSec: Double = 0
    public private(set) var naturalAspectRatio: Double = 0
    public private(set) var playbackRate: Double = 1.0
    public private(set) var activeSubtitle: SubtitleCue?
    public private(set) var selectedSubtitleID: String = ""
    public private(set) var danmakuEngine = DanmakuEngine()
    public private(set) var currentDanmakuSegment: Int = 0
    public private(set) var currentChapter: CoreChapter?
    public private(set) var sleepTimerRemainingSec: Int? = nil
    public private(set) var errorMessage: String?

    public var onEpisodeFinished: (() -> Void)?
    public var onPeriodicProgress: (() -> Void)?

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
    private var subtitleEngine = SubtitleEngine()
    private var loadedDanmakuSegments: Set<Int> = []
    private var sleepTimerTask: Task<Void, Never>?
    private var progressReportCounter = 0
    // Initial HLS seek may report an earlier keyframe, even when no media
    // ever arrived. Do not move the saved resume point back on each retry.
    private var pendingResume: Double?

    public init() {
        self.cleanupBox = CleanupBox(player: player)
        player.automaticallyWaitsToMinimizeStalling = true
        installTimeObserver()
    }

    deinit {
        cleanupBox.cleanup()
    }

    public func load(
        session: CorePlaySession,
        client: CoreClient,
        defaultSpeed: Double,
        preferBilingualSubtitles: Bool,
        offlineURL: URL? = nil,
        overrideStartAtSec: Int? = nil
    ) async {
        teardown(keepSessionMetadata: false)
        self.session = session
        waitingForVideo = session.streamType == "webm-vp9"
        self.durationSec = Double(max(session.durationSec, 0))
        let effectiveStart = overrideStartAtSec ?? max(session.resumePositionSec, session.skipIntroSec)
        self.currentTimeSec = Double(max(effectiveStart, 0))
        pendingResume = session.source == "youtube" && effectiveStart > 0 ? currentTimeSec : nil
        self.naturalAspectRatio = session.aspectRatio > 0 ? session.aspectRatio : (session.isVertical ? 9.0 / 16.0 : 0)
        self.syncTimeDerivedState(at: self.currentTimeSec)
        self.playbackRate = defaultSpeed
        self.errorMessage = nil

        AudioSessionCoordinator.shared.activate(.video)

        let mediaURL: URL?
        if let offlineURL {
            mediaURL = offlineURL
        } else {
            let path = waitingForVideo ? session.audioUrl : session.streamUrl
            mediaURL = client.tokenizedURL(path) ?? URL(string: path)
        }
        guard let url = mediaURL else {
            self.errorMessage = "无法解析播放地址"
            return
        }

        // Streaming zero-disk-cache asset configuration.
        var options: [String: Any] = [
            "AVURLAssetUsesNoPersistentCacheKey": true,
        ]
        if !session.headers.isEmpty {
            options["AVURLAssetHTTPHeaderFieldsKey"] = session.headers
        }
        let asset = AVURLAsset(url: url, options: options)
        let item = AVPlayerItem(asset: asset)
        #if os(macOS)
        // Keep native surround rendering without synthesizing a spatial mix
        // for every mono/stereo video on the Mac.
        if !UserDefaults.standard.bool(forKey: Self.spatializeStereoKey) {
            item.allowedAudioSpatializationFormats = .multichannel
        }
        #endif
        item.preferredForwardBufferDuration = 12
        player.replaceCurrentItem(with: item)

        let itemID = ObjectIdentifier(item)
        cleanupBox.statusObservation = item.observe(\.status, options: [.new]) { [weak self] observedItem, _ in
            guard observedItem.status == .failed else { return }
            let observedID = ObjectIdentifier(observedItem)
            let msg = observedItem.error?.localizedDescription ?? "视频流加载失败"
            Task { @MainActor [weak self] in
                guard let self,
                      let current = self.player.currentItem,
                      ObjectIdentifier(current) == observedID else { return }
                self.isPlaying = false
                self.isBuffering = false
                self.errorMessage = msg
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
                self.onEpisodeFinished?()
            }
        }

        cleanupBox.failedObserver = NotificationCenter.default.addObserver(
            forName: .AVPlayerItemFailedToPlayToEndTime,
            object: item,
            queue: .main
        ) { [weak self] note in
            let err = note.userInfo?[AVPlayerItemFailedToPlayToEndTimeErrorKey] as? NSError
            let msg = err?.localizedDescription ?? "视频播放中断"
            MainActor.assumeIsolated {
                guard let self,
                      let current = self.player.currentItem,
                      ObjectIdentifier(current) == itemID else { return }
                self.isPlaying = false
                self.isBuffering = false
                self.errorMessage = msg
            }
        }

        if effectiveStart > 0 {
            let cm = CMTime(seconds: Double(effectiveStart), preferredTimescale: 600)
            let tol = CMTime(seconds: 1.0, preferredTimescale: 600)
            await player.seek(to: cm, toleranceBefore: tol, toleranceAfter: tol)
        }
        guard self.session?.sessionId == session.sessionId, errorMessage == nil else { return }
        play()

        // Default bilingual subtitle selection (especially YouTube).
        if !session.subtitles.isEmpty {
            let pick = (preferBilingualSubtitles ? session.subtitles.first(where: \.bilingual) : nil)
                ?? session.subtitles.first
            if let pick {
                await selectSubtitle(pick, client: client)
            }
        }
    }

    public private(set) var waitingForVideo = false

    public func webVideoState(sessionID: String, ready: Bool, failed: Bool) {
        guard session?.sessionId == sessionID, session?.streamType == "webm-vp9" else { return }
        if failed {
            pause()
            errorMessage = "视频流中断或设备无法解码，可以切换画质或在 YouTube 续播。"
            waitingForVideo = false
            return
        }
        guard waitingForVideo == ready else { return }
        waitingForVideo = !ready
        if ready && isPlaying { play() }
        if !ready { player.pause() }
    }

    public func play() {
        if waitingForVideo { isPlaying = true; return }
        player.playImmediately(atRate: Float(playbackRate))
        isPlaying = true
    }

    public func pause() {
        player.pause()
        isPlaying = false
    }

    public func togglePlayPause() {
        isPlaying ? pause() : play()
    }

    public func seek(to seconds: Double) {
        pendingResume = nil
        let clamped = max(0, min(seconds, durationSec > 0 ? durationSec : seconds))
        currentTimeSec = clamped
        let cm = CMTime(seconds: clamped, preferredTimescale: 600)
        player.seek(to: cm, toleranceBefore: CMTime(seconds: 0.25, preferredTimescale: 600), toleranceAfter: CMTime(seconds: 0.25, preferredTimescale: 600))
        let nextCue = subtitleEngine.activeCue(at: clamped)
        if nextCue != activeSubtitle {
            activeSubtitle = nextCue
        }
        syncTimeDerivedState(at: clamped)
    }

    public func skip(by deltaSeconds: Double) {
        seek(to: currentTimeSec + deltaSeconds)
    }

    public func setRate(_ rate: Double) {
        playbackRate = max(0.5, min(3.0, rate))
        if isPlaying && !waitingForVideo {
            player.rate = Float(playbackRate)
        }
    }

    public func selectSubtitle(_ sub: CoreSubtitle?, client: CoreClient) async {
        guard let sub else {
            selectedSubtitleID = ""
            subtitleEngine = SubtitleEngine()
            activeSubtitle = nil
            return
        }
        selectedSubtitleID = sub.id
        if let raw = try? await client.subtitleText(url: sub.url) {
            subtitleEngine = SubtitleEngine.parse(raw)
            activeSubtitle = subtitleEngine.activeCue(at: currentTimeSec)
        }
    }

    public func loadDanmakuIfNeeded(client: CoreClient, enabled: Bool) async {
        guard enabled, let info = session?.danmaku, info.supported, !info.endpoint.isEmpty else { return }
        let segment = currentDanmakuSegment
        guard !loadedDanmakuSegments.contains(segment) else { return }
        loadedDanmakuSegments.insert(segment)
        do {
            let batch = try await client.danmaku(endpoint: info.endpoint, segment: segment)
            danmakuEngine.append(batch)
        } catch {
            loadedDanmakuSegments.remove(segment)
        }
    }

    /// Sets a sleep timer: positive minutes count down; `0` cancels; `-1` stops at end of current episode.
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
        sleepTimerTask = PlaybackCountdown.start(seconds: minutes * 60) { [weak self] remaining in
            self?.sleepTimerRemainingSec = remaining > 0 ? remaining : nil
            if remaining == 0 { self?.pause() }
        }
    }

    private func syncTimeDerivedState(at sec: Double) {
        let seg = max(0, Int(sec / 360.0))
        if seg != currentDanmakuSegment {
            currentDanmakuSegment = seg
        }
        let nextChapter: CoreChapter?
        if let chapters = session?.chapters, !chapters.isEmpty {
            let t = Int(sec)
            nextChapter = chapters.last { $0.startSec <= t } ?? chapters.first
        } else {
            nextChapter = nil
        }
        if nextChapter != currentChapter {
            currentChapter = nextChapter
        }
    }

    // MARK: - Unified Adaptive Layout & Episode Grouping Helpers

    public nonisolated static let defaultEpisodeGroupSize = 30

    /// True when the decoded video stream (or session fallback) is vertical (< 0.92 aspect ratio).
    public nonisolated static func isPortraitVideo(
        naturalAspectRatio: Double,
        sessionAspectRatio: Double,
        isVerticalFallback: Bool
    ) -> Bool {
        let ratio = naturalAspectRatio > 0
            ? naturalAspectRatio
            : (sessionAspectRatio > 0 ? sessionAspectRatio : (isVerticalFallback ? 9.0 / 16.0 : 16.0 / 9.0))
        return ratio < 0.92
    }

    /// True only on true wide canvases (iPad Landscape / macOS wide window), excluding iPhone Landscape (`height < 540`).
    public nonisolated static func isWideSplitCanvas(width: Double, height: Double) -> Bool {
        width >= 760 && height >= 540
    }

    /// Resolves which 0-based group contains `position`.
    public nonisolated static func episodeGroupIndex(
        forPosition position: Int,
        totalCount: Int,
        groupSize: Int = defaultEpisodeGroupSize
    ) -> Int {
        guard totalCount > 0, groupSize > 0 else { return 0 }
        let clamped = min(max(0, position), totalCount - 1)
        return clamped / groupSize
    }

    /// Returns the half-open slice range for `groupIndex` within `0..<totalCount`.
    public nonisolated static func episodeGroupSlice(
        totalCount: Int,
        groupIndex: Int,
        groupSize: Int = defaultEpisodeGroupSize
    ) -> Range<Int> {
        guard totalCount > 0, groupSize > 0 else { return 0..<0 }
        let groupCount = max(1, (totalCount + groupSize - 1) / groupSize)
        let safeGroup = min(max(0, groupIndex), groupCount - 1)
        let start = safeGroup * groupSize
        let end = min(totalCount, start + groupSize)
        return start..<end
    }

    /// Computes the next valid episode array position, or `nil` at bounds.
    public nonisolated static func stepEpisodePosition(currentPos: Int, totalCount: Int, delta: Int) -> Int? {
        guard totalCount > 1 else { return nil }
        let next = currentPos + delta
        guard next >= 0 && next < totalCount else { return nil }
        return next
    }

    /// Fully releases the hardware video decoder and buffers.
    public func teardown(keepSessionMetadata: Bool = false) {
        sleepTimerTask?.cancel()
        sleepTimerTask = nil
        sleepTimerRemainingSec = nil
        cleanupBox.removeItemObservers()
        player.pause()
        waitingForVideo = false
        player.replaceCurrentItem(with: nil)
        player.volume = 1.0
        isPlaying = false
        isBuffering = false
        subtitleEngine = SubtitleEngine()
        activeSubtitle = nil
        danmakuEngine = DanmakuEngine()
        currentDanmakuSegment = 0
        currentChapter = nil
        loadedDanmakuSegments.removeAll()
        progressReportCounter = 0
        pendingResume = nil
        if !keepSessionMetadata {
            session = nil
            currentTimeSec = 0
            durationSec = 0
            errorMessage = nil
            naturalAspectRatio = 0
            AudioSessionCoordinator.shared.activate(.idle)
        }
    }

    private func installTimeObserver() {
        let interval = CMTime(seconds: 0.25, preferredTimescale: 600)
        cleanupBox.timeObserver = player.addPeriodicTimeObserver(forInterval: interval, queue: .main) { [weak self] time in
            let sec = time.seconds
            MainActor.assumeIsolated {
                guard let self else { return }
                if sec.isFinite && sec >= 0 {
                    if let resume = self.pendingResume, sec >= resume {
                        self.pendingResume = nil
                    }
                    if self.pendingResume == nil, abs(sec - self.currentTimeSec) >= 0.05 {
                        self.currentTimeSec = sec
                    }
                    let nextCue = self.subtitleEngine.activeCue(at: sec)
                    if nextCue != self.activeSubtitle {
                        self.activeSubtitle = nextCue
                    }
                    self.syncTimeDerivedState(at: sec)
                }
                if let item = self.player.currentItem {
                    let dur = item.duration.seconds
                    if dur.isFinite && dur > 0 && abs(dur - self.durationSec) > 0.25 && (self.session?.streamType != "webm-vp9" || self.session?.durationSec == 0) {
                        self.durationSec = dur
                    }
                    let size = item.presentationSize
                    if size.width > 0 && size.height > 0 {
                        let ratio = Double(size.width / size.height)
                        if abs(ratio - self.naturalAspectRatio) > 0.02 {
                            self.naturalAspectRatio = ratio
                        }
                    }
                    let buffering = item.isPlaybackBufferEmpty && self.isPlaying
                    if buffering != self.isBuffering {
                        self.isBuffering = buffering
                    }
                }
                if self.isPlaying && self.session != nil {
                    self.progressReportCounter += 1
                    if self.progressReportCounter >= 60 {
                        self.progressReportCounter = 0
                        self.onPeriodicProgress?()
                    }
                }
            }
        }
    }
}
