import AVFoundation
import AVKit
import MyDouyinKit
import SwiftUI
import WebKit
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
            .frame(width: 44, height: 44)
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

/// Scoped danmaku host that only observes `videoEngine.currentTimeSec` when danmaku is enabled,
/// preventing 4 Hz parent-view re-evaluation during normal playback when danmaku is off.
struct LiveDanmakuLayer: View {
    let videoEngine: VideoPlaybackEngine
    let preferences: DanmakuPreferences

    var body: some View {
        if preferences.enabled {
            DanmakuCanvasOverlay(
                engine: videoEngine.danmakuEngine,
                currentTimeSec: videoEngine.currentTimeSec,
                preferences: preferences
            )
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

/// Unified adaptive full-screen video player for Bilibili, YouTube, and Hongguo across iPhone, iPad, and macOS.
/// - Identical touch & keyboard ergonomics across all platforms:
///   single-tap HUD, double-tap play/pause, horizontal drag seek, left brightness / right volume,
///   long-press 2x/3x speed boost, pinch fit/fill, Space / Left / Right / Esc / ⌘[ / ⌘] / ⇧⌘B.
/// - Orientation & form-factor aware:
///   - iPhone Portrait & iPhone Landscape (`height < 540`) & iPad Portrait (`width < 760`):
///     full-frame aspect-accurate video + dark native `.sheet` for grouped episodes (30/group) & seasons/original novel.
///   - iPad Landscape & macOS wide windows (`width >= 760 && height >= 540`):
///     vertical 9:16 videos (Hongguo) default to left theater + right 360pt side pane (with `⇧⌘B` pure-black toggle);
///     landscape 16:9 videos (Bili / YouTube / landscape Hongguo anime) default to full-width cinema with on-demand side pane.
public struct VideoPlayerView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.openURL) private var openURL
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.accessibilityVoiceOverEnabled) private var voiceOver
    @Environment(\.dynamicTypeSize) private var dynamicType
    @ScaledMetric(relativeTo: .title) private var skipIconSize: CGFloat = 32
    #if os(macOS)
    @Environment(MacVideoScreen.self) private var screen
    #endif

    public let session: CorePlaySession
    public let onClose: () -> Void

    @State private var pipCoordinator = PiPControllerCoordinator()
    @State private var showHUD = true
    @State private var isFilledAspect = false
    @State private var showControlsSheet = false
    @State private var showCatalogSheet = false
    @State private var showLandscapeSidePane = false
    @State private var catalogTab: CatalogTab = .episodes
    @State private var episodeGroupIndex: Int = 0
    @State private var detail: CoreDetail?
    @State private var showRecommends = false
    @State private var isScrubbing = false
    @State private var scrubTimeSec: Double = 0
    @State private var isHoveringHUD = false
    @State private var hudHideTask: Task<Void, Never>?
    @State private var volumeOSDTask: Task<Void, Never>?
    @State private var lastKnownWideCanvas = false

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
    @State private var hapticSelectionTrigger = 0
    @State private var hapticImpactTrigger = 0

    private enum CatalogTab: String, CaseIterable, Identifiable {
        case episodes = "选集"
        case seasons = "选季与原著"
        case danmaku = "弹幕"
        var id: String { rawValue }
    }

    private let episodeGroupSize = VideoPlaybackEngine.defaultEpisodeGroupSize

    public init(session: CorePlaySession, onClose: @escaping () -> Void) {
        self.session = session
        self.onClose = onClose
    }

    private var engine: VideoPlaybackEngine { store.videoEngine }

    private var isHongguo: Bool { session.appleMode == .hongguo }

    private var accentMode: AppleMode { session.appleMode ?? .bili }

    /// Real aspect detection: uses AVPlayerItem.presentationSize once ready so 16:9 Hongguo anime
    /// renders widescreen while 9:16 vertical short dramas get portrait split-pane ergonomics.
    private var isPortraitVideo: Bool {
        VideoPlaybackEngine.isPortraitVideo(
            naturalAspectRatio: engine.naturalAspectRatio,
            sessionAspectRatio: session.aspectRatio,
            isVerticalFallback: session.isVertical
        )
    }

    private var isCenteredPureBlackPreference: Bool {
        store.preferences.hongguoLandscapeLayout == .centeredPureBlack
    }

    private var currentEpisodePos: Int {
        session.episodePosition ?? 0
    }

    private var hasMultipleEpisodes: Bool { session.episodes.count > 1 }

    private var hasPreviousEpisode: Bool { session.previousEpisode != nil }

    private var hasNextEpisode: Bool { session.nextEpisode != nil }

    private var sameWorkSeasons: [CoreMediaCard] {
        guard let related = detail?.related else { return [] }
        return isHongguo ? related.filter(\.isHongguoSameWork) : related
    }

    private var recommendedWorks: [CoreMediaCard] {
        guard isHongguo, let related = detail?.related else { return [] }
        return related.filter { !$0.isHongguoSameWork }
    }

    private var hasSeasonsOrInfo: Bool {
        isHongguo || !sameWorkSeasons.isEmpty || !(detail?.description ?? "").isEmpty
    }

    private var hasCatalogPanel: Bool {
        hasMultipleEpisodes || hasSeasonsOrInfo
    }

    private var availableCatalogTabs: [CatalogTab] {
        var tabs: [CatalogTab] = []
        if hasMultipleEpisodes { tabs.append(.episodes) }
        if hasSeasonsOrInfo { tabs.append(.seasons) }
        tabs.append(.danmaku)
        return tabs
    }

    public var body: some View {
        Group {
            if engine.usingYouTubePlayer {
                GeometryReader { geo in
                    #if os(iOS)
                    let isPhoneLandscape = UIDevice.current.userInterfaceIdiom == .phone && geo.size.width > geo.size.height
                    #else
                    let isPhoneLandscape = false
                    #endif
                    VStack(spacing: 0) {
                        HStack {
                            Button("返回", action: onClose)
                                .frame(minHeight: PlatformMetrics.minTouchTarget)
                            #if os(macOS)
                            Text("YouTube 官方播放器").foregroundStyle(.secondary)
                            #endif
                            Spacer()
                            #if os(iOS)
                            if UIDevice.current.userInterfaceIdiom == .phone && !isPortraitVideo {
                                Button(isPhoneLandscape ? "退出全屏" : "横屏全屏") {
                                    AppOrientationController.setLandscapeFullscreen(
                                        !isPhoneLandscape,
                                        isPortraitVideo: isPortraitVideo
                                    )
                                }
                                .frame(minHeight: PlatformMetrics.minTouchTarget)
                            }
                            #endif
                            Button("切回原生画质") { showControlsSheet = true }
                                .frame(minHeight: PlatformMetrics.minTouchTarget)
                            Button("在 YouTube 打开") {
                                let t = max(0, Int(engine.currentTimeSec))
                                if let url = URL(string: "https://www.youtube.com/watch?v=\(session.id)&t=\(t)") {
                                    openURL(url)
                                }
                            }
                            .frame(minHeight: PlatformMetrics.minTouchTarget)
                        }.padding(.horizontal, 10)
                        YouTubePlayerSurface(engine: engine, session: session)
                            .id(session.sessionId)
                    }
                    #if os(iOS)
                    .statusBarHidden(isPhoneLandscape)
                    #endif
                }
                .background(Color.black)
                .sheet(isPresented: $showControlsSheet) { playerOptionsSheet }
                #if os(macOS)
                .onExitCommand(perform: onClose)
                #endif
            } else {
                nativePlayer
            }
        }
        #if os(iOS)
        .preferredColorScheme(.dark)
        .onAppear {
            AppOrientationController.updateForVideo(isPortraitVideo: isPortraitVideo)
        }
        .onChange(of: isPortraitVideo) { _, portrait in
            AppOrientationController.updateForVideo(isPortraitVideo: portrait)
        }
        .onChange(of: session.sessionId) { _, _ in
            AppOrientationController.updateForVideo(isPortraitVideo: isPortraitVideo)
        }
        .onDisappear {
            AppOrientationController.resetToDefault()
        }
        #endif
    }

