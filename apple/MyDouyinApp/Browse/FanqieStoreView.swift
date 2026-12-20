#if os(iOS)
import MyDouyinKit
import SwiftUI

struct FanqieStoreView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dynamicTypeSize) private var textSize
    let refreshID: UUID?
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
    private var categories: [CoreFilterOption] { page.filters.first?.options ?? [] }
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
    @State private var visiblePage = CoreFeedPage()
    @State private var visit = UUID()
    @State private var interacted = false
    @State private var failedAppend = false
    private struct Visit: Hashable {
        let request: Request
        let id: UUID
        let refreshID: UUID?
        let account: UUID
    }
    private var currentVisit: Visit {
        Visit(request: request, id: visit, refreshID: refreshID, account: store.accountEpoch)
    }
    private var page: CoreFeedPage {
        loadedVisit == currentVisit ? visiblePage : cachedPage(request)
    }

    private func cachedPage(_ request: Request) -> CoreFeedPage {
        guard request.search.isEmpty else { return CoreFeedPage() }
        return store.cachedHead(feed: "bookstore:" + request.channel, filters: request.filter) ?? CoreFeedPage()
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
    @State private var loading = false
    @State private var failure: String?
    @State private var ticket = UUID()
    @State private var loadedVisit: Visit?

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

    private var directory: Bool { search.isEmpty && section == .category && category == nil }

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
                }.padding(.horizontal, 16)
            }
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 16) {
                    if directory {
                        categoryGrid
                    } else if !page.items.isEmpty {
                        books
                        if page.hasMore && failure == nil {
                            Button("加载更多") { Task { await load(more: true) } }
                                .frame(maxWidth: .infinity, minHeight: 44)
                                .disabled(loading)
                        }
                    } else if loadedVisit == currentVisit && !loading && failure == nil {
                        ContentUnavailableView(emptyTitle, systemImage: "books.vertical",
                                               description: Text(emptyHint))
                    }
                    if loadedVisit == currentVisit, let failure {
                        ContentUnavailableView {
                            Label("加载失败", systemImage: "exclamationmark.circle")
                        } description: { Text(failure) } actions: {
                            Button("重试") { Task { await load(more: failedAppend) } }
                        }
                    } else if loading || loadedVisit != currentVisit {
                        ProgressView("正在获取书目…").frame(maxWidth: .infinity).padding(.top, 36)
                    }
                }
                .padding(.horizontal, 18).padding(.vertical, 14).padding(.bottom, 36)
            }
            .onScrollPhaseChange { _, phase in
                if phase == .tracking || phase == .interacting { interacted = true }
            }
            .id(currentVisit)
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
            if term == search { visit = UUID() } else { search = term }
        }
        .onChange(of: query) { _, text in if text.isEmpty { search = "" } }
        .task(id: currentVisit) {
            if loadedVisit != currentVisit { await load() }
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
                }.buttonStyle(.plain)
            }
        }
    }

    @ViewBuilder private var books: some View {
        if section == .mall && search.isEmpty {
            LazyVGrid(columns: [GridItem(.adaptive(minimum: textSize.isAccessibilitySize ? 150 : 98), spacing: 14)],
                      alignment: .leading, spacing: 20) {
                ForEach(page.items, id: \.stableKey) { book in
                    Button { interacted = true; open(book) } label: {
                        VStack(alignment: .leading, spacing: 6) {
                            cover(book)
                            Text(book.title).font(.subheadline.weight(.medium)).lineLimit(2, reservesSpace: true)
                            Text(book.author).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                        }
                        .multilineTextAlignment(.leading)
                        .contentShape(Rectangle())
                    }.buttonStyle(.plain)
                }
            }
        } else {
            ForEach(Array(page.items.enumerated()), id: \.element.stableKey) { index, book in
                HStack(spacing: 12) {
                    if section == .charts && search.isEmpty {
                        Text("\(index + 1)").font(.title3.bold().monospacedDigit())
                            .foregroundStyle(index < 3 ? Color.orange : Color.secondary)
                            .frame(minWidth: 26)
                    }
                    Button { interacted = true; open(book) } label: {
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

    private func load(more: Bool = false) async {
        guard let client = store.client else { return }
        let current = request
        let target = currentVisit
        if more && (target != loadedVisit || loading || !visiblePage.hasMore) { return }
        let id = UUID()
        ticket = id
        loading = true
        failure = nil
        let cursor = more ? page.nextCursor : ""
        if !more {
            interacted = false
            visiblePage = cachedPage(current)
            loadedVisit = target
        }
        defer {
            if ticket == id {
                loading = false
                if Task.isCancelled && !more && visiblePage.items.isEmpty { loadedVisit = nil }
            }
        }
        do {
            var result = CoreFeedPage()
            if !current.search.isEmpty {
                let response = try await client.search(query: current.search, mode: .fanqie, cursor: cursor)
                guard let matches = response.sections.first else { return }
                if !matches.error.isEmpty { throw CoreClientError.invalidResponse }
                result.items = matches.items
                result.nextCursor = matches.nextCursor
                result.hasMore = !matches.nextCursor.isEmpty
            } else {
                result = try await client.feed(mode: .fanqie, channel: current.channel, cursor: cursor, filter: current.filter)
            }
            guard ticket == id, currentVisit == target, !Task.isCancelled else { return }
            var seen = more ? Set(visiblePage.items.map(\.stableKey)) : Set<String>()
            result.items = result.items.filter { seen.insert($0.stableKey).inserted }
            result.hasMore = result.hasMore && !result.items.isEmpty && !result.nextCursor.isEmpty && result.nextCursor != cursor
            if more {
                visiblePage.items += result.items
                visiblePage.nextCursor = result.nextCursor
                visiblePage.hasMore = result.hasMore
            } else {
                if current.search.isEmpty {
                    store.saveHead(result, feed: "bookstore:" + current.channel, filters: current.filter)
                }
                if interacted && (!visiblePage.items.isEmpty || !visiblePage.filters.isEmpty) { return }
                if current.channel == "charts" && board.isEmpty { charts = result.filters }
                visiblePage = result
            }
        } catch {
            if ticket == id && currentVisit == target && !Task.isCancelled {
                failedAppend = more
                failure = error.localizedDescription
            }
        }
    }
}
#endif
