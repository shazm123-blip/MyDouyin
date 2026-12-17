import AVFoundation
import Foundation
import Observation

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

    private static let scalarWeightBias = 4
    private static let maxShortFirstParaGapMs: Int64 = 20_000
    private static let shortFirstParaRunes = 80

    public let entries: [Entry]
    public let durationMs: Int64
    public let isExact: Bool

    public var isEmpty: Bool { entries.isEmpty }

    public init(paragraphs: [String], durationMs: Int64, paraStartMs: [Int: Int64] = [:]) {
        let clampedDuration = max(0, durationMs)
        self.durationMs = clampedDuration

        var speakable: [SpeakableParagraph] = []
        speakable.reserveCapacity(paragraphs.count)
        for (idx, raw) in paragraphs.enumerated() {
            let normalized = Self.normalizeText(raw)
            guard !normalized.isEmpty else { continue }
            let runes = normalized.unicodeScalars.count
            speakable.append(SpeakableParagraph(
                index: idx,
                runes: runes,
                weight: Double(runes + Self.scalarWeightBias)
            ))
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

        self.entries = Self.weightedEntries(speakable: speakable, durationMs: clampedDuration)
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
        guard !entries.isEmpty else { return (0, 0) }
        if positionMs <= entries[0].startMs {
            return (entries[0].paragraphIndex, 0)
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
        return (entry.paragraphIndex, progress)
    }

    public static func normalizeText(_ raw: String) -> String {
        raw.replacingOccurrences(of: "\u{3000}", with: " ")
            .components(separatedBy: .whitespacesAndNewlines)
            .filter { !$0.isEmpty }
            .joined(separator: " ")
    }

    private static func weightedEntries(speakable: [SpeakableParagraph], durationMs: Int64) -> [Entry] {
        let totalWeight = speakable.reduce(0.0) { $0 + $1.weight }
        var cumulative = 0.0
        var built: [Entry] = []
        built.reserveCapacity(speakable.count)
        for (k, item) in speakable.enumerated() {
            var startMs: Int64 = 0
            if k > 0, durationMs > 0, totalWeight > 0 {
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

        func removeStreamObservers() {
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
    private var settings = ReaderSettings()
    private var chapterTimeline = FanqieAudioTimeline(paragraphs: [], durationMs: 0)
    private var chapterDurationMs: Int64 = 0
    private var chapterParaStartMs: [Int: Int64] = [:]
    private var pendingInitialSeekMs: Int64?
    private var pendingInitialParagraph: Int?
    private var isSeekingInitialPosition = false

    public override init() {
        super.init()
        synthesizer.delegate = self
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
        itemId: String = ""
    ) {
        stop(deactivateSession: false)
        guard !paragraphs.isEmpty else { return }
        self.paragraphs = paragraphs
        self.settings = settings
        self.cleanupBox.activeClient = client
        self.currentParagraphIndex = max(0, min(fromParagraph, paragraphs.count - 1))
        self.currentParagraphProgress = 0
        self.isSpeaking = true
        self.isPaused = false
        self.fallbackNotice = nil

        AudioSessionCoordinator.shared.activate(.spokenAudio)

        if settings.ttsEngine == .fanqieOfficial, let client, !bookId.isEmpty, !itemId.isEmpty {
            activeEngineLabel = "番茄官方 AI 朗读"
            startOfficialChapterAudio(
                client: client,
                bookId: bookId,
                itemId: itemId,
                toneId: settings.fanqieToneID,
                startParagraph: currentParagraphIndex
            )
        } else {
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
    }

    public func resume() {
        guard isSpeaking, isPaused else { return }
        isPaused = false
        // The pending chapter request starts playback when it returns. Starting
        // a paragraph here would run system speech alongside the official audio.
        if settings.ttsEngine == .fanqieOfficial, cleanupBox.networkTask != nil { return }
        resumeCurrentAudio()
    }

    private func resumeCurrentAudio() {
        if synthesizer.isPaused {
            synthesizer.continueSpeaking()
        } else if let audioPlayer {
            audioPlayer.play()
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
        if deactivateSession && wasSpeaking {
            AudioSessionCoordinator.shared.activate(.idle)
        }
    }

    public static func availableChineseVoices() -> [AVSpeechSynthesisVoice] {
        AVSpeechSynthesisVoice.speechVoices().filter { $0.language.lowercased().hasPrefix("zh") }
    }

    private func teardownStreamPlayer() {
        cleanupBox.removeStreamObservers()
        streamPlayer?.pause()
        streamPlayer?.replaceCurrentItem(with: nil)
        streamPlayer = nil
        chapterTimeline = FanqieAudioTimeline(paragraphs: [], durationMs: 0)
        chapterDurationMs = 0
        chapterParaStartMs = [:]
        pendingInitialSeekMs = nil
        pendingInitialParagraph = nil
        isSeekingInitialPosition = false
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
        chapterDurationMs = max(0, durationMs)
        chapterParaStartMs = paraStartMs
        chapterTimeline = FanqieAudioTimeline(
            paragraphs: paragraphs,
            durationMs: chapterDurationMs,
            paraStartMs: paraStartMs
        )
    }

    func syncOfficialPlaybackProgress(positionSeconds: Double, durationSeconds: Double) {
        guard isSpeaking,
              pendingInitialSeekMs == nil,
              pendingInitialParagraph == nil,
              !isSeekingInitialPosition else { return }
        let posMs: Int64 = positionSeconds.isFinite && positionSeconds > 0 ? Int64((positionSeconds * 1000).rounded()) : 0
        let durMs: Int64 = durationSeconds.isFinite && durationSeconds > 0 ? Int64((durationSeconds * 1000).rounded()) : 0
        if durMs > 0, (chapterDurationMs <= 0 || abs(durMs - chapterDurationMs) > 2000) {
            installOfficialTimeline(durationMs: durMs, paraStartMs: chapterParaStartMs)
        }
        guard !chapterTimeline.isEmpty else { return }
        let mapped = chapterTimeline.position(atMs: posMs)
        let quantized = min(0.95, (mapped.progress * 20).rounded(.down) / 20)
        if mapped.paragraph != currentParagraphIndex {
            currentParagraphIndex = mapped.paragraph
            currentParagraphProgress = quantized
        } else if abs(quantized - currentParagraphProgress) >= 0.05 {
            currentParagraphProgress = quantized
        }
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

    private func startOfficialChapterAudio(client: CoreClient, bookId: String, itemId: String, toneId: Int64,
                                           startParagraph: Int = 0,
                                           onFailure: (@MainActor (Int64) -> Void)? = nil) {
        cleanupBox.networkTask?.cancel()
        cleanupBox.networkTask = Task { [weak self] in
            guard let self, !Task.isCancelled else { return }
            do {
                // Let an in-flight bridge call return its session ID even if a newer
                // selection cancels this task, so we can release the unused session.
                let play = try await Task {
                    do {
                        return try await client.fanqieAudioPlay(bookId: bookId, itemId: itemId, toneId: toneId)
                    } catch CoreClientError.server(let status, _) where status == 404 && toneId != 0 && onFailure == nil {
                        return try await client.fanqieAudioPlay(bookId: bookId, itemId: itemId, toneId: 0)
                    }
                }.value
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
                let title = play.toneTitle.isEmpty ? "官方音色" : play.toneTitle
                let paraStartMs = Self.parseParaStartMs(play.paraStartMs)

                let asset = AVURLAsset(url: url, options: ["AVURLAssetUsesNoPersistentCacheKey": true])
                let item = AVPlayerItem(asset: asset)
                item.preferredForwardBufferDuration = 60
                let player = AVPlayer(playerItem: item)
                player.preventsDisplaySleepDuringVideoPlayback = false
                var switchedPosition: Double?
                if let old = self.streamPlayer {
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
                adopted = true
                self.activeEngineLabel = "番茄 AI 朗读（\(title)）"
                self.streamPlayer = player
                self.installOfficialTimeline(durationMs: play.durationMs, paraStartMs: paraStartMs)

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
                let observer = player.addPeriodicTimeObserver(
                    forInterval: CMTime(value: 1, timescale: 4),
                    queue: .main
                ) { [weak self, weak player] time in
                    let seconds = time.seconds
                    Task { @MainActor [weak self, weak player] in
                        guard let self, let player, self.streamPlayer === player else { return }
                        let durSec = player.currentItem?.duration.seconds ?? 0
                        self.syncOfficialPlaybackProgress(positionSeconds: seconds, durationSeconds: durSec)
                    }
                }
                self.cleanupBox.timeObserverPlayer = player
                self.cleanupBox.timeObserver = observer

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
                guard let url = URL(string: "\(base)/audio/speech") else {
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
                let (data, response) = try await URLSession.shared.data(for: req)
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
                self.speakWithSystemVoice(text: text)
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
}
