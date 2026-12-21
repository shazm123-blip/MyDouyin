import MyDouyinKit
import SwiftUI

/// Home uses the local history, offline library and cover thumbnails.
public struct HubHomeView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme
    @Environment(\.colorSchemeContrast) private var contrast
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Environment(\.horizontalSizeClass) private var sizeClass

    public let scrollToTopTrigger: Int
    public let onSelectMode: (AppleMode) -> Void
    public let onOpenDetail: (CoreMediaCard) -> Void
    public let onOpenDownloads: () -> Void
    public let onOpenSettings: () -> Void

    public init(
        scrollToTopTrigger: Int = 0,
        onSelectMode: @escaping (AppleMode) -> Void,
        onOpenDetail: @escaping (CoreMediaCard) -> Void,
        onOpenDownloads: @escaping () -> Void,
        onOpenSettings: @escaping () -> Void
    ) {
        self.scrollToTopTrigger = scrollToTopTrigger
        self.onSelectMode = onSelectMode
        self.onOpenDetail = onOpenDetail
        self.onOpenDownloads = onOpenDownloads
        self.onOpenSettings = onOpenSettings
    }

    #if os(iOS)
    @State private var expanded = false
    @State private var spotlightBackdrop: (key: String, image: CGImage)?
    #endif

    // Playback reports can reorder the store while this screen is under a detail or player.
    // Freeze only this visit's ordering, keeping progress and explicit removals live.
    @State private var historyOrder: [String]?
    private var displayedHistory: [CoreMediaCard] {
        guard let historyOrder else { return store.history }
        let latest = Dictionary(store.history.map { ($0.stableKey, $0) }, uniquingKeysWith: { first, _ in first })
        return historyOrder.compactMap { latest[$0] }
    }

    private func keepHistoryOrder() {
        if historyOrder == nil && !store.history.isEmpty { historyOrder = store.history.map(\.stableKey) }
    }

    private func trackScroll(_ previous: ScrollPhase, _ phase: ScrollPhase) {
        if phase == .tracking || phase == .interacting { keepHistoryOrder() }
    }

    private func openDetail(_ card: CoreMediaCard) {
        keepHistoryOrder()
        onOpenDetail(card)
    }

    public var body: some View {
        Group {
            #if os(iOS)
            if sizeClass == .compact {
                phoneHome
            } else {
                wideHome
            }
            #else
            wideHome
            #endif
        }
        .onChange(of: store.accountEpoch) { _, _ in
            historyOrder = nil
        }
        #if os(iOS)
        .onChange(of: store.memoryPurgeGeneration) { _, _ in
            spotlightBackdrop = nil
        }
        #endif
    }

    #if os(iOS)
    private var phoneHome: some View {
        let history = displayedHistory
        return ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 26) {
                if let first = history.first {
                    spotlight(first)
                        .id(first.stableKey)
                }
                VStack(alignment: .leading, spacing: 14) {
                    Text("浏览").font(.title2.bold())
                    let columns = dynamicTypeSize.isAccessibilitySize ? 2 : 5
                    LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 4), count: columns), spacing: 12) {
                        ForEach(AppleMode.allCases) { mode in
                            Button { onSelectMode(mode) } label: {
                                VStack(spacing: 8) {
                                    Image(systemName: mode.sfSymbol)
                                        .font(.title2)
                                        .foregroundStyle(mode.accentColor(for: scheme))
                                        .frame(minWidth: 50, minHeight: 50)
                                        .background(mode.accentColor(for: scheme).opacity(0.15), in: Circle())
                                    Text(mode.shortName)
                                        .font(.caption.weight(.medium))
                                        .lineLimit(1).minimumScaleFactor(0.75)
                                }
                                .frame(maxWidth: .infinity)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel(mode.displayName)
                        }
                    }
                }
                if history.count > 1 {
                    VStack(alignment: .leading, spacing: 14) {
                        HStack {
                            Text("最近打开").font(.title2.bold())
                            Spacer()
                            if history.count > 4 {
                                Button(expanded ? "收起" : "查看全部") { expanded.toggle() }
                                    .font(.subheadline)
                                    .frame(minHeight: PlatformMetrics.minTouchTarget)
                                    .contentShape(Rectangle())
                            }
                        }
                        ForEach(history.dropFirst().prefix(expanded ? history.count : 3), id: \.stableKey) { card in
                            recentRow(card)
                        }
                    }
                }
                if !store.offlineBooks.isEmpty || !store.downloads.isEmpty {
                    Button(action: onOpenDownloads) {
                        HStack {
                            Label("离线内容", systemImage: "arrow.down.circle")
                                .font(.headline)
                            Spacer()
                            Text("\(store.offlineBooks.count + store.downloads.count) 项")
                                .font(.subheadline).foregroundStyle(.secondary)
                            Image(systemName: "chevron.right").font(.caption.bold()).foregroundStyle(.tertiary)
                        }
                        .padding(.vertical, 16)
                        .contentShape(Rectangle())
                        .overlay(alignment: .top) { Rectangle().fill(Color.appHairline).frame(height: 0.5) }
                    }.buttonStyle(.plain)
                }
                if history.isEmpty {
                    AsyncLoadStateView(
                        state: .empty(title: "最近打开", systemImage: "clock", description: "观看、阅读或收听后，可以在这里继续。"),
                        topPadding: 0
                    ) {
                        Button("开始浏览") { onSelectMode(.bili) }
                            .buttonStyle(.borderedProminent)
                        Button("账号与同步") { onOpenSettings() }
                            .buttonStyle(.bordered)
                    }
                }
            }
            .padding(.horizontal, 18)
            .padding(.top, 12)
            .padding(.bottom, 32)
            .id("hub-phone-top")
        }
        .onScrollPhaseChange(trackScroll)
        .navigationTitle("首页")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { historyOrder = nil; await store.refreshHistory() }
        .onChange(of: scrollToTopTrigger) { _, _ in
            historyOrder = nil
            withAnimation(reduceMotion ? nil : .easeOut(duration: 0.22)) {
                proxy.scrollTo("hub-phone-top", anchor: .top)
            }
        }
        }
    }

    private func resume(_ card: CoreMediaCard) {
        keepHistoryOrder()
        Task { await store.openCardForPlayback(card, episodeIndex: max(0, card.episode - 1)) }
    }

    private func homeCover(
        _ card: CoreMediaCard,
        width: CGFloat,
        featured: Bool,
        onImageLoaded: ((CGImage) -> Void)? = nil
    ) -> some View {
        let ratio = (card.appleMode ?? .bili).defaultAspectRatio
        return Color.clear.aspectRatio(ratio, contentMode: .fit)
            .frame(width: width)
            .overlay {
                AsyncCoverImage(
                    url: card.cover,
                    source: card.source,
                    mediaID: card.id,
                    maxPixels: featured ? 520 : 256,
                    alignment: .top,
                    onImageLoaded: onImageLoaded
                )
            }
            .clipShape(RoundedRectangle(cornerRadius: featured ? 9 : 6))
            .overlay(RoundedRectangle(cornerRadius: featured ? 9 : 6).strokeBorder(.white.opacity(0.12), lineWidth: 0.5))
            .shadow(color: .black.opacity(featured ? 0.32 : 0.1), radius: featured ? 10 : 3, y: 4)
            .accessibilityHidden(true)
    }

    private func spotlight(_ card: CoreMediaCard) -> some View {
        let mode = card.appleMode ?? .bili
        let action = mode == .fanqie ? "继续阅读" : mode == .ximalaya ? "继续收听" : "继续播放"
        let icon = mode == .fanqie ? "book.fill" : mode == .ximalaya ? "headphones" : "play.fill"
        let layout = dynamicTypeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 14)) :
            AnyLayout(HStackLayout(alignment: .center, spacing: 16))
        let backdropCG = (spotlightBackdrop?.key == card.stableKey ? spotlightBackdrop?.image : nil)
            ?? ImagePipeline.shared.memoryCover(rawURL: card.cover, source: card.source, maxPixels: 520)
        return layout {
            Button { openDetail(card) } label: {
                homeCover(card, width: mode.defaultAspectRatio > 1 ? 120 : 98, featured: true) { loaded in
                    if spotlightBackdrop?.key != card.stableKey || spotlightBackdrop?.image !== loaded {
                        spotlightBackdrop = (card.stableKey, loaded)
                    }
                }
            }
            .accessibilityLabel("查看详情")
            VStack(alignment: .leading, spacing: 8) {
                Button { openDetail(card) } label: {
                    VStack(alignment: .leading, spacing: 6) {
                        Text(card.title)
                            .font(.title3.bold())
                            .lineLimit(dynamicTypeSize.isAccessibilitySize ? nil : 3)
                            .fixedSize(horizontal: false, vertical: true)
                        let meta = buildHeroMeta(card)
                        Text(meta.isEmpty ? mode.displayName : meta)
                            .font(.subheadline).foregroundStyle(.white.opacity(0.92))
                            .lineLimit(2)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .multilineTextAlignment(.leading)
                }
                if card.progressFraction > 0.01 {
                    ProgressView(value: card.progressFraction).tint(.white)
                }
                HStack(spacing: 0) {
                    Button { resume(card) } label: {
                        Label(action, systemImage: icon)
                            .font(.subheadline.bold())
                            .foregroundStyle(.black)
                            .padding(.horizontal, 14).padding(.vertical, 9)
                            .frame(minHeight: PlatformMetrics.minPillHeight)
                            .background(.white, in: Capsule())
                            .contentShape(Capsule())
                    }
                    Spacer(minLength: 0)
                    historyMenu(card)
                }
            }
        }
        .buttonStyle(.plain)
        .foregroundStyle(.white)
        .padding(18)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background {
            if reduceTransparency || contrast == .increased {
                Color.theaterChromeOpaque
            } else {
                ZStack {
                    mode.accentColor(for: .dark)
                    if let backdropCG {
                        Image(decorative: backdropCG, scale: 1.0)
                            .resizable()
                            .scaledToFill()
                            .scaleEffect(1.35)
                            .blur(radius: 30)
                    }
                    LinearGradient(colors: [.black.opacity(0.58), .black.opacity(0.84)], startPoint: .topLeading, endPoint: .bottomTrailing)
                }
            }
        }
        .clipShape(RoundedRectangle(cornerRadius: 22, style: .continuous))
        .overlay {
            if contrast == .increased {
                RoundedRectangle(cornerRadius: 22, style: .continuous)
                    .strokeBorder(Color.white.opacity(0.45), lineWidth: 1.0)
            }
        }
    }

    private func historyMenu(_ card: CoreMediaCard) -> some View {
        Menu {
            Button { openDetail(card) } label: { Label("查看详情", systemImage: "info.circle") }
            Button(role: .destructive) {
                Task { await store.removeHistoryItem(card) }
            } label: { Label("从历史记录移除", systemImage: "trash") }
        } label: {
            Image(systemName: "ellipsis").font(.headline).frame(width: 44, height: 44).contentShape(Rectangle())
        }
        .accessibilityLabel("更多操作")
    }

    private func recentRow(_ card: CoreMediaCard) -> some View {
        let mode = card.appleMode ?? .bili
        return HStack(spacing: 0) {
            Button { resume(card) } label: {
                HStack(spacing: 14) {
                    homeCover(card, width: mode.defaultAspectRatio > 1 ? 108 : mode == .ximalaya ? 72 : 58, featured: false)
                    VStack(alignment: .leading, spacing: 6) {
                        Text(card.title).font(.headline).lineLimit(2)
                        Text(buildHeroMeta(card)).font(.subheadline).foregroundStyle(.secondary).lineLimit(2)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .multilineTextAlignment(.leading)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            historyMenu(card).foregroundStyle(.secondary)
        }
    }
    #endif

    private var wideHome: some View {
        ScrollViewReader { proxy in
            ScrollView {
                VStack(alignment: .leading, spacing: 28) {
                if let hero = displayedHistory.first {
                    heroContinueCard(hero)
                } else {
                    welcomeCard
                }

                if displayedHistory.count > 1 {
                    VStack(alignment: .leading, spacing: 12) {
                        Text("继续观看与阅读")
                            .font(.title3.weight(.semibold))
                        PagedMediaGrid(
                            items: Array(displayedHistory.dropFirst().prefix(20)),
                            columns: MediaCardView.gridColumns(for: nil)
                        ) { card in
                            MediaCardView(
                                card: card,
                                aspectRatio: 16.0 / 9.0,
                                showModeBadge: true,
                                onSelect: { openDetail(card) },
                                onPlayDirect: {
                                    keepHistoryOrder()
                                    Task { await store.openCardForPlayback(card, episodeIndex: max(0, card.episode - 1)) }
                                },
                                onRemoveHistory: {
                                    Task { await store.removeHistoryItem(card) }
                                }
                            )
                        }
                        .onScrollPhaseChange(trackScroll)
                    }
                }

                // 5 Native Apple Platforms Grid (collapses to 1 column at accessibility text sizes)
                VStack(alignment: .leading, spacing: 12) {
                    Text("浏览平台")
                        .font(.title3.weight(.semibold))
                    let platformColumns = dynamicTypeSize.isAccessibilitySize
                        ? [GridItem(.flexible())]
                        : [GridItem(.adaptive(minimum: 156), spacing: 12, alignment: .top)]
                    LazyVGrid(columns: platformColumns, spacing: 12) {
                        ForEach(AppleMode.allCases) { mode in
                            platformEntryTile(mode)
                        }
                    }
                }

                // Offline Quick Access (shown only when offline books or downloads exist)
                if !store.offlineBooks.isEmpty || !store.downloads.isEmpty {
                    offlineSummarySection
                }
            }
            .padding(.horizontal, 24)
            .padding(.vertical, 20)
            .id("hub-wide-top")
        }
        .background(Color.appCanvasGrouped)
        .onScrollPhaseChange(trackScroll)
        .navigationTitle("首页")
        .onChange(of: scrollToTopTrigger) { _, _ in
            historyOrder = nil
            withAnimation(reduceMotion ? nil : .easeOut(duration: 0.22)) {
                proxy.scrollTo("hub-wide-top", anchor: .top)
            }
        }
        }
    }

    @ViewBuilder
    private func heroContinueCard(_ card: CoreMediaCard) -> some View {
        let mode = card.appleMode ?? .bili
        let actionLabel: String = switch mode {
        case .fanqie: "继续阅读"
        case .ximalaya: "继续收听"
        default: "继续播放"
        }

        let isWide = sizeClass == .regular && !dynamicTypeSize.isAccessibilitySize
        let buttonLayout = dynamicTypeSize.isAccessibilitySize
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: 10))
            : AnyLayout(HStackLayout(spacing: 12))

        ZStack(alignment: .leading) {
            VStack(alignment: .leading, spacing: 12) {
                HStack(spacing: 8) {
                    ModeBadgePill(mode: mode)
                    if card.episode > 0 && card.totalEpisodes > 1 {
                        Text(mode == .fanqie ? "第 \(card.episode) / \(card.totalEpisodes) 章" : "第 \(card.episode) / \(card.totalEpisodes) 集")
                            .font(.caption.weight(.medium).monospacedDigit())
                            .foregroundStyle(.secondary)
                    }
                }

                Text(card.title)
                    .font(.title.weight(.bold))
                    .lineLimit(dynamicTypeSize.isAccessibilitySize ? 3 : 2)
                    .frame(maxWidth: isWide ? 420 : .infinity, alignment: .leading)

                let subtitleLine = buildHeroMeta(card)
                if !subtitleLine.isEmpty {
                    Text(subtitleLine)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .monospacedDigit()
                        .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                }

                if card.progressFraction > 0.01 {
                    ProgressView(value: card.progressFraction)
                        .tint(mode.accentColor(for: scheme))
                        .frame(maxWidth: 320)
                }

                buttonLayout {
                    Button {
                        keepHistoryOrder()
                        Task { await store.openCardForPlayback(card, episodeIndex: max(0, card.episode - 1)) }
                    } label: {
                        Label(actionLabel, systemImage: mode == .fanqie ? "book.fill" : "play.fill")
                            .font(.subheadline.weight(.semibold))
                            .padding(.horizontal, 16)
                            .padding(.vertical, 10)
                            .frame(minHeight: 44)
                    }
                    .buttonStyle(.borderedProminent)
                    .clipShape(Capsule())

                    Button {
                        openDetail(card)
                    } label: {
                        Text(mode == .fanqie ? "书籍详情" : "详情 / 选集")
                            .font(.subheadline.weight(.medium))
                            .padding(.horizontal, 14)
                            .padding(.vertical, 10)
                            .frame(minHeight: 44)
                    }
                    .buttonStyle(.bordered)
                    .clipShape(Capsule())
                }
                .padding(.top, 4)
            }
            .padding(24)
            .frame(maxWidth: .infinity, minHeight: 220, alignment: .leading)
        }
        .background {
            ZStack {
                Color.appSurfaceCard
                if isWide {
                    GeometryReader { geo in
                        HStack(spacing: 0) {
                            Spacer(minLength: 0)
                            AsyncCoverImage(url: card.cover, source: card.source, mediaID: card.id, maxPixels: 640, alignment: .top)
                                .aspectRatio(mode.defaultAspectRatio, contentMode: .fill)
                                .frame(width: geo.size.width * 0.54, height: geo.size.height)
                                .clipped()
                                .mask(
                                    LinearGradient(
                                        stops: [
                                            .init(color: .clear, location: 0),
                                            .init(color: .black.opacity(0.75), location: 0.22),
                                            .init(color: .black, location: 0.45),
                                        ],
                                        startPoint: .leading,
                                        endPoint: .trailing
                                    )
                                )
                        }
                    }
                }
            }
        }
        .clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 20, style: .continuous)
                .strokeBorder(Color.appHairline, lineWidth: 0.5)
        )
    }

    private var welcomeCard: some View {
        let buttonLayout = dynamicTypeSize.isAccessibilitySize
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: 10))
            : AnyLayout(HStackLayout(spacing: 12))

        return VStack(alignment: .leading, spacing: 14) {
            HStack(alignment: .top, spacing: 12) {
                Image(systemName: "books.vertical.fill")
                    .font(.title2)
                    .foregroundStyle(Color.accentColor)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 4) {
                    Text("从这里开始")
                        .font(.title3.weight(.bold))
                    Text("看过的视频、读过的书和收听进度会显示在这里。")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                }
            }

            buttonLayout {
                Button {
                    onSelectMode(.bili)
                } label: {
                    Label("立即浏览", systemImage: "play.circle.fill")
                        .frame(minHeight: PlatformMetrics.minPillHeight)
                }
                .buttonStyle(.borderedProminent)
                .clipShape(Capsule())

                Button {
                    onOpenSettings()
                } label: {
                    Label("账号与同步", systemImage: "person.crop.circle")
                        .frame(minHeight: PlatformMetrics.minPillHeight)
                }
                .buttonStyle(.bordered)
                .clipShape(Capsule())
            }
        }
        .padding(22)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.appSurfaceCard, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 18, style: .continuous)
                .strokeBorder(Color.appHairline, lineWidth: 0.5)
        )
    }

    private func platformEntryTile(_ mode: AppleMode) -> some View {
        let signedIn = store.authStatus.modes[mode.rawValue]?.signedIn ?? false
        return Button {
            onSelectMode(mode)
        } label: {
            HStack(spacing: 12) {
                Image(systemName: mode.sfSymbol)
                    .font(.title3.weight(.semibold))
                    .foregroundStyle(mode.accentColor(for: scheme))
                    .frame(width: 38, height: 38)
                    .background(mode.accentColor(for: scheme).opacity(0.14), in: RoundedRectangle(cornerRadius: 10, style: .continuous))

                VStack(alignment: .leading, spacing: 2) {
                    Text(mode.displayName)
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(.primary)
                    HStack(spacing: 4) {
                        Text(mode.categoryLabel)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        if signedIn {
                            Label("已登录", systemImage: "checkmark.circle.fill")
                                .labelStyle(.iconOnly)
                                .font(.caption2)
                                .foregroundStyle(Color.semanticSuccess(for: scheme))
                        }
                    }
                }
                Spacer(minLength: 0)
            }
            .padding(14)
            .background(Color.appSurfaceCard, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 14, style: .continuous)
                    .strokeBorder(Color.appHairline, lineWidth: 0.5)
            )
        }
        .buttonStyle(.plain)
        #if os(iOS)
        .hoverEffect(.highlight)
        #endif
    }

    private var offlineSummarySection: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text("我的离线缓存")
                    .font(.title3.weight(.semibold))
                Spacer()
                Button("管理全部") { onOpenDownloads() }
                    .font(.subheadline)
                    .frame(minHeight: 44)
                    .contentShape(Rectangle())
            }
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 260), spacing: 12)], spacing: 12) {
                ForEach(store.offlineBooks.prefix(8)) { book in
                    Button {
                        let resolvedCover = book.resolvedCoverURL(client: store.client)
                        let card = CoreMediaCard(source: AppleMode.fanqie.rawValue, id: book.bookId, title: book.bookTitle, author: book.author, cover: resolvedCover)
                        keepHistoryOrder()
                        Task { await store.openCardForPlayback(card) }
                    } label: {
                        HStack(spacing: 10) {
                            AsyncCoverImage(url: book.resolvedCoverURL(client: store.client), source: AppleMode.fanqie.rawValue, mediaID: book.bookId, maxPixels: 256)
                                .frame(width: 44, height: 60)
                                .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                            VStack(alignment: .leading, spacing: 3) {
                                Text(book.bookTitle)
                                    .font(.subheadline.weight(.medium))
                                    .lineLimit(1)
                                Text("已缓存 \(book.cachedChapterCount) 章 · \(MediaFormatting.byteCount(book.sizeBytes))")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                    .monospacedDigit()
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(10)
                        .background(Color.appSurfaceCard, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                        .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(Color.appHairline, lineWidth: 0.5))
                    }
                    .buttonStyle(.plain)
                }

                ForEach(store.downloads.filter { $0.phase == .completed }.prefix(8)) { item in
                    Button {
                        let card = CoreMediaCard(source: item.source, id: item.mediaId, title: item.title, subtitle: item.subtitle, author: item.author, cover: item.cover)
                        keepHistoryOrder()
                        Task { await store.openCardForPlayback(card, episodeIndex: item.episodeIndex, episodeId: item.episodeId) }
                    } label: {
                        HStack(spacing: 10) {
                            AsyncCoverImage(url: item.cover, source: item.source, mediaID: item.mediaId, maxPixels: 256)
                                .frame(width: 72, height: 48)
                                .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                            VStack(alignment: .leading, spacing: 3) {
                                Text(item.title)
                                    .font(.subheadline.weight(.medium))
                                    .lineLimit(1)
                                Text("\(item.quality.isEmpty ? "离线视频" : item.quality) · \(MediaFormatting.byteCount(item.bytesDone))")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                    .monospacedDigit()
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(10)
                        .background(Color.appSurfaceCard, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                        .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(Color.appHairline, lineWidth: 0.5))
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    private func buildHeroMeta(_ card: CoreMediaCard) -> String {
        var parts: [String] = []
        if !card.author.isEmpty { parts.append(card.author) }
        if card.progressSec > 0 && card.durationSec > 0 {
            let progressLabel = card.appleMode == .ximalaya ? "已听" : "已看"
            parts.append("\(progressLabel) \(MediaFormatting.duration(card.progressSec)) / \(MediaFormatting.duration(card.durationSec))")
        } else if !card.subtitle.isEmpty {
            parts.append(card.subtitle)
        }
        return parts.joined(separator: " · ")
    }
}