    private var nativePlayer: some View {
        GeometryReader { geo in
            // Only iPad Landscape / macOS wide windows use a side pane; iPhone Landscape (height ~375-430pt)
            // always stays full-frame + modal sheet so the video is never crushed.
            #if os(macOS)
            let expanded = screen.expanded
            let isPhoneLandscape = false
            #else
            let expanded = false
            let isPhoneLandscape = UIDevice.current.userInterfaceIdiom == .phone && geo.size.width > geo.size.height
            #endif
            let isWideCanvas = !expanded && VideoPlaybackEngine.isWideSplitCanvas(width: Double(geo.size.width), height: Double(geo.size.height))
            let autoSplitForPortrait = isWideCanvas && isPortraitVideo && hasCatalogPanel && !isCenteredPureBlackPreference
            let showSidePane = isWideCanvas && hasCatalogPanel && (isPortraitVideo ? !isCenteredPureBlackPreference : showLandscapeSidePane)
            let videoPaneWidth = showSidePane ? max(320, geo.size.width - 360) : geo.size.width

            HStack(spacing: 0) {
                ZStack {
                    Color.theaterCanvas.ignoresSafeArea()

                    Group {
                        if session.streamType == "webm-vp9", let url = store.client?.tokenizedURL(session.streamUrl) {
                            WebMVideoSurface(
                                engine: engine, videoURL: url, sessionID: session.sessionId,
                                fill: isFilledAspect, pausedPosition: engine.isPlaying ? nil : engine.currentTimeSec
                            )
                                .id(session.sessionId)
                                .allowsHitTesting(false)
                        } else {
                            NativeVideoSurface(
                                player: engine.player,
                                videoGravity: isFilledAspect ? .resizeAspectFill : .resizeAspect,
                                pipCoordinator: pipCoordinator
                            )
                        }
                    }
                    .ignoresSafeArea()
                    .contentShape(Rectangle())
                    .onTapGesture(count: 2, coordinateSpace: .local) { location in
                        #if os(macOS)
                        screen.toggle()
                        #else
                        let fraction = location.x / max(1, videoPaneWidth)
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
                        #if os(macOS)
                        engine.togglePlayPause()
                        revealHUDTemporarily()
                        #else
                        withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.18)) {
                            if !voiceOver { showHUD.toggle() }
                        }
                        if showHUD { scheduleHUDAutoHide() }
                        #endif
                    }
                    #if os(iOS)
                    .gesture(iosTouchDragGesture(size: CGSize(width: videoPaneWidth, height: geo.size.height)))
                    .simultaneousGesture(iosLongPressBoostGesture)
                    .simultaneousGesture(iosPinchAspectGesture)
                    #endif

                    LiveDanmakuLayer(
                        videoEngine: engine,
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
                                Button("切换画质") { showControlsSheet = true }.buttonStyle(.bordered)
                            }
                            if session.source == "youtube",
                               let link = URL(string: "https://www.youtube.com/watch?v=" + session.id + "&t=" + String(Int(engine.currentTimeSec))) {
                                if !session.isLive && !session.sessionId.hasPrefix("offline-") {
                                    Button("用官方播放器续播") { engine.useYouTubePlayer(sessionID: session.sessionId) }
                                }
                                Link("用 YouTube 继续播放", destination: link).foregroundStyle(.white)
                            }
                            Button("重试") {
                                let activeEp = session.episodes.first { $0.index == session.currentEpisodeIndex }
                                let activeRoute = session.routes.first(where: \.active)?.id ?? ""
                                let activeQuality = session.qualities.first(where: \.active)?.id ?? ""
                                Task {
                                    await store.playVideo(
                                        card: session.asCard,
                                        episodeIndex: session.currentEpisodeIndex,
                                        episodeId: activeEp?.id ?? "",
                                        routeId: activeRoute,
                                        quality: activeQuality,
                                        replacingSessionID: session.sessionId
                                    )
                                }
                            }
                            .buttonStyle(.borderedProminent)
                        }
                        .padding(24)
                        .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                    } else if engine.isBuffering || engine.waitingForVideo {
                        ProgressView()
                            .controlSize(.large)
                            .tint(.white)
                    }

                    if showHUD || engine.errorMessage != nil {
                        hudOverlay(
                            paneWidth: videoPaneWidth,
                            paneHeight: geo.size.height,
                            isWideCanvas: isWideCanvas,
                            isPhoneLandscape: isPhoneLandscape,
                            showSidePane: showSidePane,
                            autoSplitForPortrait: autoSplitForPortrait
                        )
                        .transition(.opacity)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)

