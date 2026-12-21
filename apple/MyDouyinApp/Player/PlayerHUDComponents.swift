import AVFoundation
import AVKit
import MyDouyinKit
import SwiftUI
#if canImport(AppKit)
import AppKit
#elseif canImport(UIKit)
import UIKit
#endif

/// Coordinates iOS/iPadOS Picture-in-Picture bound directly to `AVPlayerLayer` (zero AVPlayerViewController overhead).
@Observable
@MainActor
public final class PiPControllerCoordinator: NSObject {
    public private(set) var isSupported: Bool = false
    public private(set) var isActive: Bool = false

    #if os(iOS)
    private var pipController: AVPictureInPictureController?

    public func attach(to playerLayer: AVPlayerLayer) {
        guard AVPictureInPictureController.isPictureInPictureSupported() else {
            isSupported = false
            return
        }
        if pipController?.playerLayer === playerLayer {
            isSupported = true
            return
        }
        let ctrl = AVPictureInPictureController(playerLayer: playerLayer)
        ctrl?.delegate = self
        ctrl?.canStartPictureInPictureAutomaticallyFromInline = true
        self.pipController = ctrl
        self.isSupported = ctrl != nil
    }

    public func togglePiP() {
        guard let pipController else { return }
        if pipController.isPictureInPictureActive {
            pipController.stopPictureInPicture()
        } else {
            pipController.startPictureInPicture()
        }
    }

    public func detach() {
        pipController?.delegate = nil
        pipController = nil
        isActive = false
    }
    #else
    public func togglePiP() {}
    public func detach() {}
    #endif
}

#if os(iOS)
extension PiPControllerCoordinator: AVPictureInPictureControllerDelegate {
    nonisolated public func pictureInPictureControllerWillStartPictureInPicture(_ pictureInPictureController: AVPictureInPictureController) {
        Task { @MainActor [weak self] in self?.isActive = true }
    }

    nonisolated public func pictureInPictureControllerDidStopPictureInPicture(_ pictureInPictureController: AVPictureInPictureController) {
        Task { @MainActor [weak self] in self?.isActive = false }
    }

    nonisolated public func pictureInPictureController(
        _ pictureInPictureController: AVPictureInPictureController,
        restoreUserInterfaceForPictureInPictureStopWithCompletionHandler completionHandler: @escaping (Bool) -> Void
    ) {
        completionHandler(true)
    }
}
#endif

/// Pure hardware-accelerated `AVPlayerLayer` surface with optional iOS PiP attachment.
public struct NativeVideoSurface: View {
    public let player: AVPlayer
    public var videoGravity: AVLayerVideoGravity = .resizeAspect
    public var pipCoordinator: PiPControllerCoordinator? = nil

    public init(
        player: AVPlayer,
        videoGravity: AVLayerVideoGravity = .resizeAspect,
        pipCoordinator: PiPControllerCoordinator? = nil
    ) {
        self.player = player
        self.videoGravity = videoGravity
        self.pipCoordinator = pipCoordinator
    }

    public var body: some View {
        #if os(macOS)
        MacAVPlayerLayerView(player: player, videoGravity: videoGravity)
        #else
        IOSAVPlayerLayerView(player: player, videoGravity: videoGravity, pipCoordinator: pipCoordinator)
        #endif
    }
}

#if os(macOS)
private struct MacAVPlayerLayerView: NSViewRepresentable {
    let player: AVPlayer
    let videoGravity: AVLayerVideoGravity

    final class PlayerHostView: NSView {
        override init(frame frameRect: NSRect) {
            super.init(frame: frameRect)
            wantsLayer = true
            layer = AVPlayerLayer()
        }
        required init?(coder: NSCoder) { fatalError() }
        var playerLayer: AVPlayerLayer { layer as! AVPlayerLayer }
    }

    func makeNSView(context: Context) -> PlayerHostView {
        let view = PlayerHostView()
        view.playerLayer.player = player
        view.playerLayer.videoGravity = videoGravity
        view.playerLayer.backgroundColor = NSColor.black.cgColor
        return view
    }

    func updateNSView(_ nsView: PlayerHostView, context: Context) {
        if nsView.playerLayer.player !== player {
            nsView.playerLayer.player = player
        }
        nsView.playerLayer.videoGravity = videoGravity
    }
}
#else
private struct IOSAVPlayerLayerView: UIViewRepresentable {
    let player: AVPlayer
    let videoGravity: AVLayerVideoGravity
    let pipCoordinator: PiPControllerCoordinator?

