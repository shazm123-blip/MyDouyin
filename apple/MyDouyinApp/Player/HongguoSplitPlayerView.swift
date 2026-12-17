import MyDouyinKit
import SwiftUI

/// Dedicated Hongguo Short Drama player:
/// - macOS / iPadOS landscape: left 9:16 video + right 360pt side pane (Episodes / Same-Work & Fanqie Novel / Danmaku)
/// - One-click toggle to pure `#000000` OLED centered layout (`⇧⌘B`)
/// - Direct jump button to native Fanqie reader when an original novel is linked.
public struct HongguoSplitPlayerView: View {
    @Environment(AppStore.self) private var store

    public let session: CorePlaySession
    public let onClose: () -> Void

    #if os(macOS)
    @Environment(MacVideoScreen.self) private var screen
    #endif
    @State private var detail: CoreDetail?
    @State private var sideTab: SideTab = .episodes
    @State private var showRecommends = false
    @State private var showCompactDrawer = false
    @State private var hapticSwitchTrigger = 0

    private enum SideTab: String, CaseIterable, Identifiable {
        case episodes = "选集"
        case info = "同剧与原著"
        case danmaku = "弹幕"
        var id: String { rawValue }
    }

    public init(session: CorePlaySession, onClose: @escaping () -> Void) {
        self.session = session
        self.onClose = onClose
    }

    private var isCenteredPureBlack: Bool {
        store.preferences.hongguoLandscapeLayout == .centeredPureBlack
    }

    private var engine: VideoPlaybackEngine { store.videoEngine }

