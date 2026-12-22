import AVFoundation
import Foundation
import Observation
import os

/// Maps chapter paragraph indices to audio millisecond offsets and back,
/// using exact Fanqie paragraph timestamps when plausibly aligned and falling
/// back to a deterministic Unicode-scalar-weighted timeline otherwise.
public struct FanqieAudioTimeline: Sendable, Equatable {
    public struct Entry: Sendable, Equatable {
        public let paragraphIndex: Int
        public let startMs: Int64
    }

    private struct SpeakableParagraph {
        let index: Int
        let runes: Int
        let weight: Double
    }

    private static let paragraphBreakBias = 3.2
    private static let titleBreakBias = 3.8
    private static let maxShortFirstParaGapMs: Int64 = 20_000
    private static let shortFirstParaRunes = 80

    public let entries: [Entry]
    public let durationMs: Int64
    public let isExact: Bool

    public var isEmpty: Bool { entries.isEmpty }

    public init(
        paragraphs: [String],
        durationMs: Int64,
        paraStartMs: [Int: Int64] = [:],
        chapterTitle: String = ""
    ) {
        let clampedDuration = max(0, durationMs)
        self.durationMs = clampedDuration

        var speakable: [SpeakableParagraph] = []
        speakable.reserveCapacity(paragraphs.count)
        for (idx, raw) in paragraphs.enumerated() {
            let normalized = Self.normalizeText(raw)
            guard !normalized.isEmpty else { continue }
            let tw = FanqieAudioAligner.textWeight(normalized)
            guard tw.hasSpoken else { continue }
            let runes = normalized.unicodeScalars.count
            speakable.append(SpeakableParagraph(
                index: idx,
                runes: runes,
                weight: tw.spoken + tw.pause + Self.paragraphBreakBias
            ))
        }
        if speakable.isEmpty {
            for (idx, raw) in paragraphs.enumerated() {
                let normalized = Self.normalizeText(raw)
                guard !normalized.isEmpty else { continue }
                let runes = normalized.unicodeScalars.count
                speakable.append(SpeakableParagraph(
                    index: idx,
                    runes: runes,
                    weight: Double(runes) + Self.paragraphBreakBias
                ))
            }
        }
        guard !speakable.isEmpty else {
            self.entries = []
            self.isExact = false
            return
        }

        if let aligned = Self.alignedStarts(speakable: speakable, durationMs: clampedDuration, paraStartMs: paraStartMs) {
            self.entries = zip(speakable, aligned).map { Entry(paragraphIndex: $0.index, startMs: $1) }
            self.isExact = true
            return
        }

        let normTitle = Self.normalizeText(chapterTitle)
        let titleWeight: Double
        if !normTitle.isEmpty && !FanqieAudioAligner.titleIncludedInFirstParagraph(chapterTitle: normTitle, paragraphs: paragraphs) {
            let tw = FanqieAudioAligner.textWeight(normTitle)
            titleWeight = tw.spoken + tw.pause + Self.titleBreakBias
        } else {
            titleWeight = 0
        }

        self.entries = Self.weightedEntries(speakable: speakable, durationMs: clampedDuration, titleWeight: titleWeight)
        self.isExact = false
    }

    public func startMs(forParagraph paragraphIndex: Int) -> Int64 {
        guard !entries.isEmpty else { return 0 }
        var low = 0
        var high = entries.count
        while low < high {
            let mid = low + (high - low) / 2
            if entries[mid].paragraphIndex < paragraphIndex {
                low = mid + 1
            } else {
                high = mid
            }
        }
        if low == 0 { return entries[0].startMs }
        if low >= entries.count { return entries[entries.count - 1].startMs }
        if entries[low].paragraphIndex == paragraphIndex { return entries[low].startMs }
        let prev = entries[low - 1]
        let next = entries[low]
        if next.paragraphIndex - paragraphIndex <= paragraphIndex - prev.paragraphIndex {
            return next.startMs
        }
        return prev.startMs
    }

    public func paragraph(atMs positionMs: Int64) -> Int {
        position(atMs: positionMs).paragraph
    }

    public func position(atMs positionMs: Int64) -> (paragraph: Int, progress: Double) {
        let full = detailedPosition(atMs: positionMs)
        return (full.paragraph, full.progress)
    }

    public func detailedPosition(atMs positionMs: Int64) -> (paragraph: Int, progress: Double, isTitle: Bool) {
        guard !entries.isEmpty else { return (0, 0, false) }
        if positionMs < entries[0].startMs {
            return (entries[0].paragraphIndex, 0, entries[0].startMs >= 400)
        }
        if positionMs == entries[0].startMs {
            return (entries[0].paragraphIndex, 0, false)
        }
        var low = 0
        var high = entries.count
        while low < high {
            let mid = low + (high - low) / 2
            if entries[mid].startMs <= positionMs {
                low = mid + 1
            } else {
                high = mid
            }
        }
        let idx = min(max(0, low - 1), entries.count - 1)
        let entry = entries[idx]
        let endMs = idx + 1 < entries.count ? entries[idx + 1].startMs : durationMs
        let progress: Double
        if endMs > entry.startMs {
            let raw = Double(positionMs - entry.startMs) / Double(endMs - entry.startMs)
            progress = min(max(0, raw), 0.999)
        } else {
            progress = 0
        }
        return (entry.paragraphIndex, progress, false)
    }

    public static func normalizeText(_ raw: String) -> String {
        raw.replacingOccurrences(of: "\u{3000}", with: " ")
            .components(separatedBy: .whitespacesAndNewlines)
            .filter { !$0.isEmpty }
            .joined(separator: " ")
    }

    private static func weightedEntries(
        speakable: [SpeakableParagraph],
        durationMs: Int64,
        titleWeight: Double = 0
    ) -> [Entry] {
        let totalWeight = titleWeight + speakable.reduce(0.0) { $0 + $1.weight }
        var cumulative = titleWeight
        var built: [Entry] = []
        built.reserveCapacity(speakable.count)
        for (k, item) in speakable.enumerated() {
            var startMs: Int64 = 0
            if (k > 0 || titleWeight > 0), durationMs > 0, totalWeight > 0 {
                let raw = Int64((Double(durationMs) * cumulative / totalWeight).rounded())
                startMs = min(durationMs, max(0, raw))
            }
            built.append(Entry(paragraphIndex: item.index, startMs: startMs))
            cumulative += item.weight
        }
        return built
    }

    private static func alignedStarts(
        speakable: [SpeakableParagraph],
        durationMs: Int64,
        paraStartMs: [Int: Int64]
    ) -> [Int64]? {
        guard durationMs > 0, paraStartMs.count >= 2 else { return nil }
        var mapped: [(pos: Int, startMs: Int64)] = []
        mapped.reserveCapacity(speakable.count)
        var prev: Int64 = 0
        for (k, sp) in speakable.enumerated() {
            guard let ms = paraStartMs[sp.index] else { continue }
            guard ms >= 0, ms < durationMs else { return nil }
            if !mapped.isEmpty, ms < prev { return nil }
            prev = ms
            mapped.append((pos: k, startMs: ms))
        }
        guard mapped.count >= 2 else { return nil }

        // Reject timestamps distorted by human-narrated audiobook intro jingles.
        if speakable.count >= 2, mapped[0].pos == 0, mapped[1].pos == 1 {
            let s0 = mapped[0].startMs
            let s1 = mapped[1].startMs
            if speakable[0].runes < shortFirstParaRunes, s1 - s0 > maxShortFirstParaGapMs {
                return nil
            }
            if speakable.count >= 6, s1 > durationMs / 3 {
                return nil
            }
        }

        var starts = Array(repeating: Int64(0), count: speakable.count)
        for mp in mapped {
            starts[mp.pos] = mp.startMs
        }
        if let first = mapped.first, first.pos > 0 {
            interpolate(&starts, speakable: speakable, from: 0, to: first.pos, startAt: 0, endAt: first.startMs, includeFrom: true)
        }
        for i in 0..<(mapped.count - 1) {
            let left = mapped[i]
            let right = mapped[i + 1]
            if right.pos > left.pos + 1 {
                interpolate(&starts, speakable: speakable, from: left.pos, to: right.pos, startAt: left.startMs, endAt: right.startMs, includeFrom: false)
            }
        }
        if let last = mapped.last, last.pos < speakable.count - 1 {
            interpolate(&starts, speakable: speakable, from: last.pos, to: speakable.count, startAt: last.startMs, endAt: durationMs, includeFrom: false)
        }
        return starts
    }

