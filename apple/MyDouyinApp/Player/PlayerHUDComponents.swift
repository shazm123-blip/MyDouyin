import AVFoundation
import AVKit
import CoreGraphics
import CoreText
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

private final class DanmakuSprite: @unchecked Sendable {
    let image: CGImage
    let scale: CGFloat

    init(image: CGImage, scale: CGFloat) {
        self.image = image
        self.scale = scale
    }
}

/// Thread-safe bounded CoreText rasterization cache so each scrolling danmaku
/// is shaped and rasterized once on entry instead of 60 times per second.
private final class DanmakuSpriteCache: @unchecked Sendable {
    static let shared = DanmakuSpriteCache()
    private let cache = NSCache<NSString, DanmakuSprite>()

    private init() {
        cache.countLimit = 192
        cache.totalCostLimit = 8 * 1024 * 1024
        #if os(iOS)
        NotificationCenter.default.addObserver(
            forName: UIApplication.didReceiveMemoryWarningNotification,
            object: nil,
            queue: nil
        ) { [weak cache] _ in
            cache?.removeAllObjects()
        }
        #endif
    }

    func sprite(text: String, colorHex: UInt32, fontSize: CGFloat, opacity: Double, scale: CGFloat) -> DanmakuSprite? {
        let clampedScale = max(1, min(3, scale))
        let roundedFont = (fontSize * 2).rounded() / 2
        let opacityBucket = Int((opacity * 100).rounded())
        let key = "\(text)|\(colorHex)|\(roundedFont)|\(opacityBucket)|\(Int((clampedScale * 10).rounded()))" as NSString
        if let hit = cache.object(forKey: key) {
            return hit
        }

        let r = CGFloat((colorHex >> 16) & 0xFF) / 255.0
        let g = CGFloat((colorHex >> 8) & 0xFF) / 255.0
        let b = CGFloat(colorHex & 0xFF) / 255.0
        let a = CGFloat(max(0.05, min(1.0, opacity)))

        #if canImport(UIKit)
        let font = UIFont.systemFont(ofSize: roundedFont, weight: .semibold)
        let color = UIColor(red: r, green: g, blue: b, alpha: a)
        #elseif canImport(AppKit)
        let font = NSFont.systemFont(ofSize: roundedFont, weight: .semibold)
        let color = NSColor(srgbRed: r, green: g, blue: b, alpha: a)
        #endif

        let attrs: [NSAttributedString.Key: Any] = [
            .font: font,
            .foregroundColor: color,
        ]
        let attrString = NSAttributedString(string: text, attributes: attrs)
        let line = CTLineCreateWithAttributedString(attrString)
        var ascent: CGFloat = 0
        var descent: CGFloat = 0
        var leading: CGFloat = 0
        let width = CGFloat(CTLineGetTypographicBounds(line, &ascent, &descent, &leading))
        guard width > 0 else { return nil }

        let pad: CGFloat = 2
        let ptWidth = ceil(width) + pad * 2
        let ptHeight = ceil(ascent + descent) + pad * 2
        let pxWidth = max(1, min(2048, Int(ceil(ptWidth * clampedScale))))
        let pxHeight = max(1, min(256, Int(ceil(ptHeight * clampedScale))))

        guard let colorSpace = CGColorSpace(name: CGColorSpace.sRGB),
              let ctx = CGContext(
                data: nil,
                width: pxWidth,
                height: pxHeight,
                bitsPerComponent: 8,
                bytesPerRow: 0,
                space: colorSpace,
                bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
              ) else {
            return nil
        }
        ctx.scaleBy(x: clampedScale, y: clampedScale)
        ctx.setShouldAntialias(true)
        ctx.setShouldSmoothFonts(false)
        ctx.setShadow(
            offset: CGSize(width: 1, height: -1),
            blur: 0,
            color: CGColor(srgbRed: 0, green: 0, blue: 0, alpha: 0.75 * a)
        )
        ctx.textPosition = CGPoint(x: pad, y: pad + descent)
        CTLineDraw(line, ctx)
        guard let cgImage = ctx.makeImage() else { return nil }

        let sprite = DanmakuSprite(image: cgImage, scale: clampedScale)
        let cost = pxWidth * pxHeight * 4
        cache.setObject(sprite, forKey: key, cost: cost)
        return sprite
    }
}

