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

    @State private var selection: AppDestination? = .home
    @State private var detailPath: [CoreMediaCard] = []

    public init() {}

    public var body: some View {
        ZStack {
            NavigationSplitView {
                List(selection: $selection) {
                    Section {
                        Label("继续看与读听", systemImage: "play.house.fill")
                            .tag(AppDestination.home)
                        Label("全局搜索", systemImage: "magnifyingglass")
                            .tag(AppDestination.search)
                    }

                    Section("平台") {
                        ForEach(AppleMode.allCases) { mode in
                            Label {
                                Text(mode.displayName)
                            } icon: {
                                Image(systemName: mode.sfSymbol)
                                    .foregroundStyle(mode.accentColor(for: scheme))
                            }
                            .tag(AppDestination.mode(mode))
                        }
                    }

                    Section("媒体库") {
                        let activeCount = store.downloads.filter { $0.phase == .active }.count
                        Label {
                            HStack {
                                Text("离线缓存")
                                Spacer()
                                if activeCount > 0 {
                                    Text("\(activeCount)")
                                        .font(.caption2.weight(.semibold).monospacedDigit())
                                        .padding(.horizontal, 6)
                                        .padding(.vertical, 2)
                                        .background(Color.accentColor.opacity(0.18), in: Capsule())
                                }
                            }
                        } icon: {
                            Image(systemName: "arrow.down.circle.fill")
                        }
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
                        }
                }
                .toolbar {
                    ToolbarItemGroup(placement: .automatic) {
                        if store.audioEngine.hasActiveSession {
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
                        .help("立即同步 WebDAV（⇧⌘S）")
                    }
                }
            }
            .onChange(of: selection) { _, _ in
                detailPath.removeAll()
            }

            // Full-window theater overlays (Video / Hongguo Split / Fanqie Reader)
            if let session = store.activeVideoSession {
                MacPlayerContainer {
                    if session.appleMode == .hongguo {
                        HongguoSplitPlayerView(session: session) {
                            Task { await store.closeVideoPlayer() }
                        }
                    } else {
                        VideoPlayerView(session: session) {
                            Task { await store.closeVideoPlayer() }
                        }
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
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
                ToastOverlay(message: store.toastMessage)
            }
            .zIndex(20)
        }
        .sheet(isPresented: Bindable(store).activeAudioExpanded) {
            XimalayaPlayerView {
                store.activeAudioExpanded = false
            }
        }
    }

    @ViewBuilder
    private var detailRoot: some View {
        switch selection ?? .home {
        case .home:
            HubHomeView(
                onSelectMode: { selection = .mode($0) },
                onOpenDetail: { detailPath.append($0) },
                onOpenDownloads: { selection = .downloads },
                onOpenSettings: { openSettings() }
            )
        case .search:
            GlobalSearchView { card in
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
        case .downloads, .favorites:
            DownloadsView()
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

    public init(card: CoreMediaCard) {
        self.card = card
    }

    public var body: some View {
        Group {
            if let localSession {
                MacPlayerContainer {
                    AuxiliaryVideoSurface(session: localSession, engine: engine)
                }
                .navigationTitle(localSession.title)
            } else if let errorText {
                ContentUnavailableView("无法播放", systemImage: "exclamationmark.triangle", description: Text(errorText))
            } else {
                ProgressView("正在加载 \(card.title)…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(Color.theaterCanvas)
                    .foregroundStyle(.white)
            }
        }
        .preferredColorScheme(.dark)
        .task(id: store.client != nil) {
            guard localSession == nil, let client = store.client else { return }
            do {
                let s = try await client.play(request: CorePlayRequest(source: card.source, id: card.id, extra: card.extra))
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
                }
            }
        }
    }
}

private struct AuxiliaryVideoSurface: View {
    @Environment(MacVideoScreen.self) private var screen
    @Environment(AppStore.self) private var store
    let session: CorePlaySession
    let engine: VideoPlaybackEngine

    var body: some View {
        ZStack(alignment: .bottomTrailing) {
            Color.black
            Group {
                if session.streamType == "webm-vp9", let url = store.client?.tokenizedURL(session.streamUrl) {
                    WebMVideoSurface(
                        engine: engine, videoURL: url, sessionID: session.sessionId,
                        fill: false, pausedPosition: engine.isPlaying ? nil : engine.currentTimeSec
                    )
                        .allowsHitTesting(false)
                } else {
                    NativeVideoSurface(player: engine.player)
                }
            }
            .contentShape(Rectangle())
            .onTapGesture(count: 2) { screen.toggle() }
            .onTapGesture { engine.togglePlayPause() }
            MacVideoScreenButton().padding(16)
        }
        .ignoresSafeArea()
    }
}

// Only the player moves to AppKit's full-screen window. The library window
// retains its frame, toolbar, sidebar and Space, and the player stays alive.
@MainActor @Observable final class MacVideoScreen {
    private(set) var expanded = false
    weak var player: NSView?
    private var keys: Any?
    @ObservationIgnored private weak var home: NSView?
    @ObservationIgnored private var theater: TheaterWindow?
    @ObservationIgnored private var switching = false

    private final class TheaterWindow: NSWindow {
        override var canBecomeKey: Bool { true }
        override var canBecomeMain: Bool { false }
    }

    func attach(_ view: NSView) {
        player = view
        home = view.superview
        keys = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            guard let self, let window = self.player?.window,
                  event.window === window || (event.window == nil && window.isKeyWindow),
                  window.attachedSheet == nil, !(window.firstResponder is NSTextView),
                  event.modifierFlags.intersection([.command, .option, .control, .shift]).isEmpty else { return event }
            if event.charactersIgnoringModifiers == "f" || (event.keyCode == 53 && self.expanded) {
                if !event.isARepeat { self.toggle() }
                return nil
            }
            return event
        }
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
                home.window?.makeKeyAndOrderFront(nil)
            } else if let screen = home.window?.screen {
                let window = TheaterWindow(contentRect: screen.frame, styleMask: .borderless,
                                           backing: .buffered, defer: false)
                window.isReleasedWhenClosed = false
                window.backgroundColor = .black
                window.hasShadow = false
                window.animationBehavior = .none
                window.collectionBehavior = [.moveToActiveSpace, .fullScreenAuxiliary]
                window.level = NSWindow.Level(rawValue: NSWindow.Level.mainMenu.rawValue + 1)
                window.hidesOnDeactivate = true
                guard let root = window.contentView else { return }
                self.theater = window
                player.removeFromSuperview()
                player.frame = root.bounds
                root.addSubview(player)
                self.expanded = true
                window.makeKeyAndOrderFront(nil)
            }
            player.window?.makeFirstResponder(player)
        }
    }

    func detach() {
        if let keys { NSEvent.removeMonitor(keys) }
        keys = nil
        // A close while expanded has no destination. Release the window
        // after SwiftUI has completed the dismantle transaction.
        if let window = theater {
            theater = nil
            DispatchQueue.main.async { window.orderOut(nil) }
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
                .frame(width: 36, height: 36).background(.white.opacity(0.14), in: Circle())
        }
        .buttonStyle(.plain)
        .help(screen.expanded ? "退出视频全屏（Esc）" : "视频全屏（F 或双击画面）")
        .accessibilityLabel(screen.expanded ? "退出视频全屏" : "视频全屏")
    }
}

private struct MacPlayerContainer<Content: View>: NSViewRepresentable {
    @Environment(AppStore.self) private var store
    @ViewBuilder let content: () -> Content

    func makeCoordinator() -> MacVideoScreen { MacVideoScreen() }

    func makeNSView(context: Context) -> NSView {
        let container = NSView()
        let host = NSHostingView(rootView: AnyView(content().environment(store).environment(context.coordinator)))
        host.sizingOptions = []
        host.frame = container.bounds
        host.autoresizingMask = [.width, .height]
        container.addSubview(host)
        context.coordinator.attach(host)
        return container
    }

    func updateNSView(_ view: NSView, context: Context) {
        let screen = context.coordinator
        (screen.player as? NSHostingView<AnyView>)?.rootView = AnyView(content().environment(store).environment(screen))
    }

    static func dismantleNSView(_ view: NSView, coordinator: MacVideoScreen) { coordinator.detach() }
}
#endif