    private static func interpolate(
        _ starts: inout [Int64],
        speakable: [SpeakableParagraph],
        from: Int,
        to: Int,
        startAt: Int64,
        endAt: Int64,
        includeFrom: Bool
    ) {
        let span = max(0, endAt - startAt)
        var totalWeight = 0.0
        for k in from..<to {
            totalWeight += speakable[k].weight
        }
        var cumulative = 0.0
        for k in from..<to {
            if k > from || includeFrom {
                let offset = totalWeight > 0 ? Int64((Double(span) * cumulative / totalWeight).rounded()) : 0
                starts[k] = min(endAt, max(startAt, startAt + offset))
            }
            cumulative += speakable[k].weight
        }
    }
}

/// Multi-engine speech synthesizer for Fanqie novels:
/// - Engine 1: Fanqie Official AI Reading (`GET /api/v1/fanqie/audio/play` via Go Core loopback proxy)
///   with multi-voice tone selection and automatic fallback to Apple native offline speech
/// - Engine 2: OpenAI-compatible `/audio/speech` endpoint (OpenAI, Fish Speech, Kokoro, ChatTTS)
///   with automatic fallback to Apple native speech on network failure
/// - Engine 3: Apple native offline `AVSpeechSynthesizer` (zero network, works completely offline)
@Observable
@MainActor
public final class DualEngineTTS: NSObject, AVSpeechSynthesizerDelegate, AVAudioPlayerDelegate {
    public private(set) var isSpeaking: Bool = false
    public private(set) var isPaused: Bool = false
    public private(set) var currentParagraphIndex: Int = 0
    public private(set) var currentParagraphProgress: Double = 0
    public private(set) var isSpeakingTitle: Bool = false
    public private(set) var isExactTimeline: Bool = false
    public private(set) var activeEngineLabel: String = "番茄官方 AI 朗读"
    public private(set) var fallbackNotice: String?

    public var onChapterFinished: (() -> Void)?

    private final class CleanupBox: @unchecked Sendable {
        var streamEndObserver: (any NSObjectProtocol)?
        var streamFailedObserver: (any NSObjectProtocol)?
        var streamStatusObservation: NSKeyValueObservation?
        var timeObserverPlayer: AVPlayer?
        var timeObserver: Any?
        var activeOfficialSessionId: String?
        var activeClient: CoreClient?
        var networkTask: Task<Void, Never>?
        var alignmentTask: Task<Void, Never>?
        var streamPollTask: Task<Void, Never>?
        var localAudioFileURL: URL?
        var streamPauseContinuation: CheckedContinuation<Void, Never>?

        func wakeStreamPoll() {
            let cont = streamPauseContinuation
            streamPauseContinuation = nil
            cont?.resume()
        }

        func removeStreamObservers() {
            alignmentTask?.cancel()
            alignmentTask = nil
            if let fileURL = localAudioFileURL {
                localAudioFileURL = nil
                try? FileManager.default.removeItem(at: fileURL)
            }
            if let obs = timeObserver, let player = timeObserverPlayer {
                player.removeTimeObserver(obs)
            }
            timeObserver = nil
            timeObserverPlayer = nil
            if let obs = streamEndObserver {
                NotificationCenter.default.removeObserver(obs)
                streamEndObserver = nil
            }
            if let obs = streamFailedObserver {
                NotificationCenter.default.removeObserver(obs)
                streamFailedObserver = nil
            }
            streamStatusObservation?.invalidate()
            streamStatusObservation = nil
        }

        func cleanup() {
            networkTask?.cancel()
            networkTask = nil
            streamPollTask?.cancel()
            streamPollTask = nil
            wakeStreamPoll()
            removeStreamObservers()
            if let sid = activeOfficialSessionId, let client = activeClient {
                activeOfficialSessionId = nil
                Task { try? await client.closePlay(sessionId: sid) }
            }
        }
    }

    private let synthesizer = AVSpeechSynthesizer()
    private var activeUtteranceID: ObjectIdentifier?
    private var audioPlayer: AVAudioPlayer?
    private var streamPlayer: AVPlayer?
    private let cleanupBox = CleanupBox()
    private var paragraphs: [String] = []
    private var bookTitle: String = ""
    private var chapterTitle: String = ""
    private var settings = ReaderSettings()
    private var chapterTimeline = FanqieAudioTimeline(paragraphs: [], durationMs: 0)
    private var chapterDurationMs: Int64 = 0
    private var chapterParaStartMs: [Int: Int64] = [:]
    private var pendingInitialSeekMs: Int64?
    private var pendingInitialParagraph: Int?
    private var isSeekingInitialPosition = false
    private var officialStartedAt: Date?
    private var officialRequestedStartParagraph: Int = 0
    private var isStreamMode = false
    private var streamSegments: [CoreFanqieAudioStreamSegment] = []
    private var streamSeenKeys: Set<String> = []
    private var streamIndex = 0
    private(set) var streamIsEnd = false
    private var streamTaskId = ""
    private var streamSessionId = ""
    private var streamToneTitle = ""
    private(set) var waitingForNextSegment = false
    private var streamGeneration = 0
    @ObservationIgnored private var pendingAlignment: PendingAlignment?

    private struct PendingAlignment {
        weak var player: AVPlayer?
        let alignURL: URL
        let predownloadedURL: URL?
        let alignFileExt: String
        let alignTitle: String
        let alignParagraphs: [String]
        let alignBookId: String
        let alignItemId: String
        let resolvedToneId: Int64
        let alignSession: URLSession
    }

    private static var didSweepTempAudio = false
    private static let maxInitialEmptyStreamPolls = 12
    private static let maxInitialWarmupStreamPolls = 120

    public override init() {
        super.init()
        synthesizer.delegate = self
        if !Self.didSweepTempAudio {
            Self.didSweepTempAudio = true
            Task.detached(priority: .utility) {
                Self.sweepStaleChapterTempFiles()
            }
        }
    }

    nonisolated static func sweepStaleChapterTempFiles(in directory: URL = FileManager.default.temporaryDirectory) {
        guard let entries = try? FileManager.default.contentsOfDirectory(
            at: directory,
            includingPropertiesForKeys: nil
        ) else { return }
        for url in entries where url.lastPathComponent.hasPrefix("fq-chapter-") {
            try? FileManager.default.removeItem(at: url)
        }
    }

    deinit {
        cleanupBox.cleanup()
    }

    public func start(
        paragraphs: [String],
        fromParagraph: Int,
        settings: ReaderSettings,
        client: CoreClient? = nil,
        bookId: String = "",
        itemId: String = "",
        bookTitle: String = "",
        chapterTitle: String = ""
    ) {
        stop(deactivateSession: false)
        guard !paragraphs.isEmpty else { return }
        self.paragraphs = paragraphs
        self.bookTitle = bookTitle
        self.chapterTitle = chapterTitle
        self.settings = settings
        self.cleanupBox.activeClient = client
        self.currentParagraphIndex = max(0, min(fromParagraph, paragraphs.count - 1))
        self.currentParagraphProgress = 0
        self.isSpeakingTitle = false
        self.isSpeaking = true
        self.isPaused = false
        self.fallbackNotice = nil

        AudioSessionCoordinator.shared.activate(.spokenAudio)

        if settings.ttsEngine == .fanqieOfficial, let client, !bookId.isEmpty, !itemId.isEmpty {
            activeEngineLabel = "番茄官方 AI 朗读"
            updateLiveActivity(force: true)
            startOfficialChapterAudio(
                client: client,
                bookId: bookId,
                itemId: itemId,
                toneId: settings.fanqieToneID,
                startParagraph: currentParagraphIndex
            )
        } else {
            updateLiveActivity(force: true)
            speakCurrentParagraph()
        }
    }

    public func pause() {
        guard isSpeaking, !isPaused else { return }
        isPaused = true
        if synthesizer.isSpeaking {
            synthesizer.pauseSpeaking(at: .word)
        }
        audioPlayer?.pause()
        streamPlayer?.pause()
        updateLiveActivity(force: true)
    }

    public func resume() {
        guard isSpeaking, isPaused else { return }
        isPaused = false
        wakeStreamPoll()
        updateLiveActivity(force: true)
        // The pending chapter request starts playback when it returns. Starting
        // a paragraph here would run system speech alongside the official audio.
        if settings.ttsEngine == .fanqieOfficial, cleanupBox.networkTask != nil { return }
        resumeCurrentAudio()
    }

    private func wakeStreamPoll() {
        cleanupBox.wakeStreamPoll()
    }

