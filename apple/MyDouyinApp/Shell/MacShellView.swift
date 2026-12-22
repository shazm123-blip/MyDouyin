#if os(macOS)
import MyDouyinKit
import AppKit
import SwiftUI

/// macOS 15+ (Sequoia) native shell using a 2-level `NavigationSplitView`.
/// Strictly follows HIG `sidebars.md › Desktop (macOS)`: no critical actions at the sidebar bottom,
/// and Settings opens in its own fixed-toolbar native window via `⌘,`.
public struct MacShellView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.openWindow) private var openWindow
    @Environment(\.openSettings) private var openSettings
    @Environment(\.colorScheme) private var scheme
    @Environment(\.appearsActive) private var appearsActive

    @State private var selection: AppDestination? = .home
    @State private var detailPath: [CoreMediaCard] = []
    @State private var searchCache = GlobalSearchSessionCache()
    @State private var homeScrollTop = 0
    @State private var searchScrollTop = 0
    @State private var downloadsScrollTop = 0
    @State private var theaterPurgeTask: Task<Void, Never>?

    private func navigate(_ target: AppDestination?) {
        guard let target else { return }
        let repeatTap = selection == target
        let returningFromDetail = !detailPath.isEmpty
        if repeatTap {
            if returningFromDetail {
                detailPath.removeAll()
            } else {
                switch target {
                case .home:
                    homeScrollTop &+= 1
                    Task { await store.refreshHistory() }
                case .search:
                    searchScrollTop &+= 1
                case .mode(let mode):
                    store.enterMode(mode, reselect: true)
                case .downloads:
                    downloadsScrollTop &+= 1
                }
            }
            return
        }
        detailPath.removeAll()
        selection = target
        if target == .home { Task { await store.refreshHistory() } }
    }

    public init() {}

    private var hasFullWindowOverlay: Bool {
        store.activeVideoSession != nil || store.activeReaderCard != nil
    }

    public var body: some View {
        ZStack {
            NavigationSplitView {
                List(selection: Binding(get: { selection }, set: navigate)) {
                    Section {
                        Label("首页", systemImage: "house.fill")
                            .tag(AppDestination.home)
                        Label("全局搜索", systemImage: "magnifyingglass")
                            .tag(AppDestination.search)
                    }

                    Section("平台") {
                        ForEach(AppleMode.allCases) { mode in
                            Label(mode.displayName, systemImage: mode.sfSymbol)
                                .tag(AppDestination.mode(mode))
                        }
                    }

                    Section("媒体库") {
                        Label("离线缓存", systemImage: "arrow.down.circle.fill")
                            .badge(store.activeDownloadCount)
                            .tag(AppDestination.downloads)
                    }
                }
                .listStyle(.sidebar)
                .navigationSplitViewColumnWidth(min: 196, ideal: 224, max: 268)
            } detail: {
                NavigationStack(path: $detailPath) {
                    detailRoot
                        .navigationDestination(for: CoreMediaCard.self) { card in
                            MediaDetailView(card: card) { related in
                                detailPath.append(related)
                            }
                            .navigationBarBackButtonHidden(hasFullWindowOverlay)
                        }
                }
                .toolbar {
                    if !hasFullWindowOverlay {
                        ToolbarItemGroup(placement: .automatic) {
                            if store.ttsEngine.isSpeaking && !store.audioEngine.isPlaying {
                                let ttsTitle: String = {
                                    if let title = store.activeTTSChapter?.bookTitle, !title.isEmpty { return title }
                                    if !store.activeTTSBookTitle.isEmpty { return store.activeTTSBookTitle }
                                    return "番茄听书"
                                }()
                                Button {
                                    store.openActiveTTSReader()
                                } label: {
                                    Label(ttsTitle, systemImage: "waveform")
                                }
                                .help("返回番茄阅读器")
                            } else if store.audioEngine.hasActiveSession {
                                Button {
                                    store.activeAudioExpanded = true
                                } label: {
                                    Label(
                                        store.audioEngine.session?.title ?? "正在收听",
                                        systemImage: store.audioEngine.isPlaying ? "waveform" : "headphones"
                                    )
                                }
                            }
                            Button {
                                Task { await store.syncWebDAVNow(upload: false) }
                            } label: {
                                Label("同步 WebDAV", systemImage: "arrow.triangle.2.circlepath")
                            }
                            .help("立即同步 WebDAV（⌥⇧⌘S）")
                        }
                    }
                }
            }
            .toolbar(hasFullWindowOverlay ? .hidden : .automatic, for: .windowToolbar)
            .opacity(hasFullWindowOverlay ? 0 : 1)
            .accessibilityHidden(hasFullWindowOverlay)
            .allowsHitTesting(!hasFullWindowOverlay)
            .onChange(of: selection) { _, selected in
                if case .mode(let mode) = selected { store.prepareRecommendations(entering: mode) }
            }
            .onChange(of: store.requestedDestinationNonce) { _, _ in
                guard let dest = store.requestedDestination, !hasFullWindowOverlay else { return }
                navigate(dest)
            }
            .onChange(of: store.accountEpoch) { _, _ in
                searchCache.clear()
            }
            .onChange(of: store.cacheClearedNonce) { _, _ in
                searchCache.clear()
            }
            .onChange(of: appearsActive) { _, active in
                if active && !hasFullWindowOverlay {
                    store.reloadCoverBitmapsIfPurged()
                }
            }
            .onChange(of: hasFullWindowOverlay) { _, active in
                theaterPurgeTask?.cancel()
                theaterPurgeTask = nil
                guard active else {
                    store.reloadCoverBitmapsIfPurged()
                    return
                }
                theaterPurgeTask = Task {
                    do { try await Task.sleep(for: .seconds(2.5)) } catch { return }
                    guard !Task.isCancelled, hasFullWindowOverlay else { return }
                    store.purgeCoverBitmaps()
                    await ImagePipeline.shared.clearMemory()
                }
            }
            .onDisappear {
                theaterPurgeTask?.cancel()
                theaterPurgeTask = nil
            }

            // Full-window theater overlays (Video / Hongguo Split / Fanqie Reader)
            if let session = store.activeVideoSession {
                MacPlayerContainer(sessionID: session.sessionId) {
                    VideoPlayerView(session: session) {
                        Task { await store.closeVideoPlayer() }
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(Color.black.ignoresSafeArea())
                .ignoresSafeArea()
                .transition(.opacity)
                .zIndex(10)
            } else if let readerCard = store.activeReaderCard {
                FanqieReaderView(book: readerCard) {
                    store.activeReaderCard = nil
                }
                .transition(.opacity)
                .zIndex(10)
            }

            VStack {
                Spacer()
                StoreToastHost()
            }
            .zIndex(20)
        }
        .sheet(isPresented: Bindable(store).activeAudioExpanded) {
            XimalayaPlayerView {
                store.activeAudioExpanded = false
            }
        }
        .onReceive(NotificationCenter.default.publisher(for: .macRefreshActiveView)) { _ in
            guard !hasFullWindowOverlay else { return }
            switch selection ?? .home {
            case .home:
                Task { await store.refreshHistory() }
            case .mode(let mode):
                store.enterMode(mode, reselect: true)
            case .downloads:
                Task { await store.refreshDownloads() }
            case .search:
                searchScrollTop &+= 1
            }
        }
    }

    @ViewBuilder
    private var detailRoot: some View {
        switch selection ?? .home {
        case .home:
            HubHomeView(
                scrollToTopTrigger: homeScrollTop,
                onSelectMode: { navigate(.mode($0)) },
                onOpenDetail: { detailPath.append($0) },
                onOpenDownloads: { navigate(.downloads) },
                onOpenSettings: { openSettings() }
            )
        case .search:
            GlobalSearchView(scrollToTopTrigger: searchScrollTop, sessionCache: searchCache) { card in
                detailPath.append(card)
            }
        case .mode(let mode):
            ModeBrowseView(
                mode: mode,
                onOpenDetail: { detailPath.append($0) },
                onOpenNewWindow: { card in
                    openWindow(id: "video-window", value: card)
                }
            )
        case .downloads:
            DownloadsView(scrollToTopTrigger: downloadsScrollTop)
        }
    }
}

/// Auxiliary macOS multi-window player (`WindowGroup(id: "video-window", for: CoreMediaCard.self)`).
public struct MacAuxiliaryPlayerWindow: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismissWindow) private var dismissWindow

    public let card: CoreMediaCard
    @State private var localSession: CorePlaySession?
    @State private var engine = VideoPlaybackEngine()
    @State private var errorText: String?
    @State private var loadNonce = 0

    public init(card: CoreMediaCard) {
        self.card = card
    }

    public var body: some View {
        Group {
            if let localSession {
                MacPlayerContainer(sessionID: localSession.sessionId) {
                    AuxiliaryVideoSurface(
                        session: localSession,
                        engine: engine,
                        onRetry: {
                            let oldSessionID = localSession.sessionId
                            engine.teardown()
                            self.localSession = nil
                            errorText = nil
                            if let client = store.client, !oldSessionID.isEmpty {
                                Task { try? await client.closePlay(sessionId: oldSessionID) }
                            }
                            loadNonce &+= 1
                        },
                        onSwitchStream: { quality, audioTrack in
                            guard let client = store.client, let current = self.localSession else { return }
                            let resumeSec = max(0, Int(engine.currentTimeSec))
                            let activeEp = current.episodes.first { $0.index == current.currentEpisodeIndex }
                            let activeRoute = current.routes.first(where: \.active)?.id ?? ""
                            let oldSessionID = current.sessionId
                            do {
                                let req = CorePlayRequest(
                                    source: current.source,
                                    id: current.id,
                                    routeId: activeRoute,
                                    episodeIndex: current.currentEpisodeIndex,
                                    episodeId: activeEp?.id ?? "",
                                    quality: quality,
                                    audioQuality: store.coreSettings.biliAudioQuality,
                                    audioTrack: audioTrack,
                                    extra: card.extra,
                                    maxHeight: store.defaultMaxVideoHeight(forRequestedQuality: quality)
                                )
                                var next = try await client.play(request: req)
                                if resumeSec > 0 && !next.isLive {
                                    next.resumePositionSec = resumeSec
                                }
                                engine.teardown()
                                self.localSession = next
                                if !oldSessionID.isEmpty && oldSessionID != next.sessionId {
                                    Task { try? await client.closePlay(sessionId: oldSessionID) }
                                }
                                await engine.load(
                                    session: next,
                                    client: client,
                                    defaultSpeed: store.preferences.defaultPlaybackSpeed,
                                    preferBilingualSubtitles: store.preferences.youtubeBilingualSubtitles,
                                    enableBiliSubtitles: store.preferences.biliSubtitlesEnabled
                                )
                            } catch {
                                store.showToast(error.localizedDescription)
                            }
                        },
                        onClose: { dismissWindow() }
                    )
                }
                .focusedSceneValue(engine)
                .navigationTitle(localSession.title)
            } else if let errorText {
                ContentUnavailableView {
                    Label("无法播放", systemImage: "exclamationmark.triangle")
                } description: {
                    Text(errorText)
                } actions: {
                    Button("重试") {
                        self.errorText = nil
                        loadNonce &+= 1
                    }
                    .buttonStyle(.borderedProminent)
                }
            } else {
                ProgressView("正在加载 \(card.title)…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(Color.theaterCanvas)
                    .foregroundStyle(.white)
            }
        }
        .environment(\.colorScheme, .dark)
        .task(id: "\(store.client != nil)-\(loadNonce)") {
            guard localSession == nil, let client = store.client else { return }
            do {
                let s = try await client.play(request: CorePlayRequest(
                    source: card.source,
                    id: card.id,
                    extra: card.extra,
                    maxHeight: store.defaultMaxVideoHeight(forRequestedQuality: "")
                ))
                localSession = s
                await engine.load(
                    session: s,
                    client: client,
                    defaultSpeed: store.preferences.defaultPlaybackSpeed,
                    preferBilingualSubtitles: store.preferences.youtubeBilingualSubtitles,
                    enableBiliSubtitles: store.preferences.biliSubtitlesEnabled
                )
            } catch {
                errorText = error.localizedDescription
            }
        }
        .onDisappear {
            let closingSession = localSession
            let pos = Int(engine.currentTimeSec)
            let dur = Int(engine.durationSec)
            engine.teardown()
            if let client = store.client, let s = closingSession, !s.sessionId.isEmpty {
                store.invalidateDetailCache(source: s.source, id: s.id)
                let currentEp = s.episodes.first { $0.index == s.currentEpisodeIndex }
                Task {
                    try? await client.reportProgress(CoreProgressReport(
                        sessionId: s.sessionId,
                        source: s.source,
                        id: s.id,
                        episodeIndex: s.currentEpisodeIndex,
                        episodeId: currentEp?.id ?? "",
                        ref: currentEp?.ref ?? 0,
                        positionSec: max(0, pos),
                        durationSec: max(0, dur),
                        finished: CorePlaySession.didFinish(source: s.source, position: pos, duration: dur),
                        flush: true,
                        card: s.asCard
                    ))
                    try? await client.closePlay(sessionId: s.sessionId)
                    await store.refreshHistory()
                }
            }
        }
    }
}

