import AVFoundation
import AVKit
import WebKit
import MyDouyinKit
import SwiftUI
#if canImport(AppKit)
import AppKit
#endif
#if canImport(UIKit)
import MediaPlayer
import UIKit
#endif

/// Coordinates iOS/iPadOS Picture-in-Picture bound directly to `AVPlayerLayer` (zero AVPlayerViewController overhead).
@Observable
@MainActor
public final class PiPControllerCoordinator: NSObject {
    public private(set) var isSupported: Bool = false
    public private(set) var isActive: Bool = false
    public var onRestoreUI: (() -> Void)?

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
        MainActor.assumeIsolated {
            self.onRestoreUI?()
        }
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
    public init() {}

    public var body: some View {
        #if os(macOS)
        MacAirPlayPicker()
            .frame(width: 24, height: 24)
        #else
        IOSAirPlayPicker()
            .frame(width: 28, height: 28)
        #endif
    }
}

#if os(macOS)
private struct MacAirPlayPicker: NSViewRepresentable {
    func makeNSView(context: Context) -> AVRoutePickerView {
        let view = AVRoutePickerView()
        view.isRoutePickerButtonBordered = false
        return view
    }
    func updateNSView(_ nsView: AVRoutePickerView, context: Context) {}
}
#else
private struct IOSAirPlayPicker: UIViewRepresentable {
    func makeUIView(context: Context) -> AVRoutePickerView {
        let view = AVRoutePickerView()
        view.tintColor = .label
        view.activeTintColor = .systemBlue
        return view
    }
    func updateUIView(_ uiView: AVRoutePickerView, context: Context) {}
}
#endif

/// Single-layer zero-allocation SwiftUI Canvas danmaku renderer (OFF by default).
public struct DanmakuCanvasOverlay: View {
    public let engine: DanmakuEngine
    public let currentTimeSec: Double
    public let preferences: DanmakuPreferences

    public init(engine: DanmakuEngine, currentTimeSec: Double, preferences: DanmakuPreferences) {
        self.engine = engine
        self.currentTimeSec = currentTimeSec
        self.preferences = preferences
    }

    public var body: some View {
        if preferences.enabled {
            Canvas(opaque: false, rendersAsynchronously: true) { context, size in
                let laneHeight = max(24, preferences.fontSize + 8)
                let areaHeight = size.height * max(0.2, min(0.85, preferences.areaFraction))
                let maxLanes = max(1, Int(areaHeight / laneHeight))
                let frames = engine.activeFrames(at: currentTimeSec, prefs: preferences, maxLanes: maxLanes)

                for frame in frames {
                    let y = CGFloat(frame.lane) * laneHeight + 16
                    let x = frame.isPinned ? size.width * 0.5 : CGFloat(frame.normalizedX) * size.width
                    let text = Text(frame.text)
                        .font(.system(size: preferences.fontSize, weight: .semibold))
                        .foregroundStyle(Color(hex: frame.colorHex, alpha: preferences.opacity))
                    context.draw(text, at: CGPoint(x: x, y: y), anchor: frame.isPinned ? .center : .leading)
                }
            }
            .allowsHitTesting(false)
        }
    }
}

/// Full-screen theater video player for Bilibili & YouTube across macOS, iPadOS, and iOS.
/// Includes iOS/iPadOS touch gestures (brightness, volume, horizontal seek, 2x/3x hold, pinch aspect),
/// native PiP, bilingual subtitles, YouTube chapters, single-layer Canvas danmaku, and macOS float-on-top.
public struct VideoPlayerView: View {
    @Environment(AppStore.self) private var store

    public let session: CorePlaySession
    public let onClose: () -> Void

    @State private var pipCoordinator = PiPControllerCoordinator()
    @Environment(\.accessibilityVoiceOverEnabled) private var voiceOver
    @State private var showHUD = true
    #if os(macOS)
    @Environment(MacVideoScreen.self) private var screen
    #endif
    @State private var isFilledAspect = false
    @State private var showControlsSheet = false
    @State private var isFloatingOnTop = false
    @State private var isScrubbing = false
    @State private var scrubTimeSec: Double = 0
    @State private var hudHideTask: Task<Void, Never>?