    public var body: some View {
        GeometryReader { geo in
            #if os(macOS)
            let canSplit = geo.size.width >= 760 && !isCenteredPureBlack && !screen.expanded
            #else
            let canSplit = geo.size.width >= 760 && !isCenteredPureBlack
            #endif
            HStack(spacing: 0) {
                // 9:16 Video Theater Area
                ZStack {
                    Color.theaterCanvas.ignoresSafeArea()
                    NativeVideoSurface(player: engine.player, videoGravity: .resizeAspect)
                        .aspectRatio(9.0 / 16.0, contentMode: .fit)
                        #if os(macOS)
                        .onTapGesture(count: 2) { screen.toggle() }
                        #endif
                        .onTapGesture { engine.togglePlayPause() }
                        .gesture(
                            DragGesture(minimumDistance: 36)
                                .onEnded { value in
                                    guard !canSplit, abs(value.translation.height) > abs(value.translation.width) else { return }
                                    if value.translation.height < -68 {
                                        switchEpisode(delta: 1)
                                    } else if value.translation.height > 68 {
                                        switchEpisode(delta: -1)
                                    }
                                }
                        )

                    DanmakuCanvasOverlay(
                        engine: engine.danmakuEngine,
                        currentTimeSec: engine.currentTimeSec,
                        preferences: store.preferences.danmaku
                    )
                    .task(id: "\(session.sessionId)-\(store.preferences.danmaku.enabled)-\(engine.currentDanmakuSegment)") {
                        if let client = store.client {
                            await engine.loadDanmakuIfNeeded(client: client, enabled: store.preferences.danmaku.enabled)
                        }
                    }

                    if let errMsg = engine.errorMessage, !errMsg.isEmpty {
                        VStack(spacing: 10) {
                            Image(systemName: "exclamationmark.triangle.fill")
                                .font(.title)
                                .foregroundStyle(.yellow)
                            Text(errMsg)
                                .font(.caption)
                                .foregroundStyle(.white)
                                .multilineTextAlignment(.center)
                                .frame(maxWidth: 260)
                            Button("重试") {
                                let activeEp = session.episodes.first { $0.index == session.currentEpisodeIndex }
                                let resumeSec = Int(engine.currentTimeSec)
                                Task {
                                    await store.playVideo(
                                        card: session.asCard,
                                        episodeIndex: session.currentEpisodeIndex,
                                        episodeId: activeEp?.id ?? "",
                                        resumeAtSec: resumeSec > 0 ? resumeSec : nil
                                    )
                                }
                            }
                            .buttonStyle(.borderedProminent)
                        }
                        .padding(18)
                        .background(.ultraThinMaterial, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                    }

                    // Minimal top/bottom overlay inside video pane
                    VStack {
                        HStack(spacing: 10) {
                            Button {
                                onClose()
                            } label: {
                                Image(systemName: "chevron.backward")
                                    .foregroundStyle(.white)
                                    .frame(width: 34, height: 34)
                                    .background(.ultraThinMaterial, in: Circle())
                            }
                            .buttonStyle(.plain)

                            VStack(alignment: .leading, spacing: 2) {
                                Text(session.title)
                                    .font(.headline)
                                    .foregroundStyle(.white)
                                    .lineLimit(1)
                                Text("第 \(session.currentEpisodeIndex + 1) / \(max(session.episodes.count, 1)) 集")
                                    .font(.caption.monospacedDigit())
                                    .foregroundStyle(Color.theaterInkSecondary)
                            }
                            Spacer()

                            if !session.qualities.isEmpty {
                                Menu {
                                    ForEach(session.qualities) { q in
                                        Button {
                                            guard !q.active else { return }
                                            let index = session.currentEpisodeIndex
                                            let ep = session.episodes.first { $0.index == index }
                                            let resume = Int(engine.currentTimeSec)
                                            Task {
                                                await store.playVideo(card: session.asCard, episodeIndex: index,
                                                    episodeId: ep?.id ?? "", quality: q.id, resumeAtSec: resume)
                                            }
                                        } label: {
                                            if q.active { Label(q.label, systemImage: "checkmark") }
                                            else { Text(q.label) }
                                        }
                                    }
                                } label: {
                                    Text(session.qualities.first(where: \.active)?.label ?? "画质")
                                        .foregroundStyle(.white).font(.subheadline.bold()).frame(minHeight: 44)
                                }.accessibilityLabel("切换画质")
                            }

                            if geo.size.width >= 760 {
                                Button {
                                    withAnimation(.easeInOut(duration: 0.2)) {
                                        store.preferences.hongguoLandscapeLayout = isCenteredPureBlack ? .splitPane : .centeredPureBlack
                                    }
                                } label: {
                                    Label(isCenteredPureBlack ? "展开侧栏" : "纯黑居中", systemImage: isCenteredPureBlack ? "sidebar.right" : "rectangle.center.inset.filled")
                                        .font(.caption.weight(.semibold))
                                        .foregroundStyle(.white)
                                        .padding(.horizontal, 12)
                                        .padding(.vertical, 6)
                                        .background(.ultraThinMaterial, in: Capsule())
                                }
                                .buttonStyle(.plain)
                                .keyboardShortcut("b", modifiers: [.command, .shift])
                            } else {
                                Button {
                                    showCompactDrawer = true
                                } label: {
                                    Label("选集", systemImage: "list.bullet")
                                        .font(.caption.weight(.semibold))
                                        .foregroundStyle(.white)
                                        .padding(.horizontal, 12)
                                        .padding(.vertical, 6)
                                        .background(.ultraThinMaterial, in: Capsule())
                                }
                                .buttonStyle(.plain)
                            }
                        }
                        .padding(18)

                        Spacer()

                        HStack(spacing: 14) {
                            Button {
                                engine.togglePlayPause()
                            } label: {
                                Image(systemName: engine.isPlaying ? "pause.fill" : "play.fill")
                                    .foregroundStyle(.white)
                            }
                            .buttonStyle(.plain)

                            Text(MediaFormatting.duration(Int(engine.currentTimeSec)))
                                .font(.caption.monospacedDigit())
                                .foregroundStyle(.white)

                            ProgressView(value: engine.durationSec > 0 ? min(1, engine.currentTimeSec / engine.durationSec) : 0)
                                .tint(.white)

                            #if os(macOS)
                            MacVideoScreenButton()
                            #endif
                            Text(MediaFormatting.duration(Int(engine.durationSec)))
                                .font(.caption.monospacedDigit())
                                .foregroundStyle(Color.theaterInkSecondary)
                        }
                        .padding(.horizontal, 20)
                        .padding(.bottom, 18)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)

                if canSplit {
                    sidePanel
                        .frame(width: 360)
                        .background(Color.theaterSidePane)
                        .transition(.move(edge: .trailing))
                }
            }
        }
        .background(Color.theaterCanvas)
        .overlay { ToastOverlay(message: store.toastMessage).allowsHitTesting(false) }
        .preferredColorScheme(.dark)
        .sensoryFeedback(.selection, trigger: hapticSwitchTrigger)
        .sheet(isPresented: $showCompactDrawer) {
            sidePanel
                .background(Color.theaterSidePane)
                .preferredColorScheme(.dark)
                .presentationDetents([.medium, .large])
                .presentationDragIndicator(.visible)
        }
        .task(id: session.id) {
            if let client = store.client {
                detail = try? await client.detail(card: session.asCard)
            }
        }
    }

    private func switchEpisode(delta: Int) {
        let nextIdx = session.currentEpisodeIndex + delta
        guard nextIdx >= 0 && nextIdx < session.episodes.count else { return }
        let target = session.episodes[nextIdx]
        hapticSwitchTrigger += 1
        Task {
            await store.playVideo(card: session.asCard, episodeIndex: target.index, episodeId: target.id)
        }
    }

    private var sidePanel: some View {
        VStack(alignment: .leading, spacing: 14) {
            Picker("", selection: $sideTab) {
                ForEach(SideTab.allCases) { tab in
                    Text(tab.rawValue).tag(tab)
                }
            }
            .pickerStyle(.segmented)
            .padding(.horizontal, 16)
            .padding(.top, 16)

            ScrollView {
                switch sideTab {
                case .episodes:
                    LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 8), count: 5), spacing: 8) {
                        ForEach(session.episodes) { ep in
                            let current = ep.index == session.currentEpisodeIndex
                            Button {
                                Task {
                                    await store.playVideo(card: session.asCard, episodeIndex: ep.index, episodeId: ep.id)
                                }
                            } label: {
                                Text("\(ep.index + 1)")
                                    .font(.subheadline.weight(current ? .bold : .medium).monospacedDigit())
                                    .foregroundStyle(current ? .white : Color.theaterInkPrimary)
                                    .frame(maxWidth: .infinity, minHeight: 40)
                                    .background(
                                        current ? Color(hex: AppleMode.hongguo.darkAccentHex) : Color.white.opacity(0.08),
                                        in: RoundedRectangle(cornerRadius: 8, style: .continuous)
                                    )
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .padding(.horizontal, 16)

                case .info:
                    VStack(alignment: .leading, spacing: 14) {
                        if let desc = detail?.description, !desc.isEmpty {
                            Text(desc)
                                .font(.subheadline)
                                .foregroundStyle(Color.theaterInkSecondary)
                        }

                        if let bookID = (detail?.card ?? session.asCard).fanqieOriginalBookID {
                            Button {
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
                                .background(Color.orange.opacity(0.2), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                                .foregroundStyle(.orange)
                            }
                            .buttonStyle(.plain)
                        }

                        if let related = detail?.related {
                            let sameWork = related.filter(\.isHongguoSameWork)
                            let recs = related.filter { !$0.isHongguoSameWork }

                            if !sameWork.isEmpty {
                                Text("同部剧 / 换季 (\(sameWork.count))")
                                    .font(.subheadline.weight(.semibold))
                                    .foregroundStyle(.white)
                                ForEach(sameWork, id: \.stableKey) { item in
                                    Button {
                                        Task { await store.openCardForPlayback(item) }
                                    } label: {
                                        HStack {
                                            AsyncCoverImage(url: item.cover, source: item.source, maxPixels: 180)
                                                .frame(width: 44, height: 60)
                                                .clipShape(RoundedRectangle(cornerRadius: 6, style: .continuous))
                                            VStack(alignment: .leading, spacing: 3) {
                                                Text(item.title)
                                                    .font(.subheadline.weight(.medium))
                                                    .foregroundStyle(.white)
                                                    .lineLimit(2)
                                                if !item.subtitle.isEmpty {
                                                    Text(item.subtitle)
                                                        .font(.caption)
                                                        .foregroundStyle(Color.theaterInkSecondary)
                                                        .lineLimit(1)
                                                }
                                            }
                                            Spacer()
                                        }
                                        .padding(8)
                                        .background(.white.opacity(0.06), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                                    }
                                    .buttonStyle(.plain)
                                }
                            }

                            if !recs.isEmpty {
                                DisclosureGroup("查看同类猜你喜欢 (\(recs.count))", isExpanded: $showRecommends) {
                                    VStack(spacing: 8) {
                                        ForEach(recs.prefix(12), id: \.stableKey) { item in
                                            Button {
                                                Task { await store.openCardForPlayback(item) }
                                            } label: {
                                                HStack {
                                                    Text(item.title)
                                                        .font(.caption)
                                                        .foregroundStyle(Color.theaterInkPrimary)
                                                        .lineLimit(1)
                                                    Spacer()
                                                }
                                                .padding(8)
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
                    }
                    .padding(.horizontal, 16)

                case .danmaku:
                    VStack(alignment: .leading, spacing: 14) {
                        Toggle("开启弹幕（默认关闭）", isOn: Binding(
                            get: { store.preferences.danmaku.enabled },
                            set: { store.preferences.danmaku.enabled = $0 }
                        ))
                        .foregroundStyle(.white)

                        Text("弹幕采用单层 Canvas 零分配绘制，关闭时 0% GPU 开销。")
                            .font(.caption)
                            .foregroundStyle(Color.theaterInkSecondary)
                    }
                    .padding(.horizontal, 16)
                }
            }
            .padding(.bottom, 16)
        }
    }
}