private struct AuxiliaryVideoSurface: View {
    @Environment(\.accessibilityVoiceOverEnabled) private var voiceOver
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.scenePhase) private var scenePhase
    @Environment(MacVideoScreen.self) private var screen
    @Environment(AppStore.self) private var store
    let session: CorePlaySession
    let engine: VideoPlaybackEngine
    let onRetry: () -> Void
    let onSwitchStream: (_ quality: String, _ audioTrack: String) async -> Void
    let onClose: () -> Void

    @State private var hudController = PlayerHUDAutoHideController()
    @State private var isScrubbing = false
    @State private var scrubTimeSec: Double = 0
    @State private var showOptionsSheet = false

    var body: some View {
        ZStack {
            Color.black
            Group {
                if session.streamType == "webm-vp9", let url = store.client?.tokenizedURL(session.streamUrl) {
                    WebMVideoSurface(
                        engine: engine, videoURL: url, sessionID: session.sessionId,
                        fill: false, pausedPosition: engine.isPlaying ? nil : engine.currentTimeSec,
                        isBackgrounded: scenePhase == .background
                    )
                    .allowsHitTesting(false)
                } else {
                    NativeVideoSurface(player: engine.player)
                }
            }
            .contentShape(Rectangle())
            .onTapGesture(count: 2) { screen.toggle() }
            .onTapGesture {
                engine.togglePlayPause()
                revealHUD()
            }

            LiveDanmakuLayer(
                videoEngine: engine,
                preferences: store.preferences.danmaku
            )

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
                    .padding(.bottom, hudController.showHUD ? 104 : 28)
                }
                .padding(.horizontal, 28)
                .allowsHitTesting(false)
            }

            PlayerStatusOverlay(
                errorMessage: engine.errorMessage,
                isBuffering: engine.isBuffering || engine.waitingForVideo,
                maxMessageWidth: 320,
                cardPadding: 20
            ) {
                HStack(spacing: 10) {
                    Button("播放设置") { showOptionsSheet = true }
                        .buttonStyle(.bordered)
                    Button("重试") { onRetry() }
                        .buttonStyle(.borderedProminent)
                }
            }

            if hudController.showHUD || !engine.isPlaying || engine.errorMessage != nil {
                VStack(spacing: 0) {
                    HStack(spacing: 10) {
                        Button {
                            onClose()
                        } label: {
                            HStack(spacing: 4) {
                                Image(systemName: "xmark")
                                    .font(.caption.weight(.bold))
                                Text("关闭")
                                    .font(.caption.weight(.semibold))
                            }
                            .foregroundStyle(.white)
                            .padding(.horizontal, 12)
                            .frame(height: 32)
                            .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Capsule())
                        }
                        .buttonStyle(.plain)
                        .contentShape(Capsule())

                        Text(session.title)
                            .font(.subheadline.weight(.semibold))
                            .foregroundStyle(.white)
                            .lineLimit(1)
                        Spacer()
                        MacFloatingPinButton(diameter: 32, font: .caption.weight(.semibold))
                        Button {
                            showOptionsSheet = true
                        } label: {
                            Image(systemName: "slider.horizontal.3")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(.white)
                                .frame(width: 32, height: 32)
                                .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Circle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("播放设置")
                        .help("播放与音画设置")
                    }
                    .padding(.horizontal, 16)
                    .padding(.top, max(12, screen.topSafeInset + 8))
                    .padding(.bottom, 10)
                    .background(LinearGradient(colors: [.black.opacity(0.7), .clear], startPoint: .top, endPoint: .bottom))
                    .onHover { hovering in
                        hudController.setHovering(hovering, zone: .top, reduceMotion: reduceMotion, canAutoHide: canAutoHideHUD)
                    }

                    Spacer()

                    VStack(spacing: 8) {
                        VideoTimelineRow(
                            engine: engine,
                            chapters: session.chapters,
                            isScrubbing: $isScrubbing,
                            scrubTimeSec: $scrubTimeSec,
                            onSeekCommitted: { scheduleHUDAutoHide() }
                        )
                        HStack(spacing: 12) {
                            Button {
                                engine.togglePlayPause()
                                revealHUD()
                            } label: {
                                Image(systemName: engine.isPlaying ? "pause.fill" : "play.fill")
                                    .font(.body.weight(.semibold))
                                    .foregroundStyle(.white)
                                    .frame(width: 34, height: 34)
                                    .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Circle())
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel(engine.isPlaying ? "暂停播放" : "继续播放")

                            MacVolumeControl(engine: engine, onAdjust: { revealHUD() })

                            Spacer()

                            PlayerSpeedMenu(engine: engine, compactPill: true) { scheduleHUDAutoHide() }
                            MacVideoScreenButton()
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.bottom, 14)
                    .padding(.top, 10)
                    .background(LinearGradient(colors: [.clear, .black.opacity(0.75)], startPoint: .top, endPoint: .bottom))
                    .onHover { hovering in
                        hudController.setHovering(hovering, zone: .bottom, reduceMotion: reduceMotion, canAutoHide: canAutoHideHUD)
                    }
                }
                .transition(.opacity)
            }
        }
        .ignoresSafeArea()
        .onChange(of: voiceOver) { _, enabled in
            if enabled { hudController.showHUD = true }
            scheduleHUDAutoHide()
        }
        .onChange(of: hudController.showHUD) { _, visible in
            engine.setHUDVisible(visible)
        }
        .onChange(of: scenePhase) { _, phase in
            engine.setBackgroundMode(phase == .background)
        }
        .onChange(of: engine.isPlaying) { _, playing in
            if !playing {
                Task { await reportAuxiliaryProgress(flush: true) }
            }
        }
        .onChange(of: engine.subtitleErrorMessage, initial: true) { _, message in
            if let message, !showOptionsSheet { store.showToast(message) }
        }
        .task(id: "\(session.sessionId)-\(store.preferences.danmaku.enabled)-\(engine.currentDanmakuSegment)") {
            if let client = store.client {
                await engine.loadDanmakuIfNeeded(client: client, enabled: store.preferences.danmaku.enabled)
            }
        }
        .task(id: "\(session.sessionId)-\(engine.isPlaying)") {
            guard engine.isPlaying, !session.sessionId.isEmpty else { return }
            while !Task.isCancelled && engine.isPlaying {
                do { try await Task.sleep(for: .seconds(15)) } catch { return }
                guard !Task.isCancelled else { return }
                await reportAuxiliaryProgress(flush: false)
            }
        }
        .sheet(isPresented: $showOptionsSheet) {
            PlayerOptionsSheet(session: session, engine: engine, onSwitchStream: onSwitchStream) {
                showOptionsSheet = false
            }
        }
        .onAppear {
            engine.setHUDVisible(hudController.showHUD)
            engine.setBackgroundMode(scenePhase == .background)
            wireMacControls()
            scheduleHUDAutoHide()
        }
        .onDisappear {
            hudController.reset()
            engine.setHUDVisible(true)
            engine.setBackgroundMode(false)
            screen.clearHandlers()
        }
    }

    private func wireMacControls() {
        MacPlaybackControlWiring.attach(
            screen: screen,
            engine: engine,
            isLive: session.isLive,
            seekStepSeconds: { store.preferences.seekStepSeconds },
            onRevealHUD: { revealHUD() },
            onEscape: { onClose() }
        )
    }

    private func canAutoHideHUD() -> Bool {
        VideoPlaybackEngine.canAutoHideHUD(
            playing: engine.isPlaying, voiceOver: voiceOver, scrubbing: isScrubbing,
            hovering: hudController.isHoveringHUD, hasError: engine.errorMessage != nil,
            fullKeyboardAccess: NSApp.isFullKeyboardAccessEnabled
        ) && !showOptionsSheet
    }

    private func reportAuxiliaryProgress(flush: Bool) async {
        guard let client = store.client, !session.sessionId.isEmpty else { return }
        let pos = Int(engine.currentTimeSec)
        let dur = Int(engine.durationSec)
        guard pos > 0 else { return }
        let currentEp = session.episodes.first { $0.index == session.currentEpisodeIndex }
        try? await client.reportProgress(CoreProgressReport(
            sessionId: session.sessionId,
            source: session.source,
            id: session.id,
            episodeIndex: session.currentEpisodeIndex,
            episodeId: currentEp?.id ?? "",
            ref: currentEp?.ref ?? 0,
            positionSec: max(0, pos),
            durationSec: max(0, dur),
            finished: CorePlaySession.didFinish(source: session.source, position: pos, duration: dur),
            flush: flush,
            card: session.asCard
        ))
    }

    private func revealHUD() {
        hudController.reveal(reduceMotion: reduceMotion, canAutoHide: canAutoHideHUD)
    }

    private func scheduleHUDAutoHide() {
        hudController.schedule(reduceMotion: reduceMotion, canAutoHide: canAutoHideHUD)
    }
}