                if showSidePane {
                    catalogPanel(isModalSheet: false)
                        .frame(width: 360)
                        .background(Color.theaterSidePane)
                        .transition(reduceMotion ? .opacity : .move(edge: .trailing))
                }
            }
            .animation(reduceMotion ? nil : .easeInOut(duration: 0.2), value: showSidePane)
            .onAppear {
                lastKnownWideCanvas = isWideCanvas
            }
            .onChange(of: isWideCanvas) { _, wide in
                lastKnownWideCanvas = wide
                if wide && showCatalogSheet {
                    showCatalogSheet = false
                    if !isPortraitVideo && hasCatalogPanel {
                        showLandscapeSidePane = true
                    }
                }
            }
            #if os(iOS)
            .statusBarHidden(!showHUD || isPhoneLandscape)
            .persistentSystemOverlays(showHUD ? .automatic : .hidden)
            #endif
        }
        .background(Color.theaterCanvas)
        .toastHost(store.toastMessage, bottomInset: 16)
        .onChange(of: voiceOver) { _, enabled in
            if enabled { showHUD = true }
            scheduleHUDAutoHide()
        }
        .onChange(of: engine.subtitleErrorMessage, initial: true) { _, message in
            if let message, !showControlsSheet { store.showToast(message) }
        }
        .onChange(of: engine.errorMessage, initial: true) { _, error in
            if error != nil { Task { await store.recoverYouTubeIfNeeded(session) } }
        }
        .onChange(of: engine.isPlaying) { _, playing in
            if playing {
                if showHUD { scheduleHUDAutoHide() }
            } else if VideoPlaybackEngine.shouldRevealHUDOnPause(isAutoAdvancing: store.isAutoAdvancingVideo) {
                showHUD = true
            }
        }
        .onChange(of: isScrubbing) { _, scrubbing in
            if scrubbing {
                hudHideTask?.cancel()
            } else if showHUD {
                scheduleHUDAutoHide()
            }
        }
        .onChange(of: showControlsSheet) { _, shown in
            if shown {
                hudHideTask?.cancel()
            } else if showHUD {
                scheduleHUDAutoHide()
            }
        }
        .onChange(of: showCatalogSheet) { _, shown in
            if shown {
                hudHideTask?.cancel()
            } else if showHUD {
                scheduleHUDAutoHide()
            }
        }
        .sensoryFeedback(.selection, trigger: hapticSelectionTrigger)
        .sensoryFeedback(.impact(weight: .light), trigger: hapticImpactTrigger)
        .sheet(isPresented: $showControlsSheet) {
            playerOptionsSheet
        }
        .sheet(isPresented: $showCatalogSheet) {
            NavigationStack {
                catalogPanel(isModalSheet: true)
                    .background(Color.theaterSidePane)
                    .navigationTitle(hasMultipleEpisodes ? "选集与分季" : "同剧与原著")
                    #if os(iOS)
                    .navigationBarTitleDisplayMode(.inline)
                    #endif
                    .toolbar {
                        ToolbarItem(placement: .confirmationAction) {
                            Button("完成") { showCatalogSheet = false }
                        }
                    }
            }
            .preferredColorScheme(.dark)
            .presentationDetents([.medium, .large])
            .presentationDragIndicator(.visible)
        }
        .onAppear {
            syncCatalogDefaults()
            #if os(macOS)
            wireMacScreenHandlers()
            #endif
            scheduleHUDAutoHide()
        }
        .onChange(of: session.sessionId) { _, newSessionID in
            syncCatalogDefaults()
            #if os(macOS)
            wireMacScreenHandlers()
            #endif
            if VideoPlaybackEngine.shouldSuppressHUDReveal(
                sessionID: newSessionID,
                lastAutoAdvancedSessionID: store.lastAutoAdvancedSessionID
            ) {
                if showHUD { scheduleHUDAutoHide() }
            } else {
                revealHUDTemporarily()
            }
        }
        .onChange(of: session.currentEpisodeIndex) { _, _ in
            syncCatalogDefaults()
        }
        .onChange(of: store.playerSidePaneToggleNonce) { _, _ in
            guard hasCatalogPanel else { return }
            toggleSidePane(isWideCanvas: lastKnownWideCanvas)
        }
        .onDisappear {
            hudHideTask?.cancel()
            volumeOSDTask?.cancel()
            if !pipCoordinator.isActive {
                pipCoordinator.detach()
            }
            #if os(macOS)
            screen.clearHandlers()
            if screen.isFloating {
                screen.setFloating(false)
            }
            #endif
        }
        .task(id: "\(session.sessionId)-\(store.preferences.danmaku.enabled)-\(engine.currentDanmakuSegment)") {
            if let client = store.client {
                await engine.loadDanmakuIfNeeded(client: client, enabled: store.preferences.danmaku.enabled)
            }
        }
        .task(id: "\(session.source):\(session.id)") {
            detail = nil
            showRecommends = false
            if let client = store.client, (isHongguo || hasMultipleEpisodes) {
                detail = try? await client.detail(card: session.asCard)
            }
        }
        // MacVideoScreen owns bare keys on macOS and yields to editing and
        // Full Keyboard Access. A second responder here would bypass it.
        #if !os(macOS)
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
        .onKeyPress(.downArrow) {
            if hasCatalogPanel {
                toggleSidePane(isWideCanvas: lastKnownWideCanvas)
            } else {
                showControlsSheet = true
            }
            return .handled
        }
        .onKeyPress(.upArrow) {
            revealHUDTemporarily()
            return .handled
        }
        .onKeyPress(.escape) {
            if showCatalogSheet {
                showCatalogSheet = false
            } else if showLandscapeSidePane {
                showLandscapeSidePane = false
            } else {
                onClose()
            }
            return .handled
        }
        #endif
    }

    private func syncCatalogDefaults() {
        episodeGroupIndex = VideoPlaybackEngine.episodeGroupIndex(
            forPosition: currentEpisodePos,
            totalCount: session.episodes.count,
            groupSize: episodeGroupSize
        )
        if !availableCatalogTabs.contains(catalogTab) {
            catalogTab = availableCatalogTabs.first ?? .danmaku
        }
    }

    private func toggleSidePane(isWideCanvas: Bool) {
        if isWideCanvas {
            if isPortraitVideo {
                withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.2)) {
                    store.preferences.hongguoLandscapeLayout = isCenteredPureBlackPreference ? .splitPane : .centeredPureBlack
                }
            } else {
                withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.2)) {
                    showLandscapeSidePane.toggle()
                }
            }
        } else {
            syncCatalogDefaults()
            showCatalogSheet = true
        }
    }

    private func stepEpisode(_ delta: Int) {
        hapticSelectionTrigger += 1
        revealHUDTemporarily()
        Task {
            await store.stepVideoEpisode(delta: delta)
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
                if showHUD { scheduleHUDAutoHide() }
            }
    }

    private var iosLongPressBoostGesture: some Gesture {
        LongPressGesture(minimumDuration: 0.45)
            .sequenced(before: DragGesture(minimumDistance: 0))
            .onChanged { value in
                switch value {
                case .second(true, let drag):
                    if !isSpeedBoostActive {
                        isSpeedBoostActive = true
                        speedBoostRate = 2.0
                        engine.setTemporaryRate(2.0)
                        hapticImpactTrigger += 1
                    }
                    if let drag {
                        let want3x = drag.translation.height < -48
                        let targetRate = want3x ? 3.0 : 2.0
                        if targetRate != speedBoostRate {
                            speedBoostRate = targetRate
                            engine.setTemporaryRate(targetRate)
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
                    engine.setTemporaryRate(nil)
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
                .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Capsule())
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
                .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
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
        .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Capsule())
    }

    // MARK: - HUD Overlay

    private func skipButton(forward: Bool) -> some View {
        let step = store.preferences.seekStepSeconds
        return Button {
            engine.skip(by: Double(forward ? step : -step))
            revealHUDTemporarily()
        } label: {
            Image(systemName: forward ? "goforward" : "gobackward")
                .font(.system(size: min(skipIconSize, 48), weight: .medium))
                .overlay(Text("\(step)").font(.caption2.bold()).dynamicTypeSize(...DynamicTypeSize.xxxLarge).offset(y: 2))
                .frame(width: 52, height: 52)
                .background(.black.opacity(0.62), in: Circle())
                .contentShape(Circle())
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
                    .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                    .frame(width: 72, height: 72)
                    .background(.black.opacity(0.55), in: Circle())
            }
            .accessibilityLabel(engine.isPlaying ? "暂停" : "播放")
            if !session.isLive { skipButton(forward: true) }
        }
        .foregroundStyle(.white)
        .buttonStyle(.plain)
    }

    private var speedPicker: some View {
        Picker("播放倍速", selection: Binding(
            get: { engine.playbackRate },
            set: { rate in
                engine.setRate(rate)
                scheduleHUDAutoHide()
            }
        )) {
            PlaybackSpeed.options(PlaybackSpeed.video)
        }
    }

    private func toggleAspect() {
        isFilledAspect.toggle()
        hapticSelectionTrigger += 1
        scheduleHUDAutoHide()
    }

    #if os(iOS)
    private func toggleFullscreen(_ landscape: Bool) {
        AppOrientationController.setLandscapeFullscreen(!landscape, isPortraitVideo: isPortraitVideo)
        hapticSelectionTrigger += 1
        scheduleHUDAutoHide()
    }
    #endif

    private func compactActions(isWideCanvas: Bool, isPhoneLandscape: Bool, showSidePane: Bool, showShortcuts: Bool) -> some View {
        Menu {
            if hasCatalogPanel {
                Button(showSidePane ? "收起选集" : (sameWorkSeasons.isEmpty ? "选集" : "选集与选季"),
                       systemImage: "list.bullet") { toggleSidePane(isWideCanvas: isWideCanvas) }
            }
            if !showShortcuts {
                if hasMultipleEpisodes {
                    Button("上一集", systemImage: "backward.end.fill") { stepEpisode(-1) }
                        .disabled(!hasPreviousEpisode)
                    Button("下一集", systemImage: "forward.end.fill") { stepEpisode(1) }
                        .disabled(!hasNextEpisode)
                }
                Menu("播放倍速", systemImage: "speedometer") { speedPicker }
            }
            if !session.qualities.isEmpty {
                Menu("画质", systemImage: "display") { qualityChoices }
            }
            Button(isFilledAspect ? "适应窗口" : "填充画面", systemImage: "aspectratio", action: toggleAspect)
            #if os(iOS)
            if !showShortcuts && UIDevice.current.userInterfaceIdiom == .phone && !isPortraitVideo {
                Button(isPhoneLandscape ? "退出全屏" : "横屏全屏", systemImage: "arrow.up.left.and.arrow.down.right") {
                    toggleFullscreen(isPhoneLandscape)
                }
            }
            if session.streamType != "webm-vp9" && pipCoordinator.isSupported {
                Button(pipCoordinator.isActive ? "退出画中画" : "开启画中画", systemImage: "pip") {
                    pipCoordinator.togglePiP()
                }
            }
            #elseif os(macOS)
            Button(screen.isFloating ? "取消窗口置顶" : "悬浮置顶小窗", systemImage: "pin") { screen.toggleFloating() }
                .disabled(screen.expanded)
            Button(screen.expanded ? "退出视频全屏" : "视频全屏") { screen.toggle() }
            #endif
            Button("播放设置", systemImage: "slider.horizontal.3") { showControlsSheet = true }
        } label: {
            Image(systemName: "ellipsis")
                .font(.headline.weight(.semibold))
                .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                .foregroundStyle(Color.theaterInkPrimary)
                .frame(width: 44, height: 44)
                .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Circle())
        }
        .menuIndicator(.hidden)
        .buttonStyle(.plain)
        .accessibilityLabel("更多播放操作")
    }

    private func hudOverlay(
        paneWidth: CGFloat,
        paneHeight: CGFloat,
        isWideCanvas: Bool,
        isPhoneLandscape: Bool,
        showSidePane: Bool,
        autoSplitForPortrait: Bool
    ) -> some View {
        let short = paneHeight < 400
        let compact = paneWidth < 600 || short || dynamicType >= .xxLarge
        let showShortcuts = !short && paneWidth >= 320 && dynamicType < .xxLarge
        return VStack(spacing: 0) {
            // Top HUD bar
            HStack(spacing: compact ? 8 : 12) {
                Button {
                    onClose()
                } label: {
                    #if os(macOS)
                    HStack(spacing: 4) {
                        Image(systemName: "chevron.backward")
                            .font(.subheadline.weight(.semibold))
                        Text("返回")
                            .font(.subheadline.weight(.semibold))
                    }
                    .foregroundStyle(Color.theaterInkPrimary)
                    .padding(.horizontal, 14)
                    .frame(height: 36)
                    .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Capsule())
                    #else
                    Image(systemName: "chevron.backward")
                        .font(.headline.weight(.semibold))
                        .foregroundStyle(Color.theaterInkPrimary)
                        .frame(width: 44, height: 44)
                        .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Circle())
                    #endif
                }
                .buttonStyle(.plain)
                #if os(macOS)
                .contentShape(Capsule())
                .help("返回列表（Esc）")
                #else
                .contentShape(Circle())
                #endif
                .accessibilityLabel("返回")
                .dynamicTypeSize(...DynamicTypeSize.xxxLarge)

                let epPart = hasMultipleEpisodes ? "第 \(currentEpisodePos + 1) / \(session.episodes.count) 集" : ""
                let cleanSubtitle = (hasMultipleEpisodes && session.subtitle.contains("第") && session.subtitle.contains("集"))
                    ? ""
                    : session.subtitle
                let subParts = [epPart, cleanSubtitle, session.author, engine.currentChapter?.title ?? ""]
                    .filter { !$0.isEmpty }
                    .joined(separator: " · ")
                VStack(alignment: .leading, spacing: 2) {
                    Text(session.title)
                        .font(.headline)
                        .foregroundStyle(Color.theaterInkPrimary)
                        .lineLimit(compact && !short ? 2 : 1)
                    if !subParts.isEmpty && !short && !dynamicType.isAccessibilitySize {
                        Text(subParts)
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(Color.theaterInkSecondary)
                            .lineLimit(1)
                    }
                }
                .accessibilityElement(children: .ignore)
                .accessibilityLabel([session.title, subParts].filter { !$0.isEmpty }.joined(separator: "，"))

                Spacer(minLength: 4)

                if compact {
                    compactActions(isWideCanvas: isWideCanvas, isPhoneLandscape: isPhoneLandscape,
                                   showSidePane: showSidePane, showShortcuts: showShortcuts)
                } else {
                    if hasCatalogPanel {
                        Button {
                            toggleSidePane(isWideCanvas: isWideCanvas)
                        } label: {
                            let labelText: String = {
                                if isWideCanvas && isPortraitVideo {
                                    return showSidePane ? "纯黑居中" : "选集·选季"
                                } else if isWideCanvas {
                                    return showSidePane ? "收起" : (sameWorkSeasons.isEmpty ? "选集" : "选集·选季")
                                } else {
                                    return sameWorkSeasons.isEmpty ? "选集" : "选集·选季"
                                }
                            }()
                            let iconName: String = {
                                if isWideCanvas && showSidePane {
                                    return autoSplitForPortrait ? "rectangle.center.inset.filled" : "sidebar.right"
                                }
                                return "list.bullet"
                            }()
                            Label(labelText, systemImage: iconName)
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(.white)
                                .padding(.horizontal, 12)
                                .frame(minHeight: PlatformMetrics.minPillHeight)
                                .contentShape(Capsule())
                                .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Capsule())
                        }
                        .buttonStyle(.plain)
                        #if !os(macOS)
                        .keyboardShortcut("b", modifiers: [.command, .shift])
                        #endif
                    }

                    AirPlayRouteButton()
                        .accessibilityLabel("隔空播放")

                    #if os(iOS)
                    if session.streamType != "webm-vp9" && pipCoordinator.isSupported {
                        Button {
                            pipCoordinator.togglePiP()
                        } label: {
                            Image(systemName: pipCoordinator.isActive ? "pip.exit" : "pip.enter")
                                .font(.subheadline.weight(.semibold))
                                .foregroundStyle(Color.theaterInkPrimary)
                                .frame(width: 44, height: 44)
                                .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Circle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(pipCoordinator.isActive ? "退出画中画" : "开启画中画")
                    }
                    #elseif os(macOS)
                    Button {
                        screen.toggleFloating()
                    } label: {
                        Image(systemName: screen.isFloating ? "pin.fill" : "pin")
                            .font(.subheadline.weight(.semibold))
                            .foregroundStyle(screen.isFloating ? Color.badgeHdrGold : Color.theaterInkPrimary)
                            .frame(width: 34, height: 34)
                            .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Circle())
                    }
                    .buttonStyle(.plain)
                    .contentShape(Circle())
                    .accessibilityLabel(screen.isFloating ? "取消窗口置顶" : "悬浮置顶小窗")
                    .help("悬浮置顶小窗 (⌥⌘F)")
                    .disabled(screen.expanded)
                    #endif

                    Button {
                        showControlsSheet = true
                    } label: {
                        Image(systemName: "slider.horizontal.3")
                            .font(.subheadline.weight(.semibold))
                            .foregroundStyle(Color.theaterInkPrimary)
                            .frame(width: 44, height: 44)
                            .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Circle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("播放设置")
                }
            }
            .padding(.horizontal, compact ? 12 : 22)
            #if os(macOS)
            .padding(.top, max(12, screen.topSafeInset + 8))
            #else
            .padding(.top, short ? 4 : 8)
            #endif
            .padding(.bottom, short ? 4 : 12)
            .background(
                LinearGradient(colors: [.black.opacity(0.75), .clear], startPoint: .top, endPoint: .bottom)
            )
            #if os(macOS)
            .onHover { hovering in
                isHoveringHUD = hovering
                if hovering {
                    hudHideTask?.cancel()
                } else {
                    scheduleHUDAutoHide()
                }
            }
            #endif

            Spacer(minLength: 0)
            if engine.errorMessage == nil && !engine.isBuffering && !engine.waitingForVideo && activeGesture == .none {
                transportControls
            }
            Spacer(minLength: 0)

            // Bottom HUD bar with timeline & YouTube chapter ticks
            VStack(spacing: 10) {
                VideoTimelineRow(
                    engine: engine,
                    chapters: session.chapters,
                    isScrubbing: $isScrubbing,
                    scrubTimeSec: $scrubTimeSec,
                    onSeekCommitted: {
                        hapticSelectionTrigger += 1
                        scheduleHUDAutoHide()
                    },
                    short: short
                )

                if !compact || showShortcuts {
                    playbackActions(isPhoneLandscape: isPhoneLandscape, compact: compact)
                }
            }

            .padding(.horizontal, compact ? 12 : 22)
            .padding(.bottom, short ? 4 : 8)
            .padding(.top, short ? 4 : 12)
            .background(
                LinearGradient(colors: [.clear, .black.opacity(0.78)], startPoint: .top, endPoint: .bottom)
            )
            #if os(macOS)
            .onHover { hovering in
                isHoveringHUD = hovering
                if hovering {
                    hudHideTask?.cancel()
                } else {
                    scheduleHUDAutoHide()
                }
            }
            #endif
        }
    }

    private func playbackActions(isPhoneLandscape: Bool, compact: Bool) -> some View {
        HStack(spacing: 12) {
            if hasMultipleEpisodes {
                Button {
                    stepEpisode(-1)
                } label: {
                    Image(systemName: "backward.end.fill")
                        .foregroundStyle(hasPreviousEpisode ? .white : .white.opacity(0.35))
                        .frame(width: 44, height: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(!hasPreviousEpisode)
                .accessibilityLabel("上一集")

                Button {
                    stepEpisode(1)
                } label: {
                    Image(systemName: "forward.end.fill")
                        .foregroundStyle(hasNextEpisode ? .white : .white.opacity(0.35))
                        .frame(width: 44, height: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(!hasNextEpisode)
                .accessibilityLabel("下一集")
            }

            if !compact && !session.qualities.isEmpty {
                Menu {
                    qualityChoices
                } label: {
                    Text(session.qualities.first(where: \.active)?.label ?? "画质")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.white)
                        .lineLimit(1)
                        .padding(.horizontal, 12)
                        .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minPillHeight)
                        .contentShape(Capsule())
                        .background(.white.opacity(0.14), in: Capsule())
                }
                .accessibilityLabel("切换画质")
            }
            #if os(macOS)
            if !compact { MacVolumeControl(engine: engine, onAdjust: { revealHUDTemporarily() }) }
            #endif
            Spacer(minLength: 4)

            if !compact {
                Button {
                    store.preferences.danmaku.enabled.toggle()
                    revealHUDTemporarily()
                } label: {
                    Text(store.preferences.danmaku.enabled ? "弹幕：开" : "弹幕：关")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(store.preferences.danmaku.enabled ? Color.badgeTechBlue : Color.theaterInkPrimary.opacity(0.88))
                        .padding(.horizontal, 10)
                        .frame(minHeight: PlatformMetrics.minPillHeight)
                        .contentShape(Capsule())
                        .background(store.preferences.danmaku.enabled ? Color.white.opacity(0.14) : Color.black.opacity(0.55), in: Capsule())
                }
                .buttonStyle(.plain)
            }
            Menu {
                speedPicker
            } label: {
                Text(PlaybackSpeed.label(engine.playbackRate))
                    .font(.caption.weight(.semibold).monospacedDigit())
                    .foregroundStyle(.white)
                    .padding(.horizontal, 12)
                    .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                    .contentShape(Capsule())
                    .background(.white.opacity(0.14), in: Capsule())
            }
            .accessibilityLabel("播放倍速")
            .accessibilityValue(PlaybackSpeed.label(engine.playbackRate, spoken: true))

            if !compact {
                Button {
                    toggleAspect()
                } label: {
                    Image(systemName: isFilledAspect ? "rectangle.arrowtriangle.2.inward" : "rectangle.arrowtriangle.2.outward")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.white)
                        .frame(width: 44, height: 44)
                        .background(.white.opacity(0.14), in: Circle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(isFilledAspect ? "适应窗口" : "填充画面")
                .help(isFilledAspect ? "适应窗口" : "填充画面")
            }
            #if os(macOS)
            MacVideoScreenButton()
            #elseif os(iOS)
            if UIDevice.current.userInterfaceIdiom == .phone && !isPortraitVideo {
                Button {
                    toggleFullscreen(isPhoneLandscape)
                } label: {
                    Image(systemName: isPhoneLandscape
                          ? "arrow.down.right.and.arrow.up.left"
                          : "arrow.up.left.and.arrow.down.right")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.white)
                        .frame(width: 44, height: 44)
                        .background(.white.opacity(0.14), in: Circle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(isPhoneLandscape ? "退出全屏" : "横屏全屏")
            }
            #endif
        }
    }

    // MARK: - Unified Catalog Panel (Grouped Episodes / Seasons & Novel / Danmaku)

    private func catalogPanel(isModalSheet: Bool) -> some View {
        let tabs = availableCatalogTabs
        return VStack(alignment: .leading, spacing: 14) {
            if tabs.count > 1 {
                Picker("面板切换", selection: $catalogTab) {
                    ForEach(tabs) { tab in
                        let title: String = {
                            switch tab {
                            case .episodes:
                                return "选集 (\(session.episodes.count))"
                            case .seasons:
                                let count = sameWorkSeasons.count
                                if isHongguo {
                                    return count > 0 ? "选季与原著 (\(count))" : "选季与原著"
                                }
                                return count > 0 ? "相关作品 (\(count))" : "简介"
                            case .danmaku:
                                return "弹幕"
                            }
                        }()
                        Text(title).tag(tab)
                    }
                }
                .pickerStyle(.segmented)
                .padding(.horizontal, 16)
                .padding(.top, isModalSheet ? 8 : 16)
            }

            ScrollView {
                switch catalogTab {
                case .episodes:
                    groupedEpisodesSection(isModalSheet: isModalSheet)
                case .seasons:
                    seasonsAndNovelSection(isModalSheet: isModalSheet)
                case .danmaku:
                    danmakuQuickSection
                }
            }
            .padding(.bottom, 16)
        }
    }

    @ViewBuilder
    private func groupedEpisodesSection(isModalSheet: Bool) -> some View {
        let episodes = session.episodes
        let total = episodes.count
        let needsGrouping = total > episodeGroupSize
        let groupCount = max(1, (total + episodeGroupSize - 1) / episodeGroupSize)
        let safeGroup = min(max(0, episodeGroupIndex), groupCount - 1)
        let range = needsGrouping
            ? VideoPlaybackEngine.episodeGroupSlice(totalCount: total, groupIndex: safeGroup, groupSize: episodeGroupSize)
            : 0..<total
        let slice = Array(episodes[range])
        let numericTiles = isHongguo || slice.allSatisfy { $0.title.isEmpty || $0.title.count <= 6 }

        VStack(alignment: .leading, spacing: 12) {
            if needsGrouping {
                EpisodeGroupBar(
                    totalCount: total,
                    groupSize: episodeGroupSize,
                    selectedGroup: $episodeGroupIndex,
                    accentColor: Color(hex: accentMode.darkAccentHex),
                    onAccentColor: accentMode.onAccentColor(for: .dark),
                    inactiveBackground: Color.white.opacity(0.09),
                    inactiveForeground: Color.theaterInkPrimary,
                    horizontalPadding: 16
                )
            }

            if numericTiles {
                let columns = Array(repeating: GridItem(.flexible(), spacing: 8), count: 5)
                LazyVGrid(columns: columns, spacing: 8) {
                    ForEach(slice) { ep in
                        let current = ep.index == session.currentEpisodeIndex
                        Button {
                            if isModalSheet { showCatalogSheet = false }
                            Task {
                                await store.playVideo(card: session.asCard, episodeIndex: ep.index, episodeId: ep.id)
                            }
                        } label: {
                            Text("\(ep.index + 1)")
                                .font(.subheadline.weight(current ? .bold : .medium).monospacedDigit())
                                .foregroundStyle(current ? accentMode.onAccentColor(for: .dark) : Color.theaterInkPrimary)
                                .frame(maxWidth: .infinity, minHeight: 44)
                                .background(
                                    current ? Color(hex: accentMode.darkAccentHex) : Color.white.opacity(0.08),
                                    in: RoundedRectangle(cornerRadius: 8, style: .continuous)
                                )
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("第 \(ep.index + 1) 集")
                    }
                }
                .padding(.horizontal, 16)
            } else {
                LazyVStack(spacing: 8) {
                    ForEach(slice) { ep in
                        let current = ep.index == session.currentEpisodeIndex
                        Button {
                            if isModalSheet { showCatalogSheet = false }
                            Task {
                                await store.playVideo(card: session.asCard, episodeIndex: ep.index, episodeId: ep.id)
                            }
                        } label: {
                            HStack(spacing: 10) {
                                Text(ep.title.isEmpty ? "第 \(ep.index + 1) 集" : ep.title)
                                    .font(.subheadline.weight(current ? .semibold : .regular))
                                    .foregroundStyle(current ? accentMode.onAccentColor(for: .dark) : Color.theaterInkPrimary)
                                    .lineLimit(2)
                                    .multilineTextAlignment(.leading)
                                Spacer()
                                if current {
                                    Image(systemName: "waveform")
                                        .font(.caption.weight(.semibold))
                                        .foregroundStyle(accentMode.onAccentColor(for: .dark))
                                }
                            }
                            .padding(.horizontal, 12)
                            .padding(.vertical, 10)
                            .frame(minHeight: 44)
                            .background(
                                current ? Color(hex: accentMode.darkAccentHex) : Color.white.opacity(0.08),
                                in: RoundedRectangle(cornerRadius: 10, style: .continuous)
                            )
                        }
                        .buttonStyle(.plain)
                    }
                }
                .padding(.horizontal, 16)
            }
        }
    }

    private func seasonsAndNovelSection(isModalSheet: Bool) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            if let desc = detail?.description, !desc.isEmpty {
                Text(desc)
                    .font(.subheadline)
                    .foregroundStyle(Color.theaterInkSecondary)
            }

            if let bookID = (detail?.card ?? session.asCard).fanqieOriginalBookID {
                Button {
                    if isModalSheet { showCatalogSheet = false }
                    store.openFanqieOriginalNovel(bookId: bookID, title: session.title)
                } label: {
                    HStack {
                        Image(systemName: "book.closed.fill")
                        Text("直跳原生番茄阅读器看原著")
                            .font(.subheadline.weight(.semibold))
                        Spacer()
                        Image(systemName: "chevron.right")
                    }
                    .padding(12)
                    .frame(minHeight: 44)
                    .background(Color.orange.opacity(0.2), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                    .foregroundStyle(.orange)
                }
                .buttonStyle(.plain)
            }

            if !sameWorkSeasons.isEmpty {
                Text(isHongguo ? "同部剧 / 换季 (\(sameWorkSeasons.count))" : "相关推荐 (\(sameWorkSeasons.count))")
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(.white)

                ForEach(sameWorkSeasons, id: \.stableKey) { item in
                    let unreleased = item.isReservationOnly
                    Button {
                        if unreleased {
                            store.showToast("这部短剧还未上线")
                            return
                        }
                        if isModalSheet { showCatalogSheet = false }
                        Task { await store.openCardForPlayback(item) }
                    } label: {
                        HStack(spacing: 10) {
                            AsyncCoverImage(url: item.cover, source: item.source, mediaID: item.id, maxPixels: 180)
                                .frame(width: 48, height: 64)
                                .clipShape(RoundedRectangle(cornerRadius: 6, style: .continuous))
                            VStack(alignment: .leading, spacing: 4) {
                                if !item.badge.isEmpty {
                                    Text(item.badge)
                                        .font(.caption2.weight(.semibold))
                                        .foregroundStyle(unreleased ? Color.theaterInkSecondary : accentMode.onAccentColor(for: .dark))
                                        .padding(.horizontal, 6)
                                        .padding(.vertical, 2)
                                        .background(
                                            unreleased ? Color.white.opacity(0.14) : Color(hex: accentMode.darkAccentHex),
                                            in: Capsule()
                                        )
                                }
                                Text(item.title)
                                    .font(.subheadline.weight(.medium))
                                    .foregroundStyle(unreleased ? Color.theaterInkSecondary : .white)
                                    .lineLimit(2)
                                    .multilineTextAlignment(.leading)
                                let meta = item.totalEpisodes > 0 ? "共 \(item.totalEpisodes) 集" : item.subtitle
                                if !meta.isEmpty {
                                    Text(meta)
                                        .font(.caption)
                                        .foregroundStyle(Color.theaterInkSecondary)
                                        .lineLimit(1)
                                }
                            }
                            Spacer()
                        }
                        .padding(8)
                        .background(.white.opacity(unreleased ? 0.03 : 0.06), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                        .opacity(unreleased ? 0.72 : 1.0)
                    }
                    .buttonStyle(.plain)
                }
            } else if isHongguo && detail != nil {
                Text("当前剧集暂无其他季或同原著版本")
                    .font(.caption)
                    .foregroundStyle(Color.theaterInkSecondary)
            }

            if !recommendedWorks.isEmpty {
                DisclosureGroup("查看同类猜你喜欢 (\(recommendedWorks.count))", isExpanded: $showRecommends) {
                    VStack(spacing: 8) {
                        ForEach(recommendedWorks.prefix(12), id: \.stableKey) { item in
                            Button {
                                if isModalSheet { showCatalogSheet = false }
                                Task { await store.openCardForPlayback(item) }
                            } label: {
                                HStack {
                                    Text(item.title)
                                        .font(.caption)
                                        .foregroundStyle(Color.theaterInkPrimary)
                                        .lineLimit(1)
                                    Spacer()
                                }
                                .padding(10)
                                .frame(minHeight: PlatformMetrics.minTouchTarget)
                                .contentShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                                .background(.white.opacity(0.05), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .padding(.top, 8)
                }
                .foregroundStyle(Color.theaterInkSecondary)
            }
        }
        .padding(.horizontal, 16)
    }

    private var danmakuQuickSection: some View {
        VStack(alignment: .leading, spacing: 14) {
            Toggle("开启弹幕", isOn: Binding(
                get: { store.preferences.danmaku.enabled },
                set: { store.preferences.danmaku.enabled = $0 }
            ))
            .foregroundStyle(.white)

            Toggle("屏蔽顶部 / 底部弹幕", isOn: Binding(
                get: { store.preferences.danmaku.blockTopBottom },
                set: { store.preferences.danmaku.blockTopBottom = $0 }
            ))
            .foregroundStyle(.white)

            Toggle("屏蔽彩色弹幕", isOn: Binding(
                get: { store.preferences.danmaku.blockColored },
                set: { store.preferences.danmaku.blockColored = $0 }
            ))
            .foregroundStyle(.white)
        }
        .padding(.horizontal, 16)
    }

    // MARK: - Options Sheet

    private var qualityChoices: some View {
        ForEach(session.qualities) { q in
            Button {
                showControlsSheet = false
                guard !q.active else { return }
                let activeEp = session.episodes.first { $0.index == session.currentEpisodeIndex }
                let activeRoute = session.routes.first(where: \.active)?.id ?? ""
                let activeAudio = session.audioTracks.first(where: \.active)?.id ?? ""
                Task {
                    await store.playVideo(
                        card: session.asCard,
                        episodeIndex: session.currentEpisodeIndex,
                        episodeId: activeEp?.id ?? "",
                        routeId: activeRoute,
                        quality: q.id,
                        audioTrack: activeAudio,
                        replacingSessionID: session.sessionId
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

    private var subtitleChoices: some View {
        Section("字幕轨道") {
            Button {
                guard engine.session?.sessionId == session.sessionId else { return }
                engine.disableSubtitles()
            } label: {
                HStack {
                    Text("关闭字幕")
                    Spacer()
                    if engine.selectedSubtitleID.isEmpty { Image(systemName: "checkmark") }
                }
            }
            .accessibilityAddTraits(engine.selectedSubtitleID.isEmpty ? .isSelected : [])
            ForEach(session.subtitles) { sub in
                Button {
                    guard engine.session?.sessionId == session.sessionId, let client = store.client else { return }
                    engine.requestSubtitle(sub, client: client)
                } label: {
                    HStack {
                        Text(sub.label)
                        Spacer()
                        if engine.pendingSubtitleID == sub.id {
                            ProgressView().controlSize(.small).accessibilityLabel("正在加载字幕")
                        }
                        if engine.selectedSubtitleID == sub.id {
                            Image(systemName: "checkmark").foregroundStyle(Color.accentColor)
                        }
                    }
                }
                .accessibilityAddTraits(engine.selectedSubtitleID == sub.id ? .isSelected : [])
            }
            if let message = engine.subtitleErrorMessage {
                Label(message, systemImage: "exclamationmark.circle")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            }
        }
    }

    private var playerOptionsSheet: some View {
        NavigationStack {
            Form {
                HStack {
                    Text("隔空播放")
                    Spacer()
                    AirPlayRouteButton().accessibilityLabel("隔空播放")
                }
                if !session.qualities.isEmpty {
                    Section("画质") {
                        qualityChoices
                    }
                }

                if session.audioTracks.count > 1 {
                    Section("多语言音轨") {
                        ForEach(session.audioTracks) { track in
                            Button {
                                showControlsSheet = false
                                let activeEp = session.episodes.first { $0.index == session.currentEpisodeIndex }
                                let activeRoute = session.routes.first(where: \.active)?.id ?? ""
                                let activeQuality = session.qualities.first(where: \.active)?.id ?? ""
                                Task {
                                    await store.playVideo(
                                        card: session.asCard,
                                        episodeIndex: session.currentEpisodeIndex,
                                        episodeId: activeEp?.id ?? "",
                                        routeId: activeRoute,
                                        quality: activeQuality,
                                        audioTrack: track.id,
                                        replacingSessionID: session.sessionId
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
                    subtitleChoices
                }

                Section("弹幕设置") {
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
                        get: { engine.sleepTimerSelection },
                        set: { engine.setSleepTimer(minutes: $0) }
                    )) {
                        Text("关闭").tag(0)
                        Text("15 分钟").tag(15)
                        Text("30 分钟").tag(30)
                        Text("60 分钟").tag(60)
                        Text("播完本集停").tag(-1)
                    }
                    if let remaining = engine.sleepTimerRemainingSec, remaining > 0 {
                        LabeledContent("剩余时间", value: MediaFormatting.duration(remaining))
                    }
                }
            }
            .navigationTitle("播放与音画设置")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成") { showControlsSheet = false }
                }
            }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
        #if os(macOS)
        .frame(minWidth: 380, minHeight: 420)
        #endif
    }

    private func revealHUDTemporarily() {
        withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.16)) { showHUD = true }
        scheduleHUDAutoHide()
    }

    private var canAutoHideHUD: Bool {
        VideoPlaybackEngine.canAutoHideHUD(
            playing: engine.isPlaying, voiceOver: voiceOver, scrubbing: isScrubbing,
            hovering: isHoveringHUD, hasError: engine.errorMessage != nil
        ) && !showControlsSheet && !showCatalogSheet
    }

    private func scheduleHUDAutoHide() {
        hudHideTask?.cancel()
        guard canAutoHideHUD else { return }
        hudHideTask = Task {
            try? await Task.sleep(for: .seconds(3.0))
            guard !Task.isCancelled, canAutoHideHUD else { return }
            withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.2)) { showHUD = false }
        }
    }

    #if os(macOS)
    private func showVolumeOSD() {
        gestureVolumeValue = engine.isMuted ? 0 : Double(engine.volume)
        activeGesture = .volume
        volumeOSDTask?.cancel()
        volumeOSDTask = Task {
            try? await Task.sleep(for: .seconds(1.2))
            guard !Task.isCancelled else { return }
            if activeGesture == .volume {
                activeGesture = .none
            }
        }
    }

    private func wireMacScreenHandlers() {
        screen.onPlayPause = {
            engine.togglePlayPause()
            revealHUDTemporarily()
        }
        screen.onSeek = { direction in
            if !session.isLive {
                engine.skip(by: Double(direction) * Double(store.preferences.seekStepSeconds))
                revealHUDTemporarily()
            }
        }
        screen.onVolumeDelta = { delta in
            engine.adjustVolume(by: delta)
            showVolumeOSD()
            revealHUDTemporarily()
        }
        screen.onToggleMute = {
            engine.toggleMute()
            showVolumeOSD()
            revealHUDTemporarily()
        }
        screen.onEscape = {
            if showControlsSheet {
                showControlsSheet = false
            } else if showCatalogSheet {
                showCatalogSheet = false
            } else if showLandscapeSidePane {
                showLandscapeSidePane = false
            } else {
                onClose()
            }
        }
        screen.onPointerActivity = {
            revealHUDTemporarily()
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
    let pausedPosition: Double?

    @MainActor final class Coordinator {
        var clock: Task<Void, Never>?
        private var fill = false
        private var pausedPosition: Double?
        private let changes = AsyncStream<Void>.makeStream(bufferingPolicy: .bufferingNewest(1))

        func update(_ parent: WebMVideoSurface) {
            guard fill != parent.fill || pausedPosition != parent.pausedPosition else { return }
            fill = parent.fill
            pausedPosition = parent.pausedPosition
            changes.continuation.yield(())
        }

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
            update(parent)
            let url = parent.videoURL
            let engine = parent.engine
            let id = parent.sessionID
            guard url.host == "127.0.0.1" || url.host == "localhost" || url.host == "::1",
                  let encoded = try? JSONEncoder().encode(url.absoluteString) else {
                engine.webVideoState(sessionID: id, ready: false, failed: true)
                return view
            }
            #if os(iOS)
            let loader = WebMSource.script
            #else
            let loader = """
                function attachWebM(video,url) {
                  video.src=url;
                  video.play().catch(e=>{if(e.name!='AbortError')failed=true});
                  return t=>t;
                }
                """
            #endif
            view.loadHTMLString("""
                <meta name="viewport" content="width=device-width,initial-scale=1">
                <style>body{margin:0;background:black}video{width:100%;height:100%;object-fit:contain}</style>
                <video muted playsinline preload="auto"></video>
                <script>
                const v=document.querySelector('video');
                v.muted=true;
                \(loader)
                const feed=attachWebM(v, \(String(decoding: encoded, as: UTF8.self)));
                let failed=false;
                window.syncFrame=(t,rate,fill,paused)=>{
                  t=feed(t);
                  if(v.error || failed) return -1;
                  v.style.objectFit=fill?'cover':'contain';
                  if(paused) v.pause();
                  if(t===null || v.readyState<1 || v.seeking) return 0;
                  let delta=t-v.currentTime;
                  if(Math.abs(delta)>0.45){v.currentTime=t;return 0;}
                  if(paused) return 1;
                  if(v.readyState<2){if(v.paused && !v.ended) v.play().catch(()=>{});return 0;}
                  if(rate<=0){v.pause();return 1;}
                  v.playbackRate=Math.max(.25,rate+Math.max(-.08,Math.min(.08,delta*.6)));
                  if(v.paused && !v.ended) v.play().catch(e=>{if(e.name!='AbortError')failed=true});
                  return 1;
                };
                </script>
                """, baseURL: url.deletingLastPathComponent())
            let events = changes.stream
            clock = Task { @MainActor [weak view, weak self] in
                var changes = events.makeAsyncIterator()
                var waiting = 0
                while !Task.isCancelled, let view, let self, engine.session?.sessionId == id {
                    let paused = !engine.isPlaying
                    let t = paused ? engine.currentTimeSec : engine.player.currentTime().seconds
                    let rate = engine.player.timeControlStatus == .playing ? engine.player.rate : 0
                    let result = try? await view.evaluateJavaScript(
                        "window.syncFrame?.(\(t.isFinite ? t : 0),\(rate),\(self.fill),\(paused))") as? Int
                    guard !Task.isCancelled else { break }
                    waiting = result == 1 ? 0 : waiting + 1
                    let failed = result == -1 || (!paused && waiting > 160)
                    engine.webVideoState(sessionID: id, ready: result == 1, failed: failed)
                    if failed { break }
                    // A stable paused frame needs no timer. Buffer a wake-up if
                    // playback, seek or crop changed while JavaScript was running.
                    if paused && (result == 1 || waiting >= 16) {
                        guard await changes.next() != nil else { break }
                        waiting = 0
                    } else {
                        try? await Task.sleep(for: .milliseconds(350))
                    }
                }
            }
            return view
        }

        func stop(_ view: WKWebView) {
            clock?.cancel()
            changes.continuation.finish()
            view.stopLoading()
            view.loadHTMLString("", baseURL: nil)
        }
    }

    func makeCoordinator() -> Coordinator { Coordinator() }
    #if os(iOS)
    func makeUIView(context: Context) -> WKWebView { context.coordinator.make(self) }
    func updateUIView(_ view: WKWebView, context: Context) { context.coordinator.update(self) }
    static func dismantleUIView(_ view: WKWebView, coordinator: Coordinator) { coordinator.stop(view) }
    #else
    func makeNSView(context: Context) -> WKWebView { context.coordinator.make(self) }
    func updateNSView(_ view: WKWebView, context: Context) { context.coordinator.update(self) }
    static func dismantleNSView(_ view: WKWebView, coordinator: Coordinator) { coordinator.stop(view) }
    #endif
}

private struct YouTubePlayerSurface: PlatformWebMView {
    private static let origin = URL(string: "https://\(Bundle.main.bundleIdentifier ?? "dev.margbug.mydouyin.mac")/")
    let engine: VideoPlaybackEngine
    let session: CorePlaySession

    @MainActor final class Coordinator: NSObject, WKScriptMessageHandler, WKNavigationDelegate {
        weak var engine: VideoPlaybackEngine?
        var clock: Task<Void, Never>?
        let sessionID: String

        init(_ parent: YouTubePlayerSurface) {
            engine = parent.engine
            sessionID = parent.session.sessionId
        }

        func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
            guard message.frameInfo.isMainFrame, let values = message.body as? [NSNumber],
                  values.count == 3 else { return }
            // WebKit throttles JavaScript timers in occluded windows. Read the
            // official clock from the host only while the video is playing.
            if values[0].intValue != 1 {
                clock?.cancel()
                clock = nil
            } else if clock == nil {
                clock = Task { @MainActor [weak view = message.webView, weak self] in
                    while !Task.isCancelled {
                        do { try await Task.sleep(for: .seconds(1)) } catch { return }
                        guard let view, let self, self.engine?.session?.sessionId == self.sessionID,
                              self.engine?.usingYouTubePlayer == true else { return }
                        _ = try? await view.evaluateJavaScript("report()")
                    }
                }
            }
            engine?.youtubePlayerUpdate(sessionID: sessionID, state: values[0].intValue,
                                        seconds: values[1].doubleValue, duration: values[2].doubleValue)
        }

        func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                     decisionHandler: @escaping @MainActor (WKNavigationActionPolicy) -> Void) {
            if action.targetFrame?.isMainFrame == false || action.request.url?.scheme == "about" {
                decisionHandler(.allow)
            } else if action.navigationType == .other && action.request.url == YouTubePlayerSurface.origin {
                decisionHandler(.allow)
            } else {
                decisionHandler(.cancel)
            }
        }
    }

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    private func makeView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        #if os(iOS)
        config.allowsInlineMediaPlayback = true
        #endif
        config.websiteDataStore = .nonPersistent()
        config.mediaTypesRequiringUserActionForPlayback = []
        config.userContentController.add(context.coordinator, name: "progress")
        let view = WKWebView(frame: .zero, configuration: config)
        view.navigationDelegate = context.coordinator
        engine.youtubeCommand = { [weak view] command in
            view?.evaluateJavaScript("window.player?.\(command)")
        }
        view.loadHTMLString(Self.page(id: session.id, start: Int(engine.currentTimeSec),
                                     rate: engine.playbackRate), baseURL: Self.origin)
        return view
    }

    static func page(id: String, start: Int, rate: Double) -> String {
        guard id.wholeMatch(of: /[A-Za-z0-9_-]{11}/) != nil else { return "" }
        return """
        <!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
        <style>html,body,#player{width:100%;height:100%;margin:0;border:0;background:black;color:white}</style>
        <div id="player">正在加载 YouTube…</div>
        <script>
        var player, timeout;
        function watchBuffer() {
          clearTimeout(timeout);
          timeout=setTimeout(failed,30000);
        }
        function report() {
          if (!player) return;
          const state=player.getPlayerState();
          if (state===3 && !timeout) watchBuffer();
          if ([0,1,2,5].includes(state)) { clearTimeout(timeout); timeout=null; }
          window.webkit.messageHandlers.progress.postMessage(
            [player.getPlayerState(),player.getCurrentTime(),player.getDuration()]);
        }
        function failed() {
          clearTimeout(timeout);
          if (player?.destroy) player.destroy();
          player=null;
          document.body.textContent='无法嵌入此视频，请在 YouTube 打开或切回原生画质。';
        }
        watchBuffer();
        function onYouTubeIframeAPIReady() {
          if (!document.getElementById('player')) return;
          player=new YT.Player('player',{videoId:'\(id)',width:'100%',height:'100%',
            playerVars:{start:\(start),playsinline:1,origin:location.origin},
            events:{
              onReady:()=>{watchBuffer();player.setPlaybackRate(\(rate));player.playVideo()},
              onAutoplayBlocked:()=>{clearTimeout(timeout);timeout=null},
              onStateChange:report,
              onError:failed
            }});
        }
        </script>
        <script src="https://www.youtube.com/iframe_api" onerror="failed()"></script>
        """
    }

    #if os(iOS)
    func makeUIView(context: Context) -> WKWebView { makeView(context: context) }
    func updateUIView(_ view: WKWebView, context: Context) {}
    static func dismantleUIView(_ view: WKWebView, coordinator: Coordinator) { stop(view, coordinator) }
    #else
    func makeNSView(context: Context) -> WKWebView { makeView(context: context) }
    func updateNSView(_ view: WKWebView, context: Context) {}
    static func dismantleNSView(_ view: WKWebView, coordinator: Coordinator) { stop(view, coordinator) }
    #endif

    private static func stop(_ view: WKWebView, _ coordinator: Coordinator) {
        coordinator.clock?.cancel()
        view.configuration.userContentController.removeScriptMessageHandler(forName: "progress")
        view.stopLoading()
        view.loadHTMLString("", baseURL: nil)
    }
}
