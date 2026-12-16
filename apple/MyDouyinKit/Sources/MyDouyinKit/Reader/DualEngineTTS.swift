import AVFoundation
import Foundation
import Observation

/// Dual-engine speech synthesizer for Fanqie novels:
/// - Engine 1: Apple native offline `AVSpeechSynthesizer` (zero network, works completely offline)
/// - Engine 2: OpenAI-compatible `/audio/speech` endpoint (OpenAI, Fish Speech, Kokoro, ChatTTS)
///   with automatic fallback to Apple native speech on network failure.
@Observable
@MainActor
public final class DualEngineTTS: NSObject, AVSpeechSynthesizerDelegate, AVAudioPlayerDelegate {
    public private(set) var isSpeaking: Bool = false
    public private(set) var isPaused: Bool = false
    public private(set) var currentParagraphIndex: Int = 0
    public private(set) var activeEngineLabel: String = "Apple 离线语音"
    public private(set) var fallbackNotice: String?

    public var onChapterFinished: (() -> Void)?

    private let synthesizer = AVSpeechSynthesizer()
    private var audioPlayer: AVAudioPlayer?
    private var paragraphs: [String] = []
    private var settings = ReaderSettings()
    private var openAITask: Task<Void, Never>?

    public override init() {
        super.init()
        synthesizer.delegate = self
    }

    public func start(paragraphs: [String], fromParagraph: Int, settings: ReaderSettings) {
        stop()
        guard !paragraphs.isEmpty else { return }
        self.paragraphs = paragraphs
        self.settings = settings
        self.currentParagraphIndex = max(0, min(fromParagraph, paragraphs.count - 1))
        self.isSpeaking = true
        self.isPaused = false
        self.fallbackNotice = nil

        AudioSessionCoordinator.shared.onPauseRequested = { [weak self] in
            self?.pause()
        }
        AudioSessionCoordinator.shared.onResumeAfterInterruption = { [weak self] in
            self?.resume()
        }
        AudioSessionCoordinator.shared.activate(.spokenAudio)
        speakCurrentParagraph()
    }

    public func pause() {
        guard isSpeaking, !isPaused else { return }
        isPaused = true
        if synthesizer.isSpeaking {
            synthesizer.pauseSpeaking(at: .word)
        }
        audioPlayer?.pause()
    }

    public func resume() {
        guard isSpeaking, isPaused else { return }
        isPaused = false
        if synthesizer.isPaused {
            synthesizer.continueSpeaking()
        } else if let audioPlayer {
            audioPlayer.play()
        } else {
            speakCurrentParagraph()
        }
    }

    public func togglePause() {
        isPaused ? resume() : pause()
    }

    public func stop() {
        openAITask?.cancel()
        openAITask = nil
        if synthesizer.isSpeaking || synthesizer.isPaused {
            synthesizer.stopSpeaking(at: .immediate)
        }
        audioPlayer?.stop()
        audioPlayer = nil
        isSpeaking = false
        isPaused = false
    }

    public static func availableChineseVoices() -> [AVSpeechSynthesisVoice] {
        AVSpeechSynthesisVoice.speechVoices().filter { $0.language.lowercased().hasPrefix("zh") }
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
            activeEngineLabel = "Apple 离线语音"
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
        synthesizer.speak(utterance)
    }

    private func speakWithOpenAI(text: String) {
        let cfg = settings.openAITTS
        openAITask?.cancel()
        openAITask = Task { [weak self] in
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
            stop()
            onChapterFinished?()
        }
    }

    // MARK: - Delegates

    nonisolated public func speechSynthesizer(_ synthesizer: AVSpeechSynthesizer, didFinish utterance: AVSpeechUtterance) {
        Task { @MainActor [weak self] in
            self?.advanceParagraph()
        }
    }

    nonisolated public func audioPlayerDidFinishPlaying(_ player: AVAudioPlayer, successfully flag: Bool) {
        Task { @MainActor [weak self] in
            self?.advanceParagraph()
        }
    }
}