/// Single-layer zero-allocation SwiftUI Canvas danmaku renderer (OFF by default).
public struct DanmakuCanvasOverlay: View {
    public let engine: DanmakuEngine
    public let currentTimeSec: Double
    public let preferences: DanmakuPreferences
    public var reduceMotion: Bool
    @Environment(\.displayScale) private var displayScale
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
            let scale = max(1, displayScale)
            Canvas(opaque: false, rendersAsynchronously: true) { context, size in
                let laneHeight = max(24, scaledFontSize + 8)
                let areaHeight = size.height * max(0.2, min(0.85, preferences.areaFraction))
                let maxLanes = max(1, Int(areaHeight / laneHeight))
                let frames = engine.activeFrames(at: currentTimeSec, prefs: preferences, maxLanes: maxLanes)

                if reduceMotion {
                    for (slot, frame) in frames.suffix(maxLanes).enumerated() {
                        let y = CGFloat(slot) * laneHeight + 16
                        drawFrame(frame, at: CGPoint(x: size.width * 0.5, y: y), anchor: .center,
                                  fontSize: scaledFontSize, scale: scale, in: &context)
                    }
                } else {
                    for frame in frames {
                        let y = CGFloat(frame.lane) * laneHeight + 16
                        let x = frame.isPinned ? size.width * 0.5 : CGFloat(frame.normalizedX) * size.width
                        drawFrame(frame, at: CGPoint(x: x, y: y), anchor: frame.isPinned ? .center : .leading,
                                  fontSize: scaledFontSize, scale: scale, in: &context)
                    }
                }
            }
            .allowsHitTesting(false)
        }
    }

    private func drawFrame(
        _ frame: ActiveDanmakuFrame,
        at point: CGPoint,
        anchor: UnitPoint,
        fontSize: CGFloat,
        scale: CGFloat,
        in context: inout GraphicsContext
    ) {
        if let sprite = DanmakuSpriteCache.shared.sprite(
            text: frame.text,
            colorHex: frame.colorHex,
            fontSize: fontSize,
            opacity: preferences.opacity,
            scale: scale
        ) {
            context.draw(Image(decorative: sprite.image, scale: sprite.scale), at: point, anchor: anchor)
            return
        }
        let text = Text(frame.text)
            .font(.system(size: fontSize, weight: .semibold))
            .foregroundStyle(Color(hex: frame.colorHex, alpha: preferences.opacity))
        context.draw(text, at: point, anchor: anchor)
    }
}

/// Scoped danmaku host driven by a gated TimelineView(.animation) while actively
/// playing supported non-empty danmaku in the foreground. Pauses the TimelineView
/// completely during empty danmaku gaps and halves FPS under Low Power Mode.
struct LiveDanmakuLayer: View {
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let videoEngine: VideoPlaybackEngine
    let preferences: DanmakuPreferences

    @State private var isInEmptyGap = false
    @State private var isLowPowerMode = ProcessInfo.processInfo.isLowPowerModeEnabled

    private struct GateKey: Hashable {
        let active: Bool
        let isPlaying: Bool
        let version: UInt64
        let wakeNonce: UInt64
        let segment: Int
        let speedBucket: Int
        let rateBucket: Int
        let blockTopBottom: Bool
        let blockColored: Bool
    }

    private var shouldRender: Bool {
        preferences.enabled
            && videoEngine.session?.danmaku.supported == true
            && !videoEngine.danmakuEngine.isEmpty
            && scenePhase == .active
    }

    private var liveTimeSec: Double {
        if videoEngine.isPlaying && !videoEngine.usingYouTubePlayer && videoEngine.player.currentItem != nil {
            let t = videoEngine.player.currentTime().seconds
            if t.isFinite && t >= 0 { return t }
        }
        return videoEngine.currentTimeSec
    }