struct MacVolumeControl: View {
    let engine: VideoPlaybackEngine
    let onAdjust: () -> Void

    var body: some View {
        HStack(spacing: 6) {
            Button {
                engine.toggleMute()
                onAdjust()
            } label: {
                Image(systemName: volumeIcon)
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.white)
                    .frame(width: 30, height: 30)
                    .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Circle())
            }
            .buttonStyle(.plain)
            .help(engine.isMuted ? "取消静音（M / ⇧⌘M）" : "静音（M / ⇧⌘M）")
            .accessibilityLabel(engine.isMuted ? "取消静音" : "静音")

            Slider(
                value: Binding(
                    get: { engine.isMuted ? 0.0 : Double(engine.volume) },
                    set: {
                        engine.setVolume(Float($0))
                        onAdjust()
                    }
                ),
                in: 0...1
            )
            .controlSize(.small)
            .tint(.white)
            .frame(width: 76)
            .accessibilityLabel("音量")
        }
    }

    private var volumeIcon: String {
        if engine.isMuted || engine.volume <= 0.01 { return "speaker.slash.fill" }
        if engine.volume < 0.45 { return "speaker.wave.1.fill" }
        return "speaker.wave.2.fill"
    }
}

// Only the player moves to AppKit's full-screen window. The library window
// retains its frame, toolbar, sidebar and Space, and the player stays alive.
// On multi-monitor setups, TheaterWindow never hides on deactivate: it drops
// from menu-bar-covering level to `.normal` when inactive so the user can work
// on another display while video keeps playing visibly on its screen.
@MainActor @Observable final class MacVideoScreen {
    private(set) var expanded = false
    private(set) var isFloating = false
    private(set) var topSafeInset: CGFloat = 0
    weak var player: NSView?