    final class PlayerHostView: UIView {
        override class var layerClass: AnyClass { AVPlayerLayer.self }
        var playerLayer: AVPlayerLayer { layer as! AVPlayerLayer }
    }

    func makeUIView(context: Context) -> PlayerHostView {
        let view = PlayerHostView()
        view.backgroundColor = .black
        view.playerLayer.player = player
        view.playerLayer.videoGravity = videoGravity
        pipCoordinator?.attach(to: view.playerLayer)
        return view
    }

    func updateUIView(_ uiView: PlayerHostView, context: Context) {
        if uiView.playerLayer.player !== player {
            uiView.playerLayer.player = player
        }
        uiView.playerLayer.videoGravity = videoGravity
        pipCoordinator?.attach(to: uiView.playerLayer)
    }
}
#endif

/// Native AirPlay 2 route picker wrapping `AVRoutePickerView`.
public struct AirPlayRouteButton: View {
    public var prefersDarkAppearance: Bool

    public init(prefersDarkAppearance: Bool = false) {
        self.prefersDarkAppearance = prefersDarkAppearance
    }

    public var body: some View {
        #if os(macOS)
        MacAirPlayPicker(prefersDarkAppearance: prefersDarkAppearance)
            .frame(width: 28, height: 28)
        #else
        IOSAirPlayPicker(prefersDarkAppearance: prefersDarkAppearance)
            .frame(width: 44, height: 44)
        #endif
    }
}

#if os(macOS)
private struct MacAirPlayPicker: NSViewRepresentable {
    let prefersDarkAppearance: Bool

    func makeNSView(context: Context) -> AVRoutePickerView {
        let view = AVRoutePickerView()
        view.isRoutePickerButtonBordered = false
        applyAppearance(to: view)
        return view
    }

    func updateNSView(_ nsView: AVRoutePickerView, context: Context) {
        applyAppearance(to: nsView)
    }

    private func applyAppearance(to view: AVRoutePickerView) {
        if prefersDarkAppearance {
            view.appearance = NSAppearance(named: .darkAqua)
            view.setRoutePickerButtonColor(.white, for: .normal)
            view.setRoutePickerButtonColor(.white, for: .normalHighlighted)
            view.setRoutePickerButtonColor(
                NSColor(srgbRed: 0x5E / 255.0, green: 0xB6 / 255.0, blue: 1.0, alpha: 1.0),
                for: .active
            )
        } else {
            view.appearance = nil
            view.setRoutePickerButtonColor(.labelColor, for: .normal)
            view.setRoutePickerButtonColor(.labelColor, for: .normalHighlighted)
            view.setRoutePickerButtonColor(.controlAccentColor, for: .active)
        }
    }
}
#else
private struct IOSAirPlayPicker: UIViewRepresentable {
    let prefersDarkAppearance: Bool

    func makeUIView(context: Context) -> AVRoutePickerView {
        let view = AVRoutePickerView()
        applyAppearance(to: view)
        return view
    }

    func updateUIView(_ uiView: AVRoutePickerView, context: Context) {
        applyAppearance(to: uiView)
    }

    private func applyAppearance(to view: AVRoutePickerView) {
        if prefersDarkAppearance {
            view.overrideUserInterfaceStyle = .dark
            view.tintColor = .white
            view.activeTintColor = UIColor(red: 0x5E / 255.0, green: 0xB6 / 255.0, blue: 1.0, alpha: 1.0)
        } else {
            view.overrideUserInterfaceStyle = .unspecified
            view.tintColor = .label
            view.activeTintColor = .systemBlue
        }
    }
}
#endif

/// Single-layer zero-allocation SwiftUI Canvas danmaku renderer (OFF by default).
public struct DanmakuCanvasOverlay: View {
    public let engine: DanmakuEngine
    public let currentTimeSec: Double
    public let preferences: DanmakuPreferences
    public var reduceMotion: Bool
    @ScaledMetric(relativeTo: .body) private var danmakuScaleReference: CGFloat = 18

    public init(
        engine: DanmakuEngine,
        currentTimeSec: Double,
        preferences: DanmakuPreferences,
        reduceMotion: Bool = false
    ) {
        self.engine = engine
        self.currentTimeSec = currentTimeSec
        self.preferences = preferences
        self.reduceMotion = reduceMotion
    }

