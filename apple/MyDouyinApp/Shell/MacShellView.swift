#if os(macOS)
import MyDouyinKit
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
                if session.appleMode == .hongguo {
                    HongguoSplitPlayerView(session: session) {
                        Task { await store.closeVideoPlayer() }
                    }
                    .transition(.opacity)
                    .zIndex(10)
                } else {
                    VideoPlayerView(session: session) {
                        Task { await store.closeVideoPlayer() }
                    }
                    .transition(.opacity)
                    .zIndex(10)
                }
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
                ZStack {
                    Color.theaterCanvas.ignoresSafeArea()
                    NativeVideoSurface(player: engine.player)
                        .ignoresSafeArea()
                        .onTapGesture { engine.togglePlayPause() }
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
                    preferBilingualSubtitles: store.preferences.youtubeBilingualSubtitles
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
                        finished: dur > 0 && Double(pos) / Double(dur) >= 0.92,
                        flush: true,
                        card: s.asCard
                    ))
                    try? await client.closePlay(sessionId: s.sessionId)
                }
            }
        }
    }
}
#endif
