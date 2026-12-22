import AVFoundation
import Foundation

/// Coordinates Apple audio routing across video, spoken-audio, and idle modes:
/// - Video: `.moviePlayback` + `.longFormVideo` -> activates AirPods Spatial Audio & Head Tracking
/// - Spoken audio (Ximalaya / Fanqie TTS): `.spokenAudio` + `.longFormAudio` -> ducks/pauses cleanly for navigation prompts
/// - Idle/Reading: deactivates with `.notifyOthersOnDeactivation` so external Apple Music / Podcasts resume naturally.
@MainActor
public final class AudioSessionCoordinator {
    public static let shared = AudioSessionCoordinator()

    public enum AudioContext: Sendable, Equatable {
        case idle
        case video
        case spokenAudio
    }

    public private(set) var activeContext: AudioContext = .idle
    public var onPauseRequested: (() -> Void)?
    public var onResumeAfterInterruption: (() -> Void)?

    #if os(iOS)
    private let audioQueue = DispatchQueue(label: "dev.margbug.mydouyin.audio-session", qos: .userInitiated)
    private var interruptionObserver: (any NSObjectProtocol)?
    private var routeChangeObserver: (any NSObjectProtocol)?
    private var secondaryAudioObserver: (any NSObjectProtocol)?
    #endif

    private init() {
        installObservers()
    }

    #if os(iOS)
    private var activationGeneration: UInt64 = 0
    #endif

    public func activate(_ context: AudioContext) {
        guard activeContext != context else { return }
        let previous = activeContext
        activeContext = context
        #if os(iOS)
        activationGeneration &+= 1
        let gen = activationGeneration
        audioQueue.async { [weak self] in
            let session = AVAudioSession.sharedInstance()
            do {
                switch context {
                case .idle:
                    try session.setActive(false, options: [.notifyOthersOnDeactivation])
                case .video:
                    try session.setCategory(.playback, mode: .moviePlayback, policy: .longFormVideo, options: [])
                    try session.setActive(true)
                case .spokenAudio:
                    try session.setCategory(.playback, mode: .spokenAudio, policy: .longFormAudio, options: [])
                    try session.setActive(true)
                }
            } catch {
                // Roll back activeContext on activation failure so subsequent play()
                // attempts can retry instead of hitting the guard short-circuit.
                if context != .idle {
                    Task { @MainActor [weak self] in
                        guard let self, self.activationGeneration == gen, self.activeContext == context else { return }
                        self.activeContext = previous
                    }
                }
            }
        }
        #endif
    }

    private func installObservers() {
        #if os(iOS)
        let center = NotificationCenter.default
        interruptionObserver = center.addObserver(
            forName: AVAudioSession.interruptionNotification,
            object: nil,
            queue: .main
        ) { [weak self] note in
            let typeRaw = note.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt
            let optionsRaw = note.userInfo?[AVAudioSessionInterruptionOptionKey] as? UInt ?? 0
            Task { @MainActor [weak self] in
                guard let self, let typeRaw,
                      let type = AVAudioSession.InterruptionType(rawValue: typeRaw) else { return }
                switch type {
                case .began:
                    self.onPauseRequested?()
                case .ended:
                    let options = AVAudioSession.InterruptionOptions(rawValue: optionsRaw)
                    if options.contains(.shouldResume) {
                        self.onResumeAfterInterruption?()
                    }
                @unknown default:
                    break
                }
            }
        }

        routeChangeObserver = center.addObserver(
            forName: AVAudioSession.routeChangeNotification,
            object: nil,
            queue: .main
        ) { [weak self] note in
            let reasonRaw = note.userInfo?[AVAudioSessionRouteChangeReasonKey] as? UInt
            Task { @MainActor [weak self] in
                guard let self, let reasonRaw,
                      let reason = AVAudioSession.RouteChangeReason(rawValue: reasonRaw) else { return }
                if reason == .oldDeviceUnavailable {
                    self.onPauseRequested?()
                }
            }
        }

        secondaryAudioObserver = center.addObserver(
            forName: AVAudioSession.silenceSecondaryAudioHintNotification,
            object: nil,
            queue: .main
        ) { [weak self] note in
            let typeRaw = note.userInfo?[AVAudioSessionSilenceSecondaryAudioHintTypeKey] as? UInt
            Task { @MainActor [weak self] in
                guard let self, let typeRaw,
                      let hintType = AVAudioSession.SilenceSecondaryAudioHintType(rawValue: typeRaw) else { return }
                if hintType == .begin {
                    self.onPauseRequested?()
                }
            }
        }
        #endif
    }
}