    public var body: some View {
        if preferences.enabled && !engine.isEmpty {
            let scaledFontSize = max(12, preferences.fontSize * (danmakuScaleReference / 18.0))
            Canvas(opaque: false, rendersAsynchronously: true) { context, size in
                let laneHeight = max(24, scaledFontSize + 8)
                let areaHeight = size.height * max(0.2, min(0.85, preferences.areaFraction))
                let maxLanes = max(1, Int(areaHeight / laneHeight))
                let frames = engine.activeFrames(at: currentTimeSec, prefs: preferences, maxLanes: maxLanes)

                if reduceMotion {
                    for (slot, frame) in frames.suffix(maxLanes).enumerated() {
                        let y = CGFloat(slot) * laneHeight + 16
                        let text = Text(frame.text)
                            .font(.system(size: scaledFontSize, weight: .semibold))
                            .foregroundStyle(Color(hex: frame.colorHex, alpha: preferences.opacity))
                        context.draw(text, at: CGPoint(x: size.width * 0.5, y: y), anchor: .center)
                    }
                } else {
                    for frame in frames {
                        let y = CGFloat(frame.lane) * laneHeight + 16
                        let x = frame.isPinned ? size.width * 0.5 : CGFloat(frame.normalizedX) * size.width
                        let text = Text(frame.text)
                            .font(.system(size: scaledFontSize, weight: .semibold))
                            .foregroundStyle(Color(hex: frame.colorHex, alpha: preferences.opacity))
                        context.draw(text, at: CGPoint(x: x, y: y), anchor: frame.isPinned ? .center : .leading)
                    }
                }
            }
            .allowsHitTesting(false)
        }
    }
}

/// Scoped danmaku host driven by a gated TimelineView(.animation) while actively
/// playing supported non-empty danmaku in the foreground (zero idle/120Hz churn).
struct LiveDanmakuLayer: View {
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let videoEngine: VideoPlaybackEngine
    let preferences: DanmakuPreferences

    private var shouldRender: Bool {
        preferences.enabled
            && videoEngine.session?.danmaku.supported == true
            && !videoEngine.danmakuEngine.isEmpty
            && scenePhase == .active
    }

    var body: some View {
        if shouldRender {
            TimelineView(.animation(
                minimumInterval: reduceMotion ? 0.5 : (1.0 / 60.0),
                paused: !videoEngine.isPlaying
            )) { _ in
                let liveSec: Double = {
                    if videoEngine.isPlaying && !videoEngine.usingYouTubePlayer && videoEngine.player.currentItem != nil {
                        let t = videoEngine.player.currentTime().seconds
                        if t.isFinite && t >= 0 { return t }
                    }
                    return videoEngine.currentTimeSec
                }()
                DanmakuCanvasOverlay(
                    engine: videoEngine.danmakuEngine,
                    currentTimeSec: liveSec,
                    preferences: preferences,
                    reduceMotion: reduceMotion
                )
            }
        }
    }
}

/// Scoped timeline scrubber that isolates 4 Hz `currentTimeSec` reads from the root `VideoPlayerView`.
struct VideoTimelineRow: View {
    let engine: VideoPlaybackEngine
    let chapters: [CoreChapter]
    @Binding var isScrubbing: Bool
    @Binding var scrubTimeSec: Double
    let onSeekCommitted: () -> Void
    var short = false

    private var elapsed: String {
        MediaFormatting.duration(Int(isScrubbing ? scrubTimeSec : engine.currentTimeSec))
    }