    // iOS / iPadOS Gesture HUD state
    private enum ActiveGestureKind { case none, seek, brightness, volume }
    @State private var activeGesture: ActiveGestureKind = .none
    @State private var gestureStartTime: Double = 0
    @State private var gesturePreviewTime: Double = 0
    @State private var gestureStartBrightness: Double = 0.5
    @State private var gestureBrightnessValue: Double = 0.5
    @State private var gestureStartVolume: Double = 0.7
    @State private var gestureVolumeValue: Double = 0.7
    @State private var isSpeedBoostActive = false
    @State private var speedBoostRate: Double = 2.0
    @State private var rateBeforeBoost: Double = 1.0
    @State private var hapticSelectionTrigger = 0
    @State private var hapticImpactTrigger = 0

    public init(session: CorePlaySession, onClose: @escaping () -> Void) {
        self.session = session
        self.onClose = onClose
    }

    private var engine: VideoPlaybackEngine { store.videoEngine }

    public var body: some View {
        GeometryReader { geo in
            ZStack {
                Color.theaterCanvas.ignoresSafeArea()

                Group {
                    if session.streamType == "webm-vp9", let url = store.client?.tokenizedURL(session.streamUrl) {
                        WebMVideoSurface(engine: engine, videoURL: url, sessionID: session.sessionId, fill: isFilledAspect)
                            .id(session.sessionId)
                            .allowsHitTesting(false)
                    } else {
                        NativeVideoSurface(player: engine.player,
                            videoGravity: isFilledAspect ? .resizeAspectFill : .resizeAspect,
                            pipCoordinator: pipCoordinator)
                    }
                }
                .ignoresSafeArea()
                .contentShape(Rectangle())
                .onTapGesture(count: 2, coordinateSpace: .local) { location in
                    #if os(macOS)
                    screen.toggle()
                    #else
                    let fraction = location.x / max(1, geo.size.width)
                    if !session.isLive && fraction < 0.33 {
                        engine.skip(by: -Double(store.preferences.seekStepSeconds))
                    } else if !session.isLive && fraction > 0.67 {
                        engine.skip(by: Double(store.preferences.seekStepSeconds))
                    } else {
                        engine.togglePlayPause()
                    }
                    #endif
                    hapticImpactTrigger += 1
                    revealHUDTemporarily()
                }
                .onTapGesture {
                    withAnimation(.easeInOut(duration: 0.18)) {
                        showHUD.toggle()
                    }
                    if showHUD { scheduleHUDAutoHide() }
                }
                #if os(iOS)
                .gesture(iosTouchDragGesture(size: geo.size))
                .simultaneousGesture(iosLongPressBoostGesture)
                .simultaneousGesture(iosPinchAspectGesture)
                #endif

                DanmakuCanvasOverlay(
                    engine: engine.danmakuEngine,
                    currentTimeSec: engine.currentTimeSec,
                    preferences: store.preferences.danmaku
                )

                // Bilingual / single-line subtitle overlay
                if let cue = engine.activeSubtitle {
                    VStack(spacing: 4) {
                        Spacer()
                        VStack(spacing: 2) {
                            Text(cue.primaryText)
                                .font(.title3.weight(.semibold))
                                .foregroundStyle(.white)
                                .multilineTextAlignment(.center)
                            if let secondary = cue.secondaryText, !secondary.isEmpty {
                                Text(secondary)
                                    .font(.body.weight(.medium))
                                    .foregroundStyle(.white.opacity(0.9))
                                    .multilineTextAlignment(.center)
                            }
                        }
                        .padding(.horizontal, 14)
                        .padding(.vertical, 8)
                        .background(.black.opacity(0.62), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                        .padding(.bottom, showHUD ? 116 : 34)
                    }
                    .padding(.horizontal, 32)
                    .allowsHitTesting(false)
                }

                // Live gesture feedback overlays (brightness / volume / seek / 2x-3x boost)
                gestureIndicatorOverlay

                if let errMsg = engine.errorMessage, !errMsg.isEmpty {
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
                            .frame(maxWidth: 360)
                        if session.qualities.count > 1 {
                            Button("切换画质") { showControlsSheet = true }
                                .buttonStyle(.bordered)
                        }
                        if session.source == "youtube",
                           let link = URL(string: "https://www.youtube.com/watch?v=" + session.id + "&t=" + String(Int(engine.currentTimeSec))) {
                            Link("用 YouTube 继续播放", destination: link).foregroundStyle(.white)
                        }
                        Button("重试") {
                            let activeEp = session.episodes.first { $0.index == session.currentEpisodeIndex }
                            let activeRoute = session.routes.first(where: \.active)?.id ?? ""
                            let activeQuality = session.qualities.first(where: \.active)?.id ?? ""
                            let resumeSec = Int(engine.currentTimeSec)
                            Task {
                                await store.playVideo(
                                    card: session.asCard,
                                    episodeIndex: session.currentEpisodeIndex,
                                    episodeId: activeEp?.id ?? "",
                                    routeId: activeRoute,
                                    quality: activeQuality,
                                    resumeAtSec: resumeSec
                                )
                            }
                        }
                        .buttonStyle(.borderedProminent)
                    }
                    .padding(24)
                    .background(.ultraThinMaterial, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                } else if engine.isBuffering || engine.waitingForVideo {
                    ProgressView()
                        .controlSize(.large)
                        .tint(.white)
                }

                if showHUD || engine.errorMessage != nil {
                    hudOverlay
                        .transition(.opacity)
                }
            }
        }
        .overlay { ToastOverlay(message: store.toastMessage).allowsHitTesting(false) }
        .preferredColorScheme(.dark)
        .sensoryFeedback(.selection, trigger: hapticSelectionTrigger)
        .sensoryFeedback(.impact(weight: .light), trigger: hapticImpactTrigger)
        .sheet(isPresented: $showControlsSheet) {
            playerOptionsSheet
        }
        .onAppear {
            scheduleHUDAutoHide()
        }
        .onChange(of: engine.errorMessage) { _, error in
            if error != nil { Task { await store.recoverWebMIfNeeded(session) } }
        }
        .onChange(of: engine.isPlaying) { _, playing in
            if playing { scheduleHUDAutoHide() } else { showHUD = true }
        }
        .onDisappear {
            hudHideTask?.cancel()
            if !pipCoordinator.isActive {
                pipCoordinator.detach()
            }
            #if os(macOS)
            if isFloatingOnTop {
                setMacWindowFloating(false)
            }
            #endif
        }
        .task(id: "\(session.sessionId)-\(store.preferences.danmaku.enabled)-\(engine.currentDanmakuSegment)") {
            if let client = store.client {
                await engine.loadDanmakuIfNeeded(client: client, enabled: store.preferences.danmaku.enabled)
            }
        }
        .focusable()
        .onKeyPress(.space) {
            engine.togglePlayPause()
            revealHUDTemporarily()
            return .handled
        }
        .onKeyPress(.leftArrow) {
            engine.skip(by: -Double(store.preferences.seekStepSeconds))
            revealHUDTemporarily()
            return .handled
        }
        .onKeyPress(.rightArrow) {
            engine.skip(by: Double(store.preferences.seekStepSeconds))
            revealHUDTemporarily()
            return .handled
        }
        .onKeyPress(.escape) {
            #if os(macOS)
            if screen.expanded { screen.toggle(); return .handled }
            #endif
            onClose()
            return .handled
        }
    }

    // MARK: - iOS / iPadOS Touch Gestures

    #if os(iOS)
    private func iosTouchDragGesture(size: CGSize) -> some Gesture {
        DragGesture(minimumDistance: 16)
            .onChanged { value in
                let dx = value.translation.width
                let dy = value.translation.height
                if activeGesture == .none {
                    if abs(dx) > abs(dy) * 1.15 {
                        guard !session.isLive, engine.durationSec > 0 else { return }
                        activeGesture = .seek
                        gestureStartTime = engine.currentTimeSec
                        gesturePreviewTime = engine.currentTimeSec
                    } else if value.startLocation.x < size.width * 0.5 {
                        activeGesture = .brightness
                        let currentB = Self.currentScreenBrightness()
                        gestureStartBrightness = currentB
                        gestureBrightnessValue = currentB
                    } else {
                        activeGesture = .volume
                        let currentV = Double(engine.player.volume)
                        gestureStartVolume = currentV
                        gestureVolumeValue = currentV
                    }
                }

                switch activeGesture {
                case .seek:
                    let totalSpan = max(60.0, min(engine.durationSec, 300.0))
                    let deltaSec = (Double(dx) / max(Double(size.width), 240.0)) * totalSpan
                    let target = max(0, min(engine.durationSec > 0 ? engine.durationSec : .greatestFiniteMagnitude, gestureStartTime + deltaSec))
                    gesturePreviewTime = target
                case .brightness:
                    let delta = -Double(dy) / max(Double(size.height) * 0.55, 180.0)
                    let next = max(0.02, min(1.0, gestureStartBrightness + delta))
                    gestureBrightnessValue = next
                    Self.setScreenBrightness(next)
                case .volume:
                    let delta = -Double(dy) / max(Double(size.height) * 0.55, 180.0)
                    let next = max(0.0, min(1.0, gestureStartVolume + delta))
                    gestureVolumeValue = next
                    engine.player.volume = Float(next)
                case .none:
                    break
                }
            }
            .onEnded { _ in
                if activeGesture == .seek {
                    engine.seek(to: gesturePreviewTime)
                    hapticSelectionTrigger += 1
                }
                activeGesture = .none
            }
    }

    private var iosLongPressBoostGesture: some Gesture {
        LongPressGesture(minimumDuration: 0.45)
            .sequenced(before: DragGesture(minimumDistance: 0))
            .onChanged { value in
                switch value {
                case .second(true, let drag):
                    if !isSpeedBoostActive {
                        rateBeforeBoost = engine.playbackRate
                        isSpeedBoostActive = true
                        speedBoostRate = 2.0
                        engine.setRate(2.0)
                        hapticImpactTrigger += 1
                    }
                    if let drag {
                        let want3x = drag.translation.height < -48
                        let targetRate = want3x ? 3.0 : 2.0
                        if targetRate != speedBoostRate {
                            speedBoostRate = targetRate
                            engine.setRate(targetRate)
                            hapticSelectionTrigger += 1
                        }
                    }
                default:
                    break
                }
            }
            .onEnded { _ in
                if isSpeedBoostActive {
                    isSpeedBoostActive = false
                    engine.setRate(rateBeforeBoost)
                }
            }
    }

    private var iosPinchAspectGesture: some Gesture {
        MagnifyGesture()
            .onEnded { value in
                let wantFill = value.magnification > 1.12
                let wantFit = value.magnification < 0.88
                if wantFill && !isFilledAspect {
                    isFilledAspect = true
                    hapticSelectionTrigger += 1
                } else if wantFit && isFilledAspect {
                    isFilledAspect = false
                    hapticSelectionTrigger += 1
                }
            }
    }

    private static func currentScreenBrightness() -> Double {
        let scene = UIApplication.shared.connectedScenes.first as? UIWindowScene
        return Double(scene?.screen.brightness ?? 0.5)
    }

    private static func setScreenBrightness(_ value: Double) {
        let scene = UIApplication.shared.connectedScenes.first as? UIWindowScene
        scene?.screen.brightness = CGFloat(value)
    }
    #endif

    @ViewBuilder
    private var gestureIndicatorOverlay: some View {
        VStack {
            if isSpeedBoostActive {
                HStack(spacing: 6) {
                    Image(systemName: "forward.fill")
                    Text(String(format: "%.1fx 倍速播放中（上滑切 3x）", speedBoostRate))
                        .font(.caption.weight(.semibold).monospacedDigit())
                }
                .foregroundStyle(.white)
                .padding(.horizontal, 14)
                .padding(.vertical, 8)
                .background(.ultraThinMaterial, in: Capsule())
                .padding(.top, 56)
            }

            Spacer()

            switch activeGesture {
            case .seek:
                let delta = Int(gesturePreviewTime - gestureStartTime)
                let sign = delta >= 0 ? "+" : "-"
                VStack(spacing: 4) {
                    Text("\(MediaFormatting.duration(Int(gesturePreviewTime))) / \(MediaFormatting.duration(Int(engine.durationSec)))")
                        .font(.headline.weight(.bold).monospacedDigit())
                        .foregroundStyle(.white)
                    Text("\(sign)\(MediaFormatting.duration(abs(delta)))")
                        .font(.caption.weight(.semibold).monospacedDigit())
                        .foregroundStyle(Color.badgeTechBlue)
                }
                .padding(.horizontal, 18)
                .padding(.vertical, 12)
                .background(.ultraThinMaterial, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            case .brightness:
                meterPill(icon: "sun.max.fill", label: "亮度", value: gestureBrightnessValue)
            case .volume:
                meterPill(icon: gestureVolumeValue <= 0.01 ? "speaker.slash.fill" : "speaker.wave.2.fill", label: "音量", value: gestureVolumeValue)
            case .none:
                EmptyView()
            }

            Spacer()
        }
        .allowsHitTesting(false)
    }

    private func meterPill(icon: String, label: String, value: Double) -> some View {
        HStack(spacing: 10) {
            Image(systemName: icon)
                .foregroundStyle(.white)
            Text(label)
                .font(.caption.weight(.semibold))
                .foregroundStyle(.white)
            ProgressView(value: value)
                .tint(.white)
                .frame(width: 110)
            Text("\(Int(round(value * 100)))%")
                .font(.caption.monospacedDigit())
                .foregroundStyle(.white)
                .frame(width: 36, alignment: .trailing)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .background(.ultraThinMaterial, in: Capsule())
    }

    // MARK: - HUD Overlay

    private func skipButton(forward: Bool) -> some View {
        let step = store.preferences.seekStepSeconds
        return Button {
            engine.skip(by: Double(forward ? step : -step))
            revealHUDTemporarily()
        } label: {
            Image(systemName: forward ? "goforward" : "gobackward")
                .font(.system(size: 32, weight: .medium))
                .overlay(Text("\(step)").font(.caption2.bold()).offset(y: 2))
                .frame(width: 52, height: 52)
                .background(.black.opacity(0.45), in: Circle())
        }
        .accessibilityLabel(forward ? "快进 \(step) 秒" : "快退 \(step) 秒")
    }

    private var transportControls: some View {
        HStack(spacing: 28) {
            if !session.isLive { skipButton(forward: false) }
            Button {
                engine.togglePlayPause()
                hapticImpactTrigger += 1
                revealHUDTemporarily()
            } label: {
                Image(systemName: engine.isPlaying ? "pause.fill" : "play.fill")
                    .font(.largeTitle.weight(.semibold))
                    .frame(width: 72, height: 72)
                    .background(.black.opacity(0.55), in: Circle())
            }
            .accessibilityLabel(engine.isPlaying ? "暂停" : "播放")
            if !session.isLive { skipButton(forward: true) }
        }
        .foregroundStyle(.white)
        .buttonStyle(.plain)
    }

    private var hudOverlay: some View {
        VStack(spacing: 0) {
            // Top HUD bar
            HStack(spacing: 12) {
                Button {
                    onClose()
                } label: {
                    Image(systemName: "chevron.backward")
                        .font(.headline.weight(.semibold))
                        .foregroundStyle(Color.theaterInkPrimary)
                        .frame(width: 44, height: 44)
                        .background(.ultraThinMaterial, in: Circle())
                }
                .buttonStyle(.plain)

                .accessibilityLabel("返回")

                VStack(alignment: .leading, spacing: 2) {
                    Text(session.title)
                        .font(.headline)
                        .foregroundStyle(Color.theaterInkPrimary)
                        .lineLimit(1)
                    let subParts = [session.subtitle, session.author, engine.currentChapter?.title ?? ""]
                        .filter { !$0.isEmpty }
                        .joined(separator: " · ")
                    if !subParts.isEmpty {
                        Text(subParts)
                            .font(.caption)
                            .foregroundStyle(Color.theaterInkSecondary)
                            .lineLimit(1)
                    }
                }

                Spacer()

                AirPlayRouteButton()

                #if os(iOS)
                if session.streamType != "webm-vp9" && pipCoordinator.isSupported {
                    Button {
                        pipCoordinator.togglePiP()
                    } label: {
                        Image(systemName: pipCoordinator.isActive ? "pip.exit" : "pip.enter")
                            .font(.subheadline.weight(.semibold))
                            .foregroundStyle(Color.theaterInkPrimary)
                            .frame(width: 44, height: 44)
                            .background(.ultraThinMaterial, in: Circle())
                    }
                    .buttonStyle(.plain)
                }
                #elseif os(macOS)
                Button {
                    isFloatingOnTop.toggle()
                    setMacWindowFloating(isFloatingOnTop)
                } label: {
                    Image(systemName: isFloatingOnTop ? "pin.fill" : "pin")
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(isFloatingOnTop ? Color.badgeHdrGold : Color.theaterInkPrimary)
                        .frame(width: 32, height: 32)
                        .background(.ultraThinMaterial, in: Circle())
                }
                .buttonStyle(.plain)
                .disabled(screen.expanded)
                .help("悬浮置顶小窗 (⌥⌘F)")
                #endif

                Button {
                    showControlsSheet = true
                } label: {
                    Image(systemName: "slider.horizontal.3")
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(Color.theaterInkPrimary)
                        .frame(width: 44, height: 44)
                        .background(.ultraThinMaterial, in: Circle())
                }
                .buttonStyle(.plain)
            }
            .padding(.horizontal, 22)
            .padding(.top, 8)
            .padding(.bottom, 12)
            .background(
                LinearGradient(colors: [.black.opacity(0.75), .clear], startPoint: .top, endPoint: .bottom)
            )

            Spacer()

            // Bottom HUD bar with timeline & YouTube chapter ticks
            VStack(spacing: 10) {
                HStack(spacing: 12) {
                    Text(MediaFormatting.duration(Int(isScrubbing ? scrubTimeSec : engine.currentTimeSec)))
                        .font(.caption.weight(.medium).monospacedDigit())
                        .foregroundStyle(Color.theaterInkPrimary)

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
                                    hudHideTask?.cancel()
                                    scrubTimeSec = engine.currentTimeSec
                                } else {
                                    scheduleHUDAutoHide()
                                    engine.seek(to: scrubTimeSec)
                                    hapticSelectionTrigger += 1
                                }
                            }
                        )
                        .tint(.white)

                        if !session.chapters.isEmpty && engine.durationSec > 0 {
                            GeometryReader { geo in
                                ForEach(session.chapters) { chapter in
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
                    .frame(height: 36)
                    .disabled(session.isLive || engine.durationSec <= 0)
                    .accessibilityLabel("播放进度")

                    Text(MediaFormatting.duration(Int(engine.durationSec)))
                        .font(.caption.weight(.medium).monospacedDigit())
                        .foregroundStyle(Color.theaterInkSecondary)
                }

                HStack(spacing: 14) {
                    if let quality = session.qualities.first(where: \.active) {
                        Button(quality.label) { showControlsSheet = true }
                            .font(.caption.bold()).lineLimit(1)
                    }
                    Spacer(minLength: 0)
                    Button {
                        store.preferences.danmaku.enabled.toggle()
                        revealHUDTemporarily()
                    } label: {
                        Text(store.preferences.danmaku.enabled ? "弹幕: 开" : "弹幕: 关")
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(store.preferences.danmaku.enabled ? Color.badgeTechBlue : Color.theaterInkSecondary)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 5)
                            .background(.white.opacity(0.14), in: Capsule())
                    }
                    .buttonStyle(.plain)

                    Menu {
                        ForEach([0.5, 0.75, 1.0, 1.25, 1.5, 2.0, 3.0], id: \.self) { rate in
                            Button(String(format: "%.2gx", rate)) {
                                engine.setRate(rate)
                            }
                        }
                    } label: {
                        Text(String(format: "%.2gx", engine.playbackRate))
                            .font(.caption.weight(.semibold).monospacedDigit())
                            .foregroundStyle(.white)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 5)
                            .background(.white.opacity(0.14), in: Capsule())
                    }

                    Button {
                        isFilledAspect.toggle()
                        hapticSelectionTrigger += 1
                    } label: {
                        Image(systemName: isFilledAspect ? "rectangle.arrowtriangle.2.inward" : "rectangle.arrowtriangle.2.outward")
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(.white)
                            .padding(7)
                            .background(.white.opacity(0.14), in: Circle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(isFilledAspect ? "适应窗口" : "填充画面")
                    .help(isFilledAspect ? "适应窗口" : "填充画面")
                    #if os(macOS)
                    MacVideoScreenButton()
                    #endif
                }
            }
            .padding(.horizontal, 22)
            .padding(.bottom, 8)
            .padding(.top, 12)
            .background(
                LinearGradient(colors: [.clear, .black.opacity(0.78)], startPoint: .top, endPoint: .bottom)
            )
        }
        .overlay {
            if engine.errorMessage == nil && !engine.isBuffering && activeGesture == .none {
                transportControls
            }
        }
    }

    private var playerOptionsSheet: some View {
        NavigationStack {
            Form {
                if !session.qualities.isEmpty {
                    Section("画质") {
                        ForEach(session.qualities) { q in
                            Button {
                                showControlsSheet = false
                                let activeEp = session.episodes.first { $0.index == session.currentEpisodeIndex }
                                let activeRoute = session.routes.first(where: \.active)?.id ?? ""
                                let activeAudio = session.audioTracks.first(where: \.active)?.id ?? ""
                                let resumeSec = Int(engine.currentTimeSec)
                                Task {
                                    await store.playVideo(
                                        card: session.asCard,
                                        episodeIndex: session.currentEpisodeIndex,
                                        episodeId: activeEp?.id ?? "",
                                        routeId: activeRoute,
                                        quality: q.id,
                                        audioTrack: activeAudio,
                                        resumeAtSec: resumeSec
                                    )
                                }
                            } label: {
                                HStack {
                                    Text(q.label)
                                    Spacer()
                                    if q.active { Image(systemName: "checkmark").foregroundStyle(Color.accentColor) }
                                }
                            }
                        }
                    }
                }

                if session.audioTracks.count > 1 {
                    Section("多语言音轨（YouTube 原声/配音）") {
                        ForEach(session.audioTracks) { track in
                            Button {
                                showControlsSheet = false
                                let activeEp = session.episodes.first { $0.index == session.currentEpisodeIndex }
                                let activeRoute = session.routes.first(where: \.active)?.id ?? ""
                                let activeQuality = session.qualities.first(where: \.active)?.id ?? ""
                                let resumeSec = Int(engine.currentTimeSec)
                                Task {
                                    await store.playVideo(
                                        card: session.asCard,
                                        episodeIndex: session.currentEpisodeIndex,
                                        episodeId: activeEp?.id ?? "",
                                        routeId: activeRoute,
                                        quality: activeQuality,
                                        audioTrack: track.id,
                                        resumeAtSec: resumeSec
                                    )
                                }
                            } label: {
                                HStack {
                                    Text(track.label)
                                    Spacer()
                                    if track.active { Image(systemName: "checkmark").foregroundStyle(Color.accentColor) }
                                }
                            }
                        }
                    }
                }

                if !session.subtitles.isEmpty {
                    Section("字幕轨道") {
                        Button {
                            Task {
                                if let client = store.client {
                                    await engine.selectSubtitle(nil, client: client)
                                }
                            }
                        } label: {
                            HStack {
                                Text("关闭字幕")
                                Spacer()
                                if engine.selectedSubtitleID.isEmpty { Image(systemName: "checkmark") }
                            }
                        }
                        ForEach(session.subtitles) { sub in
                            Button {
                                Task {
                                    if let client = store.client {
                                        await engine.selectSubtitle(sub, client: client)
                                    }
                                }
                            } label: {
                                HStack {
                                    Text(sub.label)
                                    Spacer()
                                    if engine.selectedSubtitleID == sub.id { Image(systemName: "checkmark").foregroundStyle(Color.accentColor) }
                                }
                            }
                        }
                    }
                }

                Section("弹幕设置（默认关闭）") {
                    Toggle("显示弹幕", isOn: Binding(
                        get: { store.preferences.danmaku.enabled },
                        set: { store.preferences.danmaku.enabled = $0 }
                    ))
                    Picker("同屏区域", selection: Binding(
                        get: { store.preferences.danmaku.areaFraction },
                        set: { store.preferences.danmaku.areaFraction = $0 }
                    )) {
                        Text("上方 30%").tag(0.30)
                        Text("上方 35%").tag(0.35)
                        Text("上半屏 50%").tag(0.50)
                    }
                    Toggle("屏蔽顶部/底部弹幕", isOn: Binding(
                        get: { store.preferences.danmaku.blockTopBottom },
                        set: { store.preferences.danmaku.blockTopBottom = $0 }
                    ))
                    Toggle("屏蔽彩色弹幕", isOn: Binding(
                        get: { store.preferences.danmaku.blockColored },
                        set: { store.preferences.danmaku.blockColored = $0 }
                    ))
                }

                Section("定时关闭") {
                    Picker("睡眠定时", selection: Binding(
                        get: {
                            if let rem = engine.sleepTimerRemainingSec {
                                return rem < 0 ? -1 : max(1, (rem + 59) / 60)
                            }
                            return 0
                        },
                        set: { engine.setSleepTimer(minutes: $0) }
                    )) {
                        Text("关闭").tag(0)
                        Text("15 分钟").tag(15)
                        Text("30 分钟").tag(30)
                        Text("60 分钟").tag(60)
                        Text("播完本集停").tag(-1)
                    }
                }
            }
            .navigationTitle("播放与音画设置")
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成") { showControlsSheet = false }
                }
            }
        }
        .presentationDetents([.medium, .large])
        #if os(macOS)
        .frame(minWidth: 380, minHeight: 420)
        #endif
    }

    private func revealHUDTemporarily() {
        withAnimation(.easeInOut(duration: 0.16)) { showHUD = true }
        scheduleHUDAutoHide()
    }

    private func scheduleHUDAutoHide() {
        hudHideTask?.cancel()
        hudHideTask = Task {
            try? await Task.sleep(for: .seconds(3.5))
            guard !Task.isCancelled, engine.isPlaying, !isScrubbing, !voiceOver, engine.errorMessage == nil else { return }
            withAnimation(.easeInOut(duration: 0.2)) { showHUD = false }
        }
    }

    #if os(macOS)
    private func setMacWindowFloating(_ floating: Bool) {
        if let window = NSApp.keyWindow {
            window.level = floating ? .floating : .normal
            if floating {
                window.collectionBehavior.insert([.canJoinAllSpaces, .fullScreenAuxiliary])
            }
        }
    }
    #endif
}

// Only local media is loaded. AVPlayer supplies the audio clock, transport,
// rate and seeking. Hold audio until the corresponding VP9 frame is ready.
#if os(iOS)
typealias PlatformWebMView = UIViewRepresentable
#else
typealias PlatformWebMView = NSViewRepresentable
#endif
struct WebMVideoSurface: PlatformWebMView {
    let engine: VideoPlaybackEngine
    let videoURL: URL
    let sessionID: String
    let fill: Bool