    @ObservationIgnored var onPlayPause: (() -> Void)?
    @ObservationIgnored var onSeek: ((Int) -> Void)?
    @ObservationIgnored var onVolumeDelta: ((Float) -> Void)?
    @ObservationIgnored var onToggleMute: (() -> Void)?
    @ObservationIgnored var onEscape: (() -> Void)?
    @ObservationIgnored var onPointerActivity: (() -> Void)?

    @ObservationIgnored private var keysMonitor: Any?
    @ObservationIgnored private var mouseMonitor: Any?
    @ObservationIgnored private var lastMouseActivity: CFTimeInterval = 0
    @ObservationIgnored private var observers: [any NSObjectProtocol] = []
    @ObservationIgnored private var workspaceObservers: [any NSObjectProtocol] = []
    @ObservationIgnored private weak var home: NSView?
    @ObservationIgnored private weak var pinnedWindow: NSWindow?
    @ObservationIgnored private var pinnedOriginalBehavior: NSWindow.CollectionBehavior?
    @ObservationIgnored private var theater: TheaterWindow?
    @ObservationIgnored private var switching = false

    private final class TheaterWindow: NSWindow {
        override var canBecomeKey: Bool { true }
        override var canBecomeMain: Bool { true }
    }

    func clearHandlers() {
        onPlayPause = nil
        onSeek = nil
        onVolumeDelta = nil
        onToggleMute = nil
        onEscape = nil
        onPointerActivity = nil
    }