    private func waitWhilePaused() async {
        while isPaused && isSpeaking && isStreamMode && !Task.isCancelled {
            await withTaskCancellationHandler {
                await withCheckedContinuation { (cont: CheckedContinuation<Void, Never>) in
                    if !isPaused || !isSpeaking || !isStreamMode || Task.isCancelled {
                        cont.resume()
                        return
                    }
                    cleanupBox.wakeStreamPoll()
                    cleanupBox.streamPauseContinuation = cont
                }
            } onCancel: {
                Task { @MainActor [weak self] in
                    self?.wakeStreamPoll()
                }
            }
        }
    }

    private func resumeCurrentAudio() {
        if synthesizer.isPaused {
            synthesizer.continueSpeaking()
        } else if let audioPlayer {
            audioPlayer.play()
        } else if isStreamMode && waitingForNextSegment {
            if streamSegments.indices.contains(streamIndex), let client = cleanupBox.activeClient {
                waitingForNextSegment = false
                playOfficialStreamSegment(client: client)
            } else if streamIsEnd {
                waitingForNextSegment = false
                stop(deactivateSession: false)
                onChapterFinished?()
            }
            return
        } else if let streamPlayer {
            if pendingInitialSeekMs != nil || pendingInitialParagraph != nil || isSeekingInitialPosition {
                return
            }
            let rate = Float(max(0.75, min(2.5, settings.fanqiePlaybackRate)))
            streamPlayer.playImmediately(atRate: rate)
        } else if !synthesizer.isSpeaking {
            speakCurrentParagraph()
        }
    }

    public func togglePause() {
        isPaused ? resume() : pause()
    }

    public func updatePlaybackRate(_ rate: Double) {
        settings.fanqiePlaybackRate = max(0.75, min(2.5, rate))
        if let streamPlayer, isSpeaking, !isPaused, cleanupBox.networkTask == nil,
           pendingInitialSeekMs == nil, pendingInitialParagraph == nil, !isSeekingInitialPosition {
            streamPlayer.rate = Float(settings.fanqiePlaybackRate)
        }
        if isSpeaking {
            updateLiveActivity(force: true)
        }
    }

    public func stop() {
        stop(deactivateSession: true)
    }

    private func stop(deactivateSession: Bool) {
        let wasSpeaking = isSpeaking
        cleanupBox.networkTask?.cancel()
        cleanupBox.networkTask = nil
        activeUtteranceID = nil
        if synthesizer.isSpeaking || synthesizer.isPaused {
            synthesizer.stopSpeaking(at: .immediate)
        }
        audioPlayer?.stop()
        audioPlayer = nil
        teardownStreamPlayer()
        isSpeaking = false
        isPaused = false
        currentParagraphProgress = 0
        isSpeakingTitle = false
        if deactivateSession && wasSpeaking {
            AudioSessionCoordinator.shared.activate(.idle)
            LiveActivityBridge.shared.endAudio()
        }
    }

    private func updateLiveActivity(force: Bool) {
        guard isSpeaking else { return }
        let totalCount = max(1, paragraphs.count)
        let clampedIdx = max(0, min(currentParagraphIndex, totalCount - 1))
        let paraProgress = min(1.0, max(0.0, (Double(clampedIdx) + currentParagraphProgress) / Double(totalCount)))

        var progress = paraProgress
        var timerStart: Date?
        var timerEnd: Date?
        var trailingText = "\(clampedIdx + 1)/\(totalCount)"

        if !isStreamMode, chapterDurationMs > 0, let player = streamPlayer {
            let totalSec = Double(chapterDurationMs) / 1000.0
            let currentSec = player.currentTime().seconds
            if totalSec > 0, currentSec.isFinite, currentSec >= 0 {
                progress = min(1.0, max(0.0, currentSec / totalSec))
                let remSec = max(0, Int(totalSec - currentSec))
                let remMin = max(1, (remSec + 59) / 60)
                trailingText = "\(remMin)m"
                let rate = max(0.75, min(2.5, settings.fanqiePlaybackRate))
                if !isPaused && rate > 0 {
                    let now = Date()
                    timerStart = now.addingTimeInterval(-currentSec / rate)
                    timerEnd = now.addingTimeInterval(max(1.0, (totalSec - currentSec) / rate))
                }
            }
        }

        let title = bookTitle.isEmpty ? (chapterTitle.isEmpty ? "番茄听书" : chapterTitle) : bookTitle
        let subtitle = chapterTitle.isEmpty ? activeEngineLabel : chapterTitle
        LiveActivityBridge.shared.updateAudio(
            source: AppleMode.fanqie.rawValue,
            title: title,
            subtitle: subtitle,
            progress: progress,
            isPlaying: !isPaused,
            trailingText: trailingText,
            accentHex: AppleMode.fanqie.darkAccentHex,
            timerStartDate: timerStart,
            timerEndDate: timerEnd,
            force: force
        )
    }

    private func teardownStreamPlayer() {
        cleanupBox.streamPollTask?.cancel()
        cleanupBox.streamPollTask = nil
        wakeStreamPoll()
        pendingAlignment = nil
        cleanupBox.removeStreamObservers()
        streamPlayer?.pause()
        streamPlayer?.replaceCurrentItem(with: nil)
        streamPlayer = nil
        chapterTimeline = FanqieAudioTimeline(paragraphs: [], durationMs: 0)
        chapterDurationMs = 0
        chapterParaStartMs = [:]
        isExactTimeline = false
        pendingInitialSeekMs = nil
        pendingInitialParagraph = nil
        isSeekingInitialPosition = false
        officialStartedAt = nil
        officialRequestedStartParagraph = 0
        isStreamMode = false
        streamSegments = []
        streamSeenKeys = []
        streamIndex = 0
        streamIsEnd = false
        streamTaskId = ""
        streamSessionId = ""
        streamToneTitle = ""
        waitingForNextSegment = false
        streamGeneration += 1
        if let sid = cleanupBox.activeOfficialSessionId, let client = cleanupBox.activeClient {
            cleanupBox.activeOfficialSessionId = nil
            Task { try? await client.closePlay(sessionId: sid) }
        }
    }

    func switchOfficialTone(_ toneId: Int64, bookId: String, itemId: String,
                            onFailure: @escaping @MainActor (Int64) -> Void) {
        guard isSpeaking, settings.ttsEngine == .fanqieOfficial,
              let client = cleanupBox.activeClient, !bookId.isEmpty, !itemId.isEmpty else { return }
        // Freeze the position without changing the user's pause/resume intent.
        streamPlayer?.pause()
        startOfficialChapterAudio(client: client, bookId: bookId, itemId: itemId,
                                  toneId: toneId, startParagraph: currentParagraphIndex, onFailure: onFailure)
    }

    static func tonePosition(seconds: Double, oldDuration: Double, newDuration: Double) -> Double {
        guard seconds.isFinite, seconds > 0 else { return 0 }
        guard newDuration.isFinite, newDuration > 0 else { return seconds }
        // Different narrators take different lengths of time to read the same chapter.
        let target = oldDuration.isFinite && oldDuration > 0 ? seconds / oldDuration * newDuration : seconds
        return min(target, max(0, newDuration - 0.1))
    }

    private static func parseParaStartMs(_ raw: [String: Int64]?) -> [Int: Int64] {
        guard let raw, !raw.isEmpty else { return [:] }
        var out: [Int: Int64] = [:]
        out.reserveCapacity(raw.count)
        for (key, value) in raw {
            if let idx = Int(key), idx >= 0, value >= 0 {
                out[idx] = value
            }
        }
        return out
    }

    func installOfficialTimeline(durationMs: Int64, paraStartMs: [Int: Int64] = [:]) {
        let minRequiredDuration = (paraStartMs.values.max() ?? 0) + 500
        let effectiveDuration = paraStartMs.isEmpty ? max(0, durationMs) : max(durationMs, minRequiredDuration)
        chapterDurationMs = effectiveDuration
        chapterParaStartMs = paraStartMs
        chapterTimeline = FanqieAudioTimeline(
            paragraphs: paragraphs,
            durationMs: chapterDurationMs,
            paraStartMs: paraStartMs,
            chapterTitle: chapterTitle
        )
        isExactTimeline = chapterTimeline.isExact
    }