    @MainActor final class Coordinator {
        var clock: Task<Void, Never>?
        var fill = false

        func make(_ parent: WebMVideoSurface) -> WKWebView {
            let config = WKWebViewConfiguration()
            config.websiteDataStore = .nonPersistent()
            config.mediaTypesRequiringUserActionForPlayback = []
            #if os(iOS)
            config.allowsInlineMediaPlayback = true
            #endif
            let view = WKWebView(frame: .zero, configuration: config)
            #if os(iOS)
            view.isOpaque = false
            view.scrollView.isScrollEnabled = false
            #endif
            fill = parent.fill
            let url = parent.videoURL
            let engine = parent.engine
            let id = parent.sessionID
            guard url.host == "127.0.0.1" || url.host == "localhost" || url.host == "::1",
                  let encoded = try? JSONEncoder().encode(url.absoluteString) else {
                engine.webVideoState(sessionID: id, ready: false, failed: true)
                return view
            }
            view.loadHTMLString("""
                <meta name="viewport" content="width=device-width,initial-scale=1">
                <style>body{margin:0;background:black}video{width:100%;height:100%;object-fit:contain}</style>
                <video muted playsinline preload="auto"></video>
                <script>
                const v=document.querySelector('video');
                v.muted=true;
                v.src=\(String(decoding: encoded, as: UTF8.self));
                let failed=false;
                v.play().catch(e=>{if(e.name!='AbortError')failed=true});
                window.syncFrame=(t,rate,fill)=>{
                  if(v.error || failed) return -1;
                  v.style.objectFit=fill?'cover':'contain';
                  if(v.readyState<1 || v.seeking) return 0;
                  let delta=t-v.currentTime;
                  if(Math.abs(delta)>0.45){v.currentTime=t;return 0;}
                  if(v.readyState<2){if(v.paused && !v.ended) v.play().catch(()=>{});return 0;}
                  if(rate<=0){v.pause();return 1;}
                  v.playbackRate=Math.max(.25,rate+Math.max(-.08,Math.min(.08,delta*.6)));
                  if(v.paused && !v.ended) v.play().catch(e=>{if(e.name!='AbortError')failed=true});
                  return 1;
                };
                </script>
                """, baseURL: url.deletingLastPathComponent())
            clock = Task { @MainActor [weak view, weak self] in
                var waiting = 0
                while !Task.isCancelled, let view, let self, engine.session?.sessionId == id {
                    let t = engine.player.currentTime().seconds
                    let rate = engine.player.timeControlStatus == .playing ? engine.player.rate : 0
                    let result = try? await view.evaluateJavaScript(
                        "window.syncFrame?.(\(t.isFinite ? t : 0),\(rate),\(self.fill))") as? Int
                    guard !Task.isCancelled else { break }
                    waiting = result == 1 ? 0 : waiting + 1
                    let failed = result == -1 || waiting > 160
                    engine.webVideoState(sessionID: id, ready: result == 1, failed: failed)
                    if failed { break }
                    try? await Task.sleep(for: .milliseconds(125))
                }
            }
            return view
        }

        func stop(_ view: WKWebView) {
            clock?.cancel()
            view.stopLoading()
            view.loadHTMLString("", baseURL: nil)
        }
    }

    func makeCoordinator() -> Coordinator { Coordinator() }
    #if os(iOS)
    func makeUIView(context: Context) -> WKWebView { context.coordinator.make(self) }
    func updateUIView(_ view: WKWebView, context: Context) { context.coordinator.fill = fill }
    static func dismantleUIView(_ view: WKWebView, coordinator: Coordinator) { coordinator.stop(view) }
    #else
    func makeNSView(context: Context) -> WKWebView { context.coordinator.make(self) }
    func updateNSView(_ view: WKWebView, context: Context) { context.coordinator.fill = fill }
    static func dismantleNSView(_ view: WKWebView, coordinator: Coordinator) { coordinator.stop(view) }
    #endif
}
