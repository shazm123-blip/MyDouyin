import MyDouyinKit
import SwiftUI

public struct ModeBrowseView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme

    public let mode: AppleMode
    public let onOpenDetail: (CoreMediaCard) -> Void
    public var onOpenNewWindow: ((CoreMediaCard) -> Void)? = nil

    public init(
        mode: AppleMode,
        onOpenDetail: @escaping (CoreMediaCard) -> Void,
        onOpenNewWindow: ((CoreMediaCard) -> Void)? = nil
    ) {
        self.mode = mode
        self.onOpenDetail = onOpenDetail
        self.onOpenNewWindow = onOpenNewWindow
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
        store.feedByModeChannel[feedKey]
    }

    private var isLoading: Bool {
        store.loadingFeedKeys.contains(feedKey)
    }

    private var minCardWidth: CGFloat {
        switch mode {
        case .bili, .youtube: 244
        case .hongguo, .fanqie: 128
        case .ximalaya: 148
        }
    }

    private func cardGrid(_ items: [CoreMediaCard]) -> some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: minCardWidth), spacing: 16, alignment: .top)], spacing: 20) {
            ForEach(items, id: \.stableKey) { card in
                MediaCardView(
                    card: card,
                    onSelect: { onOpenDetail(card) },
                    onPlayDirect: {
                        Task { await store.openCardForPlayback(card) }
                    },
                    onOpenNewWindow: onOpenNewWindow.map { handler in { handler(card) } }
                )
            }
        }
    }

    private func refresh() async {
        if store.browseErrors[feedKey] != nil || store.client == nil { await store.checkConnection() }
        if channels.isEmpty {
            await store.ensureChannelsLoaded(for: mode)
        } else {
            await store.ensureFeedLoaded(mode: mode, channel: activeChannelID, forceRefresh: true)
        }
    }

    public var body: some View {
        VStack(spacing: 0) {
            if !channels.isEmpty {
                channelBar
                Divider()
            }
            if let filters = currentFeed?.filters, !filters.isEmpty {
                filterBar(filters)
                Divider()
            }

            ScrollView {
                VStack(alignment: .leading, spacing: 24) {
                    if let page = currentFeed {
                        if !page.shelves.isEmpty {
                            ForEach(page.shelves) { shelf in
                                if page.shelves.count == 1 && page.items.isEmpty {
                                    Text(shelf.title).font(.title3.weight(.semibold))
                                    cardGrid(shelf.items)
                                } else {
                                    shelfSection(shelf)
                                }
                            }
                        }

                        if !page.items.isEmpty {
                            cardGrid(page.items)

                            if page.hasMore {
                                HStack {
                                    Spacer()
                                    if isLoading {
                                        ProgressView()
                                    } else {
                                        Button("加载更多") {
                                            Task { await store.loadMoreFeed(mode: mode, channel: activeChannelID) }
                                        }
                                        .buttonStyle(.bordered)
                                        .clipShape(Capsule())
                                    }
                                    Spacer()
                                }
                                .padding(.vertical, 12)
                            }
                        }

                        if page.shelves.isEmpty && page.items.isEmpty && !isLoading {
                            ContentUnavailableView(
                                "暂无内容",
                                systemImage: mode.sfSymbol,
                                description: Text("下拉或点击刷新重新获取 \(mode.displayName) 内容")
                            )
                            .padding(.top, 60)
                        }
                    } else if let message = store.browseErrors[feedKey] {
                        ContentUnavailableView {
                            Label("加载失败", systemImage: "exclamationmark.circle")
                        } description: { Text(message) } actions: {
                            Button("重新加载") { Task { await refresh() } }
                                .buttonStyle(.borderedProminent)
                        }
                    } else if isLoading {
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
                .padding(.horizontal, 24)
                .padding(.vertical, 20)
            }
            .safeAreaInset(edge: .top) {
                if currentFeed != nil, let message = store.browseErrors[feedKey] {
                    HStack {
                        Text(message).font(.footnote)
                        Button("重试") { Task { await refresh() } }
                    }.padding().background(.regularMaterial)
                }
            }
            .refreshable {
                await refresh()
            }
        }
        .background(Color.appCanvasPrimary)
        .navigationTitle(mode.displayName)
        .toolbar {
            ToolbarItem(placement: .automatic) {
                Button {
                    Task { await refresh() }
                } label: {
                    Label("刷新", systemImage: "arrow.clockwise")
                }
            }
        }
        .task(id: "\(mode.rawValue)-\(store.client != nil)") {
            await store.ensureChannelsLoaded(for: mode)
        }
    }

    private var channelBar: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(channels) { ch in
                    let active = ch.id == activeChannelID
                    Button {
                        Task { await store.selectChannel(mode: mode, channelID: ch.id) }
                    } label: {
                        Text(ch.title)
                            .font(.subheadline.weight(active ? .semibold : .regular))
                            .foregroundStyle(active ? mode.onAccentColor(for: scheme) : Color.primary)
                            .padding(.horizontal, 14)
                            .padding(.vertical, 8)
                            .frame(minHeight: 36)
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
                            Task {
                                await store.setFeedFilter(
                                    mode: mode,
                                    channel: activeChannelID,
                                    key: group.key,
                                    value: opt.value
                                )
                            }
                        } label: {
                            Text(opt.label)
                                .font(.caption.weight(selected ? .semibold : .regular))
                                .foregroundStyle(selected ? Color.white : Color.primary)
                                .padding(.horizontal, 11)
                                .padding(.vertical, 5)
                                .background(
                                    selected ? mode.accentColor(for: scheme) : Color.appSurfaceControl,
                                    in: Capsule()
                                )
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
            .padding(.horizontal, 24)
            .padding(.vertical, 8)
        }
        .background(Color.appCanvasPrimary)
    }

    private func shelfSection(_ shelf: CoreShelf) -> some View {
        let ratio: Double = switch shelf.aspect {
        case "16:9": 16.0 / 9.0
        case "2:3": 2.0 / 3.0
        case "1:1": 1.0
        default: mode.defaultAspectRatio
        }
        let cardWidth: CGFloat = ratio >= 1.3 ? 248 : (ratio == 1.0 ? 156 : 136)

        return VStack(alignment: .leading, spacing: 12) {
            Text(shelf.title)
                .font(.title3.weight(.semibold))
            ScrollView(.horizontal, showsIndicators: false) {
                LazyHStack(alignment: .top, spacing: 16) {
                    ForEach(shelf.items, id: \.stableKey) { card in
                        MediaCardView(
                            card: card,
                            aspectRatio: ratio,
                            onSelect: { onOpenDetail(card) },
                            onPlayDirect: {
                                Task { await store.openCardForPlayback(card) }
                            },
                            onOpenNewWindow: onOpenNewWindow.map { handler in { handler(card) } }
                        )
                        .frame(width: cardWidth)
                    }
                }
                .padding(.vertical, 2)
            }
        }
    }
}
