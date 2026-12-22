import MyDouyinKit
import SwiftUI

/// Preserves search query, platform filter, and result sections across macOS Sidebar
/// switches so navigating away from Search and returning keeps prior search state intact.
@MainActor
public final class GlobalSearchSessionCache {
    public var query: String = ""
    public var selectedMode: AppleMode? = nil
    public var sections: [CoreSearchSection] = []
    public var recentQueries: [String] = []
    public var hotQueries: [String] = []
    public var hasSearched: Bool = false
    public var submittedQuery: String = ""
    public var searchError: String? = nil

    public init() {}

    public func clear() {
        query = ""
        selectedMode = nil
        sections = []
        hasSearched = false
        submittedQuery = ""
        searchError = nil
    }
}

public struct GlobalSearchView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    #endif

    private var horizontalPadding: CGFloat {
        #if os(iOS)
        return horizontalSizeClass == .compact ? 16 : 24
        #else
        return 24
        #endif
    }

    public let scrollToTopTrigger: Int
    public let sessionCache: GlobalSearchSessionCache?
    public let onOpenDetail: (CoreMediaCard) -> Void

    @State private var query: String = ""
    @State private var selectedMode: AppleMode? = nil
    @State private var sections: [CoreSearchSection] = []
    @State private var recentQueries: [String] = []
    @State private var hotQueries: [String] = []
    @State private var isSearching: Bool = false
    @State private var hasSearched: Bool = false
    @State private var searchVisit = UUID()
    @State private var resultWindow = YouTubeWindow()
    @State private var visibleVideos = VisibilityBox()
    @State private var bufferedResults: CoreSearchSection?
    @State private var submittedQuery = ""
    @State private var searchError: String?
    @State private var searchTask: Task<Void, Never>?
    @State private var pageTasks: [String: Task<Void, Never>] = [:]
    @State private var pageDemand: Set<String> = []
    @State private var failedPages: Set<String> = []
    @State private var showClearRecentConfirm = false

    public init(
        scrollToTopTrigger: Int = 0,
        sessionCache: GlobalSearchSessionCache? = nil,
        onOpenDetail: @escaping (CoreMediaCard) -> Void
    ) {
        self.scrollToTopTrigger = scrollToTopTrigger
        self.sessionCache = sessionCache
        self.onOpenDetail = onOpenDetail
        if let cache = sessionCache {
            _query = State(initialValue: cache.query)
            _selectedMode = State(initialValue: cache.selectedMode)
            _sections = State(initialValue: cache.sections)
            _recentQueries = State(initialValue: cache.recentQueries)
            _hotQueries = State(initialValue: cache.hotQueries)
            _hasSearched = State(initialValue: cache.hasSearched)
            _submittedQuery = State(initialValue: cache.submittedQuery)
            _searchError = State(initialValue: cache.searchError)
        }
    }

    private func persistSessionCache() {
        guard let sessionCache else { return }
        sessionCache.query = query
        sessionCache.selectedMode = selectedMode
        sessionCache.sections = sections
        sessionCache.recentQueries = recentQueries
        sessionCache.hotQueries = hotQueries
        sessionCache.hasSearched = hasSearched
        sessionCache.submittedQuery = submittedQuery
        sessionCache.searchError = searchError
    }

    public var body: some View {
        VStack(spacing: 0) {
            modeFilterBar
            Divider()

            ScrollViewReader { proxy in
                ScrollView {
                    VStack(alignment: .leading, spacing: 24) {
                    if isSearching && !sections.contains(where: { !$0.items.isEmpty }) {
                        AsyncLoadStateView(.loading("正在搜索「\(query)」…"))
                    } else if let searchError {
                        AsyncLoadStateView(.error(title: "搜索失败", message: searchError, retryTitle: "重试")) {
                            triggerSearch()
                        }
                    } else if !sections.isEmpty {
                        let nonEmpty = sections.filter { !$0.items.isEmpty }
                        if !nonEmpty.isEmpty {
                            ForEach(nonEmpty) { section in
                                searchSectionRow(section)
                            }
                            if isSearching { ProgressView("正在搜索其他平台…") }
                        } else {
                            let errors = sections.compactMap { $0.error.isEmpty ? nil : "\($0.label.isEmpty ? $0.source : $0.label)：\($0.error)" }
                            AsyncLoadStateView(.empty(
                                title: "未找到「\(query)」相关结果",
                                systemImage: "magnifyingglass",
                                description: errors.isEmpty ? "可以尝试切换平台或更换关键词" : errors.joined(separator: "\n")
                            ))
                        }
                    } else if hasSearched && !query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        AsyncLoadStateView(.empty(
                            title: "未找到「\(query)」相关结果",
                            systemImage: "magnifyingglass",
                            description: "可以尝试切换平台或更换关键词"
                        ))
                    } else {
                        suggestionsView
                    }
                }
                .padding(.horizontal, horizontalPadding)
                .padding(.vertical, 20)
                .id("search-top")
            }
            .id(searchVisit)
            .onChange(of: scrollToTopTrigger) { _, _ in
                withAnimation(reduceMotion ? nil : .easeOut(duration: 0.22)) {
                    proxy.scrollTo("search-top", anchor: .top)
                }
            }
            }
        }
        .background(Color.appCanvasPrimary)
        .navigationTitle("全局搜索")
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "搜视频、小说、有声书")
        #else
        .searchable(text: $query, prompt: "搜索 B站、YouTube、红果、番茄小说、喜马拉雅")
        #endif
        .onChange(of: sections.first(where: { $0.source == "youtube" })?.nextCursor) { _, _ in prepareResults() }
        .onSubmit(of: .search) {
            triggerSearch()
        }
        .onChange(of: query) { _, value in
            guard value != submittedQuery else { return }
            submittedQuery = ""
            cancelSearch()
            isSearching = false
            hasSearched = false
            searchError = nil
            sections = []
        }
        .task(id: store.client.map(ObjectIdentifier.init)) {
            await loadSuggestions()
        }
        .onChange(of: store.accountEpoch) { _, _ in
            cancelSearch()
            isSearching = false
            hasSearched = false
            searchError = nil
            sections = []
            sessionCache?.clear()
        }
        .onChange(of: store.cacheClearedNonce) { _, _ in
            cancelSearch()
            isSearching = false
            hasSearched = false
            searchError = nil
            sections = []
            sessionCache?.clear()
        }
        .onDisappear {
            persistSessionCache()
            cancelSearch()
            isSearching = false
        }
    }

    private var modeFilterBar: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                filterPill(
                    title: "全部平台",
                    active: selectedMode == nil,
                    accent: Color.brandAccent(for: scheme),
                    activeInk: Color.brandOnAccent(for: scheme)
                ) {
                    selectedMode = nil
                    if !query.isEmpty { triggerSearch() }
                }
                ForEach(AppleMode.allCases) { mode in
                    filterPill(
                        title: mode.displayName,
                        active: selectedMode == mode,
                        accent: mode.accentColor(for: scheme),
                        activeInk: mode.onAccentColor(for: scheme)
                    ) {
                        selectedMode = mode
                        if !query.isEmpty { triggerSearch() }
                    }
                }
            }
            .padding(.horizontal, horizontalPadding)
            .padding(.vertical, 10)
        }
    }

    private func filterPill(title: String, active: Bool, accent: Color, activeInk: Color, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(title)
                .font(.subheadline.weight(active ? .semibold : .regular))
                .foregroundStyle(active ? activeInk : .primary)
                .padding(.horizontal, 14)
                .padding(.vertical, 8)
                .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minPillHeight)
                .contentShape(Capsule())
                .background(active ? accent : Color.appSurfaceControl, in: Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(active ? .isSelected : [])
    }

    private func searchSectionRow(_ section: CoreSearchSection) -> some View {
        let mode = AppleMode(rawValue: section.source)
        return VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 8) {
                if let mode {
                    ModeBadgePill(mode: mode)
                }
                Text(section.label.isEmpty ? (mode?.displayName ?? section.source) : section.label)
                    .font(.title3.weight(.semibold))
                Text("\(section.items.count) 条")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
            }
            PagedMediaGrid(
                items: section.items,
                columns: MediaCardView.gridColumns(for: mode)
            ) { card in
                MediaCardView(
                    card: card,
                    onSelect: { onOpenDetail(card) },
                    onPlayDirect: { Task { await store.openCardForPlayback(card) } }
                )
                .trackYouTube(card.stableKey, in: visibleVideos, enabled: mode == .youtube) {
                    prepareResults()
                }
            }
            if let mode, !section.nextCursor.isEmpty {
                if pageTasks[section.id] != nil || failedPages.contains(section.id) {
                    PaginationFooterView(
                        isLoading: pageTasks[section.id] != nil,
                        errorMessage: failedPages.contains(section.id) ? "" : nil,
                        retryTitle: "加载失败，重试",
                        onRetry: { loadMore(section, mode: mode) },
                        onLoadingAppear: {
                            // User scrolled to the boundary while a prefetch is in flight;
                            // promote it to commit directly into sections upon completion.
                            pageDemand.insert(section.id)
                        }
                    )
                } else {
                    PageBoundary { loadMore(section, mode: mode) }
                        .frame(height: 32)
                        .id(section.nextCursor)
                }
            }
        }
    }

    @ViewBuilder
    private var suggestionsView: some View {
        if !recentQueries.isEmpty {
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text("最近搜索")
                        .font(.headline)
                    Spacer()
                    Button("清空", role: .destructive) {
                        showClearRecentConfirm = true
                    }
                    .font(.subheadline)
                    .frame(minWidth: 44, minHeight: 44)
                    .contentShape(Rectangle())
                    .confirmationDialog("清空最近搜索记录？", isPresented: $showClearRecentConfirm, titleVisibility: .visible) {
                        Button("清空", role: .destructive) {
                            Task {
                                do {
                                    try await store.client?.deleteRecent()
                                    recentQueries = []
                                } catch {
                                    store.showToast(error.localizedDescription)
                                }
                            }
                        }
                        Button("取消", role: .cancel) {}
                    }
                }
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 110), spacing: 8)], spacing: 8) {
                    ForEach(recentQueries, id: \.self) { term in
                        Button {
                            query = term
                            triggerSearch()
                        } label: {
                            Text(term)
                                .font(.subheadline)
                                .lineLimit(1)
                                .frame(maxWidth: .infinity, minHeight: PlatformMetrics.minPillHeight)
                                .padding(.horizontal, 12)
                                .contentShape(Capsule())
                                .background(Color.appSurfaceControl, in: Capsule())
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }

        if !hotQueries.isEmpty {
            VStack(alignment: .leading, spacing: 10) {
                Text("热门搜索")
                    .font(.headline)
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 120), spacing: 8)], spacing: 8) {
                    ForEach(hotQueries.prefix(16), id: \.self) { term in
                        Button {
                            query = term
                            triggerSearch()
                        } label: {
                            Text(term)
                                .font(.subheadline)
                                .lineLimit(1)
                                .frame(maxWidth: .infinity, minHeight: PlatformMetrics.minPillHeight)
                                .padding(.horizontal, 12)
                                .contentShape(Capsule())
                                .background(Color.appSurfaceCard, in: Capsule())
                                .overlay(Capsule().strokeBorder(Color.appHairline, lineWidth: 0.5))
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }

        if recentQueries.isEmpty && hotQueries.isEmpty {
            #if os(macOS)
            let searchPrompt = "输入剧名、UP 主、小说名或有声书关键词，按回车即可搜索"
            #else
            let searchPrompt = "输入剧名、UP 主、小说名或有声书关键词，轻点搜索即可查找"
            #endif
            AsyncLoadStateView(.empty(
                title: "聚合搜索 5 大平台",
                systemImage: "magnifyingglass",
                description: searchPrompt
            ))
        }
    }

    private func loadSuggestions() async {
        guard let client = store.client else { return }
        if let res = try? await client.suggest(query: "", mode: selectedMode ?? .bili) {
            recentQueries = res.recent
            hotQueries = res.hot
        }
    }

    private func cancelSearch() {
        resultWindow.reset()
        bufferedResults = nil
        searchTask?.cancel()
        for task in pageTasks.values { task.cancel() }
        pageTasks.removeAll()
        pageDemand.removeAll()
        failedPages.removeAll()
    }

    private func prepareResults() {
        guard !submittedQuery.isEmpty, let section = sections.first(where: { $0.source == "youtube" }) else { return }
        let fill = resultWindow.update(store, key: submittedQuery, items: bufferedResults?.items ?? section.items, visible: visibleVideos.ids)
        if fill, bufferedResults == nil, !failedPages.contains(section.id) {
            loadMore(section, mode: .youtube, prefetch: true)
        }
    }

    private func loadMore(_ section: CoreSearchSection, mode: AppleMode, prefetch: Bool = false) {
        let id = section.id
        guard let client = store.client, !section.nextCursor.isEmpty,
              sections.first(where: { $0.id == id })?.nextCursor == section.nextCursor else { return }
        if pageTasks[id] != nil {
            if !prefetch { pageDemand.insert(id) }
            return
        }
        if mode == .youtube, !prefetch, let staged = bufferedResults, let index = sections.firstIndex(where: { $0.id == id }) {
            sections[index] = staged
            bufferedResults = nil
            pageDemand.remove(id)
            return
        }
        let term = submittedQuery.trimmingCharacters(in: .whitespacesAndNewlines)
        failedPages.remove(id)
        if !prefetch { pageDemand.remove(id) }
        pageTasks[id] = Task {
            defer {
                if !Task.isCancelled {
                    pageTasks[id] = nil
                    pageDemand.remove(id)
                }
            }
            await store.runCatalogRequest(prefetch: prefetch) {
                do {
                    let response = try await client.search(query: term, mode: mode, cursor: section.nextCursor, prefetch: prefetch)
                    guard !Task.isCancelled, let index = sections.firstIndex(where: { $0.id == id }) else { return }
                    guard let page = response.sections.first(where: { $0.id == id }), page.error.isEmpty else {
                        failedPages.insert(id)
                        return
                    }
                    guard sections[index].nextCursor == section.nextCursor else { return }
                    var merged = sections[index]
                    merged.appendPage(page)
                    if mode == .youtube && merged.items.count > 300 {
                        merged.items.removeFirst(merged.items.count - 300)
                    }
                    let demanded = pageDemand.remove(id) != nil
                    if prefetch && !demanded && selectedMode == nil {
                        // Keep the positions of the other search providers stable until the user reaches the boundary.
                        bufferedResults = merged
                        prepareResults()
                    } else {
                        sections[index] = merged
                        if bufferedResults?.id == id { bufferedResults = nil }
                    }
                } catch {
                    if !Task.isCancelled { failedPages.insert(id) }
                }
            }
        }
    }

    private func triggerSearch() {
        searchVisit = UUID()
        submittedQuery = query
        sections = []
        cancelSearch()
        searchTask = Task { await performSearch() }
    }

    private func performSearch() async {
        let trimmed = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, let client = store.client else { return }
        let modeSnapshot = selectedMode
        searchError = nil
        sections = []
        isSearching = true
        hasSearched = true
        defer { if !Task.isCancelled { isSearching = false } }
        await store.runCatalogRequest(prefetch: false) {
            if modeSnapshot == nil {
                await withTaskGroup(of: [CoreSearchSection].self) { group in
                    for mode in AppleMode.allCases {
                        group.addTask {
                            (try? await client.globalSearchPart(query: trimmed, mode: mode).sections) ?? []
                        }
                    }
                    for await part in group {
                        guard !Task.isCancelled else { return }
                        // Append in completion order to keep already visible results in place.
                        sections.append(contentsOf: part.map(Self.uniqueItems))
                    }
                }
                if sections.isEmpty && !Task.isCancelled { searchError = "搜索失败，请重试" }
                return
            }
            do {
                let res = try await client.search(query: trimmed, mode: modeSnapshot)
                guard !Task.isCancelled else { return }
                sections = res.sections.map(Self.uniqueItems)
            } catch {
                guard !Task.isCancelled else { return }
                searchError = error.localizedDescription
            }
        }
    }

    private nonisolated static func uniqueItems(_ section: CoreSearchSection) -> CoreSearchSection {
        var result = section
        var seen = Set<String>()
        result.items = section.items.filter { seen.insert($0.stableKey).inserted }
        return result
    }
}