    private var total: String { MediaFormatting.duration(Int(engine.durationSec)) }

    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 12) {
                Text(elapsed).foregroundStyle(Color.theaterInkPrimary).fixedSize()
                scrubber.frame(minWidth: 120)
                Text(total).foregroundStyle(Color.theaterInkSecondary).fixedSize()
            }
            VStack(spacing: 0) {
                Text("\(elapsed) / \(total)")
                    .foregroundStyle(Color.theaterInkPrimary)
                    .lineLimit(short ? 1 : 2)
                    .minimumScaleFactor(0.65)
                    .multilineTextAlignment(.center)
                scrubber
            }
        }
        .font(.caption.weight(.medium).monospacedDigit())
    }

    private var scrubber: some View {
        ZStack {
            Slider(
                value: Binding(
                    get: { isScrubbing ? scrubTimeSec : engine.currentTimeSec },
                    set: { scrubTimeSec = $0 }
                ),
                in: 0...max(engine.durationSec, 1),
                onEditingChanged: { editing in
                    isScrubbing = editing
                    if editing {
                        scrubTimeSec = engine.currentTimeSec
                    } else {
                        engine.seek(to: scrubTimeSec)
                        onSeekCommitted()
                    }
                }
            )
            .tint(.white)
            .accessibilityLabel("播放进度")
            .accessibilityValue("\(elapsed)，共 \(total)")

            if !chapters.isEmpty && engine.durationSec > 0 {
                GeometryReader { geo in
                    ForEach(chapters) { chapter in
                        let ratio = min(1, max(0, Double(chapter.startSec) / engine.durationSec))
                        Rectangle()
                            .fill(Color.white.opacity(0.85))
                            .frame(width: 2, height: 8)
                            .position(x: geo.size.width * ratio, y: geo.size.height / 2)
                    }
                }
                .allowsHitTesting(false)
            }
        }
        .frame(height: PlatformMetrics.minTouchTarget)
        .disabled(engine.session?.isLive == true || engine.durationSec <= 0)
    }
}

/// Shared HUD auto-hide state machine used by both `VideoPlayerView` and `AuxiliaryVideoSurface`.
/// Uses a single sleep-until-deadline task (zero 8.3 Hz timer churn) and only mutates observable
/// `showHUD` when visibility actually transitions.
@MainActor
@Observable
final class PlayerHUDAutoHideController {
    enum HoverZone { case top, bottom }

    var showHUD: Bool = true

    @ObservationIgnored private var isHoveringTop = false
    @ObservationIgnored private var isHoveringBottom = false
    @ObservationIgnored private var hudHideTask: Task<Void, Never>?
    @ObservationIgnored private var hudHideDeadline: ContinuousClock.Instant?

    var isHoveringHUD: Bool { isHoveringTop || isHoveringBottom }

    func setHovering(
        _ hovering: Bool,
        zone: HoverZone,
        reduceMotion: Bool,
        canAutoHide: @escaping @MainActor () -> Bool
    ) {
        switch zone {
        case .top: isHoveringTop = hovering
        case .bottom: isHoveringBottom = hovering
        }
        if isHoveringHUD {
            cancel()
        } else {
            schedule(reduceMotion: reduceMotion, canAutoHide: canAutoHide)
        }
    }

    func reveal(reduceMotion: Bool, canAutoHide: @escaping @MainActor () -> Bool) {
        if !showHUD {
            withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.16)) {
                showHUD = true
            }
        }
        schedule(reduceMotion: reduceMotion, canAutoHide: canAutoHide)
    }

    func toggle(voiceOver: Bool, reduceMotion: Bool, canAutoHide: @escaping @MainActor () -> Bool) {
        withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.18)) {
            if !voiceOver { showHUD.toggle() }
        }
        if showHUD {
            schedule(reduceMotion: reduceMotion, canAutoHide: canAutoHide)
        } else {
            cancel()
        }
    }

    func schedule(
        reduceMotion: Bool,
        delay: Duration = .seconds(3.0),
        canAutoHide: @escaping @MainActor () -> Bool
    ) {
        guard canAutoHide() else {
            cancel()
            return
        }
        hudHideDeadline = ContinuousClock.now + delay
        guard hudHideTask == nil else { return }
        hudHideTask = Task { @MainActor [weak self] in
            defer { self?.hudHideTask = nil }
            while !Task.isCancelled {
                guard let self, let deadline = self.hudHideDeadline else { return }
                if ContinuousClock.now >= deadline { break }
                do {
                    try await Task.sleep(until: deadline, clock: .continuous)
                } catch {
                    return
                }
            }
            guard let self, !Task.isCancelled, canAutoHide() else { return }
            self.hudHideDeadline = nil
            withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.2)) {
                self.showHUD = false
            }
        }
    }

    func cancel() {
        hudHideDeadline = nil
        hudHideTask?.cancel()
        hudHideTask = nil
    }

    func reset() {
        cancel()
        isHoveringTop = false
        isHoveringBottom = false
    }
}

/// Shared dark-theater playback failure card & buffering indicator used by both main and auxiliary video players.
struct PlayerStatusOverlay<Actions: View>: View {
    let errorMessage: String?
    let isBuffering: Bool
    var maxMessageWidth: CGFloat = 360
    var cardPadding: CGFloat = 24
    @ViewBuilder var actions: () -> Actions