    func syncOfficialPlaybackProgress(positionSeconds: Double, durationSeconds: Double) {
        guard isSpeaking,
              !isStreamMode,
              pendingInitialSeekMs == nil,
              pendingInitialParagraph == nil,
              !isSeekingInitialPosition else { return }
        let posMs: Int64 = positionSeconds.isFinite && positionSeconds > 0 ? Int64((positionSeconds * 1000).rounded()) : 0
        let durMs: Int64 = durationSeconds.isFinite && durationSeconds > 0 ? Int64((durationSeconds * 1000).rounded()) : 0
        if durMs > 0, (chapterDurationMs <= 0 || abs(durMs - chapterDurationMs) > 2000) {
            installOfficialTimeline(durationMs: durMs, paraStartMs: chapterParaStartMs)
        }
        guard !chapterTimeline.isEmpty else { return }
        let mapped = chapterTimeline.detailedPosition(atMs: posMs)
        let quantized = min(0.95, (mapped.progress * 20).rounded(.down) / 20)
        if mapped.isTitle != isSpeakingTitle {
            isSpeakingTitle = mapped.isTitle
        }
        if mapped.paragraph != currentParagraphIndex {
            currentParagraphIndex = mapped.paragraph
            currentParagraphProgress = quantized
            updateLiveActivity(force: false)
        } else if abs(quantized - currentParagraphProgress) >= 0.05 {
            currentParagraphProgress = quantized
        }
    }

    @ObservationIgnored private var inBackground = false
    @ObservationIgnored private nonisolated let inBackgroundFlag = OSAllocatedUnfairLock(initialState: false)

    /// Removes the 4 Hz UI progress observer and defers heavy alignment while
    /// backgrounded/locked to avoid main-thread wakeups and AVAssetReader CPU
    /// spikes during screen-off TTS listening.
    public func setBackgroundMode(_ background: Bool) {
        guard inBackground != background else { return }
        inBackground = background
        inBackgroundFlag.withLock { $0 = background }
        if background {
            if let obs = cleanupBox.timeObserver, let obsPlayer = cleanupBox.timeObserverPlayer {
                obsPlayer.removeTimeObserver(obs)
                cleanupBox.timeObserver = nil
                cleanupBox.timeObserverPlayer = nil
            }
            if cleanupBox.alignmentTask != nil {
                cleanupBox.alignmentTask?.cancel()
                cleanupBox.alignmentTask = nil
            }
        } else {
            if let player = streamPlayer, cleanupBox.timeObserver == nil {
                attachOfficialTimeObserver(to: player)
                let seconds = player.currentTime().seconds
                let durSec = player.currentItem?.duration.seconds ?? 0
                if seconds.isFinite && seconds >= 0 {
                    syncOfficialPlaybackProgress(positionSeconds: seconds, durationSeconds: durSec)
                }
            }
            if let pending = pendingAlignment,
               isSpeaking,
               let player = pending.player,
               streamPlayer === player,
               cleanupBox.alignmentTask == nil {
                startAlignmentTask(pending)
            }
        }
    }

    private func attachOfficialTimeObserver(to player: AVPlayer) {
        if let obs = cleanupBox.timeObserver, let obsPlayer = cleanupBox.timeObserverPlayer {
            obsPlayer.removeTimeObserver(obs)
            cleanupBox.timeObserver = nil
            cleanupBox.timeObserverPlayer = nil
        }
        let observer = player.addPeriodicTimeObserver(
            forInterval: CMTime(value: 1, timescale: 4),
            queue: .main
        ) { [weak self, weak player] time in
            let seconds = time.seconds
            MainActor.assumeIsolated {
                guard let self, let player, self.streamPlayer === player else { return }
                let durSec = player.currentItem?.duration.seconds ?? 0
                self.syncOfficialPlaybackProgress(positionSeconds: seconds, durationSeconds: durSec)
            }
        }
        cleanupBox.timeObserverPlayer = player
        cleanupBox.timeObserver = observer
    }

    private func handleOfficialStreamReady(player: AVPlayer, item: AVPlayerItem) {
        guard isSpeaking, streamPlayer === player, player.currentItem === item else { return }
        let durSec = item.duration.seconds
        let durMs: Int64 = durSec.isFinite && durSec > 0 ? Int64((durSec * 1000).rounded()) : 0
        if durMs > 0, (chapterDurationMs <= 0 || abs(durMs - chapterDurationMs) > 2000) {
            installOfficialTimeline(durationMs: durMs, paraStartMs: chapterParaStartMs)
        }
        if pendingInitialSeekMs == nil, let pendingPara = pendingInitialParagraph, !chapterTimeline.isEmpty {
            let ms = chapterTimeline.startMs(forParagraph: pendingPara)
            pendingInitialParagraph = nil
            if ms > 0 { pendingInitialSeekMs = ms }
        }
        if let seekMs = pendingInitialSeekMs {
            guard !isSeekingInitialPosition else { return }
            isSeekingInitialPosition = true
            let target = CMTime(value: seekMs, timescale: 1000)
            player.seek(to: target, toleranceBefore: .zero, toleranceAfter: .zero) { [weak self, weak player] _ in
                Task { @MainActor [weak self, weak player] in
                    guard let self, let player, self.streamPlayer === player else { return }
                    self.pendingInitialSeekMs = nil
                    self.pendingInitialParagraph = nil
                    self.isSeekingInitialPosition = false
                    let posSec = player.currentTime().seconds
                    let itemDur = player.currentItem?.duration.seconds ?? 0
                    self.syncOfficialPlaybackProgress(positionSeconds: posSec, durationSeconds: itemDur)
                    if self.isSpeaking, !self.isPaused {
                        let rate = Float(max(0.75, min(2.5, self.settings.fanqiePlaybackRate)))
                        player.playImmediately(atRate: rate)
                    }
                }
            }
            return
        }
        pendingInitialParagraph = nil
        if !isPaused, player.rate == 0 {
            let rate = Float(max(0.75, min(2.5, settings.fanqiePlaybackRate)))
            player.playImmediately(atRate: rate)
        }
    }

    static func shouldFallbackToStream(for error: Error) -> Bool {
        if case CoreClientError.server(let status, let detail) = error {
            return status == 404 && detail.code == "no_chapter_audio"
        }
        return false
    }

    static func clampedPollGapMs(_ reqGapMs: Int) -> Int {
        let raw = reqGapMs > 0 ? reqGapMs : 800
        return min(max(raw, 300), 3000)
    }

    static func streamSegmentKey(_ segment: CoreFanqieAudioStreamSegment) -> String? {
        let trimmedURL = segment.streamUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedURL.isEmpty else { return nil }
        if segment.partNo > 0 || segment.sentenceIndex > 0 {
            return "p:\(segment.partNo):\(segment.sentenceIndex)"
        }
        return "u:\(trimmedURL)"
    }

    private func startOfficialChapterAudio(client: CoreClient, bookId: String, itemId: String, toneId: Int64,
                                           startParagraph: Int = 0,
                                           onFailure: (@MainActor (Int64) -> Void)? = nil) {
        cleanupBox.networkTask?.cancel()
        cleanupBox.networkTask = Task { [weak self] in
            guard let self, !Task.isCancelled else { return }
            do {
                // Let an in-flight bridge call return its session ID even if a newer
                // selection cancels this task, so we can release the unused session.
                let play: CoreFanqieAudioPlay
                do {
                    play = try await Task {
                        try await client.fanqieAudioPlay(bookId: bookId, itemId: itemId, toneId: toneId)
                    }.value
                } catch {
                    try Task.checkCancellation()
                    if Self.shouldFallbackToStream(for: error) {
                        let startedStream = await self.startOfficialStreamAudio(
                            client: client,
                            bookId: bookId,
                            itemId: itemId,
                            toneId: toneId,
                            startParagraph: startParagraph,
                            onFailure: onFailure
                        )
                        if startedStream || Task.isCancelled || !self.isSpeaking {
                            return
                        }
                    }
                    if case CoreClientError.server(let status, _) = error,
                       status == 404, toneId != 0, onFailure == nil {
                        play = try await Task {
                            try await client.fanqieAudioPlay(bookId: bookId, itemId: itemId, toneId: 0)
                        }.value
                    } else {
                        throw error
                    }
                }
                try await self.adoptOfficialChapterPlay(
                    play: play,
                    client: client,
                    bookId: bookId,
                    itemId: itemId,
                    toneId: toneId,
                    startParagraph: startParagraph,
                    fallbackToneTitle: "",
                    onFailure: onFailure
                )
            } catch {
                guard !Task.isCancelled, self.isSpeaking else { return }
                if let onFailure {
                    self.cleanupBox.networkTask = nil
                    onFailure(self.settings.fanqieToneID)
                    if self.streamPlayer == nil, self.fallbackNotice == nil {
                        // The user changed voice before the initial request finished.
                        self.startOfficialChapterAudio(client: client, bookId: bookId, itemId: itemId,
                                                       toneId: self.settings.fanqieToneID,
                                                       startParagraph: self.currentParagraphIndex)
                    } else if !self.isPaused {
                        self.resumeCurrentAudio()
                    }
                    return
                }
                self.fallbackFromOfficial("番茄官方 AI 朗读暂不可用，已自动回落至 Apple 离线语音")
            }
        }
    }

