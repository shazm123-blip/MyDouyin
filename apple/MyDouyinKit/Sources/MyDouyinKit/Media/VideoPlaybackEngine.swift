import AVFoundation
#if os(iOS)
import AVKit
#endif
import Foundation
import MediaPlayer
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
    public private(set) var isPlaying: Bool = false {
        didSet {
            if oldValue != isPlaying { syncBackgroundPlayback() }
        }
    }
    public private(set) var isBuffering: Bool = false
    public private(set) var currentTimeSec: Double = 0
    public private(set) var durationSec: Double = 0
    public private(set) var naturalAspectRatio: Double = 0
    public private(set) var playbackRate: Double = 1.0
    public private(set) var volume: Float = 1.0
    public private(set) var isMuted: Bool = false
    public private(set) var activeSubtitle: SubtitleCue?
    public private(set) var selectedSubtitleID: String = ""
    public private(set) var pendingSubtitleID: String?
    public private(set) var subtitleErrorMessage: String?
    public private(set) var danmakuEngine = DanmakuEngine()
    public private(set) var currentDanmakuSegment: Int = 0
    public private(set) var danmakuWakeNonce: UInt64 = 0
    public private(set) var currentChapter: CoreChapter?
    let countdown = PlaybackCountdown()
    public var sleepTimerRemainingSec: Int? { countdown.remaining }
    public var sleepTimerSelection: Int { countdown.selection }
    public private(set) var errorMessage: String?

    public var onEpisodeFinished: (() -> Void)?
    public var onPeriodicProgress: (() -> Void)?

    private final class CleanupBox: @unchecked Sendable {
        let player: AVPlayer
        var timeObserver: Any?
        var stallCheck: Task<Void, Never>?
        var endObserver: (any NSObjectProtocol)?
        var failedObserver: (any NSObjectProtocol)?
        var statusObservation: NSKeyValueObservation?

        init(player: AVPlayer) {
            self.player = player
        }

        func removeItemObservers() {
            stallCheck?.cancel()
            stallCheck = nil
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
    @ObservationIgnored private var subtitleGeneration: UInt64 = 0
    @ObservationIgnored private var subtitleRequest: Task<Void, Never>?
    @ObservationIgnored private var danmakuRequest: UUID?
    @ObservationIgnored private var progressReportCounter = 0
    @ObservationIgnored private var progressElapsedSec: Double = 0
    @ObservationIgnored private var inBackground = false
    @ObservationIgnored private var isHUDVisible = true
    @ObservationIgnored private var currentObserverInterval: Double = 0
    @ObservationIgnored private var currentOfflineURL: URL?
    @ObservationIgnored private var backgroundProgressTask: Task<Void, Never>?
    // Initial HLS seek may report an earlier keyframe, even when no media
    // ever arrived. Do not move the saved resume point back on each retry.
    @ObservationIgnored private var pendingResume: Double?
    @ObservationIgnored private var finishHandled = false
    @ObservationIgnored private var regularRate = 1.0
    @ObservationIgnored private var seekingOnLoad = false
    @ObservationIgnored private var isSeeking = false
    @ObservationIgnored private var seekGeneration: UInt64 = 0

    var isInBackgroundMode: Bool { inBackground }
    var activeObserverIntervalSec: Double { currentObserverInterval }

    static func foregroundObserverInterval(hudVisible: Bool, hasSubtitles: Bool) -> Double {
        (hudVisible || hasSubtitles) ? 0.25 : 1.0
    }

    var desiredForegroundObserverInterval: Double {
        Self.foregroundObserverInterval(hudVisible: isHUDVisible, hasSubtitles: !subtitleEngine.cues.isEmpty)
    }

    static func preferredForwardBufferDuration(isLive: Bool) -> Double {
        isLive ? 0 : 12
    }

    func shouldApplyObservedTime(_ sec: Double) -> Bool {
        guard sec.isFinite && sec >= 0 else { return false }
        if isSeeking { return false }
        if let resume = pendingResume {
            guard sec >= resume else { return false }
            pendingResume = nil
        }
        return true
    }

    public init() {
        self.cleanupBox = CleanupBox(player: player)
        player.automaticallyWaitsToMinimizeStalling = true
        updateForegroundTimeObserver()
    }

    deinit {
        subtitleRequest?.cancel()
        backgroundProgressTask?.cancel()
        cleanupBox.cleanup()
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
            if !usingYouTubePlayer, let item = player.currentItem {
                let sec = player.currentTime().seconds
                if shouldApplyObservedTime(sec) {
                    currentTimeSec = sec
                }
                let nextCue = subtitleEngine.activeCue(at: currentTimeSec)
                if nextCue != activeSubtitle {
                    activeSubtitle = nextCue
                }
                syncTimeDerivedState(at: currentTimeSec)
                let dur = item.duration.seconds
                if dur.isFinite && dur > 0 && abs(dur - durationSec) > 0.25 && (session?.streamType != "webm-vp9" || session?.durationSec == 0) {
                    durationSec = dur
                }
            }
            updateForegroundTimeObserver()
        }
        syncBackgroundPlayback()
    }

    public func setHUDVisible(_ visible: Bool) {
        guard isHUDVisible != visible else { return }
        isHUDVisible = visible
        updateForegroundTimeObserver()
    }

    private func syncBackgroundPlayback() {
        backgroundProgressTask?.cancel()
        backgroundProgressTask = nil
        syncStallCheck()
        guard inBackground, isPlaying, !usingYouTubePlayer, session != nil else { return }
        backgroundProgressTask = Task { [weak self] in
            while !Task.isCancelled {
                // Match AVPlayer's 60s audio offload buffer instead of waking AP every 15s.
                do { try await Task.sleep(for: .seconds(60)) } catch { return }
                guard !Task.isCancelled, let self, self.inBackground, self.isPlaying,
                      !self.usingYouTubePlayer, self.session != nil else { return }
                if let item = self.player.currentItem {
                    let sec = self.player.currentTime().seconds
                    if self.shouldApplyObservedTime(sec) {
                        self.currentTimeSec = sec
                        self.syncTimeDerivedState(at: sec)
                    }
                    let dur = item.duration.seconds
                    if dur.isFinite && dur > 0 && abs(dur - self.durationSec) > 0.25 && (self.session?.streamType != "webm-vp9" || self.session?.durationSec == 0) {
                        self.durationSec = dur
                    }
                }
                self.onPeriodicProgress?()
            }
        }
    }

    /// Runs the 8s YouTube HLS stall watchdog only while actively playing or
    /// seeking on load in the foreground; cancelled immediately when paused or backgrounded.
    private func syncStallCheck() {
        let shouldRun = !inBackground
            && (isPlaying || seekingOnLoad)
            && !usingYouTubePlayer
            && session?.source == "youtube"
            && session?.isLive == false
            && currentOfflineURL == nil
            && !waitingForVideo
            && errorMessage == nil
            && player.currentItem != nil
        guard shouldRun, let item = player.currentItem else {
            cleanupBox.stallCheck?.cancel()
            cleanupBox.stallCheck = nil
            return
        }
        guard cleanupBox.stallCheck == nil else { return }
        cleanupBox.stallCheck = Task { @MainActor [weak self, weak item] in
            defer {
                if let self {
                    self.cleanupBox.stallCheck = nil
                }
            }
            var last: Double?
            while !Task.isCancelled {
                do { try await Task.sleep(for: .seconds(8)) } catch { return }
                guard let self, let item, self.player.currentItem === item,
                      !self.inBackground, (self.isPlaying || self.seekingOnLoad),
                      self.errorMessage == nil else { return }
                let seconds = item.currentTime().seconds
                let current = seconds.isFinite ? seconds : 0
                if let last, abs(current - last) < 0.1 {
                    self.pause()
                    self.isBuffering = false
                    self.errorMessage = "YouTube 视频流长时间无响应，请重试或用官方播放器续播。"
                    item.cancelPendingSeeks()
                    return
                }
                last = current
            }
        }
    }

    var isStallCheckActive: Bool {
        cleanupBox.stallCheck != nil
    }

    public func load(
        session: CorePlaySession,
        client: CoreClient,
        defaultSpeed: Double,
        preferBilingualSubtitles: Bool,
        enableBiliSubtitles: Bool = false,
        offlineURL: URL? = nil,
        overrideStartAtSec: Int? = nil
    ) async {
        let sameEpisode = overrideStartAtSec != nil && self.session?.source == session.source
            && self.session?.id == session.id && self.session?.currentEpisodeIndex == session.currentEpisodeIndex
        let autoplay = !sameEpisode || isPlaying || errorMessage != nil
        let rate = sameEpisode ? regularRate : defaultSpeed
        if !sameEpisode && countdown.selection == -1 { countdown.cancel() }
        resetItem(keepSessionMetadata: false)
        let initialSubtitleGeneration = subtitleGeneration
        finishHandled = false
        self.session = session
        self.currentOfflineURL = offlineURL
        waitingForVideo = session.streamType == "webm-vp9"
        self.durationSec = Double(max(session.durationSec, 0))
        let effectiveStart = overrideStartAtSec ?? max(session.resumePositionSec, session.skipIntroSec)
        self.currentTimeSec = Double(max(effectiveStart, 0))
        pendingResume = session.source == "youtube" && effectiveStart > 0 ? currentTimeSec : nil
        self.naturalAspectRatio = session.aspectRatio > 0 ? session.aspectRatio : (session.isVertical ? 9.0 / 16.0 : 0)
        self.syncTimeDerivedState(at: self.currentTimeSec)
        regularRate = rate
        playbackRate = rate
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
        #if os(iOS)
        let titleItem = AVMutableMetadataItem()
        titleItem.identifier = .commonIdentifierTitle
        titleItem.value = (session.subtitle.isEmpty ? session.title : session.subtitle) as NSString
        titleItem.extendedLanguageTag = "und"
        var externalMeta: [AVMetadataItem] = [titleItem]
        if !session.author.isEmpty {
            let artistItem = AVMutableMetadataItem()
            artistItem.identifier = .commonIdentifierArtist
            artistItem.value = session.author as NSString
            artistItem.extendedLanguageTag = "und"
            externalMeta.append(artistItem)
        }
        item.externalMetadata = externalMeta
        #endif
        #if os(macOS)
        // Keep native surround rendering without synthesizing a spatial mix
        // for every mono/stereo video on the Mac.
        if !UserDefaults.standard.bool(forKey: Self.spatializeStereoKey) {
            item.allowedAudioSpatializationFormats = .multichannel
        }
        #endif
        item.preferredForwardBufferDuration = Self.preferredForwardBufferDuration(isLive: session.isLive)
        player.replaceCurrentItem(with: item)
        updateNowPlaying()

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
                self.finishPlayback()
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
            let tol = CMTime(seconds: sameEpisode ? 0.25 : 1.0, preferredTimescale: 600)
            seekingOnLoad = true
            syncStallCheck()
            await player.seek(to: cm, toleranceBefore: tol, toleranceAfter: tol)
            guard self.player.currentItem === item, seekingOnLoad else { return }
            seekingOnLoad = false
            syncStallCheck()
        }
        guard self.session?.sessionId == session.sessionId, !usingYouTubePlayer, errorMessage == nil else { return }
        if autoplay && !countdown.expireIfDue() { play() }

        // Default subtitle selection:
        // - Bilibili respects `enableBiliSubtitles` (default OFF).
        // - YouTube respects `preferBilingualSubtitles` ("YouTube 默认开启中英双语字幕");
        //   when disabled in Settings, do not auto-enable any subtitle track.
        let autoLoadSubtitles: Bool = switch session.source {
        case "bili": enableBiliSubtitles
        case "youtube": preferBilingualSubtitles
        default: true
        }
        // A manual choice (including Off) during the initial seek takes precedence.
        if autoLoadSubtitles && subtitleGeneration == initialSubtitleGeneration && !session.subtitles.isEmpty {
            let pick = (preferBilingualSubtitles ? session.subtitles.first(where: \.bilingual) : nil)
                ?? session.subtitles.first
            if let pick {
                await selectSubtitle(pick, client: client)
            }
        }
    }

    public private(set) var waitingForVideo = false

    public func webVideoState(sessionID: String, ready: Bool, failed: Bool) {
        guard !usingYouTubePlayer, session?.sessionId == sessionID, session?.streamType == "webm-vp9" else { return }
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

    public private(set) var usingYouTubePlayer = false
    @ObservationIgnored public var youtubeCommand: ((String) -> Void)?

    @discardableResult
    public func useYouTubePlayer(sessionID: String) -> Bool {
        guard !usingYouTubePlayer, let session, session.sessionId == sessionID,
              session.source == "youtube", !session.isLive, !session.sessionId.hasPrefix("offline-"),
              session.id.wholeMatch(of: /[A-Za-z0-9_-]{11}/) != nil else { return false }
        cleanupBox.removeItemObservers()
        usingYouTubePlayer = true
        player.pause()
        player.replaceCurrentItem(with: nil)
        isPlaying = false
        waitingForVideo = false
        isBuffering = false
        progressReportCounter = 0
        progressElapsedSec = 0
        errorMessage = nil
        pendingResume = currentTimeSec
        return true
    }

    public func youtubePlayerUpdate(sessionID: String, state: Int, seconds: Double, duration: Double) {
        guard usingYouTubePlayer, session?.sessionId == sessionID,
              seconds.isFinite, seconds >= 0, duration.isFinite, duration > 0,
              seconds <= duration + 1, [0, 1, 2, 3].contains(state) else { return }
        isPlaying = state == 1
        isBuffering = state == 3
        // Startup/buffering events may report zero before the requested seek lands.
        if let start = pendingResume {
            guard state == 1, seconds >= start else { return }
            pendingResume = nil
        }
        guard state != 3 else { return }
        currentTimeSec = seconds
        durationSec = duration
        syncTimeDerivedState(at: seconds)
        progressReportCounter += 1
        if progressReportCounter >= 15 || state != 1 {
            progressReportCounter = 0
            onPeriodicProgress?()
        }
        if state == 1 { finishHandled = false }
        if state == 0 { finishPlayback() }
    }

    private func finishPlayback() {
        guard !finishHandled else { return }
        finishHandled = true
        isPlaying = false
        isBuffering = false
        updateNowPlaying()
        if !countdown.stopAtEnd() { onEpisodeFinished?() }
    }

    public func play() {
        finishHandled = false
        if usingYouTubePlayer { youtubeCommand?("playVideo()"); updateNowPlaying(); return }
        if waitingForVideo { isPlaying = true; updateNowPlaying(); return }
        player.playImmediately(atRate: Float(playbackRate))
        isPlaying = true
        syncStallCheck()
        updateNowPlaying()
    }

    public func pause() {
        seekingOnLoad = false
        if usingYouTubePlayer { youtubeCommand?("pauseVideo()") }
        player.pause()
        isPlaying = false
        syncStallCheck()
        updateNowPlaying()
    }

    public func togglePlayPause() {
        isPlaying ? pause() : play()
    }

    public func seek(to seconds: Double) {
        finishHandled = false
        pendingResume = nil
        let clamped = max(0, min(seconds, durationSec > 0 ? durationSec : seconds))
        currentTimeSec = clamped
        if usingYouTubePlayer {
            isSeeking = false
            seekGeneration &+= 1
            danmakuWakeNonce &+= 1
            youtubeCommand?("seekTo(\(clamped), true)")
            updateNowPlaying()
            return
        }
        seekGeneration &+= 1
        danmakuWakeNonce &+= 1
        let gen = seekGeneration
        if player.currentItem != nil {
            isSeeking = true
            let cm = CMTime(seconds: clamped, preferredTimescale: 600)
            player.seek(
                to: cm,
                toleranceBefore: CMTime(seconds: 0.25, preferredTimescale: 600),
                toleranceAfter: CMTime(seconds: 0.25, preferredTimescale: 600)
            ) { [weak self] _ in
                Task { @MainActor [weak self] in
                    guard let self, self.seekGeneration == gen else { return }
                    self.isSeeking = false
                }
            }
        } else {
            isSeeking = false
        }
        let nextCue = subtitleEngine.activeCue(at: clamped)
        if nextCue != activeSubtitle {
            activeSubtitle = nextCue
        }
        syncTimeDerivedState(at: clamped)
        updateNowPlaying()
    }

    public func skip(by deltaSeconds: Double) {
        seek(to: currentTimeSec + deltaSeconds)
    }

    public func setRate(_ rate: Double) {
        regularRate = max(0.5, min(3.0, rate))
        setTemporaryRate(nil)
    }

    public func setTemporaryRate(_ rate: Double?) {
        playbackRate = rate.map { max(0.5, min(3.0, $0)) } ?? regularRate
        if usingYouTubePlayer { youtubeCommand?("setPlaybackRate(\(playbackRate))"); updateNowPlaying(); return }
        if isPlaying && !waitingForVideo {
            player.rate = Float(playbackRate)
        }
        updateNowPlaying()
    }

    private func invalidateSubtitleRequest() {
        subtitleGeneration &+= 1
        subtitleRequest?.cancel()
        subtitleRequest = nil
        pendingSubtitleID = nil
        subtitleErrorMessage = nil
    }

    public func disableSubtitles() {
        invalidateSubtitleRequest()
        subtitleEngine = SubtitleEngine()
        selectedSubtitleID = ""
        activeSubtitle = nil
        updateForegroundTimeObserver()
    }

    /// Register the user's choice synchronously, before a later tap or item change.
    @discardableResult
    public func requestSubtitle(_ sub: CoreSubtitle, client: CoreClient) -> Task<Void, Never>? {
        startSubtitleRequest(sub) { try await client.subtitleText(url: sub.url) }
    }

    public func selectSubtitle(_ sub: CoreSubtitle?, client: CoreClient) async {
        guard let sub else {
            disableSubtitles()
            return
        }
        guard !Task.isCancelled, let task = requestSubtitle(sub, client: client) else { return }
        await withTaskCancellationHandler {
            await task.value
        } onCancel: {
            task.cancel()
        }
    }

    func startSubtitleRequest(
        _ sub: CoreSubtitle, fetch: @escaping @Sendable () async throws -> String
    ) -> Task<Void, Never>? {
        guard let session, session.subtitles.contains(sub) else { return nil }
        invalidateSubtitleRequest()
        let generation = subtitleGeneration
        let sessionID = session.sessionId
        pendingSubtitleID = sub.id
        let task = Task { [weak self] in
            let parsed = try? await SubtitleEngine.load(fetch: fetch)
            guard let self, self.subtitleGeneration == generation,
                  self.session?.sessionId == sessionID else { return }
            self.subtitleRequest = nil
            self.pendingSubtitleID = nil
            guard !Task.isCancelled else { return }
            guard let parsed, !parsed.cues.isEmpty else {
                let name = sub.label.isEmpty ? "字幕" : "字幕「\(sub.label)」"
                self.subtitleErrorMessage = "\(name)加载失败，请重试或选择其他轨道。"
                return
            }
            self.subtitleEngine = parsed
            self.selectedSubtitleID = sub.id
            self.activeSubtitle = parsed.activeCue(at: self.currentTimeSec)
            self.updateForegroundTimeObserver()
        }
        subtitleRequest = task
        return task
    }

    public func loadDanmakuIfNeeded(client: CoreClient, enabled: Bool) async {
        guard !Task.isCancelled else { return }
        guard enabled, let info = session?.danmaku, info.supported, !info.endpoint.isEmpty else {
            danmakuRequest = nil
            danmakuEngine = DanmakuEngine()
            return
        }
        await loadDanmakuSegment { index in
            try await client.danmaku(endpoint: info.endpoint, segment: index)
        }
    }

    func loadDanmakuSegment(fetch: (Int) async throws -> [CoreDanmakuItem]) async {
        let index = currentDanmakuSegment
        guard danmakuRequest == nil, !danmakuEngine.contains(index) else { return }
        let request = UUID()
        danmakuRequest = request
        defer {
            if danmakuRequest == request { danmakuRequest = nil }
        }
        guard let batch = try? await fetch(index), !Task.isCancelled, danmakuRequest == request else { return }
        let segment = await DanmakuEngine.Segment.prepare(batch)
        guard !Task.isCancelled, danmakuRequest == request else { return }
        danmakuEngine.install(segment, at: index)
    }

    /// Sets a sleep timer: positive minutes count down; `0` cancels; `-1` stops at end of current episode.
    public func setSleepTimer(minutes: Int) {
        countdown.set(minutes: minutes) { [weak self] in
            self?.finishHandled = true
            self?.pause()
        }
    }

    private func syncTimeDerivedState(at sec: Double) {
        let seg = DanmakuEngine.segmentIndex(at: sec)
        if seg != currentDanmakuSegment {
            danmakuRequest = nil
            danmakuEngine.retain(around: seg)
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
    nonisolated static func stepEpisodePosition(currentPos: Int, totalCount: Int, delta: Int) -> Int? {
        guard totalCount > 1 else { return nil }
        let next = currentPos + delta
        guard next >= 0 && next < totalCount else { return nil }
        return next
    }

    /// Suppresses automatic HUD pop-ups when the player seamlessly auto-advances to the next episode/season.
    public nonisolated static func shouldSuppressHUDReveal(
        sessionID: String,
        lastAutoAdvancedSessionID: String
    ) -> Bool {
        !sessionID.isEmpty && sessionID == lastAutoAdvancedSessionID
    }

    public nonisolated static func canAutoHideHUD(
        playing: Bool, voiceOver: Bool, scrubbing: Bool, hovering: Bool, hasError: Bool,
        fullKeyboardAccess: Bool = false
    ) -> Bool {
        playing && !voiceOver && !scrubbing && !hovering && !hasError && !fullKeyboardAccess
    }

    /// Pauses caused by seamless episode auto-advance must not reveal the HUD/progress bar.
    public nonisolated static func shouldRevealHUDOnPause(isAutoAdvancing: Bool) -> Bool {
        !isAutoAdvancing
    }

    /// On iPhone, only landscape videos may rotate to landscape fullscreen; portrait videos stay portrait-locked.
    /// iPad always allows all interface orientations.
    nonisolated static func allowsLandscapeRotation(isPortraitVideo: Bool, isPhone: Bool) -> Bool {
        isPhone ? !isPortraitVideo : true
    }

    /// Fully releases the hardware video decoder and buffers.
    public func teardown(keepSessionMetadata: Bool = false) {
        countdown.cancel()
        resetItem(keepSessionMetadata: keepSessionMetadata)
    }

    private func resetItem(keepSessionMetadata: Bool) {
        seekingOnLoad = false
        isSeeking = false
        seekGeneration &+= 1
        youtubeCommand = nil
        usingYouTubePlayer = false
        cleanupBox.removeItemObservers()
        player.pause()
        waitingForVideo = false
        player.replaceCurrentItem(with: nil)
        player.volume = volume
        player.isMuted = isMuted
        isPlaying = false
        isBuffering = false
        disableSubtitles()
        danmakuEngine = DanmakuEngine()
        currentDanmakuSegment = 0
        currentChapter = nil
        danmakuRequest = nil
        progressReportCounter = 0
        progressElapsedSec = 0
        pendingResume = nil
        if !keepSessionMetadata {
            session = nil
            currentTimeSec = 0
            durationSec = 0
            errorMessage = nil
            naturalAspectRatio = 0
            MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
            AudioSessionCoordinator.shared.activate(.idle)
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
        if session.isLive {
            info[MPNowPlayingInfoPropertyIsLiveStream] = true
        } else if durationSec > 0 {
            info[MPMediaItemPropertyPlaybackDuration] = durationSec
        }
        MPNowPlayingInfoCenter.default().nowPlayingInfo = info
    }

    public func setVolume(_ value: Float) {
        let clamped = max(0, min(1, value))
        volume = clamped
        player.volume = clamped
        if clamped > 0 && isMuted {
            isMuted = false
            player.isMuted = false
        }
    }

    public func adjustVolume(by delta: Float) {
        let base: Float = isMuted ? 0 : volume
        setVolume(base + delta)
    }

    public func toggleMute() {
        isMuted.toggle()
        player.isMuted = isMuted
    }

    /// Dual-monitor safe macOS theater window policy: never hide on deactivate;
    /// keep covering the menu bar on the video's display when the user works on a
    /// different display, and drop to `.normal` only when another window on the same
    /// display takes focus.
    public static func macTheaterWindowHidesOnDeactivate() -> Bool {
        false
    }

    public static func macTheaterShouldCoverMenuBar(
        appActive: Bool,
        windowIsKey: Bool,
        otherAppActiveOnSameScreen: Bool = true
    ) -> Bool {
        if appActive {
            return windowIsKey
        }
        return !otherAppActiveOnSameScreen
    }

    static func shouldTrimResourcesInBackground(
        isPlayingVideo: Bool,
        isPlayingAudio: Bool,
        isSpeakingTTS: Bool,
        hasActiveDownloads: Bool
    ) -> Bool {
        !isPlayingVideo && !isPlayingAudio && !isSpeakingTTS && !hasActiveDownloads
    }

    private func updateForegroundTimeObserver() {
        guard !inBackground else { return }
        let target = desiredForegroundObserverInterval
        guard cleanupBox.timeObserver == nil || abs(currentObserverInterval - target) > 0.01 else { return }
        if let obs = cleanupBox.timeObserver {
            player.removeTimeObserver(obs)
            cleanupBox.timeObserver = nil
        }
        installTimeObserver(intervalSeconds: target)
    }

    private func installTimeObserver(intervalSeconds: Double) {
        currentObserverInterval = intervalSeconds
        let interval = CMTime(seconds: intervalSeconds, preferredTimescale: 600)
        cleanupBox.timeObserver = player.addPeriodicTimeObserver(forInterval: interval, queue: .main) { [weak self] time in
            let sec = time.seconds
            MainActor.assumeIsolated {
                guard let self, !self.inBackground, !self.usingYouTubePlayer, self.player.currentItem != nil else { return }
                if sec.isFinite && sec >= 0 {
                    if self.shouldApplyObservedTime(sec), abs(sec - self.currentTimeSec) >= 0.05 {
                        self.currentTimeSec = sec
                    }
                    let nextCue = self.subtitleEngine.activeCue(at: sec)
                    if nextCue != self.activeSubtitle {
                        self.activeSubtitle = nextCue
                    }
                    self.syncTimeDerivedState(at: self.currentTimeSec)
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
                    self.progressElapsedSec += intervalSeconds
                    if self.progressElapsedSec >= 15.0 {
                        self.progressElapsedSec = 0
                        self.onPeriodicProgress?()
                    }
                }
            }
        }
    }
}
