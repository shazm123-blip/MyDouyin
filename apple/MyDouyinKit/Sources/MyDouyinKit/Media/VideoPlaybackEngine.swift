import AVFoundation
import Foundation
import Observation

/// Zero-disk-cache AVFoundation video playback engine for Bilibili, YouTube, and Hongguo.
/// Releases the hardware decode pipeline immediately when `teardown()` is called (e.g. entering Fanqie/Ximalaya).
@Observable
@MainActor
public final class VideoPlaybackEngine {
    public let player = AVPlayer()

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
    public private(set) var sleepTimerRemainingSec: Int? = nil
    public private(set) var errorMessage: String?

    public var onEpisodeFinished: (() -> Void)?

    private var timeObserver: Any?
    private var endObserver: (any NSObjectProtocol)?
    private var subtitleEngine = SubtitleEngine()
    private var loadedDanmakuSegments: Set<Int> = []
    private var sleepTimerTask: Task<Void, Never>?
    private var progressReportCounter = 0

    public init() {
        player.automaticallyWaitsToMinimizeStalling = true
        installTimeObserver()
    }

    public func load(
        session: CorePlaySession,
        client: CoreClient,
        defaultSpeed: Double,
        preferBilingualSubtitles: Bool,
        offlineURL: URL? = nil
    ) async {
        teardown(keepSessionMetadata: false)
        self.session = session
        self.durationSec = Double(max(session.durationSec, 0))
        self.currentTimeSec = Double(max(session.resumePositionSec, 0))
        self.naturalAspectRatio = session.aspectRatio > 0 ? session.aspectRatio : (session.isVertical ? 9.0 / 16.0 : 0)
        self.playbackRate = defaultSpeed
        self.errorMessage = nil

        AudioSessionCoordinator.shared.onPauseRequested = { [weak self] in
            self?.pause()
        }
        AudioSessionCoordinator.shared.onResumeAfterInterruption = { [weak self] in
            self?.play()
        }
        AudioSessionCoordinator.shared.activate(.video)

        let mediaURL: URL?
        if let offlineURL {
            mediaURL = offlineURL
        } else {
            mediaURL = client.tokenizedURL(session.streamUrl) ?? URL(string: session.streamUrl)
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
        item.preferredForwardBufferDuration = 12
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
                self.onEpisodeFinished?()
            }
        }

        let startAt = max(session.resumePositionSec, session.skipIntroSec)
        if startAt > 0 {
            let cm = CMTime(seconds: Double(startAt), preferredTimescale: 600)
            await player.seek(to: cm, toleranceBefore: .zero, toleranceAfter: .zero)
        }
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

    public func play() {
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
        let clamped = max(0, min(seconds, durationSec > 0 ? durationSec : seconds))
        currentTimeSec = clamped
        let cm = CMTime(seconds: clamped, preferredTimescale: 600)
        player.seek(to: cm, toleranceBefore: CMTime(seconds: 0.25, preferredTimescale: 600), toleranceAfter: CMTime(seconds: 0.25, preferredTimescale: 600))
        activeSubtitle = subtitleEngine.activeCue(at: clamped)
    }

    public func skip(by deltaSeconds: Double) {
        seek(to: currentTimeSec + deltaSeconds)
    }

    public func setRate(_ rate: Double) {
        playbackRate = max(0.5, min(3.0, rate))
        if isPlaying {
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
        let segment = max(1, Int(currentTimeSec / 360.0) + 1)
        guard !loadedDanmakuSegments.contains(segment) else { return }
        loadedDanmakuSegments.insert(segment)
        if let batch = try? await client.danmaku(endpoint: info.endpoint, segment: segment) {
            danmakuEngine.append(batch)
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

    public var currentChapter: CoreChapter? {
        guard let chapters = session?.chapters, !chapters.isEmpty else { return nil }
        let t = Int(currentTimeSec)
        return chapters.last { $0.startSec <= t } ?? chapters.first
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
        if let endObserver {
            NotificationCenter.default.removeObserver(endObserver)
            self.endObserver = nil
        }
        player.pause()
        player.replaceCurrentItem(with: nil)
        isPlaying = false
        isBuffering = false
        subtitleEngine = SubtitleEngine()
        activeSubtitle = nil
        danmakuEngine = DanmakuEngine()
        loadedDanmakuSegments.removeAll()
        if !keepSessionMetadata {
            session = nil
            currentTimeSec = 0
            durationSec = 0
            naturalAspectRatio = 0
            AudioSessionCoordinator.shared.activate(.idle)
        }
    }

    private func installTimeObserver() {
        let interval = CMTime(seconds: 0.25, preferredTimescale: 600)
        timeObserver = player.addPeriodicTimeObserver(forInterval: interval, queue: .main) { [weak self] time in
            let sec = time.seconds
            Task { @MainActor [weak self] in
                guard let self else { return }
                if sec.isFinite && sec >= 0 {
                    self.currentTimeSec = sec
                    self.activeSubtitle = self.subtitleEngine.activeCue(at: sec)
                }
                if let item = self.player.currentItem {
                    let dur = item.duration.seconds
                    if dur.isFinite && dur > 0 {
                        self.durationSec = dur
                    }
                    let size = item.presentationSize
                    if size.width > 0 && size.height > 0 {
                        let ratio = Double(size.width / size.height)
                        if abs(ratio - self.naturalAspectRatio) > 0.02 {
                            self.naturalAspectRatio = ratio
                        }
                    }
                    self.isBuffering = item.isPlaybackBufferEmpty && self.isPlaying
                }
                self.progressReportCounter += 1
            }
        }
    }
}