    var body: some View {
        if let errMsg = errorMessage, !errMsg.isEmpty {
            VStack(spacing: 12) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.largeTitle)
                    .foregroundStyle(.yellow)
                Text("播放失败")
                    .font(.headline)
                    .foregroundStyle(.white)
                Text(errMsg)
                    .font(.subheadline)
                    .foregroundStyle(.white.opacity(0.82))
                    .multilineTextAlignment(.center)
                    .frame(maxWidth: maxMessageWidth)
                actions()
            }
            .padding(cardPadding)
            .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        } else if isBuffering {
            ProgressView()
                .controlSize(.large)
                .tint(.white)
                .accessibilityLabel("正在缓冲")
        }
    }
}

/// Reusable video playback-rate picker shared across compact menus and HUD pills.
struct PlayerSpeedPicker: View {
    let engine: VideoPlaybackEngine
    let onRateChanged: () -> Void

    var body: some View {
        Picker("播放倍速", selection: Binding(
            get: { engine.playbackRate },
            set: { rate in
                engine.setRate(rate)
                onRateChanged()
            }
        )) {
            PlaybackSpeed.options(PlaybackSpeed.video)
        }
    }
}

/// Shared speed menu capsule used by both `VideoPlayerView` and `AuxiliaryVideoSurface`.
struct PlayerSpeedMenu: View {
    let engine: VideoPlaybackEngine
    var compactPill: Bool = false
    let onRateChanged: () -> Void

    var body: some View {
        Menu {
            PlayerSpeedPicker(engine: engine, onRateChanged: onRateChanged)
        } label: {
            Text(PlaybackSpeed.label(engine.playbackRate))
                .font(.caption.weight(.semibold).monospacedDigit())
                .foregroundStyle(.white)
                .padding(.horizontal, compactPill ? 10 : 12)
                .frame(
                    minWidth: compactPill ? nil : PlatformMetrics.minTouchTarget,
                    minHeight: compactPill ? 32 : PlatformMetrics.minTouchTarget
                )
                .contentShape(Capsule())
                .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Capsule())
        }
        .accessibilityLabel("播放倍速")
        .accessibilityValue(PlaybackSpeed.label(engine.playbackRate, spoken: true))
    }
}

#if os(macOS)
/// Shared floating window-pin button used by `VideoPlayerView` and `AuxiliaryVideoSurface`.
struct MacFloatingPinButton: View {
    @Environment(MacVideoScreen.self) private var screen
    var diameter: CGFloat = 34
    var font: Font = .subheadline.weight(.semibold)

    var body: some View {
        Button {
            screen.toggleFloating()
        } label: {
            Image(systemName: screen.isFloating ? "pin.fill" : "pin")
                .font(font)
                .foregroundStyle(screen.isFloating ? Color.badgeHdrGold : Color.theaterInkPrimary)
                .frame(width: diameter, height: diameter)
                .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Circle())
        }
        .buttonStyle(.plain)
        .contentShape(Circle())
        .accessibilityLabel(screen.isFloating ? "取消窗口置顶" : "悬浮置顶小窗")
        .help("悬浮置顶小窗 (⌥⌘F)")
        .disabled(screen.expanded)
    }
}

/// Shared keyboard & pointer event wiring onto `MacVideoScreen` for both main and auxiliary players.
@MainActor
enum MacPlaybackControlWiring {
    static func attach(
        screen: MacVideoScreen,
        engine: VideoPlaybackEngine,
        isLive: Bool,
        seekStepSeconds: @escaping @MainActor () -> Int,
        onRevealHUD: @escaping @MainActor () -> Void,
        onVolumeFeedback: (@MainActor () -> Void)? = nil,
        onEscape: @escaping @MainActor () -> Void
    ) {
        screen.onPlayPause = {
            engine.togglePlayPause()
            onRevealHUD()
        }
        screen.onSeek = { direction in
            if !isLive {
                engine.skip(by: Double(direction) * Double(seekStepSeconds()))
                onRevealHUD()
            }
        }
        screen.onVolumeDelta = { delta in
            engine.adjustVolume(by: delta)
            onVolumeFeedback?()
            onRevealHUD()
        }
        screen.onToggleMute = {
            engine.toggleMute()
            onVolumeFeedback?()
            onRevealHUD()
        }
        screen.onEscape = onEscape
        screen.onPointerActivity = onRevealHUD
    }
}
#endif