    private var gateKey: GateKey {
        GateKey(
            active: shouldRender,
            isPlaying: videoEngine.isPlaying,
            version: videoEngine.danmakuEngine.version,
            wakeNonce: videoEngine.danmakuWakeNonce,
            segment: videoEngine.currentDanmakuSegment,
            speedBucket: Int((preferences.speedMultiplier * 10).rounded()),
            rateBucket: Int((videoEngine.playbackRate * 100).rounded()),
            blockTopBottom: preferences.blockTopBottom,
            blockColored: preferences.blockColored
        )
    }

    private var frameInterval: TimeInterval {
        if reduceMotion { return 0.5 }
        return isLowPowerMode ? (1.0 / 30.0) : (1.0 / 60.0)
    }

    var body: some View {
        if shouldRender {
            TimelineView(.animation(
                minimumInterval: frameInterval,
                paused: !videoEngine.isPlaying || isInEmptyGap
            )) { _ in
                DanmakuCanvasOverlay(
                    engine: videoEngine.danmakuEngine,
                    currentTimeSec: liveTimeSec,
                    preferences: preferences,
                    reduceMotion: reduceMotion
                )
            }
            .onReceive(NotificationCenter.default.publisher(for: .NSProcessInfoPowerStateDidChange)) { _ in
                isLowPowerMode = ProcessInfo.processInfo.isLowPowerModeEnabled
            }
            .task(id: gateKey) {
                guard shouldRender else {
                    isInEmptyGap = false
                    return
                }
                while !Task.isCancelled {
                    let now = liveTimeSec
                    if videoEngine.danmakuEngine.hasActiveFrames(at: now, prefs: preferences) {
                        if isInEmptyGap { isInEmptyGap = false }
                        guard videoEngine.isPlaying else { return }
                        do { try await Task.sleep(for: .milliseconds(1_500)) } catch { return }
                    } else {
                        if !isInEmptyGap { isInEmptyGap = true }
                        guard videoEngine.isPlaying else { return }
                        guard let next = videoEngine.danmakuEngine.nextEventTime(after: now, prefs: preferences) else {
                            // No remaining items in loaded segments; sleep until version/segment/seek changes.
                            return
                        }
                        let rate = max(0.25, videoEngine.playbackRate)
                        let delaySec = max(0.05, (next - now) / rate - 0.04)
                        do { try await Task.sleep(for: .seconds(delaySec)) } catch { return }
                    }
                }
            }
        }
    }
}

/// Isolated subtitle overlay so 1–3s cue changes do not invalidate the full
/// VideoPlayerView or AuxiliaryVideoSurface body tree.
struct VideoSubtitleOverlay: View {
    let engine: VideoPlaybackEngine
    let bottomPadding: CGFloat
    var horizontalPadding: CGFloat = 32

    var body: some View {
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
                .padding(.bottom, bottomPadding)
            }
            .padding(.horizontal, horizontalPadding)
            .allowsHitTesting(false)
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
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    private var elapsed: String {
        MediaFormatting.duration(Int(isScrubbing ? scrubTimeSec : engine.currentTimeSec))
    }

    private var total: String { MediaFormatting.duration(Int(engine.durationSec)) }

    private var useStackedLayout: Bool {
        short && dynamicTypeSize.isAccessibilitySize
    }

    var body: some View {
        Group {
            if useStackedLayout {
                VStack(spacing: 0) {
                    Text("\(elapsed) / \(total)")
                        .foregroundStyle(Color.theaterInkPrimary)
                        .lineLimit(1)
                        .minimumScaleFactor(0.9)
                        .multilineTextAlignment(.center)
                    scrubber
                }
            } else {
                HStack(spacing: 12) {
                    Text(elapsed).foregroundStyle(Color.theaterInkPrimary).fixedSize()
                    scrubber.frame(minWidth: 100)
                    Text(total).foregroundStyle(Color.theaterInkSecondary).fixedSize()
                }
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
            .adaptiveVideoOverlayChrome(in: RoundedRectangle(cornerRadius: 16, style: .continuous))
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
        .help("悬浮置顶小窗 (⌥⌘P)")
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
