import MyDouyinKit
import SwiftUI

public struct ModeBrowseView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @ScaledMetric(relativeTo: .caption2) private var channelLabelWidth: CGFloat = 56
    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    #endif

    public let mode: AppleMode
    public let onOpenDetail: (CoreMediaCard) -> Void
    public var onOpenNewWindow: ((CoreMediaCard) -> Void)? = nil

    private var selectedYouTubeChannelID: String { store.subscriptionID }
    @State private var youtubeChannelFilterText: String = ""
    @State private var showYouTubeChannelSidebar: Bool = true
    @State private var showAllYouTubeChannelsSheet: Bool = false

    public init(
        mode: AppleMode,
        onOpenDetail: @escaping (CoreMediaCard) -> Void,
        onOpenNewWindow: ((CoreMediaCard) -> Void)? = nil
    ) {
        self.mode = mode
        self.onOpenDetail = onOpenDetail
        self.onOpenNewWindow = onOpenNewWindow
    }

    private struct FeedViewID: Hashable {
        let key: String
        let visit: UUID?
    }

    private struct BrowseTaskID: Equatable {
        let mode: AppleMode
        let client: ObjectIdentifier?
        var channel = ""
        var revision: UUID?
        var epoch: UUID?
        var feedReload: UInt64 = 0
    }

    private var isCompactLayout: Bool {
        #if os(iOS)
        return horizontalSizeClass == .compact
        #else
        return false
        #endif
    }

    @State private var authorWindow = YouTubeWindow()
    @State private var visibleAuthors = VisibilityBox()
    @State private var visibleSheetAuthors = VisibilityBox()

    private var isYouTubeSubscriptions: Bool {
        mode == .youtube && activeChannelID == "subs"
    }

    private var subscribedYouTubeChannels: [CoreMediaCard] {
        guard isYouTubeSubscriptions else { return [] }
        return currentFeed?
            .shelves.first(where: { $0.id == "yt_channels" })?.items ?? []
    }

    private var effectiveChannelID: String {
        if isYouTubeSubscriptions && !selectedYouTubeChannelID.isEmpty {
            return "author:\(selectedYouTubeChannelID)"
        }
        return activeChannelID
    }

    private var effectiveFeedKey: String {
        store.feedKey(mode: mode, channel: effectiveChannelID)
    }

    private var effectiveFeedState: FeedChannelState {
        store.feedState(for: effectiveFeedKey)
    }

    private var effectiveFeed: CoreFeedPage? {
        effectiveFeedState.displayPage
    }

    private var effectiveIsLoading: Bool {
        effectiveFeedState.isLoading
    }

    private var channels: [CoreChannelTab] {
        store.channelsByMode[mode] ?? []
    }

    private var activeChannelID: String {
        store.activeChannelByMode[mode] ?? channels.first?.id ?? ""
    }

    private var feedKey: String {
        store.feedKey(mode: mode, channel: activeChannelID)
    }

    private var currentFeedState: FeedChannelState {
        store.feedState(for: feedKey)
    }

    private var currentFeed: CoreFeedPage? {
        currentFeedState.displayPage
    }

    private var isLoading: Bool {
        currentFeedState.isLoading
    }

    private func cardGrid(
        _ items: [CoreMediaCard],
        isScrollTargetLayout: Bool = false,
        hasBoundary: Bool = false,
        boundaryID: AnyHashable? = nil,
        onReachBoundary: (@MainActor () async -> Void)? = nil
    ) -> some View {
        PagedMediaGrid(
            items: items,
            columns: MediaCardView.gridColumns(for: mode),
            isScrollTargetLayout: isScrollTargetLayout,
            hasBoundary: hasBoundary,
            boundaryID: boundaryID,
            onReachBoundary: onReachBoundary
        ) { card in
            MediaCardView(
                card: card,
                onSelect: { store.didBrowse(effectiveFeedKey); onOpenDetail(card) },
                onPlayDirect: {
                    store.didBrowse(effectiveFeedKey)
                    Task { await store.openCardForPlayback(card) }
                },
                onOpenNewWindow: onOpenNewWindow.map { handler in { store.didBrowse(effectiveFeedKey); handler(card) } }
            )
        }
    }

    private func selectSubscription(_ id: String) {
        store.selectSubscription(id)
    }

    private func refresh() async {
        if effectiveFeedState.browseError != nil || store.client == nil { await store.checkConnection() }
        if channels.isEmpty {
            await store.ensureChannelsLoaded(for: mode)
        } else {
            await store.enterFeed(mode: mode, channel: effectiveChannelID, keepFilters: true, forceRefresh: true)?.value
        }
    }

    public var body: some View {
        let showFilterBar = !isYouTubeSubscriptions && !currentFeedState.filterGroups.isEmpty &&
            !(mode == .fanqie && activeChannelID == "category" && currentFeedState.filters["category"] == nil)
        let showCompactYTStrip = isYouTubeSubscriptions && !subscribedYouTubeChannels.isEmpty && isCompactLayout
        VStack(spacing: 0) {
            if !channels.isEmpty || showFilterBar || showCompactYTStrip {
                VStack(spacing: 0) {
                    if !channels.isEmpty {
                        channelBar
                    }
                    if showFilterBar {
                        filterBar(currentFeedState.filterGroups).id(feedKey)
                    }
                    if showCompactYTStrip {
                        compactYouTubeChannelStrip
                    }
                }
                .adaptiveChrome(.bar, opaque: .appCanvasPrimary, in: Rectangle())
                Divider()
            }

            if isYouTubeSubscriptions && !subscribedYouTubeChannels.isEmpty {
                youtubeSubscriptionsBody
            } else {
                standardFeedScroll(
                    page: currentFeed,
                    channelID: activeChannelID,
                    fKey: feedKey,
                    loading: isLoading
                )
            }
        }
        .background(Color.appCanvasPrimary)
        .navigationTitle(mode.displayName)
        .toolbar {
            ToolbarItemGroup(placement: .automatic) {
                if isYouTubeSubscriptions && !subscribedYouTubeChannels.isEmpty && !isCompactLayout {
                    Button {
                        withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.2)) {
                            showYouTubeChannelSidebar.toggle()
                        }
                    } label: {
                        Label(
                            showYouTubeChannelSidebar ? "隐藏订阅频道" : "显示订阅频道",
                            systemImage: "sidebar.left"
                        )
                    }
                    .help("显示或隐藏订阅频道栏")
                }
                Button {
                    Task { await refresh() }
                } label: {
                    Label("刷新", systemImage: "arrow.clockwise")
                }
            }
        }
        .task(id: BrowseTaskID(mode: mode, client: store.client.map(ObjectIdentifier.init),
                               channel: "category-warmup", revision: store.recommendationRevision[mode], epoch: store.accountEpoch, feedReload: store.feedReloadGeneration)) {
            if mode == .hongguo { await store.prepareDramaCategories() }
        }
        .task(id: BrowseTaskID(mode: mode, client: store.client.map(ObjectIdentifier.init),
                               revision: store.recommendationRevision[mode], epoch: store.accountEpoch, feedReload: store.feedReloadGeneration)) {
            await store.ensureChannelsLoaded(for: mode)
            if isYouTubeSubscriptions && !selectedYouTubeChannelID.isEmpty {
                await store.ensureFeedLoaded(mode: mode, channel: effectiveChannelID)
            }
        }
        .onDisappear {
            authorWindow.reset()
            if mode.usesScreenWindow { store.leaveCatalogWindow() }
        }
        .sheet(isPresented: $showAllYouTubeChannelsSheet) {
            youtubeChannelsSheet
        }
    }

    private func positionIDs(_ page: CoreFeedPage?) -> [String] {
        guard let page, !page.positionKey.isEmpty else { return [] }
        if page.shelves.count > 1 { return page.shelves.map(\.id) }
        return (page.items.isEmpty ? page.shelves.first?.items ?? [] : page.items).map(\.stableKey)
    }

    @ViewBuilder
    private func standardFeedScroll(
        page: CoreFeedPage?,
        channelID: String,
        fKey: String,
        loading: Bool,
        excludeYouTubeChannelShelf: Bool = false
    ) -> some View {
        let feedState = store.feedState(for: fKey)
        let viewID = FeedViewID(key: fKey, visit: feedState.visit)
        let dramaHome = mode == .hongguo && (channelID == "recommend" || channelID == "discover")
        let restoredWindow = (dramaHome || page?.needsCursor == true)
            && feedState.preview?.warmFresh == true && feedState.page == nil
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 24) {
                if let page {
                    let visibleShelves = excludeYouTubeChannelShelf
                        ? page.shelves.filter { $0.id != "yt_channels" }
                        : page.shelves

                    if mode == .hongguo && channelID == "recommend", let firstDrama = page.items.first {
                        hongguoSwipeBanner(firstDrama, queueCount: page.items.count, hasMore: page.hasMore)
                    }

                    if !visibleShelves.isEmpty {
                        ForEach(visibleShelves) { shelf in
                            if mode == .youtube && channelID == "library" {
                                YouTubeLibraryGrid(shelf: shelf, onOpen: onOpenDetail, onWindow: onOpenNewWindow)
                                    .id(shelf.id)
                            } else if visibleShelves.count == 1 && page.items.isEmpty {
                                Text(shelf.title).font(.title3.weight(.semibold))
                                cardGrid(shelf.items, isScrollTargetLayout: true)
                            } else {
                                // A video can appear in several groups. Restore by shelf, not by video.
                                VStack(alignment: .leading, spacing: 12) {
                                    Text(shelf.title).font(.title3.weight(.semibold))
                                    cardGrid(shelf.items)
                                }
                                .id(shelf.id)
                            }
                        }
                    }

                    if !page.items.isEmpty {
                        let canTriggerBoundary = !loading && feedState.loadMoreError == nil && feedState.browseError == nil &&
                            !feedState.pausedForDuplicates &&
                            ((page.hasMore && !page.nextCursor.isEmpty) || (restoredWindow && page.needsCursor))
                        cardGrid(
                            page.items,
                            isScrollTargetLayout: true,
                            hasBoundary: canTriggerBoundary,
                            boundaryID: AnyHashable(page.nextCursor)
                        ) {
                            store.reachFeedTail(mode: mode, channel: channelID, cursor: page.nextCursor)
                        }

                        if !loading, feedState.pausedForDuplicates, feedState.loadMoreError == nil {
                            Text("暂时都是看过的内容，继续上滑查找新内容").font(.footnote).foregroundStyle(.secondary)
                        }
                        PaginationFooterView(
                            isLoading: loading,
                            loadingMessage: feedState.preview == nil ? "正在加载更多…" : "正在更新内容…",
                            errorMessage: feedState.loadMoreError,
                            retryTitle: "重试加载",
                            onRetry: {
                                Task { await store.loadMoreFeed(mode: mode, channel: channelID, retry: true) }
                            }
                        )
                    }

                    if mode == .fanqie, channelID == "category", page.items.isEmpty,
                       let group = page.filters.first(where: { $0.key == "category" }), !group.options.isEmpty {
                        LazyVGrid(columns: [GridItem(.adaptive(minimum: 118), spacing: 12)], spacing: 12) {
                            ForEach(group.options) { option in
                                Button {
                                    store.requestFeedFilter(mode: mode, channel: channelID, key: group.key, value: option.value)
                                } label: {
                                    Text(option.label).frame(maxWidth: .infinity, minHeight: 44)
                                }
                                .buttonStyle(.bordered)
                                .id(option.id)
                            }
                        }
                        .scrollTargetLayout()
                    } else if visibleShelves.isEmpty && page.items.isEmpty && !loading {
                        #if os(macOS)
                        let emptyHint = "刷新以重新获取 \(mode.displayName) 内容"
                        #else
                        let emptyHint = "下拉或轻点刷新重新获取 \(mode.displayName) 内容"
                        #endif
                        AsyncLoadStateView(.empty(title: "暂无内容", systemImage: mode.sfSymbol, description: emptyHint))
                    }
                } else if let message = feedState.browseError {
                    AsyncLoadStateView(.error(message: message, retryTitle: "重新加载")) {
                        Task { await refresh() }
                    }
                } else if loading {
                    AsyncLoadStateView(.loading("正在加载 \(mode.displayName)…"), topPadding: 90)
                } else {
                    AsyncLoadStateView(
                        .empty(title: mode.displayName, systemImage: mode.sfSymbol, description: "正在准备频道列表…"),
                        topPadding: 80
                    )
                }
            }
            .scrollTargetLayout(isEnabled: (page?.shelves.count ?? 0) > 1)
            .padding(.horizontal, isCompactLayout ? 16 : 24)
            .padding(.vertical, 20)
        }
        .restoringFeedPosition(key: page?.positionKey ?? "", ids: positionIDs(page), cursor: page?.nextCursor ?? "",
            restoreSaved: false, onWindow: { visible in
            guard let page, !(mode == .youtube && channelID == "library") else { return }
            if mode == .fanqie, channelID == "category", page.items.isEmpty {
                store.prepareBookDirectory(page, gender: "-1", visible: visible)
            } else if page.shelves.count > 1 {
                let allRows = page.shelves.flatMap { $0.items.prefix(6) }
                let visibleKeys = Set(page.shelves.filter { visible.contains($0.id) }.flatMap { $0.items.prefix(6).map(\.stableKey) })
                store.prepareVisibleCards(allRows, visible: visibleKeys, mode: mode, pageKey: fKey)
            } else {
                let fill = store.prepareVisibleCards(page.items.isEmpty ? page.shelves.first?.items ?? [] : page.items,
                                                     visible: visible, mode: mode, pageKey: fKey)
                if restoredWindow && page.needsCursor && page.items.suffix(6).contains(where: { visible.contains($0.stableKey) }) {
                    store.reachFeedTail(mode: mode, channel: channelID, cursor: "")
                } else if fill && page.hasMore {
                    store.prepareContinuation(mode: mode, channel: channelID, cursor: page.nextCursor,
                                              visible: visible, fillingWindow: true)
                }
            }
        }) { visible in
            guard !mode.usesScreenWindow, let page, page.hasMore else { return }
            store.prepareContinuation(mode: mode, channel: channelID, cursor: page.nextCursor, visible: visible)
        }
        .onScrollPhaseChange { _, phase, context in
            if phase == .interacting || phase == .tracking { store.didBrowse(fKey) }
            if phase == .idle, let page, page.hasMore || (restoredWindow && page.needsCursor),
               context.geometry.contentSize.height - context.geometry.visibleRect.maxY < 180 {
                store.reachFeedTail(mode: mode, channel: channelID, cursor: page.nextCursor, userScroll: true)
            }
        }
        .id(viewID)
        .safeAreaInset(edge: .top) {
            if page != nil, let message = feedState.browseError {
                HStack {
                    Text(feedState.preview == nil ? message : "正在显示上次的内容。\(message)").font(.footnote)
                    Spacer()
                    Button {
                        Task { await refresh() }
                    } label: {
                        Text("重试")
                            .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.bordered)
                }.padding(.horizontal).padding(.vertical, 8).adaptiveChrome(.regularMaterial)
            }
        }
        .refreshable {
            await refresh()
        }
    }

    /// Apple HIG adaptive YouTube subscriptions view:
    /// - macOS & iPadOS Regular: leading channel list pane (1pt thin divider, collapsible) + trailing adaptive video grid.
    /// - iPhone / Compact width: top horizontal avatar strip + "全部" full-list sheet (no narrow split panes).
    @ViewBuilder
    private var youtubeSubscriptionsBody: some View {
        let selectedChannel = subscribedYouTubeChannels.first(where: { $0.authorId == selectedYouTubeChannelID })
        if isCompactLayout {
            standardFeedScroll(
                page: effectiveFeed,
                channelID: effectiveChannelID,
                fKey: effectiveFeedKey,
                loading: effectiveIsLoading,
                excludeYouTubeChannelShelf: true
            )
        } else {
            HStack(spacing: 0) {
                if showYouTubeChannelSidebar {
                    wideYouTubeChannelList
                        .frame(width: 232)
                    Divider()
                }
                VStack(spacing: 0) {
                    if let selectedChannel {
                        HStack(spacing: 12) {
                            AsyncCoverImage(
                                url: selectedChannel.cover,
                                source: selectedChannel.source,
                                mediaID: selectedChannel.id,
                                maxPixels: 120,
                                alignment: .center
                            )
                            .frame(width: 32, height: 32)
                            .clipShape(Circle())
                            VStack(alignment: .leading, spacing: 2) {
                                Text(selectedChannel.title)
                                    .font(.headline)
                                    .lineLimit(1)
                                if !selectedChannel.subtitle.isEmpty {
                                    Text(selectedChannel.subtitle)
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                }
                            }
                            Spacer()
                            Button("全部订阅") {
                                selectSubscription("")
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.small)
                        }
                        .padding(.horizontal, 24)
                        .padding(.vertical, 10)
                        Divider()
                    }
                    standardFeedScroll(
                        page: effectiveFeed,
                        channelID: effectiveChannelID,
                        fKey: effectiveFeedKey,
                        loading: effectiveIsLoading,
                        excludeYouTubeChannelShelf: true
                    )
                }
            }
        }
    }

    private var filteredYouTubeChannels: [CoreMediaCard] {
        let q = youtubeChannelFilterText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !q.isEmpty else { return subscribedYouTubeChannels }
        return subscribedYouTubeChannels.filter { $0.title.localizedCaseInsensitiveContains(q) }
    }

    private var wideYouTubeChannelList: some View {
        VStack(spacing: 0) {
            HStack(spacing: 6) {
                Image(systemName: "magnifyingglass")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                TextField("筛选订阅频道", text: $youtubeChannelFilterText)
                    .textFieldStyle(.plain)
                    .font(.subheadline)
                if !youtubeChannelFilterText.isEmpty {
                    Button {
                        youtubeChannelFilterText = ""
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("清除筛选")
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 7)
            .background(Color.appSurfaceControl, in: RoundedRectangle(cornerRadius: 8))
            .padding(.horizontal, 12)
            .padding(.vertical, 10)

            Divider()

            ScrollView {
                LazyVStack(spacing: 2) {
                    subscriptionButton(nil)
                    ForEach(filteredYouTubeChannels, id: \.stableKey) { ch in
                        subscriptionButton(ch)
                            .trackYouTube(ch.stableKey, in: visibleAuthors) {
                                updateVisibleAuthors()
                            }
                    }
                }
                .padding(.horizontal, 8)
                .padding(.vertical, 8)
            }
        }
        .background(Color.appCanvasPrimary)
    }

    private enum SubscriptionLayout { case sidebar, compact, sheet }

    private func subscriptionButton(_ channel: CoreMediaCard?, layout: SubscriptionLayout = .sidebar) -> some View {
        let inSheet = layout == .sheet
        let status = YouTubeChannelStatus(channel: channel, selectedID: selectedYouTubeChannelID)
        let title = channel?.title ?? "全部订阅"
        let largeText = dynamicTypeSize.isAccessibilitySize
        return Button {
            selectSubscription(channel?.authorId ?? "")
            if inSheet { showAllYouTubeChannelsSheet = false }
        } label: {
            if layout == .compact {
                VStack(spacing: 5) {
                    channelAvatar(channel, size: 44)
                        .overlay {
                            if status.isSelected {
                                Circle().stroke(Color.accentColor, lineWidth: 2)
                            }
                        }
                        .overlay(alignment: .bottomTrailing) {
                            if !largeText { channelIndicators(status) }
                        }
                    if largeText { channelIndicators(status) }
                    Text(channel == nil ? "全部" : title)
                        .font(.caption2.weight(status.isSelected ? .semibold : .regular))
                        .foregroundStyle(status.isSelected ? Color.accentColor : .primary)
                        .lineLimit(largeText ? 2 : 1)
                        .frame(width: channelLabelWidth)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .contentShape(Rectangle())
            } else {
                HStack(spacing: 8) {
                    channelAvatar(channel, size: inSheet ? 32 : 28)
                    VStack(alignment: .leading, spacing: 3) {
                        Text(title)
                            .font(.subheadline.weight(status.isSelected ? .semibold : .regular))
                            .lineLimit(largeText ? nil : 1)
                            .fixedSize(horizontal: false, vertical: true)
                        if largeText { channelIndicators(status) }
                    }
                    Spacer(minLength: 0)
                    if !largeText { channelIndicators(status) }
                    if status.isSelected {
                        Image(systemName: "checkmark").foregroundStyle(Color.accentColor)
                    }
                }
                .padding(.horizontal, inSheet ? 0 : 10)
                .padding(.vertical, inSheet ? 0 : 7)
                .frame(maxWidth: .infinity, minHeight: PlatformMetrics.minTouchTarget, alignment: .leading)
                .background(
                    status.isSelected && !inSheet ? Color.accentColor.opacity(0.16) : Color.clear,
                    in: RoundedRectangle(cornerRadius: 8)
                )
                .contentShape(Rectangle())
            }
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text(title))
        .accessibilityValue(Text(status.accessibilityValue))
        .accessibilityAddTraits(status.isSelected ? .isSelected : [])
    }

    private func channelAvatar(_ channel: CoreMediaCard?, size: CGFloat) -> some View {
        Group {
            if let channel {
                AsyncCoverImage(
                    url: channel.cover,
                    source: AppleMode.youtube.rawValue,
                    mediaID: channel.id,
                    maxPixels: size == 44 ? 120 : 96,
                    alignment: .center
                )
            } else {
                ZStack {
                    Circle().fill(Color.accentColor.opacity(0.16))
                    Image(systemName: "rectangle.stack.fill")
                        .font(.system(size: size * 0.45))
                        .foregroundStyle(Color.accentColor)
                }
            }
        }
        .frame(width: size, height: size)
        .clipShape(Circle())
        .accessibilityHidden(true)
    }

    @ViewBuilder
    private func channelIndicators(_ status: YouTubeChannelStatus) -> some View {
        if status.isLive || status.hasNew {
            HStack(spacing: 3) {
                if status.isLive {
                    Image(systemName: "antenna.radiowaves.left.and.right")
                        .font(.caption.weight(.bold))
                        .foregroundStyle(Color.semanticError(for: scheme))
                }
                if status.hasNew {
                    Circle().fill(Color.accentColor).frame(width: 8, height: 8)
                }
            }
            .padding(3)
            .background(Color.appCanvasPrimary, in: Capsule())
            .accessibilityHidden(true)
        }
    }

    private var compactYouTubeChannelStrip: some View {
        HStack(alignment: .center, spacing: 0) {
            ScrollView(.horizontal, showsIndicators: false) {
                LazyHStack(alignment: .top, spacing: 12) {
                    subscriptionButton(nil, layout: .compact)
                    ForEach(subscribedYouTubeChannels.prefix(24), id: \.stableKey) { ch in
                        subscriptionButton(ch, layout: .compact)
                            .trackYouTube(ch.stableKey, in: visibleAuthors) {
                                updateVisibleAuthors()
                            }
                    }
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 10)
            }
            .fixedSize(horizontal: false, vertical: true)
            Button {
                showAllYouTubeChannelsSheet = true
            } label: {
                VStack(spacing: 4) {
                    Image(systemName: "chevron.right.circle")
                        .font(.title3)
                    Text("全部")
                        .font(.caption2)
                }
                .foregroundStyle(Color.accentColor)
                .padding(.horizontal, 12)
                .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("查看全部订阅频道")
        }
    }

    private func updateVisibleAuthors() {
        guard isYouTubeSubscriptions, !showAllYouTubeChannelsSheet else { return }
        let authors = isCompactLayout ? Array(subscribedYouTubeChannels.prefix(24)) : filteredYouTubeChannels
        authorWindow.update(store, key: "rail", items: authors, visible: visibleAuthors.ids, authors: true)
    }

    private var youtubeChannelsSheet: some View {
        NavigationStack {
            List {
                subscriptionButton(nil, layout: .sheet)
                ForEach(filteredYouTubeChannels, id: \.stableKey) { ch in
                    subscriptionButton(ch, layout: .sheet)
                        .trackYouTube(ch.stableKey, in: visibleSheetAuthors) {
                            authorWindow.update(store, key: "allAuthors", items: filteredYouTubeChannels, visible: visibleSheetAuthors.ids, authors: true)
                        }
                }
            }
            .searchable(text: $youtubeChannelFilterText, prompt: "搜索订阅频道")
            .navigationTitle("订阅频道")
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成") { showAllYouTubeChannelsSheet = false }
                }
            }
        }
    }

    private func hongguoSwipeBanner(_ drama: CoreMediaCard, queueCount: Int, hasMore: Bool) -> some View {
        let bannerLayout = dynamicTypeSize.isAccessibilitySize
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: 12))
            : AnyLayout(HStackLayout(alignment: .center, spacing: 16))
        return bannerLayout {
            AsyncCoverImage(
                url: drama.cover,
                source: drama.source,
                mediaID: drama.id,
                maxPixels: 256,
                alignment: .top
            )
            .frame(width: 72, height: 96)
            .clipShape(RoundedRectangle(cornerRadius: 10))

            VStack(alignment: .leading, spacing: 6) {
                Text("沉浸刷剧 · \(queueCount)\(hasMore ? "+" : "") 部连刷推荐")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(mode.accentColor(for: scheme))
                Text(drama.title)
                    .font(.headline)
                    .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                if !drama.subtitle.isEmpty {
                    Text(drama.subtitle)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                }
                WrappingActionLayout(horizontalSpacing: 10, verticalSpacing: 8) {
                    Button {
                        store.didBrowse(effectiveFeedKey)
                        Task { await store.openCardForPlayback(drama) }
                    } label: {
                        Label("立即开刷", systemImage: "play.fill")
                            .font(.subheadline.weight(.semibold))
                            .frame(minHeight: PlatformMetrics.minTouchTarget)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.borderedProminent)

                    Button {
                        store.didBrowse(effectiveFeedKey)
                        onOpenDetail(drama)
                    } label: {
                        Text("查看详情")
                            .font(.subheadline.weight(.medium))
                            .frame(minHeight: PlatformMetrics.minTouchTarget)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.bordered)
                }
            }
            if !dynamicTypeSize.isAccessibilitySize {
                Spacer(minLength: 0)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(14)
        .background(Color.appSurfaceControl, in: RoundedRectangle(cornerRadius: 14))
    }

    private var channelBar: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(channels) { ch in
                    let active = ch.id == activeChannelID
                    Button {
                        store.visitChannel(mode: mode, channelID: ch.id)
                    } label: {
                        Text(ch.title)
                            .font(.subheadline.weight(active ? .semibold : .regular))
                            .foregroundStyle(active ? mode.onAccentColor(for: scheme) : Color.primary)
                            .padding(.horizontal, 14)
                            .padding(.vertical, 8)
                            .frame(minHeight: PlatformMetrics.minPillHeight)
                            .contentShape(Capsule())
                            .background(
                                active ? mode.accentColor(for: scheme) : Color.appSurfaceControl,
                                in: Capsule()
                            )
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(active ? .isSelected : [])
                }
            }
            .padding(.horizontal, isCompactLayout ? 16 : 24)
            .padding(.vertical, 10)
        }
    }

    private func filterBar(_ groups: [CoreFilterGroup]) -> some View {
        let channel = activeChannelID
        let activeFilters = currentFeedState.filters
        return ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 10) {
                ForEach(groups) { group in
                    if !group.label.isEmpty {
                        Text(group.label)
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                    }
                    let currentValue = activeFilters[group.key] ?? group.options.first?.value ?? ""
                    ForEach(group.options) { opt in
                        let selected = opt.value == currentValue
                        Button {
                            store.requestFeedFilter(
                                mode: mode,
                                channel: channel,
                                key: group.key,
                                value: opt.value
                            )
                        } label: {
                            Text(opt.label)
                                .font(.caption.weight(selected ? .semibold : .regular))
                                .foregroundStyle(selected ? mode.onAccentColor(for: scheme) : Color.primary)
                                .padding(.horizontal, 11)
                                .padding(.vertical, 5)
                                .frame(minHeight: PlatformMetrics.minPillHeight)
                                .contentShape(Capsule())
                                .background(
                                    selected ? mode.accentColor(for: scheme) : Color.appSurfaceControl,
                                    in: Capsule()
                                )
                        }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(selected ? .isSelected : [])
                    }
                }
            }
            .padding(.horizontal, isCompactLayout ? 16 : 24)
            .padding(.vertical, 8)
        }
    }
}
