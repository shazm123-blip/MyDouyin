import MyDouyinKit
import SwiftUI

public struct MediaDetailView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme

    public let card: CoreMediaCard
    public let onOpenRelated: (CoreMediaCard) -> Void

    @Environment(\.horizontalSizeClass) private var sizeClass
    @State private var expanded = false
    @State private var loadError: String?
    @State private var detail: CoreDetail?
    @State private var selectedRouteID: String = ""
    @State private var comments: [CoreComment] = []
    @State private var detailWindow = YouTubeWindow()
    @State private var relatedVisible = VisibilityBox()
    @State private var commentVisible = VisibilityBox()
    @State private var commentCursor = ""
    @State private var commentTask: Task<Void, Never>?
    @State private var commentFailed = false
    @State private var hasLoadedInitialComments = false
    @State private var isLoadingInitialComments = false
    @State private var selectedTab: DetailTab = .episodes
    @State private var showHongguoRecommends = false
    @State private var selectedDownloadIndices: Set<Int> = []
    @State private var isBatchDownloadMode = false
    @State private var isLoading = true
    @State private var isRefreshingDetail = false
    @State private var detailTask: Task<Void, Never>?
    @State private var detailRequestTicket = UUID()
    @State private var showAlbumRuleSheet = false

    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @State private var episodeGroupIndex = 0

    private enum DetailTab: String, CaseIterable, Identifiable {
        case episodes = "选集 / 目录"
        case related = "相关推荐"
        case comments = "评论"
        var id: String { rawValue }
    }

    public init(card: CoreMediaCard, onOpenRelated: @escaping (CoreMediaCard) -> Void) {
        self.card = card
        self.onOpenRelated = onOpenRelated
    }

    private var mode: AppleMode { card.appleMode ?? .bili }

    private var wideVideo: Bool { mode == .bili || mode == .youtube }

    private var activeRoute: CoreRoute? {
        guard let routes = detail?.routes else { return nil }
        return routes.first(where: { $0.id == selectedRouteID }) ?? routes.first
    }

    private var episodes: [CoreEpisode] {
        activeRoute?.episodes ?? []
    }

    public var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 24) {
                headerSection

                if isLoading && detail == nil {
                    AsyncLoadStateView(.loading("正在加载详情…"), topPadding: 40)
                } else if let loadError {
                    AsyncLoadStateView(.error(title: "详情加载失败", message: loadError, retryTitle: "重试"), topPadding: 20) {
                        scheduleDetailLoad(forceRefresh: true)
                    }
                } else if let det = detail {
                    // Tab switcher
                    Picker("详情分页", selection: $selectedTab) {
                        ForEach(DetailTab.allCases.filter {
                            if $0 == .related && mode == .fanqie { return !det.related.isEmpty }
                            return $0 != .episodes || !wideVideo || det.routes.contains { $0.episodes.count > 1 }
                        }) { tab in
                            Text(tabLabel(tab, det: det)).tag(tab)
                        }
                    }
                    .pickerStyle(.segmented)
                    .accessibilityLabel("详情分页")
                    .frame(maxWidth: 420)

                    switch selectedTab {
                    case .episodes:
                        episodesSection(det)
                    case .related:
                        relatedSection(det)
                    case .comments:
                        if mode == .fanqie {
                            FanqieReviews(bookID: det.card.id)
                        } else {
                            commentsSection
                        }
                    }
                }
            }
            .padding(sizeClass == .compact ? 16 : 24)
        }
        .background(Color.appCanvasPrimary)
        .navigationTitle(sizeClass == .compact ? mode.displayName : card.title)
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .sheet(isPresented: $showAlbumRuleSheet) {
            ximalayaAlbumRuleSheet
        }
        .onChange(of: commentCursor) { _, _ in loadCommentsIfNeeded() }
        .onChange(of: selectedTab) { _, tab in
            if tab == .comments {
                loadInitialCommentsIfNeeded()
            }
        }
        .onChange(of: store.historyRevision) { _, _ in
            guard detail != nil, !isLoading, !isRefreshingDetail,
                  store.cachedDetail(source: card.source, id: card.id) == nil else { return }
            scheduleDetailLoad(forceRefresh: true, keepExistingContent: true)
        }
        .onDisappear {
            stopComments()
            detailTask?.cancel()
            detailTask = nil
        }
        .task(id: card.stableKey) {
            stopComments()
            detailTask?.cancel()
            detailTask = nil
            commentCursor = ""
            comments = []
            commentFailed = false
            hasLoadedInitialComments = false
            isLoadingInitialComments = false
            await loadDetail()
        }
        .task(id: detail?.card.stableKey, priority: .utility) {
            if mode == .hongguo, detail?.card.id == card.id, !Task.isCancelled {
                await store.prepareNextDrama(after: card)
            }
        }
    }

    @ViewBuilder
    private var headerSection: some View {
        let detCard = detail?.card ?? card
        let isPortrait = mode == .hongguo || mode == .fanqie

        let compact = sizeClass == .compact
        let stacked = (compact && wideVideo) || dynamicTypeSize.isAccessibilitySize
        let layout = stacked ? AnyLayout(VStackLayout(alignment: .leading, spacing: 14)) :
            AnyLayout(HStackLayout(alignment: .top, spacing: compact ? 14 : 24))
        VStack(alignment: .leading, spacing: 14) {
            layout {
                AsyncCoverImage(
                    url: detCard.cover,
                    source: detCard.source,
                    mediaID: card.id,
                    previous: card.cover,
                    maxPixels: stacked ? 640 : ((isPortrait || mode == .ximalaya) ? 480 : 640),
                    alignment: .center
                )
                    .aspectRatio(isPortrait ? 2.0 / 3.0 : (mode == .ximalaya ? 1.0 : 16.0 / 9.0), contentMode: .fit)
                    .frame(width: stacked ? nil : (compact ? 104 : (isPortrait ? 156 : (mode == .ximalaya ? 172 : 288))))
                    .clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous))

                VStack(alignment: .leading, spacing: 8) {
                    HStack(spacing: 8) {
                        ModeBadgePill(mode: mode)
                        if !detCard.score.isEmpty {
                            Label(detCard.score, systemImage: "star.fill")
                                .font(.caption.weight(.semibold).monospacedDigit())
                                .foregroundStyle(Color.semanticScore(for: scheme))
                        }
                        if let year = detail?.year, !year.isEmpty {
                            Text(year).font(.caption).foregroundStyle(.secondary)
                        }
                        if let area = detail?.area, !area.isEmpty {
                            Text(area).font(.caption).foregroundStyle(.secondary)
                        }
                    }

                    Text(detCard.title)
                        .font(.title2.weight(.bold))
                        .fixedSize(horizontal: false, vertical: true)

                    if !detCard.author.isEmpty {
                        Text(mode == .ximalaya ? "主播：\(detCard.author)" : (mode == .fanqie ? "作者：\(detCard.author)" : detCard.author))
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                    }

                    if mode == .fanqie, let tags = detail?.tags, !tags.isEmpty {
                        Text(tags.joined(separator: " · ")).font(.footnote).foregroundStyle(.secondary)
                    }
                    if !compact { actionRow(detCard: detCard) }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            if compact { actionRow(detCard: detCard) }
            if let desc = detail?.description, !desc.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    Text(desc)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .lineLimit(expanded ? nil : 3)
                        .fixedSize(horizontal: false, vertical: true)
                    if desc.count > 42 || desc.contains("\n") {
                        Button(expanded ? "收起简介" : "展开简介") { expanded.toggle() }
                            .font(.subheadline)
                            .frame(minHeight: PlatformMetrics.minTouchTarget)
                            .contentShape(Rectangle())
                    }
                }
            }
        }
        .padding(compact ? 0 : 20)
        .background(compact ? Color.clear : Color.appSurfaceCard, in: RoundedRectangle(cornerRadius: 18))
    }

    private func actionRow(detCard: CoreMediaCard) -> some View {
        let resumeIdx = detail?.resumeEpisodeIndex ?? 0
        let primaryLabel: String = switch mode {
        case .fanqie: resumeIdx > 0 ? "继续阅读 第 \(resumeIdx + 1) 章" : "开始阅读"
        case .ximalaya: resumeIdx > 0 ? "继续收听 第 \(resumeIdx + 1) 集" : "立即收听"
        default: resumeIdx > 0 ? "继续播放 第 \(resumeIdx + 1) 集" : "立即播放"
        }

        let layout = sizeClass == .compact ? AnyLayout(VStackLayout(spacing: 8)) : AnyLayout(HStackLayout(spacing: 10))
        return layout {
            Button {
                let route = detail?.routes.first { $0.id == detail?.resumeRouteId } ?? detail?.routes.first
                let targetEp = route?.episodes.first(where: { $0.index == resumeIdx }) ?? route?.episodes.first
                Task {
                    await store.openCardForPlayback(
                        detCard,
                        episodeIndex: targetEp?.index ?? resumeIdx,
                        episodeId: targetEp?.id ?? "",
                        routeId: route?.id ?? ""
                    )
                }
            } label: {
                Label(primaryLabel, systemImage: mode == .fanqie ? "book.fill" : "play.fill")
                    .font(.subheadline.weight(.semibold))
                    .frame(maxWidth: sizeClass == .compact ? .infinity : nil)
                    .frame(minHeight: PlatformMetrics.minPillHeight)
            }
            .buttonStyle(.borderedProminent)
            .clipShape(Capsule())

            WrappingActionLayout(horizontalSpacing: 10, verticalSpacing: 8) {
                if let det = detail, det.canCollect {
                    Button {
                        Task { await toggleCollect(det) }
                    } label: {
                        let text = mode == .fanqie ? (det.collected ? "已在书架" : "加入书架") : (det.collected ? "已收藏" : "收藏")
                        Label(text, systemImage: det.collected ? "star.fill" : "star")
                            .font(.subheadline.weight(.medium))
                            .frame(minHeight: PlatformMetrics.minPillHeight)
                    }
                    .buttonStyle(.bordered)
                    .clipShape(Capsule())
                }

                // Hongguo -> Direct jump to native Fanqie original novel reader!
                if mode == .hongguo, let bookID = detCard.fanqieOriginalBookID {
                    Button {
                        store.openFanqieOriginalNovel(bookId: bookID, title: detCard.title)
                    } label: {
                        Label("阅读番茄原著", systemImage: "book.closed.fill")
                            .font(.subheadline.weight(.medium))
                            .frame(minHeight: PlatformMetrics.minPillHeight)
                    }
                    .buttonStyle(.bordered)
                    .tint(AppleMode.fanqie.accentColor(for: scheme))
                    .clipShape(Capsule())
                }

                // Fanqie offline cache menu (50 / 100 / All chapters)
                if mode == .fanqie && !episodes.isEmpty {
                    Menu {
                        Button("缓存后 50 章") {
                            Task { await store.cacheFanqieChapters(book: detCard, chapters: episodes, startIndex: resumeIdx, count: 50) }
                        }
                        Button("缓存后 100 章") {
                            Task { await store.cacheFanqieChapters(book: detCard, chapters: episodes, startIndex: resumeIdx, count: 100) }
                        }
                        Button("缓存全本（\(episodes.count) 章）") {
                            Task { await store.cacheFanqieChapters(book: detCard, chapters: episodes, startIndex: 0, count: nil) }
                        }
                    } label: {
                        Label("离线缓存", systemImage: "arrow.down.circle")
                            .font(.subheadline.weight(.medium))
                            .frame(minHeight: PlatformMetrics.minPillHeight)
                    }
                    .buttonStyle(.bordered)
                    .clipShape(Capsule())
                }

                // Bilibili single / multi-P download
                if mode == .bili {
                    Button {
                        if episodes.count <= 1 {
                            let ep = episodes.first ?? CoreEpisode(index: 0, id: detCard.id, title: detCard.title)
                            Task { await store.enqueueBiliDownload(card: detCard, episode: ep) }
                        } else {
                            isBatchDownloadMode.toggle()
                            selectedDownloadIndices.removeAll()
                        }
                    } label: {
                        Label(isBatchDownloadMode ? "取消批量选择" : (episodes.count > 1 ? "批量下载" : "离线下载"), systemImage: "arrow.down.circle")
                            .font(.subheadline.weight(.medium))
                            .frame(minHeight: PlatformMetrics.minPillHeight)
                    }
                    .buttonStyle(.bordered)
                    .clipShape(Capsule())
                }

                // Ximalaya album-level skip intro/outro & playback speed
                if mode == .ximalaya {
                    Button {
                        showAlbumRuleSheet = true
                    } label: {
                        Label("专辑跳过与倍速", systemImage: "slider.horizontal.3")
                            .font(.subheadline.weight(.medium))
                            .frame(minHeight: PlatformMetrics.minPillHeight)
                    }
                    .buttonStyle(.bordered)
                    .clipShape(Capsule())
                }
            }
            .controlSize(.regular)
        }
    }

    @ViewBuilder
    private func episodesSection(_ det: CoreDetail) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            let routes = det.routes.filter { !wideVideo || $0.episodes.count > 1 }
            if routes.count == 1, wideVideo, let route = routes.first, route.name.contains("合集") {
                Text(route.name).font(.headline)
            }
            if routes.count > 1 {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(routes) { rt in
                            let active = rt.id == activeRoute?.id
                            Button {
                                selectedRouteID = rt.id
                            } label: {
                                Text("\(rt.name) (\(rt.episodes.count))")
                                    .font(.caption.weight(active ? .semibold : .regular))
                                    .foregroundStyle(active ? mode.onAccentColor(for: scheme) : .primary)
                                    .padding(.horizontal, 12)
                                    .padding(.vertical, 6)
                                    .frame(minHeight: PlatformMetrics.minPillHeight)
                                    .contentShape(Capsule())
                                    .background(active ? mode.accentColor(for: scheme) : Color.appSurfaceControl, in: Capsule())
                            }
                            .buttonStyle(.plain)
                            .accessibilityAddTraits(active ? .isSelected : [])
                        }
                    }
                }
            }

            if isBatchDownloadMode && mode == .bili {
                HStack {
                    Text("已选择 \(selectedDownloadIndices.count) 集")
                        .font(.subheadline.weight(.medium))
                    Spacer()
                    Button {
                        selectedDownloadIndices = Set(episodes.map(\.index))
                    } label: {
                        Text("全选")
                            .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                            .contentShape(Rectangle())
                    }
                    Button("开始下载") {
                        let chosen = episodes.filter { selectedDownloadIndices.contains($0.index) }
                        isBatchDownloadMode = false
                        selectedDownloadIndices.removeAll()
                        Task {
                            for ep in chosen {
                                await store.enqueueBiliDownload(card: det.card, episode: ep)
                            }
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .disabled(selectedDownloadIndices.isEmpty)
                }
                .padding(12)
                .background(Color.appSurfaceCard, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            }

            let groupSize = mode == .fanqie ? 100 : VideoPlaybackEngine.defaultEpisodeGroupSize
            let needsGrouping = episodes.count > groupSize
            let groupCount = max(1, (episodes.count + groupSize - 1) / groupSize)
            let safeGroup = min(max(0, episodeGroupIndex), groupCount - 1)
            let displayedEpisodes: [CoreEpisode] = {
                guard needsGrouping else { return episodes }
                let range = VideoPlaybackEngine.episodeGroupSlice(
                    totalCount: episodes.count,
                    groupIndex: safeGroup,
                    groupSize: groupSize
                )
                return Array(episodes[range])
            }()

            if needsGrouping {
                EpisodeGroupBar(
                    totalCount: episodes.count,
                    groupSize: groupSize,
                    selectedGroup: $episodeGroupIndex,
                    accentColor: mode.accentColor(for: scheme),
                    onAccentColor: mode.onAccentColor(for: scheme),
                    inactiveBackground: Color.appSurfaceControl,
                    inactiveForeground: .primary
                )
            }

            let minColWidth: CGFloat = mode == .fanqie || wideVideo ? 220 : 124
            LazyVGrid(columns: [GridItem(.adaptive(minimum: minColWidth), spacing: 10)], spacing: 10) {
                ForEach(displayedEpisodes, id: \.stableID) { ep in
                    let isResume = ep.index == det.resumeEpisodeIndex
                    let isChecked = selectedDownloadIndices.contains(ep.index)
                    Button {
                        if isBatchDownloadMode {
                            if isChecked { selectedDownloadIndices.remove(ep.index) }
                            else { selectedDownloadIndices.insert(ep.index) }
                        } else {
                            Task {
                                await store.openCardForPlayback(det.card, episodeIndex: ep.index, episodeId: ep.id, routeId: selectedRouteID)
                            }
                        }
                    } label: {
                        HStack(spacing: 6) {
                            if isBatchDownloadMode {
                                Image(systemName: isChecked ? "checkmark.circle.fill" : "circle")
                                    .foregroundStyle(isChecked ? Color.accentColor : .secondary)
                                    .accessibilityHidden(true)
                            }
                            Text(ep.title.isEmpty ? "第 \(ep.index + 1) 集" : ep.title)
                                .font(.subheadline.weight(isResume ? .semibold : .regular))
                                .lineLimit(wideVideo ? 2 : 1)
                            Spacer(minLength: 0)
                        }
                        .padding(.horizontal, 12)
                        .padding(.vertical, 10)
                        .frame(minHeight: PlatformMetrics.minTouchTarget)
                        .contentShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                        .background(
                            isResume ? mode.accentColor(for: scheme).opacity(0.16) : Color.appSurfaceCard,
                            in: RoundedRectangle(cornerRadius: 10, style: .continuous)
                        )
                        .overlay(
                            RoundedRectangle(cornerRadius: 10, style: .continuous)
                                .strokeBorder(isResume ? mode.accentColor(for: scheme) : Color.appHairline, lineWidth: isResume ? 1.2 : 0.5)
                        )
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(isBatchDownloadMode ? (isChecked ? .isSelected : []) : (isResume ? .isSelected : []))
                }
            }
        }
    }

    @ViewBuilder
    private func relatedSection(_ det: CoreDetail) -> some View {
        if mode == .hongguo {
            let sameWork = det.related.filter(\.isHongguoSameWork)
            let recommends = det.related.filter { !$0.isHongguoSameWork }
            VStack(alignment: .leading, spacing: 18) {
                if !sameWork.isEmpty {
                    Text("同系列 / 同原著作品 (\(sameWork.count))")
                        .font(.headline)
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 132), spacing: 14)], spacing: 16) {
                        ForEach(sameWork, id: \.stableKey) { item in
                            MediaCardView(card: item, onSelect: { onOpenRelated(item) })
                        }
                    }
                } else {
                    Text("暂无同系列或同原著作品")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                }

                if !recommends.isEmpty {
                    DisclosureGroup("查看同类猜你喜欢 (\(recommends.count))", isExpanded: $showHongguoRecommends) {
                        LazyVGrid(columns: [GridItem(.adaptive(minimum: 132), spacing: 14)], spacing: 16) {
                            ForEach(recommends, id: \.stableKey) { item in
                                MediaCardView(card: item, onSelect: { onOpenRelated(item) })
                            }
                        }
                        .padding(.top, 10)
                    }
                }
            }
        } else if det.related.isEmpty {
            ContentUnavailableView("暂无相关推荐", systemImage: "sparkles")
        } else {
            LazyVGrid(columns: [GridItem(.adaptive(minimum: mode.defaultAspectRatio >= 1.3 ? 230 : 132), spacing: 14)], spacing: 16) {
                ForEach(det.related, id: \.stableKey) { item in
                    MediaCardView(card: item, onSelect: { onOpenRelated(item) })
                        .trackYouTube(item.stableKey, in: relatedVisible, enabled: mode == .youtube) {
                            guard mode == .youtube, let detail else { return }
                            detailWindow.update(store, key: "related:" + card.id, items: detail.related, visible: relatedVisible.ids)
                        }
                }
            }
        }
    }

    private func stopComments() {
        detailWindow.reset()
        commentTask?.cancel()
        commentTask = nil
        isLoadingInitialComments = false
    }

    private func loadInitialCommentsIfNeeded(force: Bool = false) {
        guard mode != .fanqie, selectedTab == .comments,
              let det = detail, let client = store.client,
              commentTask == nil else { return }
        guard force || (!hasLoadedInitialComments && comments.isEmpty) else { return }
        let targetID = det.card.id
        commentFailed = false
        isLoadingInitialComments = true
        commentTask = Task {
            defer {
                if !Task.isCancelled {
                    commentTask = nil
                    isLoadingInitialComments = false
                }
            }
            await store.runCatalogRequest(prefetch: false) {
                do {
                    let page = try await client.comments(mode: mode, id: targetID)
                    guard !Task.isCancelled, detail?.card.id == targetID, store.client === client else { return }
                    comments = page.items
                    hasLoadedInitialComments = true
                    if mode == .youtube {
                        commentCursor = page.hasMore ? page.nextCursor : ""
                    }
                } catch {
                    if !Task.isCancelled { commentFailed = true }
                }
            }
        }
    }

    private func loadCommentsIfNeeded(manual: Bool = false) {
        guard mode == .youtube, selectedTab == .comments, let client = store.client,
              commentTask == nil, !commentCursor.isEmpty, let id = detail?.card.id,
              manual || (!commentFailed && detailWindow.needsComments(store, video: id, ids: comments.map(\.stableID), visible: commentVisible.ids)) else { return }
        let token = commentCursor
        commentFailed = false
        commentTask = Task {
            defer { if !Task.isCancelled { commentTask = nil } }
            await store.runCatalogRequest(prefetch: !manual) {
                do {
                    let page = try await client.comments(mode: .youtube, id: id, cursor: token, prefetch: !manual)
                    guard !Task.isCancelled, token == commentCursor, detail?.card.id == id, store.client === client else { return }
                    var seen = Set(comments.map(\.stableID))
                    let fresh = page.items.filter { seen.insert($0.stableID).inserted }
                    comments.append(contentsOf: fresh)
                    if comments.count > 300 { comments.removeFirst(comments.count - 300) }
                    commentCursor = page.hasMore && page.nextCursor != token && !fresh.isEmpty ? page.nextCursor : ""
                } catch { if !Task.isCancelled { commentFailed = true } }
            }
        }
    }

    @ViewBuilder
    private var commentsSection: some View {
        if isLoadingInitialComments && comments.isEmpty {
            AsyncLoadStateView(.loading("正在加载评论…"), topPadding: 30)
        } else if commentFailed && comments.isEmpty {
            AsyncLoadStateView(.error(title: "评论加载失败", message: "请检查网络后重试", retryTitle: "重试"), topPadding: 20) {
                loadInitialCommentsIfNeeded(force: true)
            }
        } else if comments.isEmpty {
            AsyncLoadStateView(.empty(title: "暂无评论", systemImage: "text.bubble", description: ""), topPadding: 30)
        } else {
            LazyVStack(alignment: .leading, spacing: 12) {
                ForEach(comments, id: \.stableID) { c in
                    VStack(alignment: .leading, spacing: 6) {
                        HStack {
                            Text(c.author)
                                .font(.subheadline.weight(.semibold))
                            if c.isAuthor {
                                Text("作者")
                                    .font(.caption2.weight(.semibold))
                                    .foregroundStyle(Color.brandOnAccent(for: scheme))
                                    .padding(.horizontal, 6)
                                    .padding(.vertical, 2)
                                    .background(Color.brandAccent(for: scheme), in: Capsule())
                            }
                            Spacer()
                            Text(c.timeText)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        Text(c.text)
                            .font(.body)
                        HStack(spacing: 14) {
                            Label("\(c.likeCount)", systemImage: c.liked ? "hand.thumbsup.fill" : "hand.thumbsup")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            if c.replyCount > 0 {
                                Label("\(c.replyCount) 条回复", systemImage: "bubble.right")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                    }
                    .padding(14)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Color.appSurfaceCard, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                    .trackYouTube(c.stableID, in: commentVisible, enabled: mode == .youtube) {
                        loadCommentsIfNeeded()
                    }
                }
                if mode == .youtube && !commentCursor.isEmpty {
                    if commentFailed {
                        Button {
                            loadCommentsIfNeeded(manual: true)
                        } label: {
                            Text("重试加载评论")
                                .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.bordered)
                    } else if commentTask == nil {
                        PageBoundary { loadCommentsIfNeeded(manual: true) }
                            .frame(height: 1).id(commentCursor)
                    }
                }
            }
        }
    }

    private var ximalayaAlbumRuleSheet: some View {
        let current = store.preferences.ximalayaAlbumRules[card.id] ?? AlbumAudioRule()
        return NavigationStack {
            Form {
                Section("跳过片头与片尾（仅对本专辑生效）") {
                    Stepper("跳过片头：\(current.skipIntroSec) 秒", value: Binding(
                        get: { current.skipIntroSec },
                        set: { store.updateXimalayaAlbumRule(albumID: card.id, rule: AlbumAudioRule(skipIntroSec: max(0, $0), skipOutroSec: current.skipOutroSec, playbackRate: current.playbackRate)) }
                    ), in: 0...180, step: 5)
                    Stepper("跳过片尾：\(current.skipOutroSec) 秒", value: Binding(
                        get: { current.skipOutroSec },
                        set: { store.updateXimalayaAlbumRule(albumID: card.id, rule: AlbumAudioRule(skipIntroSec: current.skipIntroSec, skipOutroSec: max(0, $0), playbackRate: current.playbackRate)) }
                    ), in: 0...180, step: 5)
                }
                Section("专辑记忆倍速") {
                    Picker("播放倍速", selection: Binding(
                        get: { current.playbackRate },
                        set: { store.updateXimalayaAlbumRule(albumID: card.id, rule: AlbumAudioRule(skipIntroSec: current.skipIntroSec, skipOutroSec: current.skipOutroSec, playbackRate: $0)) }
                    )) {
                        PlaybackSpeed.options(PlaybackSpeed.audio)
                    }
                }
            }
            .navigationTitle("专辑播放记忆")
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成") { showAlbumRuleSheet = false }
                }
            }
        }
        #if os(macOS)
        .frame(minWidth: 360, minHeight: 280)
        #endif
    }

    private func tabLabel(_ tab: DetailTab, det: CoreDetail) -> String {
        switch tab {
        case .episodes:
            mode == .fanqie ? "目录 (\(episodes.count))" : (wideVideo && det.routes.contains { $0.name.contains("合集") } ? "合集" : "选集")
        case .related:
            mode == .hongguo ? "相关作品 (\(det.related.filter(\.isHongguoSameWork).count))" : "相关推荐"
        case .comments:
            mode == .fanqie ? "书评" : "评论"
        }
    }

    private func applyDetail(_ det: CoreDetail, preserveSelection: Bool = false) {
        var resolved = det
        if resolved.card.cover.isEmpty { resolved.card.cover = card.cover }
        detail = resolved
        if !preserveSelection || selectedRouteID.isEmpty || !resolved.routes.contains(where: { $0.id == selectedRouteID }) {
            selectedRouteID = resolved.resumeRouteId.isEmpty ? (resolved.routes.first?.id ?? "") : resolved.resumeRouteId
            if wideVideo && episodes.count <= 1 {
                if let collection = resolved.routes.first(where: { $0.episodes.count > 1 }) {
                    selectedRouteID = collection.id
                } else if !preserveSelection {
                    selectedTab = .related
                }
            }
        }
        let resumePos = episodes.firstIndex(where: { $0.index == resolved.resumeEpisodeIndex }) ?? 0
        episodeGroupIndex = VideoPlaybackEngine.episodeGroupIndex(
            forPosition: resumePos,
            totalCount: episodes.count,
            groupSize: mode == .fanqie ? 100 : VideoPlaybackEngine.defaultEpisodeGroupSize
        )
        if !preserveSelection && selectedTab == .comments {
            loadInitialCommentsIfNeeded()
        }
    }

    private func scheduleDetailLoad(forceRefresh: Bool = false, keepExistingContent: Bool = false) {
        detailTask?.cancel()
        detailTask = Task { await loadDetail(forceRefresh: forceRefresh, keepExistingContent: keepExistingContent) }
    }

    private func loadDetail(forceRefresh: Bool = false, keepExistingContent: Bool = false) async {
        let ticket = UUID()
        detailRequestTicket = ticket
        let expectedCardKey = card.stableKey
        if !keepExistingContent { loadError = nil }
        if !forceRefresh, let cached = store.cachedDetail(source: card.source, id: card.id) {
            applyDetail(cached)
            isLoading = false
            return
        }
        guard let client = store.client else { return }
        if keepExistingContent {
            isRefreshingDetail = true
        } else {
            isLoading = true
        }
        defer {
            if detailRequestTicket == ticket {
                isLoading = false
                isRefreshingDetail = false
            }
        }
        await store.runCatalogRequest(prefetch: false) {
            do {
                var det = try await client.detail(card: card)
                guard !Task.isCancelled, detailRequestTicket == ticket,
                      store.client === client, card.stableKey == expectedCardKey else { return }
                if det.card.cover.isEmpty { det.card.cover = card.cover }
                store.cacheDetail(det, for: card)
                applyDetail(det, preserveSelection: keepExistingContent)
            } catch {
                guard !Task.isCancelled, detailRequestTicket == ticket,
                      card.stableKey == expectedCardKey else { return }
                if !keepExistingContent { loadError = error.localizedDescription }
            }
        }
    }

    private func toggleCollect(_ det: CoreDetail) async {
        guard let client = store.client else { return }
        let next = !det.collected
        do {
            let updated = try await client.interact(CoreInteraction(source: det.card.source, id: det.card.id, action: .collect, on: next))
            detail?.collected = updated.collected
            if let updatedDetail = detail {
                store.cacheDetail(updatedDetail, for: card)
            }
        } catch {
            store.showToast(error.localizedDescription)
        }
    }
}
