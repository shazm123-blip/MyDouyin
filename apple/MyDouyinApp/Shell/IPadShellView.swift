#if os(iOS)
import MyDouyinKit
import SwiftUI

/// Adaptive iPadOS 18+ & iOS 18+ shell:
/// - iPadOS Regular: `TabView` with `.tabViewStyle(.sidebarAdaptable)` (top floating Tab Bar <-> full 5-platform Sidebar)
/// - iPhone / iPad Compact Split View: strict 5-tab bar (继续 / 影视 / 阅读 / 听书 / 搜索, ZERO `More` overflow!)
/// - Floating cross-mode `MiniAudioBar` when Ximalaya or Fanqie TTS is active.
public struct IPadShellView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.horizontalSizeClass) private var sizeClass
    @Environment(\.colorScheme) private var scheme

    @State private var selectedTab: MobileTab = .home
    @State private var selectedVideoSubMode: AppleMode = .bili
    @State private var homePath: [CoreMediaCard] = []
    @State private var modePaths: [AppleMode: [CoreMediaCard]] = [:]
    @State private var videoHubPath: [CoreMediaCard] = []
    @State private var showSettingsSheet = false
    @State private var showDownloadsSheet = false

    private enum MobileTab: Hashable {
        case home
        case videoHub
        case mode(AppleMode)
        case downloads
        case search
    }

    public init() {}

    public var body: some View {
        let hasActiveAudio = store.audioEngine.hasActiveSession || store.ttsEngine.isSpeaking
        ZStack(alignment: .bottom) {
            tabContent(hasActiveAudio: hasActiveAudio)

            ToastOverlay(message: store.toastMessage)
                .padding(.bottom, sizeClass == .compact ? 88 : 16)
        }
        .sheet(isPresented: $showSettingsSheet) {
            NavigationStack {
                NativeSettingsView()
                    .toolbar {
                        ToolbarItem(placement: .confirmationAction) {
                            Button("完成") { showSettingsSheet = false }
                        }
                    }
            }
        }
        .onChange(of: selectedTab) { _, tab in
            switch tab {
            case .videoHub: store.prepareRecommendations(entering: selectedVideoSubMode)
            case .mode(let mode): store.prepareRecommendations(entering: mode)
            default: break
            }
        }
        .onChange(of: sizeClass) { _, width in
            guard width == .compact else { return }
            switch selectedTab {
            case .mode(let mode) where mode.isVideoMode:
                selectedVideoSubMode = mode
                videoHubPath = modePaths[mode] ?? []
                selectedTab = .videoHub
            case .downloads:
                selectedTab = .home
                showDownloadsSheet = true
            default:
                break
            }
        }
        .sheet(isPresented: $showDownloadsSheet) {
            NavigationStack {
                DownloadsView()
                    .toolbar {
                        ToolbarItem(placement: .confirmationAction) {
                            Button("完成") { showDownloadsSheet = false }
                        }
                    }
            }
        }
        .onChange(of: store.showDownloadsDestination) { _, open in
            if open {
                showDownloadsSheet = true
                store.showDownloadsDestination = false
            }
        }
        .sheet(isPresented: Bindable(store).activeAudioExpanded) {
            XimalayaPlayerView {
                store.activeAudioExpanded = false
            }
        }
        .fullScreenCover(isPresented: Binding(
            get: { store.activeVideoSession != nil },
            set: { if !$0 { Task { await store.closeVideoPlayer() } } }
        )) {
            if let session = store.activeVideoSession {
                VideoPlayerView(session: session) {
                    Task { await store.closeVideoPlayer() }
                }
            }
        }
        .fullScreenCover(item: Bindable(store).activeReaderCard) { book in
            FanqieReaderView(book: book) {
                store.activeReaderCard = nil
            }
        }
    }

    private func modePath(_ mode: AppleMode) -> Binding<[CoreMediaCard]> {
        Binding(
            get: { modePaths[mode] ?? [] },
            set: { modePaths[mode] = $0 }
        )
    }

    @ViewBuilder
    private func tabContent(hasActiveAudio: Bool) -> some View {
        let baseTabView = TabView(selection: $selectedTab) {
            Tab("首页", systemImage: "house.fill", value: MobileTab.home) {
                NavigationStack(path: $homePath) {
                    HubHomeView(
                        onSelectMode: { mode in
                            if sizeClass == .compact && mode.isVideoMode {
                                videoHubPath.removeAll()
                                selectedVideoSubMode = mode
                                selectedTab = .videoHub
                            } else {
                                modePaths[mode] = []
                                selectedTab = .mode(mode)
                            }
                        },
                        onOpenDetail: { card in homePath.append(card) },
                        onOpenDownloads: { showDownloadsSheet = true },
                        onOpenSettings: { showSettingsSheet = true }
                    )
                    .navigationDestination(for: CoreMediaCard.self) { card in
                        MediaDetailView(card: card) { related in
                            homePath.append(related)
                        }
                    }
                    .toolbar {
                        ToolbarItemGroup(placement: .topBarTrailing) {
                            if sizeClass == .compact {
                                Button {
                                    showDownloadsSheet = true
                                } label: {
                                    Label("下载", systemImage: "arrow.down.circle")
                                }
                            }
                            Button {
                                showSettingsSheet = true
                            } label: {
                                Label("设置", systemImage: "gearshape")
                            }
                        }
                    }
                }
            }

            Tab("影视", systemImage: "film.stack.fill", value: MobileTab.videoHub) {
                NavigationStack(path: $videoHubPath) {
                    VStack(spacing: 0) {
                        Picker("视频平台", selection: $selectedVideoSubMode) {
                            Text("哔哩哔哩").tag(AppleMode.bili)
                            Text("YouTube").tag(AppleMode.youtube)
                            Text("红果短剧").tag(AppleMode.hongguo)
                        }
                        .pickerStyle(.segmented)
                        .padding(.horizontal, 16)
                        .padding(.vertical, 8)

                        ModeBrowseView(mode: selectedVideoSubMode, onOpenDetail: { card in
                            videoHubPath.append(card)
                        })
                    }
                    .navigationDestination(for: CoreMediaCard.self) { card in
                        MediaDetailView(card: card) { related in
                            videoHubPath.append(related)
                        }
                    }
                }
            }

            Tab("阅读", systemImage: "book.closed.fill", value: MobileTab.mode(.fanqie)) {
                ModeNavigationContainer(mode: .fanqie, path: modePath(.fanqie))
            }

            Tab("听书", systemImage: "headphones", value: MobileTab.mode(.ximalaya)) {
                ModeNavigationContainer(mode: .ximalaya, path: modePath(.ximalaya))
            }

            Tab("搜索", systemImage: "magnifyingglass", value: MobileTab.search) {
                SearchNavigationContainer()
            }

            // Sidebar-only expanded platform & library sections on iPadOS Regular
            // (omitted in compact iPhone width to strictly guarantee 5 tabs and zero `More` overflow).
            if sizeClass != .compact {
                TabSection("平台") {
                    Tab("哔哩哔哩", systemImage: AppleMode.bili.sfSymbol, value: MobileTab.mode(.bili)) {
                        ModeNavigationContainer(mode: .bili, path: modePath(.bili))
                    }
                    Tab("YouTube", systemImage: AppleMode.youtube.sfSymbol, value: MobileTab.mode(.youtube)) {
                        ModeNavigationContainer(mode: .youtube, path: modePath(.youtube))
                    }
                    Tab("红果短剧", systemImage: AppleMode.hongguo.sfSymbol, value: MobileTab.mode(.hongguo)) {
                        ModeNavigationContainer(mode: .hongguo, path: modePath(.hongguo))
                    }
                }
                .defaultVisibility(.hidden, for: .tabBar)

                TabSection("媒体库") {
                    Tab("离线缓存", systemImage: "arrow.down.circle.fill", value: MobileTab.downloads) {
                        NavigationStack { DownloadsView() }
                    }
                }
                .defaultVisibility(.hidden, for: .tabBar)
            }
        }
        .tabViewStyle(.sidebarAdaptable)
        .safeAreaInset(edge: .top) {
            if case .failed(let message) = store.runtimeState {
                HStack {
                    Label(message, systemImage: "exclamationmark.circle").font(.subheadline)
                    Spacer()
                    Button("重连") { Task { await store.checkConnection() } }
                }.padding().adaptiveChrome(.regularMaterial)
            }
        }

        if #available(iOS 26.1, *) {
            baseTabView
                .tabBarMinimizeBehavior(.onScrollDown)
                .tabViewBottomAccessory(isEnabled: hasActiveAudio) {
                    AudioTabAccessory() {
                        store.activeAudioExpanded = true
                    }
                }
        } else {
            baseTabView
                .safeAreaInset(edge: .bottom, spacing: 0) {
                    if hasActiveAudio {
                        MiniAudioBar {
                            store.activeAudioExpanded = true
                        }
                    }
                }
        }
    }
}

private struct ModeNavigationContainer: View {
    let mode: AppleMode
    @Binding var path: [CoreMediaCard]

    var body: some View {
        NavigationStack(path: $path) {
            Group {
                if mode == .fanqie {
                    FanqieStoreView { path.append($0) }
                } else {
                    ModeBrowseView(mode: mode) { path.append($0) }
                }
            }
            .navigationDestination(for: CoreMediaCard.self) { card in
                MediaDetailView(card: card) { related in
                    path.append(related)
                }
            }
        }
    }
}

private struct SearchNavigationContainer: View {
    @State private var path: [CoreMediaCard] = []

    var body: some View {
        NavigationStack(path: $path) {
            GlobalSearchView { card in
                path.append(card)
            }
            .navigationDestination(for: CoreMediaCard.self) { card in
                MediaDetailView(card: card) { related in
                    path.append(related)
                }
            }
        }
    }
}
#endif
