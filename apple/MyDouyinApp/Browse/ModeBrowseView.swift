import MyDouyinKit
import SwiftUI

public struct ModeBrowseView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme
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
    }

    private var isCompactLayout: Bool {
        #if os(iOS)
        return horizontalSizeClass == .compact
        #else
        return false
        #endif
    }

    @State private var authorWindow = YouTubeWindow()
    @State private var visibleAuthors: Set<String> = []
    @State private var visibleSheetAuthors: Set<String> = []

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

    private var effectiveFeed: CoreFeedPage? {
        store.feedByModeChannel[effectiveFeedKey] ?? store.feedPreviews[effectiveFeedKey]
    }

    private var effectiveIsLoading: Bool {
        store.loadingFeedKeys.contains(effectiveFeedKey)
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

    private var currentFeed: CoreFeedPage? {
        store.feedByModeChannel[feedKey] ?? store.feedPreviews[feedKey]
    }

    private var isLoading: Bool {
        store.loadingFeedKeys.contains(feedKey)
    }

    private func cardGrid(_ items: [CoreMediaCard]) -> some View {
        LazyVGrid(columns: MediaCardView.gridColumns(for: mode), spacing: 20) {
            ForEach(items, id: \.stableKey) { card in
                MediaCardView(
                    card: card,
                    onSelect: { store.didBrowse(effectiveFeedKey); onOpenDetail(card) },
                    onPlayDirect: {
                        store.didBrowse(effectiveFeedKey)
                        Task { await store.openCardForPlayback(card) }
                    },
                    onOpenNewWindow: onOpenNewWindow.map { handler in { store.didBrowse(effectiveFeedKey); handler(card) } }
                )
                .id(card.stableKey)
            }
        }
    }

    private func selectSubscription(_ id: String) {
        store.selectSubscription(id)
    }

    private func refresh() async {
        if store.browseErrors[effectiveFeedKey] != nil || store.client == nil { await store.checkConnection() }
        if channels.isEmpty {
            await store.ensureChannelsLoaded(for: mode)
        } else {
            await store.enterFeed(mode: mode, channel: effectiveChannelID, keepFilters: true)?.value
        }
    }

    public var body: some View {
        VStack(spacing: 0) {
            if !channels.isEmpty {
                channelBar
                Divider()
            }
            if !isYouTubeSubscriptions, let filters = store.filterGroupsByFeed[feedKey], !filters.isEmpty,
               !(mode == .fanqie && activeChannelID == "category" && store.activeFiltersByFeed[feedKey]?["category"] == nil) {
                filterBar(filters).id(feedKey)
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
                        withAnimation(.easeInOut(duration: 0.2)) {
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
                               channel: "category-warmup", revision: store.recommendationRevision[mode], epoch: store.accountEpoch)) {
            if mode == .hongguo { await store.prepareDramaCategories() }
        }
        .task(id: BrowseTaskID(mode: mode, client: store.client.map(ObjectIdentifier.init),
                               revision: store.recommendationRevision[mode], epoch: store.accountEpoch)) {
            await store.ensureChannelsLoaded(for: mode)
            if isYouTubeSubscriptions && !selectedYouTubeChannelID.isEmpty {
                await store.ensureFeedLoaded(mode: mode, channel: effectiveChannelID)
            }
        }
        .onChange(of: visibleAuthors) { _, ids in
            guard isYouTubeSubscriptions, !showAllYouTubeChannelsSheet else { return }
            let authors = isCompactLayout ? Array(subscribedYouTubeChannels.prefix(24)) : filteredYouTubeChannels
            authorWindow.update(store, key: "rail", items: authors, visible: ids, authors: true)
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
        let viewID = FeedViewID(key: fKey, visit: store.feedVisits[fKey])
        ScrollView {
            VStack(alignment: .leading, spacing: 24) {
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
                                    .id(shelf).id(shelf.id)
                            } else if visibleShelves.count == 1 && page.items.isEmpty {
                                Text(shelf.title).font(.title3.weight(.semibold))
                                cardGrid(shelf.items).scrollTargetLayout()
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
                        cardGrid(page.items)
                            .scrollTargetLayout()
                            .overlay(alignment: .bottom) {
                                if page.hasMore, !page.nextCursor.isEmpty, store.loadMoreErrors[fKey] == nil {
                                    PageBoundary {
                                        guard store.feedByModeChannel[fKey]?.nextCursor == page.nextCursor else { return }
                                        await store.loadMoreFeed(mode: mode, channel: channelID, automatic: true)
                                    }
                                    .frame(height: 160)
                                    // Keep the same marker once the sliding feed reaches its item cap.
                                    .id(page.items.count)
                                }
                            }

                        if loading || store.loadMoreErrors[fKey] != nil {
                            HStack(spacing: 12) {
                                Spacer()
                                if loading {
                                    ProgressView()
                                    Text(store.feedPreviews[fKey] == nil ? "正在加载更多…" : "正在更新内容…")
                                        .font(.footnote)
                                        .foregroundStyle(.secondary)
                                } else if let loadErr = store.loadMoreErrors[fKey] {
                                    Text(loadErr)
                                        .font(.footnote)
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                    Button("重试加载") {
                                        Task { await store.loadMoreFeed(mode: mode, channel: channelID, retry: true) }
                                    }
                                    .buttonStyle(.bordered)
                                    .clipShape(Capsule())
                                }
                                Spacer()
                            }
                            .padding(.vertical, 12)
                        }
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
                        ContentUnavailableView(
                            "暂无内容",
                            systemImage: mode.sfSymbol,
                            description: Text("下拉或点击刷新重新获取 \(mode.displayName) 内容")
                        )
                        .padding(.top, 60)
                    }
                } else if let message = store.browseErrors[fKey] {
                    ContentUnavailableView {
                        Label("加载失败", systemImage: "exclamationmark.circle")
                    } description: { Text(message) } actions: {
                        Button("重新加载") { Task { await refresh() } }
                            .buttonStyle(.borderedProminent)
                    }
                } else if loading {
                    VStack(spacing: 12) {
                        ProgressView()
                        Text("正在加载 \(mode.displayName)…")
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.top, 90)
                } else {
                    ContentUnavailableView(
                        mode.displayName,
                        systemImage: mode.sfSymbol,
                        description: Text("正在准备频道列表…")
                    )
                    .padding(.top, 80)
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
                let rows = page.shelves.filter { visible.contains($0.id) }.flatMap { $0.items.prefix(6) }
                store.prepareVisibleCards(rows, visible: Set(rows.map(\.stableKey)), mode: mode)
            } else {
                let fill = store.prepareVisibleCards(page.items.isEmpty ? page.shelves.first?.items ?? [] : page.items,
                                                     visible: visible, mode: mode, pageKey: fKey)
                if fill && page.hasMore {
                    store.prepareContinuation(mode: mode, channel: channelID, cursor: page.nextCursor,
                                              visible: visible, fillingWindow: true)
                }
            }
        }) { visible in
            guard !mode.usesScreenWindow, let page, page.hasMore else { return }
            store.prepareContinuation(mode: mode, channel: channelID, cursor: page.nextCursor, visible: visible)
        }
        .onScrollPhaseChange { _, phase in
            if phase == .interacting || phase == .tracking { store.didBrowse(fKey) }
        }
        .id(viewID)
        .safeAreaInset(edge: .top) {
            if page != nil, let message = store.browseErrors[fKey] {
                HStack {
                    Text(store.feedPreviews[fKey] == nil ? message : "正在显示上次的内容。\(message)").font(.footnote)
                    Button("重试") { Task { await refresh() } }
                }.padding().adaptiveChrome(.regularMaterial)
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
            VStack(spacing: 0) {
                compactYouTubeChannelStrip
                Divider()
                standardFeedScroll(
                    page: effectiveFeed,
                    channelID: effectiveChannelID,
                    fKey: effectiveFeedKey,
                    loading: effectiveIsLoading,
                    excludeYouTubeChannelShelf: true
                )
            }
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
                    youtubeChannelRow(
                        title: "全部订阅",
                        avatarURL: "",
                        cardID: "all",
                        hasNew: false,
                        isLive: false,
                        isAll: true,
                        selected: selectedYouTubeChannelID.isEmpty
                    ) {
                        selectSubscription("")
                    }
                    ForEach(filteredYouTubeChannels, id: \.stableKey) { ch in
                        let isSelected = selectedYouTubeChannelID == ch.authorId
                        let hasNew = ch.extra["hasNew"]?.boolValue == true
                        let isLive = ch.isLive || ch.extra["isLive"]?.boolValue == true
                        youtubeChannelRow(
                            title: ch.title,
                            avatarURL: ch.cover,
                            cardID: ch.id,
                            hasNew: hasNew,
                            isLive: isLive,
                            isAll: false,
                            selected: isSelected
                        ) {
                            selectSubscription(ch.authorId)
                        }
                        .trackYouTube(ch.stableKey, in: $visibleAuthors)
                    }
                }
                .padding(.horizontal, 8)
                .padding(.vertical, 8)
            }
        }
        .background(Color.appCanvasPrimary)
    }

    private func youtubeChannelRow(
        title: String,
        avatarURL: String,
        cardID: String,
        hasNew: Bool,
        isLive: Bool,
        isAll: Bool,
        selected: Bool,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            HStack(spacing: 10) {
                if isAll {
                    ZStack {
                        Circle()
                            .fill(Color.accentColor.opacity(selected ? 0.24 : 0.14))
                        Image(systemName: "rectangle.stack.fill")
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(Color.accentColor)
                    }
                    .frame(width: 28, height: 28)
                } else {
                    AsyncCoverImage(
                        url: avatarURL,
                        source: AppleMode.youtube.rawValue,
                        mediaID: cardID,
                        maxPixels: 96,
                        alignment: .center
                    )
                    .frame(width: 28, height: 28)
                    .clipShape(Circle())
                }
                Text(title)
                    .font(.subheadline.weight(selected ? .semibold : .regular))
                    .foregroundStyle(.primary)
                    .lineLimit(1)
                Spacer(minLength: 4)
                if isLive || hasNew {
                    Circle()
                        .fill(isLive ? Color.red : Color.accentColor)
                        .frame(width: 6, height: 6)
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 7)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                selected ? Color.accentColor.opacity(0.16) : Color.clear,
                in: RoundedRectangle(cornerRadius: 8)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private var compactYouTubeChannelStrip: some View {
        HStack(spacing: 0) {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 12) {
                    compactChannelAvatar(
                        title: "全部",
                        avatarURL: "",
                        cardID: "all",
                        hasNew: false,
                        isLive: false,
                        isAll: true,
                        selected: selectedYouTubeChannelID.isEmpty
                    ) {
                        selectSubscription("")
                    }
                    ForEach(subscribedYouTubeChannels.prefix(24), id: \.stableKey) { ch in
                        compactChannelAvatar(
                            title: ch.title,
                            avatarURL: ch.cover,
                            cardID: ch.id,
                            hasNew: ch.extra["hasNew"]?.boolValue == true,
                            isLive: ch.isLive || ch.extra["isLive"]?.boolValue == true,
                            isAll: false,
                            selected: selectedYouTubeChannelID == ch.authorId
                        ) {
                            selectSubscription(ch.authorId)
                        }
                        .trackYouTube(ch.stableKey, in: $visibleAuthors)
                    }
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 10)
            }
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
            }
            .buttonStyle(.plain)
            .accessibilityLabel("查看全部订阅频道")
        }
        .background(Color.appCanvasPrimary)
    }

    private func compactChannelAvatar(
        title: String,
        avatarURL: String,
        cardID: String,
        hasNew: Bool,
        isLive: Bool,
        isAll: Bool,
        selected: Bool,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            VStack(spacing: 5) {
                ZStack(alignment: .bottomTrailing) {
                    Group {
                        if isAll {
                            ZStack {
                                Circle().fill(Color.accentColor.opacity(0.16))
                                Image(systemName: "rectangle.stack.fill")
                                    .font(.subheadline)
                                    .foregroundStyle(Color.accentColor)
                            }
                        } else {
                            AsyncCoverImage(
                                url: avatarURL,
                                source: AppleMode.youtube.rawValue,
                                mediaID: cardID,
                                maxPixels: 120,
                                alignment: .center
                            )
                            .clipShape(Circle())
                        }
                    }
                    .frame(width: 44, height: 44)
                    .overlay {
                        Circle()
                            .stroke(selected ? Color.accentColor : Color.clear, lineWidth: 2)
                    }
                    if isLive || hasNew {
                        Circle()
                            .fill(isLive ? Color.red : Color.accentColor)
                            .frame(width: 10, height: 10)
                            .overlay(Circle().stroke(Color.appCanvasPrimary, lineWidth: 1.5))
                    }
                }
                Text(title)
                    .font(.caption2.weight(selected ? .semibold : .regular))
                    .foregroundStyle(selected ? Color.accentColor : .primary)
                    .lineLimit(1)
                    .frame(width: 56)
            }
        }
        .buttonStyle(.plain)
    }

    private var youtubeChannelsSheet: some View {
        NavigationStack {
            List {
                Button {
                    selectSubscription("")
                    showAllYouTubeChannelsSheet = false
                } label: {
                    HStack(spacing: 12) {
                        Image(systemName: "rectangle.stack.fill")
                            .foregroundStyle(Color.accentColor)
                            .frame(width: 32, height: 32)
                        Text("全部订阅")
                            .fontWeight(selectedYouTubeChannelID.isEmpty ? .semibold : .regular)
                        Spacer()
                        if selectedYouTubeChannelID.isEmpty {
                            Image(systemName: "checkmark").foregroundStyle(Color.accentColor)
                        }
                    }
                }
                ForEach(filteredYouTubeChannels, id: \.stableKey) { ch in
                    let isSelected = selectedYouTubeChannelID == ch.authorId
                    let hasNew = ch.extra["hasNew"]?.boolValue == true
                    Button {
                        selectSubscription(ch.authorId)
                        showAllYouTubeChannelsSheet = false
                    } label: {
                        HStack(spacing: 12) {
                            AsyncCoverImage(
                                url: ch.cover,
                                source: ch.source,
                                mediaID: ch.id,
                                maxPixels: 96,
                                alignment: .center
                            )
                            .frame(width: 32, height: 32)
                            .clipShape(Circle())
                            Text(ch.title)
                                .foregroundStyle(.primary)
                                .lineLimit(1)
                            Spacer()
                            if hasNew {
                                Circle()
                                    .fill(Color.accentColor)
                                    .frame(width: 7, height: 7)
                            }
                            if isSelected {
                                Image(systemName: "checkmark").foregroundStyle(Color.accentColor)
                            }
                        }
                    }
                    .trackYouTube(ch.stableKey, in: $visibleSheetAuthors)
                }
            }
            .onChange(of: visibleSheetAuthors) { _, ids in
                authorWindow.update(store, key: "allAuthors", items: filteredYouTubeChannels, visible: ids, authors: true)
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
        HStack(spacing: 16) {
            AsyncCoverImage(
                url: drama.cover,
                source: drama.source,
                mediaID: drama.id,
                maxPixels: 320,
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
                    .lineLimit(1)
                if !drama.subtitle.isEmpty {
                    Text(drama.subtitle)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                }
                HStack(spacing: 10) {
                    Button {
                        store.didBrowse(effectiveFeedKey)
                        Task { await store.openCardForPlayback(drama) }
                    } label: {
                        Label("立即开刷", systemImage: "play.fill")
                    }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.small)

                    Button("查看详情") {
                        store.didBrowse(effectiveFeedKey)
                        onOpenDetail(drama)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                }
            }
            Spacer(minLength: 0)
        }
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
            .padding(.horizontal, 24)
            .padding(.vertical, 10)
        }
        .background(Color.appCanvasPrimary)
    }

    private func filterBar(_ groups: [CoreFilterGroup]) -> some View {
        let channel = activeChannelID
        let activeFilters = store.activeFiltersByFeed[feedKey] ?? [:]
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
            .padding(.horizontal, 24)
            .padding(.vertical, 8)
        }
        .background(Color.appCanvasPrimary)
    }
}
