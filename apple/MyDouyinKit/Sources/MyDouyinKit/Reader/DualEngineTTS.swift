import AVFoundation
import Foundation
import Observation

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
    public private(set) var activeEngineLabel: String = "番茄官方 AI 朗读"
    public private(set) var fallbackNotice: String?

    public var onChapterFinished: (() -> Void)?

    private final class CleanupBox: @unchecked Sendable {
        var streamEndObserver: (any NSObjectProtocol)?
        var streamFailedObserver: (any NSObjectProtocol)?
        var streamStatusObservation: NSKeyValueObservation?
        var activeOfficialSessionId: String?
        var activeClient: CoreClient?
        var networkTask: Task<Void, Never>?

        func removeStreamObservers() {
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
        self.isSpeaking = true
        self.isPaused = false
        self.fallbackNotice = nil

        AudioSessionCoordinator.shared.activate(.spokenAudio)

        if settings.ttsEngine == .fanqieOfficial, let client, !bookId.isEmpty, !itemId.isEmpty {
            activeEngineLabel = "番茄官方 AI 朗读"
            startOfficialChapterAudio(client: client, bookId: bookId, itemId: itemId, toneId: settings.fanqieToneID)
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
        if synthesizer.isPaused {
            synthesizer.continueSpeaking()
        } else if let audioPlayer {
            audioPlayer.play()
        } else if let streamPlayer {
            let rate = Float(max(0.75, min(2.5, settings.fanqiePlaybackRate)))
            streamPlayer.playImmediately(atRate: rate)
        } else {
            speakCurrentParagraph()
        }
    }

    public func togglePause() {
        isPaused ? resume() : pause()
    }

    public func updatePlaybackRate(_ rate: Double) {
        settings.fanqiePlaybackRate = max(0.75, min(2.5, rate))
        if let streamPlayer, isSpeaking, !isPaused {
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
        if let sid = cleanupBox.activeOfficialSessionId, let client = cleanupBox.activeClient {
            cleanupBox.activeOfficialSessionId = nil
            Task { try? await client.closePlay(sessionId: sid) }
        }
        isSpeaking = false
        isPaused = false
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
    }

    private func startOfficialChapterAudio(client: CoreClient, bookId: String, itemId: String, toneId: Int64) {
        cleanupBox.networkTask?.cancel()
        cleanupBox.networkTask = Task { [weak self] in
            guard let self, !Task.isCancelled else { return }
            do {
                let play: CoreFanqieAudioPlay
                do {
                    play = try await client.fanqieAudioPlay(bookId: bookId, itemId: itemId, toneId: toneId)
                } catch CoreClientError.server(let status, _) where status == 404 && toneId != 0 {
                    try Task.checkCancellation()
                    // Saved global tone may not exist on this book; retry once with book default tone.
                    play = try await client.fanqieAudioPlay(bookId: bookId, itemId: itemId, toneId: 0)
                }
                guard !Task.isCancelled, self.isSpeaking else {
                    if !play.sessionId.isEmpty {
                        try? await client.closePlay(sessionId: play.sessionId)
                    }
                    return
                }
                self.cleanupBox.networkTask = nil
                if !play.sessionId.isEmpty {
                    self.cleanupBox.activeOfficialSessionId = play.sessionId
                }
                guard let url = client.tokenizedURL(play.streamUrl) ?? URL(string: play.streamUrl) else {
                    throw URLError(.badURL)
                }
                let title = play.toneTitle.isEmpty ? "官方音色" : play.toneTitle
                self.activeEngineLabel = "番茄 AI 朗读（\(title)）"

                let asset = AVURLAsset(url: url, options: ["AVURLAssetUsesNoPersistentCacheKey": true])
                let item = AVPlayerItem(asset: asset)
                item.preferredForwardBufferDuration = 60
                let player = AVPlayer(playerItem: item)
                player.preventsDisplaySleepDuringVideoPlayback = false
                self.streamPlayer = player

                let itemID = ObjectIdentifier(item)
                self.cleanupBox.streamStatusObservation = item.observe(\.status, options: [.new]) { [weak self] observedItem, _ in
                    guard observedItem.status == .failed else { return }
                    let observedID = ObjectIdentifier(observedItem)
                    Task { @MainActor [weak self] in
                        guard let self, self.isSpeaking,
                              let current = self.streamPlayer?.currentItem,
                              ObjectIdentifier(current) == observedID else { return }
                        self.fallbackFromOfficial("番茄官方音频流加载失败，已自动回落至 Apple 离线语音")
                    }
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

                if !self.isPaused {
                    let rate = Float(max(0.75, min(2.5, self.settings.fanqiePlaybackRate)))
                    player.playImmediately(atRate: rate)
                }
            } catch {
                guard !Task.isCancelled, self.isSpeaking else { return }
                self.fallbackFromOfficial("番茄官方 AI 朗读暂不可用，已自动回落至 Apple 离线语音")
            }
        }
    }

    private func fallbackFromOfficial(_ notice: String) {
        cleanupBox.networkTask = nil
        teardownStreamPlayer()
        if let sid = cleanupBox.activeOfficialSessionId, let client = cleanupBox.activeClient {
            cleanupBox.activeOfficialSessionId = nil
            Task { try? await client.closePlay(sessionId: sid) }
        }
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
            speakCurrentParagraph()
        } else {
            stop(deactivateSession: false)
            onChapterFinished?()
        }
    }

    // MARK: - Delegates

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
