#if os(iOS)
import MyDouyinKit
import SwiftUI

struct FanqieStoreView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme
    @Environment(\.dynamicTypeSize) private var textSize
    let refreshID: UUID?
    let open: (CoreMediaCard) -> Void

    private enum Section: String, CaseIterable {
        case mall = "书城", category = "分类", charts = "榜单", shelf = "书架", history = "历史"
    }
    private enum Mall: String, CaseIterable {
        case discover = "推荐", hot = "热门", publication = "出版"
    }

    private struct Request: Hashable {
        let channel: String
        var filter: [String: String] = [:]
        var search = ""
    }

    private struct Visit: Hashable {
        let request: Request
        let id: UUID
        let refreshID: UUID?
        let account: UUID
        let revision: UUID?
        let feedReload: UInt64
    }

    /// Zero-allocation random-access wrapper supplying `(offset, element)` without copying into `Array`.
    private struct IndexedCards: RandomAccessCollection {
        let base: [CoreMediaCard]
        var startIndex: Int { base.startIndex }
        var endIndex: Int { base.endIndex }
        subscript(position: Int) -> (offset: Int, element: CoreMediaCard) {
            (position, base[position])
        }
    }

    @State private var section = Section.mall
    @State private var mall = Mall.discover
    @State private var gender = "-1"
    @State private var category: CoreFilterOption?
    @State private var status = -1
    @State private var words = -1
    @State private var order = 0
    @State private var board = ""
    @State private var boardName = "总榜"
    @State private var newBooks = false
    @State private var comics = false
    @State private var query = ""
    @State private var search = ""
    @State private var searching = false
    @State private var visit = UUID()
    @State private var loadedVisit: Visit?

    // Dedicated state for search queries only (all catalog/shelf/history tabs share AppStore's feed engine).
    @State private var searchPage = CoreFeedPage()
    @State private var searchLoading = false
    @State private var searchError: String?
    @State private var searchRetryMore = false
    @State private var searchTicket = UUID()

    private var currentVisit: Visit {
        Visit(request: request, id: visit, refreshID: refreshID, account: store.accountEpoch, revision: store.recommendationRevision[.fanqie], feedReload: store.feedReloadGeneration)
    }

    private var request: Request {
        if !search.isEmpty { return Request(channel: "search", search: search) }
        switch section {
        case .mall:
            switch mall {
            case .discover: return Request(channel: "discover")
            case .hot: return Request(channel: "hot")
            case .publication: return Request(channel: "publication")
            }
        case .category:
            var filter = ["gender": gender]
            if let category {
                filter["category"] = category.value
                filter["status"] = String(status)
                filter["words"] = String(words)
                filter["sort"] = String(order)
            }
            return Request(channel: "category", filter: filter)
        case .charts:
            return Request(channel: "charts", filter: board.isEmpty ? [:] :
                            ["board": board.replacingOccurrences(of: "_2_", with: newBooks ? "_1_" : "_2_")])
        case .shelf:
            return Request(channel: "shelf", filter: ["kind": comics ? "comic" : "novel"])
        case .history:
            return Request(channel: "recent")
        }
    }

    private var directory: Bool { search.isEmpty && section == .category && category == nil }
    private var isSharedFeed: Bool { search.isEmpty }
    private var isMallGrid: Bool { section == .mall && search.isEmpty }
    private var sharedKey: String { store.feedKey(mode: .fanqie, channel: request.channel) }
    private var sharedFeedState: FeedChannelState { store.feedState(for: sharedKey) }
    private var categories: [CoreFilterOption] { page.filters.first?.options ?? [] }
    private var chartGroups: [CoreFilterGroup] {
        sharedFeedState.filterGroups.isEmpty ? page.filters : sharedFeedState.filterGroups
    }

    private var page: CoreFeedPage {
        guard isSharedFeed else { return searchPage }
        return store.displayPage(for: sharedKey, matching: request.filter) ?? CoreFeedPage()
    }

    private var loading: Bool {
        guard isSharedFeed else { return searchLoading }
        return sharedFeedState.isLoading
    }

    private var failure: String? {
        guard isSharedFeed else { return searchError }
        guard sharedFeedState.filters == request.filter else { return nil }
        return sharedFeedState.browseError ?? sharedFeedState.loadMoreError
    }

    private func selectSection(_ target: Section) {
        if section == target {
            visit = UUID()
            return
        }
        section = target
        mall = .discover
        category = nil
        gender = "-1"
        board = ""
        boardName = "总榜"
        newBooks = false
        comics = false
    }

    var body: some View {
        VStack(spacing: 0) {
            if search.isEmpty {
                Picker("阅读", selection: Binding(get: { section }, set: selectSection)) {
                    ForEach(Section.allCases, id: \.self) { Text($0.rawValue).tag($0) }
                }
                .pickerStyle(.segmented)
                .padding(.horizontal, 16).padding(.vertical, 8)
                controls.padding(.horizontal, 16)
            } else {
                HStack {
                    Text("“\(search)”").font(.headline).lineLimit(1)
                    Spacer()
                    Button("结束搜索") { searching = false; query = ""; search = "" }
                        .frame(minHeight: PlatformMetrics.minTouchTarget)
                        .contentShape(Rectangle())
                }.padding(.horizontal, 16)
            }
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 16) {
                    if directory {
                        categoryGrid
                    } else if !page.items.isEmpty {
                        books
                        if isSharedFeed && page.warmFresh && page.needsCursor && !loading && failure == nil {
                            PageBoundary {
                                guard loadedVisit == currentVisit, !loading, failure == nil else { return }
                                store.continuePreview(mode: .fanqie, channel: request.channel)
                            }.frame(height: 1).id(page.positionKey)
                        }
                    } else if loadedVisit == currentVisit && !loading && failure == nil {
                        AsyncLoadStateView(
                            .empty(title: emptyTitle, systemImage: "books.vertical", description: emptyHint),
                            topPadding: 0
                        )
                    }
                    if loadedVisit == currentVisit, let failure {
                        AsyncLoadStateView(.error(message: failure, retryTitle: "重试"), topPadding: 0) {
                            Task {
                                await load(more: isSharedFeed ? sharedFeedState.loadMoreError != nil : searchRetryMore)
                            }
                        }
                    } else if loading || loadedVisit != currentVisit {
                        if page.items.isEmpty && !(directory && !categories.isEmpty) {
                            AsyncLoadStateView(.loading("正在获取书目…"), topPadding: 36)
                        } else {
                            PaginationFooterView(isLoading: true, loadingAccessibilityLabel: "正在更新书目")
                        }
                    }
                }
                .scrollTargetLayout(isEnabled: !isMallGrid && !directory)
                .padding(.horizontal, 18).padding(.vertical, 14).padding(.bottom, 36)
            }
            .restoringFeedPosition(key: page.positionKey, ids: page.items.map(\.stableKey), cursor: page.nextCursor,
                restoreSaved: false, onWindow: { visible in
                if directory {
                    store.prepareBookDirectory(page, gender: gender, visible: visible)
                } else {
                    let fill = store.prepareVisibleCards(page.items, visible: visible, mode: .fanqie,
                                                         list: !isMallGrid, pageKey: isSharedFeed ? sharedKey : page.positionKey)
                    guard fill, isSharedFeed, page.hasMore, !page.nextCursor.isEmpty, !loading, failure == nil else { return }
                    store.prepareContinuation(mode: .fanqie, channel: request.channel, cursor: page.nextCursor,
                                              visible: visible, fillingWindow: true)
                }
            })
            .onDisappear { store.leaveCatalogWindow() }
            .onScrollPhaseChange { _, phase in
                if phase == .tracking || phase == .interacting { didBrowse() }
            }
            .id(currentVisit)
            .refreshable { await load(refresh: true) }
        }
        .navigationTitle("番茄小说")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button { store.showDownloadsDestination = true } label: {
                    Label("离线阅读", systemImage: "arrow.down.circle")
                }
            }
        }
        .searchable(text: $query, isPresented: $searching, placement: .navigationBarDrawer(displayMode: .always),
                    prompt: "搜书名、作者")
        .onSubmit(of: .search) {
            let term = query.trimmingCharacters(in: .whitespacesAndNewlines)
            if term == search { visit = UUID() } else { search = term }
        }
        .onChange(of: query) { _, text in if text.isEmpty { search = "" } }
        .task(id: store.client.map(ObjectIdentifier.init), priority: .utility) {
            await store.prepareBookCategories()
        }
        .task(id: currentVisit) {
            if loadedVisit != currentVisit { await load(refresh: loadedVisit != nil && loadedVisit?.refreshID != refreshID) }
        }
    }

    @ViewBuilder private var controls: some View {
        switch section {
        case .mall:
            HStack(spacing: 24) {
                ForEach(Mall.allCases, id: \.self) { item in
                    Button { if mall == item { visit = UUID() } else { mall = item } } label: {
                        Text(item.rawValue).font(.headline)
                            .foregroundStyle(mall == item ? Color.primary : Color.secondary)
                            .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                            .contentShape(Rectangle())
                            .overlay(alignment: .bottom) {
                                if mall == item { Capsule().fill(AppleMode.fanqie.accentColor(for: scheme)).frame(width: 22, height: 3) }
                            }
                    }
                    .accessibilityAddTraits(mall == item ? .isSelected : [])
                }
                Spacer()
            }
        case .category:
            if let category {
                let barLayout = textSize.isAccessibilitySize
                    ? AnyLayout(VStackLayout(alignment: .leading, spacing: 8))
                    : AnyLayout(HStackLayout(spacing: 10))
                barLayout {
                    Button { self.category = nil } label: {
                        Label(category.label, systemImage: "chevron.left")
                            .font(.headline)
                            .lineLimit(1)
                            .frame(minHeight: PlatformMetrics.minTouchTarget)
                            .contentShape(Rectangle())
                    }
                    if !textSize.isAccessibilitySize { Spacer() }
                    WrappingActionLayout(horizontalSpacing: 10, verticalSpacing: 6) {
                        Menu {
                            Picker("状态", selection: $status) {
                                Text("全部状态").tag(-1); Text("已完结").tag(0); Text("连载中").tag(1)
                            }
                            Picker("字数", selection: $words) {
                                Text("不限字数").tag(-1); Text("30 万字以下").tag(0); Text("30–50 万字").tag(1)
                                Text("50–100 万字").tag(2); Text("100–200 万字").tag(3)
                            }
                            Button("清除筛选") { status = -1; words = -1 }
                        } label: {
                            Label(status == -1 && words == -1 ? "筛选" : "已筛选", systemImage: "line.3.horizontal.decrease.circle")
                                .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                                .contentShape(Rectangle())
                        }
                        Picker("排序", selection: $order) {
                            Text("最热").tag(0); Text("最新").tag(1); Text("字数").tag(2)
                        }
                        .pickerStyle(.menu)
                        .frame(minHeight: PlatformMetrics.minTouchTarget)
                        .contentShape(Rectangle())
                    }
                }
                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                if status != -1 || words != -1 {
                    Text([status == -1 ? nil : (status == 0 ? "已完结" : "连载中"),
                          words == -1 ? nil : ["30 万字以下","30–50 万字","50–100 万字","100–200 万字"][words]]
                        .compactMap { $0 }.joined(separator: " · "))
                        .font(.footnote).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .leading)
                }
            } else {
                let headerLayout = textSize.isAccessibilitySize
                    ? AnyLayout(VStackLayout(alignment: .leading, spacing: 8))
                    : AnyLayout(HStackLayout(spacing: 10))
                headerLayout {
                    Text("全部分类").font(.headline)
                    if !textSize.isAccessibilitySize { Spacer() }
                    Picker("读者", selection: $gender) {
                        Text("全部").tag("-1"); Text("男频").tag("1"); Text("女频").tag("0")
                    }.pickerStyle(.segmented).frame(maxWidth: textSize.isAccessibilitySize ? .infinity : 186)
                }.frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
            }
        case .charts:
            let chartLayout = textSize.isAccessibilitySize
                ? AnyLayout(VStackLayout(alignment: .leading, spacing: 8))
                : AnyLayout(HStackLayout(spacing: 10))
            chartLayout {
                Menu {
                    Button("总榜") { board = ""; boardName = "总榜"; newBooks = false }
                    ForEach(chartGroups) { group in
                        Menu(group.label) {
                            ForEach(group.options) { option in
                                Button(option.label) {
                                    board = (group.key == "1" ? "1_2_" : "0_2_") + option.value
                                    boardName = group.label + " · " + option.label
                                }
                            }
                        }
                    }
                } label: {
                    HStack {
                        Text(boardName).lineLimit(1)
                        Image(systemName: "chevron.down").font(.caption).accessibilityHidden(true)
                    }
                    .font(.headline).frame(minHeight: 44)
                }
                if !textSize.isAccessibilitySize { Spacer() }
                if !board.isEmpty {
                    Picker("榜单", selection: $newBooks) {
                        Text("阅读榜").tag(false); Text("新书榜").tag(true)
                    }.pickerStyle(.segmented).frame(maxWidth: textSize.isAccessibilitySize ? .infinity : 145)
                } else if !chartGroups.isEmpty {
                    Text("轻点切换分榜").font(.caption).foregroundStyle(.secondary)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        case .shelf:
            Picker("收藏类型", selection: $comics) {
                Text("小说").tag(false); Text("漫剧").tag(true)
            }.pickerStyle(.segmented).frame(maxWidth: textSize.isAccessibilitySize ? .infinity : 180).padding(.top, 6)
        case .history:
            EmptyView()
        }
    }

    private var categoryGrid: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: textSize.isAccessibilitySize ? 155 : 98), spacing: 10)], spacing: 10) {
            ForEach(categories) { option in
                Button {
                    status = -1; words = -1; order = 0; category = option
                } label: {
                    Text(option.label).font(.subheadline.weight(.medium))
                        .frame(maxWidth: .infinity, minHeight: 48)
                        .background(Color.appSurfaceControl, in: RoundedRectangle(cornerRadius: 12))
                }.buttonStyle(.plain).id(option.id)
            }
        }
        .scrollTargetLayout()
    }

    @ViewBuilder private var books: some View {
        if isMallGrid {
            let canTriggerBoundary = page.hasMore && !page.nextCursor.isEmpty && failure == nil
            let current = request
            let cursor = page.nextCursor
            PagedMediaGrid(
                items: page.items,
                columns: [GridItem(.adaptive(minimum: textSize.isAccessibilitySize ? 150 : 98), spacing: 14)],
                alignment: .leading,
                spacing: 20,
                isScrollTargetLayout: true,
                hasBoundary: canTriggerBoundary,
                boundaryID: AnyHashable(page.items.count),
                onReachBoundary: {
                    guard current == request, !loading, failure == nil, cursor == page.nextCursor else { return }
                    await load(more: true)
                }
            ) { book in
                Button { didBrowse(); open(book) } label: {
                    VStack(alignment: .leading, spacing: 6) {
                        cover(book)
                        Text(book.title).font(.subheadline.weight(.medium)).lineLimit(2, reservesSpace: true)
                        Text(book.author).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                    }
                    .multilineTextAlignment(.leading)
                    .contentShape(Rectangle())
                }.buttonStyle(.plain)
            }
        } else {
            let indexed = IndexedCards(base: page.items)
            let lastIndex = page.items.count - 1
            ForEach(indexed, id: \.element.stableKey) { index, book in
                HStack(spacing: 12) {
                    if section == .charts && search.isEmpty {
                        Text("\(index + 1)").font(.title3.bold().monospacedDigit())
                            .foregroundStyle(index < 3 ? Color.semanticScore(for: scheme) : Color.secondary)
                            .frame(minWidth: 26)
                    }
                    Button { didBrowse(); open(book) } label: {
                        HStack(spacing: 14) {
                            cover(book).frame(width: 72)
                            VStack(alignment: .leading, spacing: 6) {
                                Text(book.title).font(.headline).lineLimit(2)
                                if !book.author.isEmpty { Text(book.author).font(.subheadline).foregroundStyle(.secondary).lineLimit(1) }
                                if !book.subtitle.isEmpty { Text(book.subtitle).font(.caption).foregroundStyle(.secondary).lineLimit(2) }
                                if !book.score.isEmpty { Label(book.score, systemImage: "star.fill").font(.caption).foregroundStyle(Color.semanticScore(for: scheme)) }
                            }.frame(maxWidth: .infinity, alignment: .leading)
                        }.contentShape(Rectangle()).multilineTextAlignment(.leading)
                    }.buttonStyle(.plain)
                    if search.isEmpty && (section == .history || section == .shelf) {
                        Button { Task { await store.openCardForPlayback(book, episodeIndex: max(0, book.episode - 1)) } } label: {
                            Image(systemName: book.appleMode == .fanqie ? "book" : "play.fill")
                                .frame(width: PlatformMetrics.minTouchTarget, height: PlatformMetrics.minTouchTarget)
                                .contentShape(Rectangle())
                        }.accessibilityLabel(book.appleMode == .fanqie ? "继续阅读" : "继续播放")
                    }
                }
                .id(book.stableKey)
                .background {
                    if index == lastIndex { pageBoundary.id(page.nextCursor) }
                }
            }
        }
    }

    @ViewBuilder
    private var pageBoundary: some View {
        if page.hasMore, !page.nextCursor.isEmpty, failure == nil {
            let current = request
            let cursor = page.nextCursor
            PageBoundary {
                guard current == request, !loading, failure == nil, cursor == page.nextCursor else { return }
                await load(more: true)
            }
        }
    }

    private func cover(_ book: CoreMediaCard) -> some View {
        Color.clear.aspectRatio(0.75, contentMode: .fit)
            .overlay { AsyncCoverImage(url: book.cover, source: book.source, mediaID: book.id, maxPixels: 420) }
            .clipShape(RoundedRectangle(cornerRadius: 8))
            .accessibilityHidden(true)
    }

    private var emptyTitle: String {
        if !search.isEmpty { return "没有找到相关书籍" }
        switch section {
        case .shelf: return comics ? "还没有收藏漫剧" : "书架还是空的"
        case .history: return "还没有阅读记录"
        default: return "暂无书目"
        }
    }

    private var emptyHint: String {
        if !search.isEmpty { return "试试其他书名或作者" }
        if section == .shelf { return comics ? "登录后可同步番茄收藏的漫剧" : "在书籍详情中轻点「加入书架」" }
        return section == .category ? "试试其他筛选条件" : "下拉刷新或去书城看看"
    }

    private func didBrowse() {
        if isSharedFeed { store.didBrowse(sharedKey) }
    }

    private func load(more: Bool = false, refresh: Bool = false) async {
        guard let client = store.client else { return }
        store.catalogInteraction()
        let current = request
        let target = currentVisit
        if more && (target != loadedVisit || loading || !page.hasMore) { return }
        if isSharedFeed {
            loadedVisit = target
            if more {
                await store.loadMoreFeed(mode: .fanqie, channel: current.channel, retry: true)
            } else if isMallGrid && !refresh {
                await store.visitChannel(mode: .fanqie, channelID: current.channel)?.value
            } else {
                await store.enterFeed(mode: .fanqie, channel: current.channel, filters: current.filter, forceRefresh: refresh)?.value
            }
            return
        }
        await loadSearch(more: more, target: target, client: client)
    }

    private func loadSearch(more: Bool, target: Visit, client: CoreClient) async {
        let id = UUID()
        searchTicket = id
        searchLoading = true
        searchError = nil
        let cursor = more ? searchPage.nextCursor : ""
        if !more {
            searchPage = CoreFeedPage()
            loadedVisit = target
        }
        defer {
            if searchTicket == id {
                searchLoading = false
                if Task.isCancelled && !more && searchPage.items.isEmpty { loadedVisit = nil }
            }
        }
        do {
            var next = CoreFeedPage()
            var fetchError: Error?
            await store.runCatalogRequest(prefetch: false) {
                do {
                    let response = try await client.search(query: target.request.search, mode: .fanqie, cursor: cursor)
                    guard let matches = response.sections.first, matches.error.isEmpty else {
                        throw CoreClientError.invalidResponse
                    }
                    next.items = matches.items
                    next.nextCursor = matches.nextCursor
                    next.hasMore = !matches.nextCursor.isEmpty
                } catch {
                    fetchError = error
                }
            }
            if let fetchError { throw fetchError }
            guard searchTicket == id, currentVisit == target, store.client === client, !Task.isCancelled else { return }
            var seen = more ? Set(searchPage.items.map(\.stableKey)) : Set<String>()
            next.items = next.items.filter { seen.insert($0.stableKey).inserted }
            next.hasMore = next.hasMore && !next.items.isEmpty && !next.nextCursor.isEmpty && next.nextCursor != cursor
            if more {
                searchPage.items += next.items
                searchPage.nextCursor = next.nextCursor
                searchPage.hasMore = next.hasMore
            } else {
                searchPage = next
            }
        } catch {
            if searchTicket == id && currentVisit == target && !Task.isCancelled {
                searchRetryMore = more
                searchError = error.localizedDescription
            }
        }
    }
}
#endif
