import AVFoundation
import MyDouyinKit
import SwiftUI
#if canImport(AppKit)
import AppKit
#endif
#if canImport(UIKit)
import UIKit
#endif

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
    @Environment(\.scenePhase) private var scenePhase
    @ScaledMetric(relativeTo: .title) private var skipIconSize: CGFloat = 32
    #if os(macOS)
    @Environment(MacVideoScreen.self) private var screen
    #else
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    @Environment(\.verticalSizeClass) private var verticalSizeClass
    #endif

    public let session: CorePlaySession
    public let onClose: () -> Void

    @State private var pipCoordinator = PiPControllerCoordinator()
    @State private var hudController = PlayerHUDAutoHideController()
    @State private var isFilledAspect = false
    @State private var showControlsSheet = false
    @State private var showCatalogSheet = false
    @State private var showLandscapeSidePane = false
    @State private var catalogTab: PlayerCatalogTab = .episodes
    @State private var episodeGroupIndex: Int = 0
    @State private var detail: CoreDetail?
    @State private var showRecommends = false
    @State private var isScrubbing = false
    @State private var scrubTimeSec: Double = 0
    @State private var volumeOSDTask: Task<Void, Never>?
    @State private var lastKnownWideCanvas = false

    // iOS / iPadOS Gesture HUD state
    private enum ActiveGestureKind { case none, seek, brightness, volume }
    @State private var activeGesture: ActiveGestureKind = .none
    @State private var gestureStartTime: Double = 0
    @State private var gesturePreviewTime: Double = 0
    @State private var gestureStartBrightness: Double = 0.5
    @State private var gestureBrightnessValue: Double = 0.5
    #if os(iOS)
    @State private var originalScreenBrightness: Double?
    #endif
    @State private var gestureStartVolume: Double = 0.7
    @State private var gestureVolumeValue: Double = 0.7
    @State private var isSpeedBoostActive = false
    @State private var speedBoostRate: Double = 2.0
    @State private var hapticSelectionTrigger = 0
    @State private var hapticImpactTrigger = 0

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

    private var hasNextEpisode: Bool { session.nextEpisode != nil || session.nextCard != nil }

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

    private var availableCatalogTabs: [PlayerCatalogTab] {
        var tabs: [PlayerCatalogTab] = []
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
                    let isCompactFullscreen = verticalSizeClass == .compact || horizontalSizeClass == .compact
                    let isPhoneLandscape = verticalSizeClass == .compact || (horizontalSizeClass == .compact && geo.size.width > geo.size.height)
                    #else
                    let isPhoneLandscape = false
                    #endif
                    VStack(spacing: 0) {
                        Group {
                            if dynamicType.isAccessibilitySize {
                                WrappingActionLayout(horizontalSpacing: 12, verticalSpacing: 6) {
                                    Button("返回", action: onClose)
                                        .frame(minHeight: PlatformMetrics.minTouchTarget)
                                    #if os(iOS)
                                    if isCompactFullscreen && !isPortraitVideo {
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
                                }
                                .frame(maxWidth: .infinity, alignment: .leading)
                            } else {
                                HStack(spacing: 8) {
                                    Button("返回", action: onClose)
                                        .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                                        .contentShape(Rectangle())
                                    #if os(macOS)
                                    Text("YouTube 官方播放器").foregroundStyle(.secondary)
                                    #endif
                                    Spacer()
                                    #if os(iOS)
                                    if isCompactFullscreen && !isPortraitVideo {
                                        Button(isPhoneLandscape ? "退出全屏" : "横屏全屏") {
                                            AppOrientationController.setLandscapeFullscreen(
                                                !isPhoneLandscape,
                                                isPortraitVideo: isPortraitVideo
                                            )
                                        }
                                        .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                                        .contentShape(Rectangle())
                                    }
                                    Menu {
                                        Button("切回原生画质", systemImage: "slider.horizontal.3") { showControlsSheet = true }
                                        Button("在 YouTube 打开", systemImage: "arrow.up.right.square") {
                                            let t = max(0, Int(engine.currentTimeSec))
                                            if let url = URL(string: "https://www.youtube.com/watch?v=\(session.id)&t=\(t)") {
                                                openURL(url)
                                            }
                                        }
                                    } label: {
                                        Image(systemName: "ellipsis.circle")
                                            .font(.title3)
                                            .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                                            .contentShape(Rectangle())
                                    }
                                    .accessibilityLabel("更多播放器选项")
                                    #else
                                    Button("切回原生画质") { showControlsSheet = true }
                                        .frame(minHeight: PlatformMetrics.minTouchTarget)
                                    Button("在 YouTube 打开") {
                                        let t = max(0, Int(engine.currentTimeSec))
                                        if let url = URL(string: "https://www.youtube.com/watch?v=\(session.id)&t=\(t)") {
                                            openURL(url)
                                        }
                                    }
                                    .frame(minHeight: PlatformMetrics.minTouchTarget)
                                    #endif
                                }
                            }
                        }.padding(.horizontal, 10)
                        YouTubePlayerSurface(engine: engine, session: session, isBackgrounded: scenePhase != .active)
                            .id(session.sessionId)
                    }
                    #if os(iOS)
                    .statusBarHidden(isPhoneLandscape)
                    #endif
                }
                .background(Color.black)
                .sheet(isPresented: $showControlsSheet) {
                    PlayerOptionsSheet(session: session, engine: engine) { showControlsSheet = false }
                }
                #if os(macOS)
                .onExitCommand(perform: onClose)
                #endif
            } else {
                nativePlayer
            }
        }
        #if os(iOS)
        .preferredColorScheme(.dark)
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
            let isPhoneLandscape = verticalSizeClass == .compact || (horizontalSizeClass == .compact && geo.size.width > geo.size.height)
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
                                fill: isFilledAspect, pausedPosition: engine.isPlaying ? nil : engine.currentTimeSec,
                                isBackgrounded: scenePhase == .background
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
                        hudController.toggle(voiceOver: voiceOver, reduceMotion: reduceMotion, canAutoHide: canAutoHideHUD)
                        #endif
                    }
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(hudController.showHUD ? "视频画面" : "显示播放控制")
                    .accessibilityAddTraits(hudController.showHUD ? [] : .isButton)
                    .accessibilityAction {
                        revealHUDTemporarily()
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
                            .padding(.bottom, hudController.showHUD ? 116 : 34)
                        }
                        .padding(.horizontal, 32)
                        .allowsHitTesting(false)
                    }

                    // Live gesture feedback overlays (brightness / volume / seek / 2x-3x boost)
                    gestureIndicatorOverlay

                    PlayerStatusOverlay(
                        errorMessage: engine.errorMessage,
                        isBuffering: engine.isBuffering || engine.waitingForVideo
                    ) {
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

                    if hudController.showHUD || engine.errorMessage != nil {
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
            .statusBarHidden(!hudController.showHUD || isPhoneLandscape)
            .persistentSystemOverlays(hudController.showHUD ? .automatic : .hidden)
            #endif
        }
        .background(Color.theaterCanvas)
        .storeToastHost(bottomInset: 16)
        .onChange(of: voiceOver) { _, enabled in
            if enabled { hudController.showHUD = true }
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
                if hudController.showHUD { scheduleHUDAutoHide() }
            } else if VideoPlaybackEngine.shouldRevealHUDOnPause(isAutoAdvancing: store.isAutoAdvancingVideo) {
                hudController.showHUD = true
            }
        }
        .onChange(of: isScrubbing) { _, scrubbing in
            if scrubbing {
                hudController.cancel()
            } else if hudController.showHUD {
                scheduleHUDAutoHide()
            }
        }
        .onChange(of: showControlsSheet) { _, shown in
            if shown {
                hudController.cancel()
            } else if hudController.showHUD {
                scheduleHUDAutoHide()
            }
        }
        .onChange(of: showCatalogSheet) { _, shown in
            if shown {
                hudController.cancel()
            } else if hudController.showHUD {
                scheduleHUDAutoHide()
            }
        }
        .onChange(of: hudController.showHUD) { _, visible in
            engine.setHUDVisible(visible)
        }
        #if os(macOS)
        .onReceive(NotificationCenter.default.publisher(for: .macToggleVideoFullscreen)) { _ in
            screen.toggle()
        }
        .onReceive(NotificationCenter.default.publisher(for: .macToggleVideoFloating)) { _ in
            screen.toggleFloating()
        }
        #endif
        .sensoryFeedback(.selection, trigger: hapticSelectionTrigger)
        .sensoryFeedback(.impact(weight: .light), trigger: hapticImpactTrigger)
        .sheet(isPresented: $showControlsSheet) {
            PlayerOptionsSheet(session: session, engine: engine) { showControlsSheet = false }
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
            engine.setHUDVisible(hudController.showHUD)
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
                if hudController.showHUD { scheduleHUDAutoHide() }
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
            hudController.reset()
            volumeOSDTask?.cancel()
            engine.setHUDVisible(true)
            if !pipCoordinator.isActive {
                pipCoordinator.detach()
            }
            #if os(iOS)
            if let savedBrightness = originalScreenBrightness {
                Self.setScreenBrightness(savedBrightness)
                originalScreenBrightness = nil
            }
            #elseif os(macOS)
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
            guard isHongguo || hasMultipleEpisodes else { return }
            if let cached = store.cachedDetail(source: session.source, id: session.id) {
                detail = cached
            } else if let client = store.client, let fetched = try? await client.detail(card: session.asCard) {
                store.cacheDetail(fetched, for: session.asCard)
                detail = fetched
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

    private func catalogPanel(isModalSheet: Bool) -> some View {
        PlayerCatalogPanel(
            session: session,
            detail: detail,
            accentMode: accentMode,
            isHongguo: isHongguo,
            isModalSheet: isModalSheet,
            episodeGroupSize: episodeGroupSize,
            availableTabs: availableCatalogTabs,
            sameWorkSeasons: sameWorkSeasons,
            recommendedWorks: recommendedWorks,
            catalogTab: $catalogTab,
            episodeGroupIndex: $episodeGroupIndex,
            showRecommends: $showRecommends,
            onDismissModal: { showCatalogSheet = false }
        )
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
                        if originalScreenBrightness == nil {
                            originalScreenBrightness = currentB
                        }
                        gestureStartBrightness = currentB
                        gestureBrightnessValue = currentB
                    } else {
                        activeGesture = .volume
                        let currentV = Double(engine.volume)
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
                    engine.setVolume(Float(next))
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
                if hudController.showHUD { scheduleHUDAutoHide() }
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
                .adaptiveVideoOverlayChrome(in: Capsule())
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
                .adaptiveVideoOverlayChrome(in: RoundedRectangle(cornerRadius: 14, style: .continuous))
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
                .accessibilityHidden(true)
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
        .adaptiveVideoOverlayChrome(in: Capsule())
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
                Menu("播放倍速", systemImage: "speedometer") {
                    PlayerSpeedPicker(engine: engine) { scheduleHUDAutoHide() }
                }
            }
            if !session.qualities.isEmpty {
                Menu("画质", systemImage: "display") {
                    PlayerQualityChoices(session: session)
                }
            }
            Button(isFilledAspect ? "适应窗口" : "填充画面", systemImage: "aspectratio", action: toggleAspect)
            #if os(iOS)
            if !showShortcuts && (verticalSizeClass == .compact || horizontalSizeClass == .compact) && !isPortraitVideo {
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

                    AirPlayRouteButton(prefersDarkAppearance: true)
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
                    MacFloatingPinButton()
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
                hudController.setHovering(hovering, zone: .top, reduceMotion: reduceMotion, canAutoHide: canAutoHideHUD)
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
                hudController.setHovering(hovering, zone: .bottom, reduceMotion: reduceMotion, canAutoHide: canAutoHideHUD)
            }
            #endif
        }
    }

    private func playbackActions(isPhoneLandscape: Bool, compact: Bool) -> some View {
        let actionsLayout = dynamicType.isAccessibilitySize
            ? AnyLayout(WrappingActionLayout(horizontalSpacing: 10, verticalSpacing: 8))
            : AnyLayout(HStackLayout(spacing: 12))
        return actionsLayout {
            if hasMultipleEpisodes || hasNextEpisode {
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
                    PlayerQualityChoices(session: session)
                } label: {
                    Text(session.qualities.first(where: \.active)?.label ?? "画质")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.white)
                        .lineLimit(1)
                        .padding(.horizontal, 12)
                        .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minPillHeight)
                        .contentShape(Capsule())
                        .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Capsule())
                }
                .accessibilityLabel("切换画质")
            }
            #if os(macOS)
            if !compact { MacVolumeControl(engine: engine, onAdjust: { revealHUDTemporarily() }) }
            #endif
            if !dynamicType.isAccessibilitySize {
                Spacer(minLength: 4)
            }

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
                        .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Capsule())
                        .overlay(
                            Capsule().strokeBorder(
                                store.preferences.danmaku.enabled ? Color.badgeTechBlue.opacity(0.7) : Color.clear,
                                lineWidth: 1
                            )
                        )
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(store.preferences.danmaku.enabled ? .isSelected : [])
            }

            PlayerSpeedMenu(engine: engine) { scheduleHUDAutoHide() }

            if !compact {
                Button {
                    toggleAspect()
                } label: {
                    Image(systemName: isFilledAspect ? "rectangle.arrowtriangle.2.inward" : "rectangle.arrowtriangle.2.outward")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.white)
                        .frame(width: 44, height: 44)
                        .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Circle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(isFilledAspect ? "适应窗口" : "填充画面")
                .help(isFilledAspect ? "适应窗口" : "填充画面")
            }
            #if os(macOS)
            MacVideoScreenButton()
            #elseif os(iOS)
            if (verticalSizeClass == .compact || horizontalSizeClass == .compact) && !isPortraitVideo {
                Button {
                    toggleFullscreen(isPhoneLandscape)
                } label: {
                    Image(systemName: isPhoneLandscape
                          ? "arrow.down.right.and.arrow.up.left"
                          : "arrow.up.left.and.arrow.down.right")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.white)
                        .frame(width: 44, height: 44)
                        .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Circle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(isPhoneLandscape ? "退出全屏" : "横屏全屏")
            }
            #endif
        }
    }

    // MARK: - HUD Auto-Hide & macOS Wiring

    private func canAutoHideHUD() -> Bool {
        #if os(macOS)
        let fullKeyboard = NSApp.isFullKeyboardAccessEnabled
        #else
        let fullKeyboard = false
        #endif
        return VideoPlaybackEngine.canAutoHideHUD(
            playing: engine.isPlaying, voiceOver: voiceOver, scrubbing: isScrubbing,
            hovering: hudController.isHoveringHUD, hasError: engine.errorMessage != nil,
            fullKeyboardAccess: fullKeyboard
        ) && !showControlsSheet && !showCatalogSheet
    }

    private func revealHUDTemporarily() {
        hudController.reveal(reduceMotion: reduceMotion, canAutoHide: canAutoHideHUD)
    }

    private func scheduleHUDAutoHide() {
        hudController.schedule(reduceMotion: reduceMotion, canAutoHide: canAutoHideHUD)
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
        MacPlaybackControlWiring.attach(
            screen: screen,
            engine: engine,
            isLive: session.isLive,
            seekStepSeconds: { store.preferences.seekStepSeconds },
            onRevealHUD: { revealHUDTemporarily() },
            onVolumeFeedback: { showVolumeOSD() },
            onEscape: {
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
        )
    }
    #endif
}