    func setFloating(_ floating: Bool) {
        isFloating = floating
        if expanded {
            // Defer applying floating level until exiting borderless fullscreen.
            if !floating { restorePinnedWindow() }
            return
        }
        applyFloatingState()
    }

    func toggleFloating() {
        guard !expanded else { return }
        setFloating(!isFloating)
    }

    private func applyFloatingState() {
        if isFloating {
            guard let target = home?.window else { return }
            if pinnedWindow !== target {
                restorePinnedWindow()
                pinnedWindow = target
                pinnedOriginalBehavior = target.collectionBehavior
            }
            target.level = .floating
            target.collectionBehavior.insert([.canJoinAllSpaces, .fullScreenAuxiliary])
        } else {
            restorePinnedWindow()
        }
    }

    private func restorePinnedWindow() {
        guard let target = pinnedWindow else { return }
        target.level = .normal
        if let original = pinnedOriginalBehavior {
            target.collectionBehavior = original
        } else {
            target.collectionBehavior.remove([.canJoinAllSpaces, .fullScreenAuxiliary])
        }
        pinnedWindow = nil
        pinnedOriginalBehavior = nil
    }

    private func isOtherAppActiveOnTheaterScreen(_ theater: NSWindow) -> Bool {
        guard NSScreen.screens.count > 1, let theaterScreen = theater.screen else {
            return true
        }
        let primaryHeight = NSScreen.screens.first?.frame.height ?? theaterScreen.frame.height
        let cgTheaterRect = CGRect(
            x: theaterScreen.frame.minX,
            y: primaryHeight - theaterScreen.frame.maxY,
            width: theaterScreen.frame.width,
            height: theaterScreen.frame.height
        )
        let frontApp = NSWorkspace.shared.frontmostApplication
        let selfPID = NSRunningApplication.current.processIdentifier
        if let frontApp, frontApp.processIdentifier != selfPID,
           let list = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] {
            for info in list {
                guard (info[kCGWindowOwnerPID as String] as? pid_t) == frontApp.processIdentifier,
                      (info[kCGWindowLayer as String] as? Int) == 0,
                      let boundsDict = info[kCGWindowBounds as String] as? [String: CGFloat],
                      let x = boundsDict["X"], let y = boundsDict["Y"],
                      let w = boundsDict["Width"], let h = boundsDict["Height"],
                      w >= 50, h >= 50 else { continue }
                let center = CGPoint(x: x + w / 2, y: y + h / 2)
                return cgTheaterRect.contains(center)
            }
        }
        // Fallback while frontmostApplication is mid-transition or has no standard window (e.g. Finder desktop):
        return theaterScreen.frame.contains(NSEvent.mouseLocation)
    }

    private func syncTheaterWindowLevel(appActive: Bool, windowIsKey: Bool? = nil) {
        guard let window = theater else { return }
        let isKey = windowIsKey ?? window.isKeyWindow
        let otherOnSameScreen = appActive ? false : isOtherAppActiveOnTheaterScreen(window)
        let aboveMenuBar = VideoPlaybackEngine.macTheaterShouldCoverMenuBar(
            appActive: appActive,
            windowIsKey: isKey,
            otherAppActiveOnSameScreen: otherOnSameScreen
        )
        window.level = aboveMenuBar
            ? NSWindow.Level(rawValue: NSWindow.Level.mainMenu.rawValue + 1)
            : .normal
    }

    private func syncTheaterScreenFrame() {
        guard let window = theater else {
            syncTopSafeInset()
            return
        }
        guard let targetScreen = window.screen ?? home?.window?.screen ?? NSScreen.main else {
            toggle()
            return
        }
        if window.frame != targetScreen.frame {
            window.setFrame(targetScreen.frame, display: true)
        }
        topSafeInset = targetScreen.safeAreaInsets.top
    }

    func syncTopSafeInset() {
        if let window = theater {
            topSafeInset = window.screen?.safeAreaInsets.top ?? 0
            return
        }
        guard let home, let window = home.window else {
            topSafeInset = 0
            return
        }
        if window.styleMask.contains(.fullScreen) {
            topSafeInset = 0
            return
        }
        let homeTopInWindow = home.convert(home.bounds, to: nil).maxY
        let safeTopInWindow = window.contentLayoutRect.maxY
        topSafeInset = max(0, homeTopInWindow - safeTopInWindow)
    }

    func attach(_ view: NSView) {
        player = view
        home = view.superview
        installEventMonitors()
        installNotificationObservers()
    }

    private func installEventMonitors() {
        if let keysMonitor { NSEvent.removeMonitor(keysMonitor) }
        if let mouseMonitor { NSEvent.removeMonitor(mouseMonitor) }

        keysMonitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            guard let self, let window = self.player?.window,
                  window.isKeyWindow, event.window == nil || event.window === window,
                  window.attachedSheet == nil else { return event }

            let editing = window.firstResponder is NSText
            let mods = event.modifierFlags.intersection([.command, .option, .control, .shift])
            let ch = event.charactersIgnoringModifiers?.lowercased()

            // ⌥⌘P toggles floating pin in windowed mode (avoids colliding with standard ⌥⌘F Jump to Search).
            if mods == [.command, .option], ch == "p", !editing {
                if !event.isARepeat { self.toggleFloating() }
                return nil
            }
            guard MacPlaybackCommand.acceptsPlayerKey(
                modifiers: mods, editing: editing, fullKeyboardAccess: NSApp.isFullKeyboardAccessEnabled,
                exitingTheater: self.expanded && event.keyCode == 53
            ) else { return event }

            switch event.keyCode {
            case 49: // Space
                if let onPlayPause = self.onPlayPause {
                    if !event.isARepeat { onPlayPause() }
                    return nil
                }
            case 123: // Left arrow
                if let onSeek = self.onSeek {
                    onSeek(-1)
                    return nil
                }
            case 124: // Right arrow
                if let onSeek = self.onSeek {
                    onSeek(1)
                    return nil
                }
            case 126: // Up arrow
                if let onVolumeDelta = self.onVolumeDelta {
                    onVolumeDelta(0.1)
                    return nil
                }
            case 125: // Down arrow
                if let onVolumeDelta = self.onVolumeDelta {
                    onVolumeDelta(-0.1)
                    return nil
                }
            case 53: // Escape
                if self.expanded {
                    if !event.isARepeat { self.toggle() }
                    return nil
                }
                if let onEscape = self.onEscape {
                    if !event.isARepeat { onEscape() }
                    return nil
                }
            default:
                break
            }

            if ch == "f" {
                if !event.isARepeat { self.toggle() }
                return nil
            }
            if ch == "m", let onToggleMute = self.onToggleMute {
                if !event.isARepeat { onToggleMute() }
                return nil
            }
            return event
        }

        mouseMonitor = NSEvent.addLocalMonitorForEvents(matching: .mouseMoved) { [weak self] event in
            guard let self, let window = self.player?.window,
                  event.window === window,
                  window.attachedSheet == nil else { return event }
            let now = CACurrentMediaTime()
            if now - self.lastMouseActivity >= 0.12 {
                self.lastMouseActivity = now
                self.onPointerActivity?()
            }
            return event
        }
    }

    private func installNotificationObservers() {
        let nc = NotificationCenter.default
        for obs in observers { nc.removeObserver(obs) }
        observers.removeAll()
        let wsnc = NSWorkspace.shared.notificationCenter
        for obs in workspaceObservers { wsnc.removeObserver(obs) }
        workspaceObservers.removeAll()

        observers.append(nc.addObserver(forName: NSApplication.didResignActiveNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.syncTheaterWindowLevel(appActive: false, windowIsKey: false)
            }
        })
        observers.append(nc.addObserver(forName: NSApplication.didBecomeActiveNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.syncTheaterWindowLevel(appActive: true)
            }
        })
        observers.append(nc.addObserver(forName: NSWindow.didBecomeKeyNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.syncTheaterWindowLevel(appActive: NSApp.isActive)
            }
        })
        observers.append(nc.addObserver(forName: NSWindow.didResignKeyNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.syncTheaterWindowLevel(appActive: NSApp.isActive)
            }
        })
        observers.append(nc.addObserver(forName: NSApplication.didChangeScreenParametersNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.syncTheaterScreenFrame()
            }
        })
        observers.append(nc.addObserver(forName: NSWindow.didResizeNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.syncTopSafeInset()
            }
        })
        observers.append(nc.addObserver(forName: NSWindow.didEnterFullScreenNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.syncTopSafeInset()
            }
        })
        observers.append(nc.addObserver(forName: NSWindow.didExitFullScreenNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.syncTopSafeInset()
            }
        })

        workspaceObservers.append(wsnc.addObserver(forName: NSWorkspace.didActivateApplicationNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.syncTheaterWindowLevel(appActive: NSApp.isActive)
            }
        })
    }

    // Do not reparent NSHostingView inside key/gesture dispatch. AppKit's
    // NSView.exitFullScreenMode synchronously lays out both SwiftUI trees,
    // which can spin the main thread while the player is rendering.
    func toggle() {
        guard !switching, player != nil else { return }
        switching = true
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            defer { self.switching = false }
            guard let player = self.player, let home = self.home else { return }
            if let window = self.theater {
                window.orderOut(nil)
                player.removeFromSuperview()
                player.frame = home.bounds
                home.addSubview(player)
                self.theater = nil
                self.expanded = false
                self.syncTopSafeInset()
                if self.isFloating { self.applyFloatingState() }
                home.window?.makeKeyAndOrderFront(nil)
            } else if let screen = home.window?.screen ?? NSScreen.main {
                // Suspend floating level on the underlying host window while expanded.
                self.restorePinnedWindow()
                let window = TheaterWindow(contentRect: screen.frame, styleMask: .borderless,
                                           backing: .buffered, defer: false)
                window.isReleasedWhenClosed = false
                window.backgroundColor = .black
                window.hasShadow = false
                window.animationBehavior = .none
                window.acceptsMouseMovedEvents = true
                window.collectionBehavior = [.managed, .fullScreenNone]
                window.hidesOnDeactivate = VideoPlaybackEngine.macTheaterWindowHidesOnDeactivate()
                guard let root = window.contentView else { return }
                self.theater = window
                self.topSafeInset = screen.safeAreaInsets.top
                player.removeFromSuperview()
                player.frame = root.bounds
                root.addSubview(player)
                self.expanded = true
                self.syncTheaterWindowLevel(appActive: NSApp.isActive, windowIsKey: true)
                window.makeKeyAndOrderFront(nil)
            }
            player.window?.acceptsMouseMovedEvents = true
            player.window?.makeFirstResponder(player)
        }
    }

    func detach() {
        if let keysMonitor { NSEvent.removeMonitor(keysMonitor) }
        keysMonitor = nil
        if let mouseMonitor { NSEvent.removeMonitor(mouseMonitor) }
        mouseMonitor = nil
        let nc = NotificationCenter.default
        for obs in observers { nc.removeObserver(obs) }
        observers.removeAll()
        let wsnc = NSWorkspace.shared.notificationCenter
        for obs in workspaceObservers { wsnc.removeObserver(obs) }
        workspaceObservers.removeAll()
        clearHandlers()
        restorePinnedWindow()
        let returnWindow = home?.window
        // A close while expanded has no destination. Release the window
        // after SwiftUI has completed the dismantle transaction and restore
        // key focus to the host library window.
        if let window = theater {
            theater = nil
            expanded = false
            topSafeInset = 0
            DispatchQueue.main.async {
                window.orderOut(nil)
                returnWindow?.makeKeyAndOrderFront(nil)
            }
        }
        home = nil
        player = nil
    }
}