    /// Streams chapters that Fanqie has not pre-rendered for whole-chapter audio
    /// (404 no_chapter_audio). Returns `true` when streaming or `offAudio` took over.
    private func startOfficialStreamAudio(
        client: CoreClient,
        bookId: String,
        itemId: String,
        toneId: Int64,
        startParagraph: Int,
        onFailure: (@MainActor (Int64) -> Void)?
    ) async -> Bool {
        var sessionId = ""
        var adopted = false
        defer {
            if !adopted, !sessionId.isEmpty {
                let closing = sessionId
                Task { try? await client.closePlay(sessionId: closing) }
            }
        }
        do {
            var taskId = ""
            var isEnd = false
            var gapMs = 800
            var toneTitle = ""
            var resolvedToneId = toneId
            var segments: [CoreFanqieAudioStreamSegment] = []
            var seenKeys: Set<String> = []
            var emptyPolls = 0
            var totalPolls = 0

            @discardableResult
            func appendBatch(_ batch: CoreFanqieAudioStream) -> Bool {
                let prevCount = segments.count
                let trimmedTask = batch.taskId.trimmingCharacters(in: .whitespacesAndNewlines)
                if !trimmedTask.isEmpty { taskId = trimmedTask }
                let trimmedTitle = batch.toneTitle.trimmingCharacters(in: .whitespacesAndNewlines)
                if !trimmedTitle.isEmpty { toneTitle = trimmedTitle }
                if batch.toneId > 0 { resolvedToneId = batch.toneId }
                gapMs = Self.clampedPollGapMs(batch.reqGapMs)
                for seg in batch.segments {
                    guard let key = Self.streamSegmentKey(seg), seenKeys.insert(key).inserted else { continue }
                    segments.append(seg)
                }
                if batch.isEnd { isEnd = true }
                return segments.count > prevCount
            }

            let first = try await Task {
                try await client.fanqieAudioStream(
                    CoreFanqieAudioStreamRequest(sessionId: "", bookId: bookId, itemId: itemId, toneId: toneId)
                )
            }.value
            sessionId = first.sessionId.trimmingCharacters(in: .whitespacesAndNewlines)
            try Task.checkCancellation()
            guard isSpeaking else { return true }

            if let off = first.offAudio,
               !off.streamUrl.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                var offPlay = off
                let offSession = off.sessionId.trimmingCharacters(in: .whitespacesAndNewlines)
                if offSession.isEmpty {
                    offPlay.sessionId = sessionId
                } else if offSession != sessionId {
                    let oldSession = sessionId
                    sessionId = offSession
                    if !oldSession.isEmpty {
                        Task { try? await client.closePlay(sessionId: oldSession) }
                    }
                }
                adopted = true
                try await adoptOfficialChapterPlay(
                    play: offPlay,
                    client: client,
                    bookId: bookId,
                    itemId: itemId,
                    toneId: toneId,
                    startParagraph: startParagraph,
                    fallbackToneTitle: first.toneTitle,
                    onFailure: onFailure
                )
                return true
            }

            appendBatch(first)
            if onFailure != nil, toneId != 0, resolvedToneId != toneId {
                return false
            }

            func resolveStartIndex() -> Int? {
                guard !segments.isEmpty else { return nil }
                guard startParagraph > 0 else { return 0 }
                var hasAnyPara = false
                for (i, seg) in segments.enumerated() where seg.hasParaIndex {
                    hasAnyPara = true
                    if seg.paraIndex >= startParagraph { return i }
                }
                if !hasAnyPara { return 0 }
                return isEnd ? segments.count - 1 : nil
            }

            var startIndex = resolveStartIndex()
            while startIndex == nil, !isEnd, !taskId.isEmpty,
                  emptyPolls < Self.maxInitialEmptyStreamPolls,
                  totalPolls < Self.maxInitialWarmupStreamPolls {
                totalPolls += 1
                try await Task.sleep(for: .milliseconds(gapMs))
                try Task.checkCancellation()
                guard isSpeaking else { return true }
                let pollSid = sessionId
                let pollTaskId = taskId
                let next = try await Task {
                    try await client.fanqieAudioStream(
                        CoreFanqieAudioStreamRequest(
                            sessionId: pollSid,
                            bookId: bookId,
                            itemId: itemId,
                            toneId: toneId,
                            taskId: pollTaskId
                        )
                    )
                }.value
                let nextSession = next.sessionId.trimmingCharacters(in: .whitespacesAndNewlines)
                if !nextSession.isEmpty, sessionId.isEmpty {
                    sessionId = nextSession
                } else if !nextSession.isEmpty, nextSession != sessionId {
                    Task { try? await client.closePlay(sessionId: nextSession) }
                }
                try Task.checkCancellation()
                guard isSpeaking else { return true }
                let added = appendBatch(next)
                emptyPolls = added ? 0 : emptyPolls + 1
                startIndex = resolveStartIndex()
            }

            guard let chosenIndex = startIndex, segments.indices.contains(chosenIndex) else {
                return false
            }

            cleanupBox.networkTask = nil
            teardownStreamPlayer()
            activeUtteranceID = nil
            if synthesizer.isSpeaking || synthesizer.isPaused {
                synthesizer.stopSpeaking(at: .immediate)
            }
            fallbackNotice = nil
            settings.fanqieToneID = toneId
            cleanupBox.activeOfficialSessionId = sessionId.isEmpty ? nil : sessionId
            adopted = true

            isStreamMode = true
            streamSegments = segments
            streamSeenKeys = seenKeys
            streamIndex = chosenIndex
            streamIsEnd = isEnd
            streamTaskId = taskId
            streamSessionId = sessionId
            streamToneTitle = toneTitle.isEmpty ? "官方音色" : toneTitle
            waitingForNextSegment = false
            activeEngineLabel = "番茄 AI 朗读（流式 · \(streamToneTitle)）"
            streamGeneration += 1
            let gen = streamGeneration

            playOfficialStreamSegment(client: client)

            if !streamIsEnd, !streamTaskId.isEmpty {
                let pollSessionId = streamSessionId
                let initialTaskId = streamTaskId
                let initialGap = gapMs
                cleanupBox.streamPollTask = Task { [weak self] in
                    await self?.pollOfficialStreamLoop(
                        gen: gen,
                        client: client,
                        sessionId: pollSessionId,
                        bookId: bookId,
                        itemId: itemId,
                        toneId: toneId,
                        initialTaskId: initialTaskId,
                        initialGapMs: initialGap
                    )
                }
            }
            return true
        } catch is CancellationError {
            return true
        } catch {
            return false
        }
    }

    private func pollOfficialStreamLoop(
        gen: Int,
        client: CoreClient,
        sessionId: String,
        bookId: String,
        itemId: String,
        toneId: Int64,
        initialTaskId: String,
        initialGapMs: Int
    ) async {
        var taskId = initialTaskId
        var gapMs = Self.clampedPollGapMs(initialGapMs)
        while isSpeaking, isStreamMode, gen == streamGeneration, !Task.isCancelled, !streamIsEnd {
            if isPaused {
                await waitWhilePaused()
                guard isSpeaking, isStreamMode, gen == streamGeneration, !Task.isCancelled, !streamIsEnd else { return }
            }
            let bufferedAhead = max(0, streamSegments.count - streamIndex)
            let effectiveGapMs = Self.streamPollDelayMs(
                baseGapMs: gapMs,
                bufferedAhead: bufferedAhead,
                inBackground: inBackground
            )
            do {
                try await Task.sleep(for: .milliseconds(effectiveGapMs))
            } catch {
                return
            }
            if isPaused {
                await waitWhilePaused()
            }
            guard isSpeaking, isStreamMode, gen == streamGeneration, !Task.isCancelled, !streamIsEnd else { return }
            do {
                let batch = try await client.fanqieAudioStream(
                    CoreFanqieAudioStreamRequest(
                        sessionId: sessionId,
                        bookId: bookId,
                        itemId: itemId,
                        toneId: toneId,
                        taskId: taskId
                    )
                )
                guard isSpeaking, isStreamMode, gen == streamGeneration, !Task.isCancelled else {
                    if !batch.sessionId.isEmpty, batch.sessionId != sessionId {
                        Task { try? await client.closePlay(sessionId: batch.sessionId) }
                    }
                    return
                }
                let nextTask = batch.taskId.trimmingCharacters(in: .whitespacesAndNewlines)
                if !nextTask.isEmpty {
                    taskId = nextTask
                    streamTaskId = nextTask
                }
                gapMs = Self.clampedPollGapMs(batch.reqGapMs)
                for seg in batch.segments {
                    guard let key = Self.streamSegmentKey(seg), streamSeenKeys.insert(key).inserted else { continue }
                    streamSegments.append(seg)
                }
                if batch.isEnd { streamIsEnd = true }
                if waitingForNextSegment, !isPaused {
                    if streamSegments.indices.contains(streamIndex) {
                        waitingForNextSegment = false
                        playOfficialStreamSegment(client: client)
                    } else if streamIsEnd {
                        waitingForNextSegment = false
                        stop(deactivateSession: false)
                        onChapterFinished?()
                        return
                    }
                }
            } catch {
                guard isSpeaking, isStreamMode, gen == streamGeneration, !Task.isCancelled else { return }
                streamIsEnd = true
                if waitingForNextSegment, !isPaused {
                    waitingForNextSegment = false
                    if streamSegments.indices.contains(streamIndex) {
                        playOfficialStreamSegment(client: client)
                    } else {
                        stop(deactivateSession: false)
                        onChapterFinished?()
                    }
                }
                return
            }
        }
    }

    private func playOfficialStreamSegment(client: CoreClient) {
        guard isSpeaking, isStreamMode, streamSegments.indices.contains(streamIndex) else { return }
        let segment = streamSegments[streamIndex]
        guard let url = client.tokenizedURL(segment.streamUrl) ?? URL(string: segment.streamUrl) else {
            advanceOfficialStreamSegment(client: client)
            return
        }
        if segment.hasParaIndex {
            let clamped = max(0, min(segment.paraIndex, max(0, paragraphs.count - 1)))
            if clamped != currentParagraphIndex {
                currentParagraphIndex = clamped
                currentParagraphProgress = 0
                updateLiveActivity(force: false)
            }
            isSpeakingTitle = false
        }
        cleanupBox.removeStreamObservers()
        let asset = AVURLAsset(url: url, options: ["AVURLAssetUsesNoPersistentCacheKey": true])
        let item = AVPlayerItem(asset: asset)
        let player: AVPlayer
        if let existing = streamPlayer {
            existing.pause()
            existing.replaceCurrentItem(with: item)
            player = existing
        } else {
            let created = AVPlayer(playerItem: item)
            created.preventsDisplaySleepDuringVideoPlayback = false
            streamPlayer = created
            player = created
        }

        let itemID = ObjectIdentifier(item)
        cleanupBox.streamStatusObservation = item.observe(\.status, options: [.initial, .new]) { [weak self, weak player] observedItem, _ in
            let status = observedItem.status
            guard status == .failed || status == .readyToPlay else { return }
            let observedID = ObjectIdentifier(observedItem)
            Task { @MainActor [weak self, weak player] in
                guard let self, self.isSpeaking, self.isStreamMode,
                      let current = self.streamPlayer?.currentItem,
                      ObjectIdentifier(current) == observedID else { return }
                if status == .failed {
                    self.fallbackFromOfficial("番茄官方流式音频加载失败，已自动回落至 Apple 离线语音")
                } else if status == .readyToPlay, let player, !self.isPaused, player.rate == 0 {
                    let rate = Float(max(0.75, min(2.5, self.settings.fanqiePlaybackRate)))
                    player.playImmediately(atRate: rate)
                }
            }
        }
        cleanupBox.streamEndObserver = NotificationCenter.default.addObserver(
            forName: .AVPlayerItemDidPlayToEndTime,
            object: item,
            queue: .main
        ) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self, self.isSpeaking, self.isStreamMode,
                      let current = self.streamPlayer?.currentItem,
                      ObjectIdentifier(current) == itemID else { return }
                self.advanceOfficialStreamSegment(client: client)
            }
        }
        cleanupBox.streamFailedObserver = NotificationCenter.default.addObserver(
            forName: .AVPlayerItemFailedToPlayToEndTime,
            object: item,
            queue: .main
        ) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self, self.isSpeaking, self.isStreamMode,
                      let current = self.streamPlayer?.currentItem,
                      ObjectIdentifier(current) == itemID else { return }
                self.fallbackFromOfficial("番茄官方流式音频中断，已自动回落至 Apple 离线语音")
            }
        }
        if !isPaused {
            let rate = Float(max(0.75, min(2.5, settings.fanqiePlaybackRate)))
            player.playImmediately(atRate: rate)
        }
    }

    private func advanceOfficialStreamSegment(client: CoreClient) {
        guard isSpeaking, isStreamMode else { return }
        streamIndex += 1
        if streamSegments.indices.contains(streamIndex) {
            playOfficialStreamSegment(client: client)
        } else if streamIsEnd {
            stop(deactivateSession: false)
            onChapterFinished?()
        } else {
            waitingForNextSegment = true
        }
    }

    nonisolated static func streamPollDelayMs(baseGapMs: Int, bufferedAhead: Int, inBackground: Bool) -> Int {
        if bufferedAhead >= 8 {
            return max(baseGapMs, inBackground ? 5_000 : 2_500)
        }
        if bufferedAhead >= 4 {
            return max(baseGapMs, inBackground ? 3_000 : 1_600)
        }
        return baseGapMs
    }

    nonisolated static func shouldRunAudioAlignment(
        hasDenseExact: Bool,
        spokenParaCount: Int,
        predownloaded: Bool,
        sizeBytes: Int64,
        lowPowerMode: Bool
    ) -> Bool {
        guard !hasDenseExact, spokenParaCount >= 2, !lowPowerMode else { return false }
        // Never re-download >4 MiB or unknown-size chapters a second time while AVPlayer is
        // already streaming them; rely on the phonetic timeline unless bytes were shared locally.
        if predownloaded { return true }
        return sizeBytes > 0 && sizeBytes <= 4 * 1024 * 1024
    }

    static func shouldPredownloadChapterAudio(
        inBackground: Bool,
        hasDenseExact: Bool,
        spokenParaCount: Int,
        sizeBytes: Int64
    ) -> Bool {
        guard !inBackground, !hasDenseExact, spokenParaCount >= 2 else { return false }
        // Stream immediately while backgrounded or for large/unknown-size chapters;
        // only pre-download compact foreground chapters (<= 4 MiB) to share bytes with alignment.
        return sizeBytes > 0 && sizeBytes <= 4 * 1024 * 1024
    }

    private func adoptOfficialChapterPlay(
        play: CoreFanqieAudioPlay,
        client: CoreClient,
        bookId: String,
        itemId: String,
        toneId: Int64,
        startParagraph: Int,
        fallbackToneTitle: String,
        onFailure: (@MainActor (Int64) -> Void)?
    ) async throws {
        var adopted = false
        defer {
            if !adopted, !play.sessionId.isEmpty {
                Task { try? await client.closePlay(sessionId: play.sessionId) }
            }
        }
        try Task.checkCancellation()
        if onFailure != nil, toneId != 0, play.toneId != toneId {
            throw URLError(.resourceUnavailable)
        }
        guard let url = client.tokenizedURL(play.streamUrl) ?? URL(string: play.streamUrl) else {
            throw URLError(.badURL)
        }
        let title = play.toneTitle.isEmpty ? (fallbackToneTitle.isEmpty ? "官方音色" : fallbackToneTitle) : play.toneTitle
        let resolvedToneId = play.toneId > 0 ? play.toneId : toneId
        let cachedAligned = await FanqieAlignmentCache.shared.get(
            bookId: bookId,
            itemId: itemId,
            toneId: resolvedToneId
        )
        let serverParaStartMs = Self.parseParaStartMs(play.paraStartMs)
        let initialParaStartMs = cachedAligned ?? serverParaStartMs
        try Task.checkCancellation()

        // When no full exact alignment is available yet, only pre-download compact
        // chapters in the foreground so background TTS and large chapters stream
        // immediately via AVPlayer without blocking startup or burning battery.
        let spokenParaCount = self.paragraphs.reduce(0) { $0 + (FanqieAudioAligner.hasSpokenContent($1) ? 1 : 0) }
        let hasDenseExact = cachedAligned != nil
            || (!serverParaStartMs.isEmpty && serverParaStartMs.count * 5 >= max(1, spokenParaCount * 4))
        let alignFileExt = play.codec.lowercased().contains("mp3") ? "mp3" : "mp4"
        var sharedLocalFileURL: URL?
        defer {
            if !adopted, let fileURL = sharedLocalFileURL {
                try? FileManager.default.removeItem(at: fileURL)
            }
        }
        if Self.shouldPredownloadChapterAudio(
            inBackground: self.inBackground,
            hasDenseExact: hasDenseExact,
            spokenParaCount: spokenParaCount,
            sizeBytes: play.size
        ) {
            let alignSession = client.session
            if let downloaded = try? await Self.downloadChapterAudio(from: url, session: alignSession, fileExtension: alignFileExt) {
                sharedLocalFileURL = downloaded
            }
            try Task.checkCancellation()
        }

        let playbackURL = sharedLocalFileURL ?? url
        let asset = AVURLAsset(url: playbackURL, options: ["AVURLAssetUsesNoPersistentCacheKey": true])
        let item = AVPlayerItem(asset: asset)
        item.preferredForwardBufferDuration = 60
        let player = AVPlayer(playerItem: item)
        player.preventsDisplaySleepDuringVideoPlayback = false
        var switchedPosition: Double?
        if let old = self.streamPlayer, !self.isStreamMode {
            let position = Self.tonePosition(seconds: old.currentTime().seconds,
                                             oldDuration: old.currentItem?.duration.seconds ?? 0,
                                             newDuration: Double(play.durationMs) / 1000)
            player.isMuted = old.isMuted
            let target = CMTime(seconds: position, preferredTimescale: 600)
            guard await player.seek(to: target, toleranceBefore: .zero, toleranceAfter: .zero),
                  item.status != .failed else { throw URLError(.cannotDecodeContentData) }
            try Task.checkCancellation()
            switchedPosition = position
        }
        self.cleanupBox.networkTask = nil
        self.teardownStreamPlayer()
        self.activeUtteranceID = nil
        if self.synthesizer.isSpeaking || self.synthesizer.isPaused {
            self.synthesizer.stopSpeaking(at: .immediate)
        }
        self.fallbackNotice = nil
        self.settings.fanqieToneID = toneId
        self.cleanupBox.activeOfficialSessionId = play.sessionId.isEmpty ? nil : play.sessionId
        self.cleanupBox.localAudioFileURL = sharedLocalFileURL
        adopted = true
        self.activeEngineLabel = "番茄 AI 朗读（\(title)）"
        self.streamPlayer = player
        self.officialStartedAt = Date()
        self.officialRequestedStartParagraph = switchedPosition == nil ? startParagraph : 0
        self.installOfficialTimeline(durationMs: play.durationMs, paraStartMs: initialParaStartMs)

        if let switchedPosition {
            self.syncOfficialPlaybackProgress(
                positionSeconds: switchedPosition,
                durationSeconds: Double(play.durationMs) / 1000
            )
        } else if startParagraph > 0 {
            if play.durationMs > 0, !self.chapterTimeline.isEmpty {
                let startMs = self.chapterTimeline.startMs(forParagraph: startParagraph)
                self.pendingInitialSeekMs = startMs > 0 ? startMs : nil
            } else {
                self.pendingInitialParagraph = startParagraph
            }
        } else if !self.chapterTimeline.isEmpty {
            self.isSpeakingTitle = self.chapterTimeline.detailedPosition(atMs: 0).isTitle
        }

        // Decode the chapter's audio envelope in the background and run Viterbi
        // silence-boundary alignment (~0.5s on Apple Silicon) only for compact
        // chapters so large/unknown-size streaming chapters never download twice.
        if Self.shouldRunAudioAlignment(
            hasDenseExact: hasDenseExact,
            spokenParaCount: spokenParaCount,
            predownloaded: sharedLocalFileURL != nil,
            sizeBytes: play.size,
            lowPowerMode: ProcessInfo.processInfo.isLowPowerModeEnabled
        ) {
            let job = PendingAlignment(
                player: player,
                alignURL: url,
                predownloadedURL: sharedLocalFileURL,
                alignFileExt: alignFileExt,
                alignTitle: self.chapterTitle,
                alignParagraphs: self.paragraphs,
                alignBookId: bookId,
                alignItemId: itemId,
                resolvedToneId: resolvedToneId,
                alignSession: client.session
            )
            self.pendingAlignment = job
            if !self.inBackground {
                self.startAlignmentTask(job)
            }
        }

        let itemID = ObjectIdentifier(item)
        self.cleanupBox.streamStatusObservation = item.observe(\.status, options: [.initial, .new]) { [weak self, weak player] observedItem, _ in
            let status = observedItem.status
            guard status == .failed || status == .readyToPlay else { return }
            let observedID = ObjectIdentifier(observedItem)
            Task { @MainActor [weak self, weak player, weak observedItem] in
                guard let self, self.isSpeaking,
                      let current = self.streamPlayer?.currentItem,
                      ObjectIdentifier(current) == observedID else { return }
                if status == .failed {
                    self.fallbackFromOfficial("番茄官方音频流加载失败，已自动回落至 Apple 离线语音")
                } else if status == .readyToPlay, let player, let observedItem {
                    self.handleOfficialStreamReady(player: player, item: observedItem)
                }
            }
        }
        if !inBackground {
            attachOfficialTimeObserver(to: player)
        }

        self.cleanupBox.streamEndObserver = NotificationCenter.default.addObserver(
            forName: .AVPlayerItemDidPlayToEndTime,
            object: item,
            queue: .main
        ) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self, self.isSpeaking,
                      let current = self.streamPlayer?.currentItem,
                      ObjectIdentifier(current) == itemID else { return }
                self.stop(deactivateSession: false)
                self.onChapterFinished?()
            }
        }
        self.cleanupBox.streamFailedObserver = NotificationCenter.default.addObserver(
            forName: .AVPlayerItemFailedToPlayToEndTime,
            object: item,
            queue: .main
        ) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self, self.isSpeaking,
                      let current = self.streamPlayer?.currentItem,
                      ObjectIdentifier(current) == itemID else { return }
                self.fallbackFromOfficial("番茄官方音频流中断，已自动回落至 Apple 离线语音")
            }
        }

        if !self.isPaused, self.pendingInitialSeekMs == nil, self.pendingInitialParagraph == nil {
            let rate = Float(max(0.75, min(2.5, self.settings.fanqiePlaybackRate)))
            player.playImmediately(atRate: rate)
        }
    }

    private func startAlignmentTask(_ job: PendingAlignment) {
        cleanupBox.alignmentTask?.cancel()
        guard let player = job.player else { return }
        let alignURL = job.alignURL
        let predownloadedURL = job.predownloadedURL
        let alignFileExt = job.alignFileExt
        let alignTitle = job.alignTitle
        let alignParagraphs = job.alignParagraphs
        let alignBookId = job.alignBookId
        let alignItemId = job.alignItemId
        let resolvedToneId = job.resolvedToneId
        let alignSession = job.alignSession
        cleanupBox.alignmentTask = Task.detached(priority: .userInitiated) { [weak self, weak player] in
            for attempt in 0..<2 {
                do {
                    try Task.checkCancellation()
                    let mediaFileURL: URL
                    let ownsFile: Bool
                    if let predownloadedURL, FileManager.default.fileExists(atPath: predownloadedURL.path) {
                        mediaFileURL = predownloadedURL
                        ownsFile = false
                    } else {
                        mediaFileURL = try await Self.downloadChapterAudio(
                            from: alignURL,
                            session: alignSession,
                            fileExtension: alignFileExt
                        )
                        ownsFile = true
                    }
                    defer {
                        if ownsFile {
                            try? FileManager.default.removeItem(at: mediaFileURL)
                        }
                    }
                    try Task.checkCancellation()
                    guard let aligned = try await FanqieAudioAligner.alignFile(
                        fileURL: mediaFileURL,
                        chapterTitle: alignTitle,
                        paragraphs: alignParagraphs
                    ) else {
                        await MainActor.run { [weak self, weak player] in
                            if let self, let player, self.pendingAlignment?.player === player {
                                self.pendingAlignment = nil
                            }
                        }
                        return
                    }
                    try Task.checkCancellation()
                    await FanqieAlignmentCache.shared.set(
                        aligned,
                        bookId: alignBookId,
                        itemId: alignItemId,
                        toneId: resolvedToneId
                    )
                    await MainActor.run { [weak self, weak player] in
                        guard let self, let player, self.isSpeaking, self.streamPlayer === player else { return }
                        self.pendingAlignment = nil
                        let durSec = player.currentItem?.duration.seconds ?? 0
                        let durMs = durSec.isFinite && durSec > 0
                            ? Int64((durSec * 1000).rounded())
                            : self.chapterDurationMs
                        self.installOfficialTimeline(
                            durationMs: max(self.chapterDurationMs, durMs),
                            paraStartMs: aligned
                        )
                        // If the user started mid-chapter and our initial weighted seek landed
                        // noticeably off the requested paragraph, snap cleanly once right after load.
                        if self.officialRequestedStartParagraph > 0,
                           let startedAt = self.officialStartedAt,
                           Date().timeIntervalSince(startedAt) < 6.0,
                           !self.isSeekingInitialPosition {
                            let wantedPara = self.officialRequestedStartParagraph
                            self.officialRequestedStartParagraph = 0
                            let exactStartMs = self.chapterTimeline.startMs(forParagraph: wantedPara)
                            let currentMs = Int64((max(0, player.currentTime().seconds) * 1000).rounded())
                            if exactStartMs > 0 && abs(exactStartMs - currentMs) > 1_800 {
                                let target = CMTime(value: exactStartMs, timescale: 1000)
                                player.seek(to: target, toleranceBefore: .zero, toleranceAfter: .zero) { [weak self, weak player] _ in
                                    Task { @MainActor [weak self, weak player] in
                                        guard let self, let player, self.streamPlayer === player else { return }
                                        self.syncOfficialPlaybackProgress(
                                            positionSeconds: player.currentTime().seconds,
                                            durationSeconds: player.currentItem?.duration.seconds ?? 0
                                        )
                                    }
                                }
                                return
                            }
                        }
                        self.syncOfficialPlaybackProgress(
                            positionSeconds: player.currentTime().seconds,
                            durationSeconds: durSec
                        )
                    }
                    return
                } catch is CancellationError {
                    return
                } catch {
                    if attempt == 0 {
                        try? await Task.sleep(for: .milliseconds(800))
                        continue
                    }
                    // Best-effort alignment; keep phonetic+punctuation timeline.
                }
            }
        }
    }

    private func fallbackFromOfficial(_ notice: String) {
        cleanupBox.networkTask?.cancel()
        cleanupBox.networkTask = nil
        teardownStreamPlayer()
        fallbackNotice = notice
        activeEngineLabel = "Apple 离线语音（自动回落）"
        if !isPaused { speakCurrentParagraph() }
    }

    private func speakCurrentParagraph() {
        guard isSpeaking, currentParagraphIndex < paragraphs.count else {
            stop()
            onChapterFinished?()
            return
        }
        currentParagraphProgress = 0
        isSpeakingTitle = false
        updateLiveActivity(force: false)
        let text = paragraphs[currentParagraphIndex].trimmingCharacters(in: .whitespacesAndNewlines)
        if text.isEmpty {
            advanceParagraph()
            return
        }

        if settings.ttsEngine == .openAI && settings.openAITTS.isConfigured {
            activeEngineLabel = "OpenAI TTS (\(settings.openAITTS.voice))"
            speakWithOpenAI(text: text)
        } else {
            if fallbackNotice == nil {
                activeEngineLabel = "Apple 离线语音"
            }
            speakWithSystemVoice(text: text)
        }
    }

    private func speakWithSystemVoice(text: String) {
        let utterance = AVSpeechUtterance(string: text)
        if !settings.systemTTSVoiceIdentifier.isEmpty,
           let picked = AVSpeechSynthesisVoice(identifier: settings.systemTTSVoiceIdentifier) {
            utterance.voice = picked
        } else {
            utterance.voice = AVSpeechSynthesisVoice(language: "zh-CN")
        }
        let rate = Float(max(Double(AVSpeechUtteranceMinimumSpeechRate), min(Double(AVSpeechUtteranceMaximumSpeechRate), settings.systemTTSRate)))
        utterance.rate = rate
        activeUtteranceID = ObjectIdentifier(utterance)
        synthesizer.speak(utterance)
    }

    private func speakWithOpenAI(text: String) {
        let cfg = settings.openAITTS
        cleanupBox.networkTask?.cancel()
        cleanupBox.networkTask = Task { [weak self] in
            guard let self else { return }
            do {
                let base = cfg.baseURL.hasSuffix("/") ? String(cfg.baseURL.dropLast()) : cfg.baseURL
                guard let url = URL(string: "\(base)/audio/speech"), NetworkPrivacy.permitsSpeech(url) else {
                    throw URLError(.badURL)
                }
                var req = URLRequest(url: url)
                req.httpMethod = "POST"
                req.timeoutInterval = 20
                req.setValue("application/json", forHTTPHeaderField: "Content-Type")
                if !cfg.apiKey.isEmpty {
                    req.setValue("Bearer \(cfg.apiKey)", forHTTPHeaderField: "Authorization")
                }
                let payload: [String: Any] = [
                    "model": cfg.model,
                    "voice": cfg.voice,
                    "input": text,
                    "speed": max(0.5, min(2.5, cfg.speed)),
                    "response_format": "mp3",
                ]
                req.httpBody = try JSONSerialization.data(withJSONObject: payload)
                let (data, response) = try await PrivateRequestDelegate.speechSession.data(for: req)
                guard !Task.isCancelled else { return }
                guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode), !data.isEmpty else {
                    throw URLError(.badServerResponse)
                }
                let player = try AVAudioPlayer(data: data)
                player.delegate = self
                player.prepareToPlay()
                self.audioPlayer = player
                if !self.isPaused {
                    player.play()
                }
            } catch {
                guard !Task.isCancelled else { return }
                self.fallbackNotice = "OpenAI TTS 暂不可用，已自动回落至 Apple 离线语音"
                self.activeEngineLabel = "Apple 离线语音（自动回落）"
                if !self.isPaused {
                    self.speakWithSystemVoice(text: text)
                }
            }
        }
    }

    private func advanceParagraph() {
        guard isSpeaking else { return }
        if currentParagraphIndex + 1 < paragraphs.count {
            currentParagraphIndex += 1
            currentParagraphProgress = 0
            speakCurrentParagraph()
        } else {
            stop(deactivateSession: false)
            onChapterFinished?()
        }
    }

    // MARK: - Delegates

    nonisolated public func speechSynthesizer(
        _ synthesizer: AVSpeechSynthesizer,
        willSpeakRangeOfSpeechString characterRange: NSRange,
        utterance: AVSpeechUtterance
    ) {
        // Screen-off background TTS does not render word progress; short-circuit
        // off the main actor to avoid 3–5 Hz Task wakeups while locked.
        guard !inBackgroundFlag.withLock({ $0 }) else { return }
        let utteranceID = ObjectIdentifier(utterance)
        let totalLen = (utterance.speechString as NSString).length
        let location = characterRange.location
        Task { @MainActor [weak self] in
            guard let self, self.isSpeaking, self.activeUtteranceID == utteranceID, totalLen > 0 else { return }
            let raw = Double(max(0, location)) / Double(totalLen)
            let quantized = min(0.95, (raw * 20).rounded(.down) / 20)
            if abs(quantized - self.currentParagraphProgress) >= 0.05 {
                self.currentParagraphProgress = quantized
            }
        }
    }

    nonisolated public func speechSynthesizer(_ synthesizer: AVSpeechSynthesizer, didFinish utterance: AVSpeechUtterance) {
        let finishedID = ObjectIdentifier(utterance)
        Task { @MainActor [weak self] in
            guard let self, self.isSpeaking, self.activeUtteranceID == finishedID else { return }
            self.activeUtteranceID = nil
            self.advanceParagraph()
        }
    }

    nonisolated public func audioPlayerDidFinishPlaying(_ player: AVAudioPlayer, successfully flag: Bool) {
        let finishedID = ObjectIdentifier(player)
        Task { @MainActor [weak self] in
            guard let self, self.isSpeaking,
                  let current = self.audioPlayer,
                  ObjectIdentifier(current) == finishedID else { return }
            self.advanceParagraph()
        }
    }

    nonisolated private static func downloadChapterAudio(
        from url: URL,
        session: URLSession,
        fileExtension: String
    ) async throws -> URL {
        let (tempURL, response) = try await session.download(from: url)
        do {
            try Task.checkCancellation()
            if let http = response as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
                throw URLError(.badServerResponse)
            }
            let destURL = FileManager.default.temporaryDirectory
                .appendingPathComponent("fq-chapter-\(UUID().uuidString).\(fileExtension)")
            try FileManager.default.moveItem(at: tempURL, to: destURL)
            return destURL
        } catch {
            try? FileManager.default.removeItem(at: tempURL)
            throw error
        }
    }
}
