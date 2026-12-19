#if os(iOS)
import MyDouyinKit
import SwiftUI

struct FanqieStoreView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dynamicTypeSize) private var textSize
    let open: (CoreMediaCard) -> Void

    private enum Section: String, CaseIterable {
        case mall = "书城", category = "分类", charts = "榜单", shelf = "书架", history = "历史"
    }
    private enum Mall: String, CaseIterable {
        case discover = "推荐", hot = "热门", publication = "出版"
    }
    @State private var section = Section.mall
    @State private var mall = Mall.discover
    @State private var gender = "-1"
    @State private var category: CoreFilterOption?
    @State private var categories: [CoreFilterOption] = []
    @State private var status = -1
    @State private var words = -1
    @State private var order = 0
    @State private var charts: [CoreFilterGroup] = []
    @State private var board = ""
    @State private var boardName = "总榜"
    @State private var newBooks = false
    @State private var comics = false
    @State private var query = ""
    @State private var search = ""
    @State private var searching = false
    @State private var localPage = CoreFeedPage()
    @State private var localLoading = false
    @State private var localFailure: String?
    @State private var retryNextPage = false
    @State private var ticket = UUID()
    @State private var loadedRequest: Request?
    @State private var recentPages: [Request: (date: Date, page: CoreFeedPage)] = [:]

    private struct Request: Hashable {
        let channel: String
        var filter: [String: String] = [:]
        var search = ""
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
        case .history: return Request(channel: "recent")
        }
    }

    private struct LoadID: Equatable {
        let request: Request
        let client: ObjectIdentifier?
        let revision: UUID?
    }

    private var directory: Bool { search.isEmpty && section == .category && category == nil }
    private var usesSharedFeed: Bool { section == .mall && search.isEmpty }
    private var sharedKey: String { store.feedKey(mode: .fanqie, channel: request.channel) }
    private var page: CoreFeedPage {
        guard usesSharedFeed else { return localPage }
        return store.feedByModeChannel[sharedKey] ?? store.feedPreviews[sharedKey] ?? CoreFeedPage()
    }
    private var loading: Bool { usesSharedFeed ? store.loadingFeedKeys.contains(sharedKey) : localLoading }
    private var failure: String? {
        guard usesSharedFeed else { return localFailure }
        return store.browseErrors[sharedKey] ?? store.loadMoreErrors[sharedKey]
    }

    var body: some View {
        VStack(spacing: 0) {
            if search.isEmpty {
                Picker("阅读", selection: $section) {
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
                }.padding(.horizontal, 16)
            }
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 16) {
                    if directory {
                        categoryGrid
                    } else if !page.items.isEmpty {
                        books
                    } else if !loading && failure == nil {
                        ContentUnavailableView(emptyTitle, systemImage: "books.vertical",
                                               description: Text(emptyHint))
                    }
                    if let failure {
                        ContentUnavailableView {
                            Label("加载失败", systemImage: "exclamationmark.circle")
                        } description: { Text(failure) } actions: {
                            Button("重试") { Task {
                                await load(more: usesSharedFeed ? store.loadMoreErrors[sharedKey] != nil : retryNextPage)
                            } }
                        }
                    } else if loading {
                        if page.items.isEmpty && !(directory && !categories.isEmpty) {
                            ProgressView("正在获取书目…").frame(maxWidth: .infinity).padding(.top, 36)
                        } else {
                            ProgressView().frame(maxWidth: .infinity).accessibilityLabel("正在更新书目")
                        }
                    }
                }
                .scrollTargetLayout(isEnabled: !usesSharedFeed)
                .padding(.horizontal, 18).padding(.vertical, 14).padding(.bottom, 36)
            }
            .restoringFeedPosition(key: page.positionKey, ids: page.items.map(\.stableKey), cursor: page.nextCursor,
                fallbackIndex: store.launchFallback(for: .fanqie, key: page.positionKey), onWindow: { visible in
                if directory {
                    store.prepareBookDirectory(page, gender: gender, visible: visible)
                } else {
                    let fill = store.prepareVisibleCards(page.items, visible: visible, mode: .fanqie,
                                                         list: section != .mall, pageKey: page.positionKey)
                    guard fill, page.hasMore, !page.nextCursor.isEmpty, !loading, failure == nil else { return }
                    if usesSharedFeed {
                        store.prepareContinuation(mode: .fanqie, channel: request.channel, cursor: page.nextCursor,
                                                  visible: visible, fillingWindow: true)
                    } else if request.channel == "category" || request.channel == "charts" {
                        let target = request, cursor = page.nextCursor
                        Task {
                            guard target == request, cursor == page.nextCursor, !loading, failure == nil else { return }
                            await load(more: true, prefetch: true)
                        }
                    }
                }
            })
            .onDisappear { store.leaveCatalogWindow() }
            .id(request)
            .refreshable { await load() }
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
            if term == search { Task { await load() } } else { search = term }
        }
        .onChange(of: query) { _, text in if text.isEmpty { search = "" } }
        .task(id: store.client.map(ObjectIdentifier.init), priority: .utility) {
            await store.prepareBookCategories()
        }
        .task(id: LoadID(request: request, client: store.client.map(ObjectIdentifier.init),
                         revision: store.recommendationRevision[.fanqie])) {
            let cachedSection = request.channel == "category" || request.channel == "charts"
            let expired = cachedSection && (recentPages[request].map {
                Date().timeIntervalSince($0.date) >= AppleMode.fanqie.catalogLifetime(request.channel, filter: request.filter)
            } ?? true)
            if usesSharedFeed || loadedRequest != request || expired || section == .history || section == .shelf {
                await load(refresh: false)
            }
        }
        .onChange(of: store.activeReaderCard == nil) { _, closed in
            if closed && (section == .history || section == .shelf) { Task { await load() } }
        }
        .onChange(of: store.recommendationRevision[.fanqie]) { _, _ in clearBookLists() }
        .onChange(of: store.client.map(ObjectIdentifier.init)) { _, _ in clearBookLists() }
    }

    @ViewBuilder private var controls: some View {
        switch section {
        case .mall:
            HStack(spacing: 24) {
                ForEach(Mall.allCases, id: \.self) { item in
                    Button { mall = item } label: {
                        Text(item.rawValue).font(.headline)
                            .foregroundStyle(mall == item ? Color.primary : Color.secondary)
                            .frame(minHeight: 44)
                            .overlay(alignment: .bottom) {
                                if mall == item { Capsule().fill(.orange).frame(width: 22, height: 3) }
                            }
                    }
                    .accessibilityAddTraits(mall == item ? .isSelected : [])
                }
                Spacer()
            }
        case .category:
            if let category {
                HStack {
                    Button { self.category = nil } label: {
                        Label(category.label, systemImage: "chevron.left").font(.headline).lineLimit(1)
                    }
                    Spacer()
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
                    }
                    Picker("排序", selection: $order) {
                        Text("最热").tag(0); Text("最新").tag(1); Text("字数").tag(2)
                    }.pickerStyle(.menu)
                }
                .frame(minHeight: 44)
                if status != -1 || words != -1 {
                    Text([status == -1 ? nil : (status == 0 ? "已完结" : "连载中"),
                          words == -1 ? nil : ["30 万字以下","30–50 万字","50–100 万字","100–200 万字"][words]]
                        .compactMap { $0 }.joined(separator: " · "))
                        .font(.footnote).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .leading)
                }
            } else {
                HStack {
                    Text("全部分类").font(.headline)
                    Spacer()
                    Picker("读者", selection: $gender) {
                        Text("全部").tag("-1"); Text("男频").tag("1"); Text("女频").tag("0")
                    }.pickerStyle(.segmented).frame(maxWidth: 186)
                }.frame(minHeight: 44)
            }
        case .charts:
            HStack {
                Menu {
                    Button("总榜") { board = ""; boardName = "总榜"; newBooks = false }
                    ForEach(charts) { group in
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
                    HStack { Text(boardName).lineLimit(1); Image(systemName: "chevron.down").font(.caption) }
                        .font(.headline).frame(minHeight: 44)
                }
                Spacer()
                if !board.isEmpty {
                    Picker("榜单", selection: $newBooks) {
                        Text("阅读榜").tag(false); Text("新书榜").tag(true)
                    }.pickerStyle(.segmented).frame(maxWidth: 145)
                } else if !charts.isEmpty {
                    Text("点击切换分榜").font(.caption).foregroundStyle(.secondary)
                }
            }
        case .shelf:
            Picker("收藏类型", selection: $comics) {
                Text("小说").tag(false); Text("漫剧").tag(true)
            }.pickerStyle(.segmented).frame(maxWidth: 180).padding(.top, 6)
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
        if section == .mall && search.isEmpty {
            LazyVGrid(columns: [GridItem(.adaptive(minimum: textSize.isAccessibilitySize ? 150 : 98), spacing: 14)],
                      alignment: .leading, spacing: 20) {
                ForEach(page.items, id: \.stableKey) { book in
                    Button { open(book) } label: {
                        VStack(alignment: .leading, spacing: 6) {
                            cover(book)
                            Text(book.title).font(.subheadline.weight(.medium)).lineLimit(2, reservesSpace: true)
                            Text(book.author).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                        }
                        .multilineTextAlignment(.leading)
                        .contentShape(Rectangle())
                    }.buttonStyle(.plain).id(book.stableKey)
                }
            }
            .scrollTargetLayout()
            .overlay(alignment: .bottom) {
                pageBoundary.frame(height: 160).id(page.items.count)
            }
        } else {
            ForEach(Array(page.items.enumerated()), id: \.element.stableKey) { index, book in
                HStack(spacing: 12) {
                    if section == .charts && search.isEmpty {
                        Text("\(index + 1)").font(.title3.bold().monospacedDigit())
                            .foregroundStyle(index < 3 ? Color.orange : Color.secondary)
                            .frame(minWidth: 26)
                    }
                    Button { open(book) } label: {
                        HStack(spacing: 14) {
                            cover(book).frame(width: 72)
                            VStack(alignment: .leading, spacing: 6) {
                                Text(book.title).font(.headline).lineLimit(2)
                                if !book.author.isEmpty { Text(book.author).font(.subheadline).foregroundStyle(.secondary).lineLimit(1) }
                                if !book.subtitle.isEmpty { Text(book.subtitle).font(.caption).foregroundStyle(.secondary).lineLimit(2) }
                                if !book.score.isEmpty { Label(book.score, systemImage: "star.fill").font(.caption).foregroundStyle(.orange) }
                            }.frame(maxWidth: .infinity, alignment: .leading)
                        }.contentShape(Rectangle()).multilineTextAlignment(.leading)
                    }.buttonStyle(.plain)
                    if search.isEmpty && (section == .history || section == .shelf) {
                        Button { Task { await store.openCardForPlayback(book, episodeIndex: max(0, book.episode - 1)) } } label: {
                            Image(systemName: book.appleMode == .fanqie ? "book" : "play.fill").frame(width: 44, height: 44)
                        }.accessibilityLabel(book.appleMode == .fanqie ? "继续阅读" : "继续播放")
                    }
                }
                .id(book.stableKey)
                .background {
                    if index == page.items.count - 1 { pageBoundary.id(page.nextCursor) }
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
            .overlay { AsyncCoverImage(url: book.cover, source: book.source, maxPixels: 420) }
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
        if section == .shelf { return comics ? "登录后可同步番茄收藏的漫剧" : "在书籍详情中点击「加入书架」" }
        return section == .category ? "试试其他筛选条件" : "下拉刷新或去书城看看"
    }

    private func clearBookLists() {
        ticket = UUID()
        localPage = CoreFeedPage()
        localLoading = false
        localFailure = nil
        recentPages.removeAll()
        loadedRequest = nil
    }

    private func load(more: Bool = false, refresh: Bool = true, prefetch: Bool = false) async {
        guard let client = store.client else { return }
        store.catalogInteraction()
        let current = request
        if usesSharedFeed {
            if more {
                await store.loadMoreFeed(mode: .fanqie, channel: current.channel, retry: true)
            } else if refresh {
                await store.ensureFeedLoaded(mode: .fanqie, channel: current.channel, forceRefresh: true)
            } else {
                await store.selectChannel(mode: .fanqie, channelID: current.channel)
            }
            return
        }
        if more && (localLoading || loadedRequest != current) { return }
        let id = UUID()
        ticket = id
        localLoading = true
        localFailure = nil
        let cursor = more ? page.nextCursor : ""
        if !more && (loadedRequest != current || !["category", "charts"].contains(current.channel)) {
            loadedRequest = nil
            localPage = CoreFeedPage()
            if directory { categories = [] }
        }
        defer { if ticket == id { localLoading = false } }
        do {
            var result = CoreFeedPage()
            let cacheable = current.channel == "category" || current.channel == "charts"
            let cached = recentPages[current].flatMap { Date().timeIntervalSince($0.date) < 180 ? $0.page : nil }
            if !more && !refresh, let cached {
                result = cached
            } else if !current.search.isEmpty {
                let response = try await client.search(query: current.search, mode: .fanqie, cursor: cursor)
                guard let matches = response.sections.first else { throw CoreClientError.invalidResponse }
                if !matches.error.isEmpty { throw CoreClientError.invalidResponse }
                result.items = matches.items
                result.nextCursor = matches.nextCursor
                result.hasMore = !matches.nextCursor.isEmpty
            } else if !more && cacheable {
                if loadedRequest != current,
                   let preview = try? await client.recommendations(mode: .fanqie, channel: current.channel,
                                                                  filter: current.filter, previewOnly: true) {
                    guard ticket == id, request == current, store.client === client, !Task.isCancelled else { return }
                    if directory { categories = preview.filters.first?.options ?? [] }
                    if current.channel == "charts" && board.isEmpty { charts = preview.filters }
                    localPage = preview
                }
                try Task.checkCancellation()
                result = try await client.recommendations(mode: .fanqie, channel: current.channel,
                                                          filter: current.filter, previewOnly: false, refresh: refresh)
                if !refresh { result = result.preservingOrder(of: localPage) }
            } else {
                result = try await client.feed(mode: .fanqie, channel: current.channel, cursor: cursor, filter: current.filter, prefetch: prefetch)
            }
            guard ticket == id, request == current, store.client === client, !Task.isCancelled else { return }
            if !more && cacheable && result.isEmptyCatalog(mode: .fanqie, channel: current.channel, filter: current.filter) {
                retryNextPage = false
                localFailure = "番茄暂时没有返回书目，请稍后重试。"
                return
            }
            if !more && cacheable && (refresh || cached == nil) {
                recentPages[current] = (Date(), result)
                if recentPages.count > 12, let oldest = recentPages.min(by: { $0.value.date < $1.value.date }) {
                    recentPages[oldest.key] = nil
                }
            }
            if directory { categories = result.filters.first?.options ?? [] }
            if current.channel == "charts" && board.isEmpty { charts = result.filters }
            if !more { localPage = CoreFeedPage(); localPage.positionKey = result.positionKey }
            if directory { localPage.filters = result.filters }
            loadedRequest = current
            var seen = Set(page.items.map(\.stableKey))
            let fresh = result.items.filter { seen.insert($0.stableKey).inserted }
            localPage.items += fresh
            localPage.nextCursor = result.nextCursor
            localPage.hasMore = result.hasMore && !fresh.isEmpty && !result.nextCursor.isEmpty && result.nextCursor != cursor
        } catch {
            guard ticket == id, request == current, store.client === client, !Task.isCancelled else { return }
            retryNextPage = more
            let saved = !more && ["category", "charts"].contains(current.channel) && (!localPage.items.isEmpty || (directory && !categories.isEmpty))
            localFailure = (saved ? "正在显示上次的内容。" : "") + error.localizedDescription
        }
    }
}
#endif