struct MacVideoScreenButton: View {
    @Environment(MacVideoScreen.self) private var screen

    var body: some View {
        Button { screen.toggle() } label: {
            Image(systemName: screen.expanded ? "arrow.down.right.and.arrow.up.left" : "arrow.up.left.and.arrow.down.right")
                .font(.body.weight(.semibold)).foregroundStyle(.white)
                .frame(width: 36, height: 36)
                .adaptiveChrome(.ultraThinMaterial, opaque: .theaterChromeOpaque, in: Circle())
        }
        .buttonStyle(.plain)
        .contentShape(Circle())
        .help(screen.expanded ? "退出视频全屏（Esc）" : "视频全屏（F 或双击画面）")
        .accessibilityLabel(screen.expanded ? "退出视频全屏" : "视频全屏")
    }
}

private struct MacPlayerContainer<Content: View>: NSViewRepresentable {
    @Environment(AppStore.self) private var store
    let sessionID: String
    @ViewBuilder let content: () -> Content

    @MainActor
    final class Coordinator {
        let screen = MacVideoScreen()
        var lastSessionID: String = ""
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    // A preferred color scheme on an embedded hosting view changes its whole
    // NSWindow. Keep the theater dark locally, including after a full-screen move.
    private func playerRoot(_ screen: MacVideoScreen) -> AnyView {
        AnyView(content().environment(store).environment(screen).environment(\.colorScheme, .dark))
    }

    func makeNSView(context: Context) -> NSView {
        let container = NSView()
        let screen = context.coordinator.screen
        context.coordinator.lastSessionID = sessionID
        let host = NSHostingView(rootView: playerRoot(screen))
        host.sizingOptions = []
        host.frame = container.bounds
        host.autoresizingMask = [.width, .height]
        container.addSubview(host)
        screen.attach(host)
        DispatchQueue.main.async {
            container.window?.acceptsMouseMovedEvents = true
            screen.syncTopSafeInset()
        }
        return container
    }

    func updateNSView(_ view: NSView, context: Context) {
        guard context.coordinator.lastSessionID != sessionID else { return }
        context.coordinator.lastSessionID = sessionID
        let screen = context.coordinator.screen
        (screen.player as? NSHostingView<AnyView>)?.rootView = playerRoot(screen)
        DispatchQueue.main.async {
            screen.syncTopSafeInset()
        }
    }

    static func dismantleNSView(_ view: NSView, coordinator: Coordinator) { coordinator.screen.detach() }
}
#endif
