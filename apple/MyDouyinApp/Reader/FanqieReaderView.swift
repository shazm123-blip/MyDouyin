import MyDouyinKit
import SwiftUI

public struct FanqieReaderView: View {
    @Environment(AppStore.self) private var store

    public let book: CoreMediaCard
    public let onClose: () -> Void

    @Environment(\.colorScheme) private var systemScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.scenePhase) private var phase
    @ScaledMetric(relativeTo: .body) private var scale: CGFloat = 1
    #if os(iOS)
    @State private var layout: BookLayout?
    #endif
    @State private var scrollParagraph: Int?
    @State private var loadError: String?
    @AppStorage("reader.showTurnTip") private var showTip = true
    @AppStorage("reader.dayPaper") private var dayPaper: ReaderPaperTheme = .sepia
    @State private var requestedID = ""
    @State private var loadID = UUID()
    @State private var chapter: CoreReadChapter?
    @State private var toc: [CoreEpisode] = []
    @State private var officialTones: [CoreFanqieAudioTone] = []
    @Environment(\.dynamicTypeSize) private var dynamicType
    @State private var resizeTask: Task<Void, Never>?
    @State private var pages: [ReaderPageSlice] = []
    @State private var currentPageIndex: Int = 0
    @State private var showHUD = false
    @State private var showTypographySheet = false
    @State private var showTOCSheet = false
    @State private var showCommentsSheet = false
    @State private var commentParagraph: Int?
    @State private var marks: [ReaderBookmark] = []
    @State private var cachedChapterIDs: Set<String> = []
    @State private var isBatchCaching = false
    @State private var tocQuery = ""
    @State private var markError: String?
    @State private var savingMark = false
    @State private var isAutoReading = false
    @State private var autoReadTask: Task<Void, Never>?
    @State private var isLoading = true
    @State private var containerSize: CGSize = .zero

    public init(book: CoreMediaCard, onClose: @escaping () -> Void) {
        self.book = book
        self.onClose = onClose
    }

    private var settings: ReaderSettings { store.preferences.reader }
    private var theme: ReaderPaperTheme {
        settings.autoNightDarkTheme && systemScheme == .dark && !settings.paperTheme.isDark ? .charcoal : settings.paperTheme
    }
    private var isTTSActiveForCurrentChapter: Bool {
        guard store.ttsEngine.isSpeaking, let chapter else { return false }
        let activeBookID = chapter.bookId.isEmpty ? book.id : chapter.bookId
        return store.activeTTSBookID == activeBookID &&
               store.activeTTSChapter?.itemId == chapter.itemId
    }
    private var activeTTSParagraph: Int? {
        (isTTSActiveForCurrentChapter && !store.ttsEngine.isSpeakingTitle)
            ? store.ttsEngine.currentParagraphIndex
            : nil
    }

    private func toggleNight() {
        let night = theme.isDark
        if !settings.paperTheme.isDark { dayPaper = settings.paperTheme }
        store.preferences.reader.autoNightDarkTheme = false
        store.preferences.reader.paperTheme = night ? dayPaper : .charcoal
        showHUD = false
    }

    private func isDualColumn(for width: CGFloat) -> Bool {
        switch settings.columnMode {
        case .single: false
        case .dual: width >= 620
        case .automatic: width >= 820
        }
    }

    public var body: some View {
        GeometryReader { geo in
            let dual = isDualColumn(for: geo.size.width)
            ZStack {
                theme.backgroundColor.ignoresSafeArea()

                if isLoading && chapter == nil {
                    ProgressView("正在载入章节…")
                        .tint(theme.textColor)
                        .foregroundStyle(theme.textColor)
                } else if let chapter {
                    if chapter.locked && chapter.paragraphs.isEmpty {
                        ContentUnavailableView(
                            chapter.title.isEmpty ? "章节已锁定" : chapter.title,
                            systemImage: "lock.fill",
                            description: Text(chapter.notice.isEmpty ? "当前章节需要登录或订阅后阅读" : chapter.notice)
                        )
                        .foregroundStyle(theme.textColor)
                    } else if settings.pageTurnMode == .verticalScroll {
                        verticalScrollReader(chapter: chapter)
                    } else {
                        #if os(iOS)
                        if let layout, !dual, layout.pages.indices.contains(currentPageIndex) {
                            let mode: ReaderPageTurnMode = reduceMotion ? .instant : settings.pageTurnMode
                            BookPager(layout: layout, mode: mode, index: $currentPageIndex,
                                      highlightedParagraph: activeTTSParagraph,
                                      toggle: { showHUD.toggle() }, boundary: { turnPage(forward: $0) })
                                .id(ObjectIdentifier(layout))
                                .id(mode)
                                .accessibilityAction(named: "阅读菜单") { showHUD.toggle() }
                                .accessibilityAction(named: "上一页") { turnPage(forward: false) }
                                .accessibilityAction(named: "下一页") { turnPage(forward: true) }
                        } else {
                            pagedReader(chapter: chapter, size: geo.size, dualColumn: dual)
                        }
                        #else
                        pagedReader(chapter: chapter, size: geo.size, dualColumn: dual)
                        #endif
                    }
                } else {
                    ContentUnavailableView {
                        Label("无法打开章节", systemImage: "book.closed")
                    } description: { Text(loadError ?? "请检查网络后重试") } actions: {
                        Button("重试") { Task { await retryChapter() } }
                    }
                }

                // Minimal persistent footer (chapter + progress)
                VStack {
                    Spacer()
                    HStack {
                        Text(chapter?.title ?? book.title)
                            .font(.caption2)
                            .foregroundStyle(theme.secondaryColor)
                            .lineLimit(1)
                        Spacer()
                        if store.ttsEngine.isSpeaking {
                            Label(store.ttsEngine.activeEngineLabel, systemImage: "waveform")
                                .font(.caption2.weight(.medium))
                                .foregroundStyle(.orange)
                        }
                        if settings.pageTurnMode != .verticalScroll && !pages.isEmpty {
                            Text("\(currentPageIndex + 1) / \(pages.count) 页")
                                .font(.caption.monospacedDigit()).foregroundStyle(theme.secondaryColor)
                        } else if let ch = chapter, ch.total > 0 {
                            Text("第 \(ch.index + 1)/\(ch.total) 章")
                                .font(.caption2.monospacedDigit())
                                .foregroundStyle(theme.secondaryColor)
                        }
                    }
                    .padding(.horizontal, max(20, settings.horizontalMargin))
                    .padding(.bottom, 10)
                }
                .allowsHitTesting(false)

                if showTip && !showHUD && chapter != nil && !isLoading && (settings.pageTurnMode == .verticalScroll || !pages.isEmpty) {
                    VStack {
                        Spacer()
                        Text(settings.pageTurnMode == .verticalScroll ? "轻点正文打开阅读菜单" : "左右翻页 · 轻点中央打开阅读菜单")
                            .font(.footnote.weight(.medium))
                            .padding(.horizontal, 16).padding(.vertical, 12)
                            .adaptiveChrome(.regularMaterial, in: Capsule())
                            .padding(.bottom, 40)
                    }
                    .allowsHitTesting(false)
                    .task {
                        do { try await Task.sleep(for: .seconds(4)) } catch { return }
                        showTip = false
                    }
                }
                if isLoading && chapter != nil { ProgressView().padding().adaptiveChrome(.regularMaterial, in: Capsule()) }
                if let loadError, chapter != nil {
                    VStack {
                        Text(loadError)
                        Button("重试") { Task { await retryChapter() } }
                        Button("取消") { self.loadError = nil }
                    }.padding().adaptiveChrome(.regularMaterial, in: RoundedRectangle(cornerRadius: 16))
                }
                if showHUD || chapter == nil || chapter?.paragraphs.isEmpty == true {
                    readerHUDOverlay
                        .transition(.opacity)
                }
            }
            .onChange(of: geo.size, initial: true) { _, newSize in
                containerSize = newSize
                resizeTask?.cancel()
                if pages.isEmpty {
                    repaginate(for: newSize)
                } else {
                    resizeTask = Task { @MainActor in
                        do { try await Task.sleep(for: .milliseconds(100)) } catch { return }
                        repaginate(for: newSize)
                    }
                }
            }
            .onChange(of: store.preferences.reader) { old, new in
                guard old.pageTurnMode != new.pageTurnMode || old.columnMode != new.columnMode ||
                      old.fontSize != new.fontSize || old.fontFamily != new.fontFamily ||
                      old.horizontalMargin != new.horizontalMargin || old.paragraphSpacing != new.paragraphSpacing ||
                      old.lineSpacingMultiplier != new.lineSpacingMultiplier || old.paperTheme != new.paperTheme ||
                      old.autoNightDarkTheme != new.autoNightDarkTheme else { return }
                let position = old.pageTurnMode == .verticalScroll ? scrollParagraph :
                    (pages.indices.contains(currentPageIndex) ? pages[currentPageIndex].firstParagraphIndex : nil)
                repaginate(for: containerSize)
                if new.pageTurnMode == .verticalScroll {
                    scrollParagraph = position
                    if isAutoReading { toggleAutoRead() }
                } else if old.pageTurnMode == .verticalScroll {
                    currentPageIndex = pageIndex(forParagraph: position ?? 0)
                }
            }
        }
        .onChange(of: store.ttsEngine.fallbackNotice) { _, notice in
            if let notice, settings.ttsEngine == .fanqieOfficial { store.showToast(notice) }
        }
        .onChange(of: showHUD) { _, visible in if visible { showTip = false } }
        .onChange(of: systemScheme) { _, _ in repaginate(for: containerSize) }
        .onChange(of: scale) { _, _ in repaginate(for: containerSize) }
        .onChange(of: phase) { _, phase in
            if phase == .background { Task { await persistProgress() } }
        }
        .environment(\.colorScheme, theme.isDark ? .dark : .light)
        .sheet(isPresented: $showTypographySheet) { typographySheet }
        .sheet(isPresented: $showTOCSheet) { tocSheet }
        .sheet(isPresented: $showCommentsSheet) {
            NavigationStack {
                ScrollView {
                    FanqieReviews(bookID: book.id, itemID: chapter?.itemId ?? "", paragraph: commentParagraph)
                        .padding()
                }
                .navigationTitle(commentParagraph == nil ? "本章评论" : "段落评论")
                .toolbar { Button("关闭") { showCommentsSheet = false } }
            }
        }
        .task {
            do { marks = try await store.client?.bookmarks(book: book.id) ?? [] }
            catch { if !Task.isCancelled { markError = error.localizedDescription } }
        }
        .alert("书签操作失败", isPresented: Binding(get: { markError != nil }, set: { if !$0 { markError = nil } })) {
            Button("知道了") { markError = nil }
        } message: { Text(markError ?? "") }
        .task(id: "\(chapter?.itemId ?? "")-\(currentPageIndex)-\(scrollParagraph ?? 0)") {
            guard chapter != nil else { return }
            do { try await Task.sleep(for: .seconds(1)) } catch { return }
            await persistProgress()
        }
        .task(id: book.id) {
            let initial = store.activeReaderInitialItemID
            store.activeReaderInitialItemID = ""
            await loadBookAndChapter(itemID: initial)
        }
        .onChange(of: store.activeReaderSyncedChapter?.itemId) { _, newItemID in
            guard let synced = store.activeReaderSyncedChapter,
                  let newItemID,
                  !newItemID.isEmpty,
                  store.activeTTSBookID == (chapter?.bookId.isEmpty == false ? chapter?.bookId : book.id),
                  synced.itemId != chapter?.itemId else { return }
            loadID = UUID()
            isLoading = false
            chapter = synced
            cachedChapterIDs.insert(synced.itemId)
            repaginate(for: containerSize)
            currentPageIndex = 0
            scrollParagraph = 0
            schedulePrefetch()
        }
        .onChange(of: store.ttsEngine.currentParagraphIndex) { _, _ in
            followTTSPosition(animated: true)
        }
        .onChange(of: store.ttsEngine.currentParagraphProgress) { _, _ in
            followTTSPosition(animated: true)
        }
        .onChange(of: store.ttsEngine.isSpeakingTitle) { _, _ in
            followTTSPosition(animated: true)
        }
        .onChange(of: store.ttsEngine.isSpeaking) { _, speaking in
            if speaking {
                followTTSPosition(animated: true)
            }
        }
        .onChange(of: store.preferences.reader.prefetchChapterCount) { _, _ in
            schedulePrefetch()
        }
        .onDisappear {
            resizeTask?.cancel()
            autoReadTask?.cancel()
            if !isTTSActiveForCurrentChapter {
                store.cancelFanqiePrefetch()
            }
            Task {
                await persistProgress()
                await store.refreshHistory()
            }
        }
        .focusable()
        .onKeyPress(.leftArrow) {
            turnPage(forward: false)
            return .handled
        }
        .onKeyPress(.rightArrow) {
            turnPage(forward: true)
            return .handled
        }
        .onKeyPress(.escape) {
            onClose()
            return .handled
        }
    }

    private func pagedReader(chapter: CoreReadChapter, size: CGSize, dualColumn: Bool) -> some View {
        let step = dualColumn ? 2 : 1
        let leftIndex = min(currentPageIndex, max(0, pages.count - 1))
        let rightIndex = leftIndex + 1

        return ZStack {
            HStack(spacing: 36) {
                if leftIndex < pages.count {
                    pageTextView(pages[leftIndex])
                        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                }
                if dualColumn {
                    Divider().background(theme.secondaryColor.opacity(0.25))
                    if rightIndex < pages.count {
                        pageTextView(pages[rightIndex])
                            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                    } else {
                        Spacer().frame(maxWidth: .infinity)
                    }
                }
            }
            .padding(.horizontal, settings.horizontalMargin)
            .padding(.top, 28)
            .padding(.bottom, 38)
            .id("\(chapter.itemId)-\(leftIndex)-\(dualColumn)")
            .transition(pageTransition)

            // Three-zone tap targets: left (prev), center (HUD), right (next)
            HStack(spacing: 0) {
                Color.clear
                    .contentShape(Rectangle())
                    .onTapGesture { turnPage(forward: false, step: step) }
                Color.clear
                    .contentShape(Rectangle())
                    .onTapGesture {
                        withAnimation(.easeInOut(duration: 0.16)) { showHUD.toggle() }
                    }
                Color.clear
                    .contentShape(Rectangle())
                    .onTapGesture { turnPage(forward: true, step: step) }
            }
        }
    }

    private func verticalScrollReader(chapter: CoreReadChapter) -> some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: settings.paragraphSpacing) {
                Text(chapter.title)
                    .font(readerFont(size: settings.fontSize + 5, weight: .bold))
                    .foregroundStyle(isTTSActiveForCurrentChapter && store.ttsEngine.isSpeakingTitle ? Color.orange : theme.textColor)
                    .padding(.bottom, 8)

                ForEach(Array(chapter.paragraphs.enumerated()), id: \.offset) { idx, para in
                    let speakingThis = activeTTSParagraph == idx
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text("　　\(para)")
                            .font(readerFont(size: settings.fontSize, weight: .regular))
                            .lineSpacing(settings.fontSize * max(0.2, settings.lineSpacingMultiplier - 1.0))
                            .foregroundStyle(speakingThis ? Color.orange : theme.textColor)
                        if settings.showParagraphCommentBadges {
                            Button {
                                commentParagraph = idx
                                showCommentsSheet = true
                            } label: {
                                Image(systemName: "text.bubble")
                                    .font(.caption2)
                                    .foregroundStyle(theme.secondaryColor.opacity(0.65))
                                    .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                                    .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel("查看第 \(idx + 1) 段评论")
                        }
                    }
                }

                HStack(spacing: 14) {
                    if !chapter.prevId.isEmpty {
                        Button("上一章") { Task { await loadChapter(itemID: chapter.prevId) } }
                            .buttonStyle(.bordered)
                    }
                    Spacer()
                    Button("本章评论") { commentParagraph = nil; showCommentsSheet = true }
                        .buttonStyle(.bordered)
                    Spacer()
                    if !chapter.nextId.isEmpty {
                        Button("下一章") { Task { await loadChapter(itemID: chapter.nextId) } }
                            .buttonStyle(.borderedProminent)
                    }
                }
                .padding(.top, 28)
                .padding(.bottom, 60)
            }
            .scrollTargetLayout()
            .padding(.horizontal, settings.horizontalMargin)
            .padding(.top, 28)
        }
        .scrollPosition(id: $scrollParagraph, anchor: .top)
        .onTapGesture {
            withAnimation(.easeInOut(duration: 0.16)) { showHUD.toggle() }
        }
    }

    private func pageTextView(_ slice: ReaderPageSlice) -> some View {
        Text(pageAttributedText(slice))
            .font(readerFont(size: settings.fontSize, weight: .regular))
            .lineSpacing(settings.fontSize * max(0.2, settings.lineSpacingMultiplier - 1.0))
            .foregroundStyle(theme.textColor)
            .multilineTextAlignment(.leading)
    }

    private func pageAttributedText(_ slice: ReaderPageSlice) -> AttributedString {
        var attributed = AttributedString(slice.text)
        guard let activePara = activeTTSParagraph,
              let span = slice.paragraphSpans.first(where: { $0.paragraphIndex == activePara }),
              span.utf16Length > 0 else {
            return attributed
        }
        let nsText = slice.text as NSString
        let start = min(max(0, span.utf16Location), nsText.length)
        let end = min(nsText.length, start + span.utf16Length)
        guard end > start,
              let strRange = Range(NSRange(location: start, length: end - start), in: slice.text),
              let lower = AttributedString.Index(strRange.lowerBound, within: attributed),
              let upper = AttributedString.Index(strRange.upperBound, within: attributed) else {
            return attributed
        }
        attributed[lower..<upper].backgroundColor = Color.orange.opacity(theme.isDark ? 0.24 : 0.18)
        return attributed
    }

    private var pageTransition: AnyTransition {
        if reduceMotion { return .identity }
        return switch settings.pageTurnMode {
        #if os(iOS)
        case .curl: .move(edge: .trailing)
        #endif
        case .instant, .verticalScroll: .identity
        case .slide: .asymmetric(insertion: .move(edge: .trailing), removal: .move(edge: .leading))
        case .cover: .move(edge: .trailing)
        }
    }

    private var readerHUDOverlay: some View {
        let compact = containerSize.width < 500
        return VStack {
            // Top bar
            HStack(spacing: compact ? 3 : 12) {
                Button {
                    onClose()
                } label: {
                    Label("返回", systemImage: "chevron.backward")
                        .font(.subheadline.weight(.medium))
                }
                .buttonStyle(.bordered)
                .clipShape(Capsule())
                .fixedSize(horizontal: true, vertical: false)

                VStack(alignment: .leading, spacing: 2) {
                    Text(book.title)
                        .font(.subheadline.weight(.semibold))
                        .lineLimit(compact ? 2 : 1)
                    if let ch = chapter {
                        Text(ch.title)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                }

                .frame(maxWidth: .infinity, alignment: .leading)

                Button {
                    Task { await toggleMark() }
                } label: {
                    Label(currentMark == nil ? "添加书签" : "移除书签",
                          systemImage: currentMark == nil ? "bookmark" : "bookmark.fill")
                        .labelStyle(.iconOnly).frame(width: 44, height: 44)
                }.disabled(savingMark || chapter?.paragraphs.isEmpty != false)
                Button(action: toggleNight) {
                    Label(theme.isDark ? "日间模式" : "夜间模式", systemImage: theme.isDark ? "sun.max" : "moon")
                        .labelStyle(.iconOnly).frame(width: 44, height: 44)
                }
                Menu {
                    Button("缓存后 10 章") { startBatchCache(count: 10) }
                    Button("缓存后 50 章") { startBatchCache(count: 50) }
                    Button("缓存后 100 章") { startBatchCache(count: 100) }
                    Button("缓存全本") { startBatchCache(count: nil) }
                } label: {
                    Label("缓存章节", systemImage: isBatchCaching ? "arrow.down.circle.fill" : "arrow.down.circle")
                        .labelStyle(.iconOnly).frame(width: 44, height: 44)
                }
                .disabled(isBatchCaching || toc.isEmpty)
                Menu {
                    Button("查看章评") { commentParagraph = nil; showCommentsSheet = true }
                    Toggle("滚动模式显示段评", isOn: Bindable(store).preferences.reader.showParagraphCommentBadges)
                } label: {
                    Label("评论", systemImage: "text.bubble").labelStyle(.iconOnly).frame(width: 44, height: 44)
                }
            }
            .padding(.horizontal, compact ? 10 : 20)
            .padding(.vertical, 12)
            .adaptiveChrome(.regularMaterial)

            Spacer()

            // Bottom reader toolbar
            VStack(spacing: 12) {
                if let ch = chapter {
                    HStack {
                        Button("上一章") { Task { await loadChapter(itemID: ch.prevId) } }
                            .disabled(ch.prevId.isEmpty)
                        Spacer()
                        Text("第 \(ch.index + 1) / \(max(ch.total, 1)) 章")
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                        Spacer()
                        Button("下一章") { Task { await loadChapter(itemID: ch.nextId) } }
                            .disabled(ch.nextId.isEmpty)
                    }
                }

                HStack(spacing: 4) {
                    Button { showTOCSheet = true } label: {
                        VStack(spacing: 4) {
                            Image(systemName: "list.bullet")
                            Text("目录").font(.caption2)
                        }
                    }
                    .buttonStyle(.plain).frame(minWidth: 44, minHeight: 44)

                    Spacer()

                    Button { toggleTTS() } label: {
                        VStack(spacing: 4) {
                            Image(systemName: store.ttsEngine.isSpeaking ? "stop.circle.fill" : "headphones")
                                .foregroundStyle(store.ttsEngine.isSpeaking ? .orange : .primary)
                            Text(store.ttsEngine.isSpeaking ? "停听书" : "听书").font(.caption2)
                        }
                    }
                    .buttonStyle(.plain).frame(minWidth: 44, minHeight: 44)

                    Spacer()

                    Button { toggleAutoRead(); showHUD = false } label: {
                        VStack(spacing: 4) {
                            Image(systemName: isAutoReading ? "pause.circle.fill" : "play.circle")
                                .foregroundStyle(isAutoReading ? Color.accentColor : .primary)
                            Text(isAutoReading ? "暂停" : "自动").font(.caption2)
                        }
                    }
                    .buttonStyle(.plain).frame(minWidth: 44, minHeight: 44)
                    .disabled(settings.pageTurnMode == .verticalScroll)

                    Spacer()

                    Button { showTypographySheet = true } label: {
                        VStack(spacing: 4) {
                            Image(systemName: "textformat.size")
                            Text("排版").font(.caption2)
                        }
                    }
                    .buttonStyle(.plain).frame(minWidth: 44, minHeight: 44)
                }
                .padding(.horizontal, 12)
            }
            .padding(.horizontal, 20)
            .padding(.vertical, 14)
            .adaptiveChrome(.regularMaterial)
        }
    }

    private var typographySheet: some View {
        NavigationStack {
            Form {
                Section("纸张与夜间模式") {
                    Toggle("跟随系统深色模式", isOn: Bindable(store).preferences.reader.autoNightDarkTheme)
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: dynamicType.isAccessibilitySize ? 112 : 48), spacing: 8)], spacing: 12) {
                        ForEach(ReaderPaperTheme.allCases) { item in
                            Button {
                                store.preferences.reader.autoNightDarkTheme = false
                                store.preferences.reader.paperTheme = item
                            } label: {
                                VStack(spacing: 4) {
                                    Circle()
                                        .fill(item.backgroundColor)
                                        .frame(width: 34, height: 34)
                                        .overlay(
                                            Circle().strokeBorder(
                                                theme == item ? Color.accentColor : Color.primary.opacity(0.2),
                                                lineWidth: theme == item ? 2.5 : 1
                                            )
                                        )
                                        .overlay {
                                            if theme == item {
                                                Image(systemName: "checkmark").font(.body.bold())
                                                    .foregroundStyle(item.textColor)
                                            }
                                        }
                                    Text(item.displayName)
                                        .font(.caption2)
                                        .foregroundStyle(.primary)
                                }
                                .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel(item.displayName)
                            .accessibilityAddTraits(theme == item ? .isSelected : [])
                            .frame(maxWidth: .infinity)
                        }
                    }
                    .padding(.vertical, 4)
                }

                Section("翻页与分栏") {
                    Picker("翻页方式", selection: Binding(
                        get: { store.preferences.reader.pageTurnMode },
                        set: { store.preferences.reader.pageTurnMode = $0 }
                    )) {
                        ForEach(ReaderPageTurnMode.allCases) { m in Text(m.displayName).tag(m) }
                    }
                    Picker("大屏分栏（iPad / Mac）", selection: Binding(
                        get: { store.preferences.reader.columnMode },
                        set: { store.preferences.reader.columnMode = $0 }
                    )) {
                        ForEach(ReaderColumnMode.allCases) { c in Text(c.displayName).tag(c) }
                    }
                }

                Section("字体、字号与间距") {
                    Picker("正文字体", selection: Binding(
                        get: { store.preferences.reader.fontFamily },
                        set: { store.preferences.reader.fontFamily = $0 }
                    )) {
                        ForEach(ReaderFontFamily.allCases) { f in Text(f.displayName).tag(f) }
                    }
                    Stepper("字号：\(Int(settings.fontSize)) pt", value: Binding(
                        get: { store.preferences.reader.fontSize },
                        set: { store.preferences.reader.fontSize = $0 }
                    ), in: 14...32, step: 1)
                    Slider(value: Binding(
                        get: { store.preferences.reader.lineSpacingMultiplier },
                        set: { store.preferences.reader.lineSpacingMultiplier = $0 }
                    ), in: 1.2...2.2, step: 0.05) {
                        Text("行距 \(String(format: "%.2fx", settings.lineSpacingMultiplier))")
                    }
                    Stepper("段距：\(Int(settings.paragraphSpacing)) pt", value: Binding(
                        get: { store.preferences.reader.paragraphSpacing },
                        set: { store.preferences.reader.paragraphSpacing = $0 }
                    ), in: 4...28, step: 2)
                    Stepper("左右边距：\(Int(settings.horizontalMargin)) pt", value: Binding(
                        get: { store.preferences.reader.horizontalMargin },
                        set: { store.preferences.reader.horizontalMargin = $0 }
                    ), in: 12...48, step: 4)
                }

                Section("自动与听书") {
                    Stepper("自动翻页速度：\(settings.autoReadCPM) 字/分", value: Binding(
                        get: { store.preferences.reader.autoReadCPM },
                        set: { store.preferences.reader.autoReadCPM = $0 }
                    ), in: 200...900, step: 30)

                    Picker("听书引擎", selection: Binding(
                        get: { store.preferences.reader.ttsEngine },
                        set: { store.preferences.reader.ttsEngine = $0 }
                    )) {
                        ForEach(ReaderTTSEngine.allCases) { e in Text(e.displayName).tag(e) }
                    }

                    if settings.ttsEngine == .fanqieOfficial {
                        if !officialTones.isEmpty {
                            Picker("番茄官方音色", selection: Binding(
                                get: { store.preferences.reader.fanqieToneID },
                                set: { id in
                                    let bookID = chapter.flatMap { $0.bookId.isEmpty ? nil : $0.bookId } ?? book.id
                                    store.selectFanqieTone(id, bookID: bookID)
                                }
                            )) {
                                Text("默认推荐音色").tag(Int64(0))
                                ForEach(officialTones) { tone in
                                    Text(tone.label).tag(tone.id)
                                }
                            }
                        }
                        Slider(value: Binding(
                            get: { store.preferences.reader.fanqiePlaybackRate },
                            set: {
                                store.preferences.reader.fanqiePlaybackRate = $0
                                store.ttsEngine.updatePlaybackRate($0)
                            }
                        ), in: 0.75...2.5, step: 0.05) {
                            Text("朗读倍速 \(String(format: "%.2fx", settings.fanqiePlaybackRate))")
                        }
                    }

                    Toggle("显示行尾段评气泡", isOn: Binding(
                        get: { store.preferences.reader.showParagraphCommentBadges },
                        set: { store.preferences.reader.showParagraphCommentBadges = $0 }
                    ))
                }

                Section("离线预缓存") {
                    Picker("自动预缓存后续章节", selection: Binding(
                        get: { store.preferences.reader.prefetchChapterCount },
                        set: { store.preferences.reader.prefetchChapterCount = $0 }
                    )) {
                        ForEach(ReaderSettings.prefetchChapterOptions, id: \.self) { count in
                            Text(count == 0 ? "关闭" : "后 \(count) 章").tag(count)
                        }
                    }

                    HStack {
                        Text("本书已缓存")
                        Spacer()
                        Text("\(cachedChapterIDs.count) / \(max(toc.count, chapter?.total ?? cachedChapterIDs.count)) 章")
                            .foregroundStyle(.secondary)
                            .monospacedDigit()
                    }

                    HStack(spacing: 10) {
                        Button("缓存后 20 章") { startBatchCache(count: 20) }
                            .buttonStyle(.bordered)
                            .disabled(isBatchCaching || toc.isEmpty)
                        Button("缓存后 50 章") { startBatchCache(count: 50) }
                            .buttonStyle(.bordered)
                            .disabled(isBatchCaching || toc.isEmpty)
                        Button("缓存全本") { startBatchCache(count: nil) }
                            .buttonStyle(.borderedProminent)
                            .disabled(isBatchCaching || toc.isEmpty)
                    }
                }
            }
            .navigationTitle("阅读排版与听书设置")
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成") { showTypographySheet = false }
                }
            }
        }
        #if os(macOS)
        .frame(minWidth: 420, minHeight: 520)
        #endif
    }

    private var position: Int {
        if settings.pageTurnMode == .verticalScroll { return scrollParagraph ?? 0 }
        return pages.indices.contains(currentPageIndex) ? pages[currentPageIndex].firstParagraphIndex : 0
    }

    private var currentMark: ReaderBookmark? {
        marks.first { $0.itemID == chapter?.itemId && $0.paragraph == position }
    }

    private func toggleMark() async {
        guard !savingMark, let client = store.client, let chapter,
              chapter.paragraphs.indices.contains(position) else { return }
        savingMark = true
        defer { savingMark = false }
        do {
            if let mark = currentMark {
                try await client.deleteBookmark(book: book.id, id: mark.id)
                marks.removeAll { $0.id == mark.id }
            } else {
                let mark = ReaderBookmark(itemID: chapter.itemId, paragraph: position, title: chapter.title,
                                          snippet: String(chapter.paragraphs[position].prefix(68)))
                marks = try await client.addBookmark(book: book.id, mark: mark)
            }
        } catch { markError = error.localizedDescription }
    }

    private func goTo(_ id: String, paragraph: Int = 0) {
        showTOCSheet = false
        tocQuery = ""
        Task { await loadChapter(itemID: id, targetParagraph: paragraph) }
    }

    private var tocSheet: some View {
        NavigationStack {
            ScrollViewReader { proxy in
                List {
                    if !marks.isEmpty && tocQuery.isEmpty {
                        Section("书签") {
                            ForEach(marks) { mark in
                                Button { goTo(mark.itemID, paragraph: mark.paragraph) } label: {
                                    VStack(alignment: .leading) {
                                        Label(mark.title ?? "书签", systemImage: "bookmark.fill")
                                        Text(mark.snippet ?? "").lineLimit(2).font(.caption).foregroundStyle(.secondary)
                                    }
                                }
                            }
                        }
                    }
                    if !tocQuery.isEmpty, let chapter {
                        Section("本章正文") {
                            ForEach(chapter.paragraphs.indices.filter { chapter.paragraphs[$0].localizedStandardContains(tocQuery) }, id: \.self) { index in
                                Button { goTo(chapter.itemId, paragraph: index) } label: {
                                    Text(chapter.paragraphs[index]).lineLimit(3)
                                }
                            }
                        }
                    }
                    Section(cachedChapterIDs.isEmpty ? "章节（\(toc.count)）" : "章节（\(toc.count) · 已缓存 \(cachedChapterIDs.count)）") {
                        ForEach(toc.filter { tocQuery.isEmpty || $0.title.localizedStandardContains(tocQuery) }) { ep in
                            Button { goTo(ep.id) } label: {
                                HStack {
                                    Text(ep.title)
                                        .fontWeight(ep.id == chapter?.itemId ? .bold : .regular)
                                        .foregroundStyle(ep.id == chapter?.itemId ? Color.accentColor : .primary)
                                    Spacer()
                                    if cachedChapterIDs.contains(ep.id) {
                                        Image(systemName: "arrow.down.circle.fill")
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                            .accessibilityLabel("已缓存")
                                    }
                                }
                            }.id(ep.id)
                        }
                    }
                }
                .onChange(of: toc.count, initial: true) { _, _ in
                    if marks.isEmpty, let id = chapter?.itemId { proxy.scrollTo(id, anchor: .center) }
                }
            }
            .searchable(text: $tocQuery, prompt: "搜索章节或本章正文")
            .navigationTitle("目录与书签")
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("关闭") { showTOCSheet = false } }
            }
        }
        .onDisappear { tocQuery = "" }
        #if os(macOS)
        .frame(minWidth: 380, minHeight: 480)
        #endif
    }

    private func readerFont(size: Double, weight: Font.Weight) -> Font {
        switch settings.fontFamily {
        case .systemSans: .system(size: size, weight: weight, design: .default)
        case .serif: .system(size: size, weight: weight, design: .serif)
        case .rounded: .system(size: size, weight: weight, design: .rounded)
        case .kaiti: .custom("STKaiti", size: size)
        }
    }

    private func repaginate(for size: CGSize) {
        guard let chapter, size.width >= 100, size.height >= 160 else { return }
        let anchoredParagraph = position
        guard settings.pageTurnMode != .verticalScroll else {
            pages = []
            #if os(iOS)
            layout = nil
            #endif
            return
        }
        let dual = isDualColumn(for: size.width)
        #if os(iOS)
        if !dual && settings.pageTurnMode != .verticalScroll {
            let anchor = layout.flatMap { $0.starts.indices.contains(currentPageIndex) ? $0.starts[currentPageIndex] : nil }
            let next = BookLayout(chapter: chapter, size: size, settings: settings, theme: theme, scale: min(2, scale))
            layout = next
            pages = next.pages
            currentPageIndex = anchor.flatMap { offset in next.starts.lastIndex { $0 <= offset } }
                ?? pageIndex(forParagraph: anchoredParagraph)
            if isTTSActiveForCurrentChapter {
                followTTSPosition(animated: false)
            }
            return
        }
        layout = nil
        #endif
        let horizontalPad = settings.horizontalMargin * 2 + (dual ? 37 : 0)
        let colWidth = dual ? (size.width - horizontalPad) / 2.0 : (size.width - horizontalPad)
        let colHeight = max(120, size.height - 80)

        pages = CoreTextPaginator.paginate(
            chapterTitle: chapter.title,
            paragraphs: chapter.paragraphs,
            pageSize: CGSize(width: colWidth, height: colHeight),
            fontSize: settings.fontSize,
            lineSpacingMultiplier: settings.lineSpacingMultiplier,
            paragraphSpacing: settings.paragraphSpacing
        )
        currentPageIndex = pageIndex(forParagraph: anchoredParagraph)
        if isTTSActiveForCurrentChapter {
            followTTSPosition(animated: false)
        }
    }

    private func turnPage(forward: Bool, step: Int = 1) {
        guard let chapter, !isLoading else { return }
        let anim: Animation? = reduceMotion || settings.pageTurnMode == .instant ? nil : .easeOut(duration: 0.2)
        withAnimation(anim) {
            if forward {
                if currentPageIndex + step < pages.count {
                    currentPageIndex += step
                } else if !chapter.nextId.isEmpty {
                    Task { await loadChapter(itemID: chapter.nextId) }
                }
            } else {
                if currentPageIndex - step >= 0 {
                    currentPageIndex -= step
                } else if !chapter.prevId.isEmpty {
                    Task { await loadChapter(itemID: chapter.prevId, landAtEnd: true) }
                }
            }
        }
    }

    private func toggleAutoRead() {
        isAutoReading.toggle()
        autoReadTask?.cancel()
        autoReadTask = nil
        guard isAutoReading else { return }
        if store.ttsEngine.isSpeaking {
            store.ttsEngine.stop()
        }
        autoReadTask = Task { @MainActor in
            while isAutoReading && !Task.isCancelled {
                let chars = pages.indices.contains(currentPageIndex) ? max(80, pages[currentPageIndex].text.count) : 200
                let cpm = max(150, Double(settings.autoReadCPM))
                let seconds = max(3.0, (Double(chars) / cpm) * 60.0)
                try? await Task.sleep(for: .seconds(seconds))
                guard isAutoReading && !Task.isCancelled else { break }
                turnPage(forward: true, step: isDualColumn(for: containerSize.width) ? 2 : 1)
            }
        }
    }

    private func toggleTTS() {
        if store.ttsEngine.isSpeaking {
            store.ttsEngine.stop()
            return
        }
        if isAutoReading {
            toggleAutoRead()
        }
        guard let chapter else { return }
        let startPara = position
        let activeBookId = chapter.bookId.isEmpty ? book.id : chapter.bookId
        store.startFanqieTTS(bookID: activeBookId, chapter: chapter, fromParagraph: startPara)
    }

    private func loadBookAndChapter(itemID: String) async {
        cachedChapterIDs = await OfflineBookCache.shared.cachedItemIDs(bookId: book.id)
        if itemID.isEmpty, store.ttsEngine.isSpeaking,
           store.activeTTSBookID == book.id,
           let activeChapter = store.activeTTSChapter, !activeChapter.itemId.isEmpty {
            await loadChapter(itemID: activeChapter.itemId, targetParagraph: store.ttsEngine.currentParagraphIndex)
        } else {
            let saved = UserDefaults.standard.dictionary(forKey: "reader.position." + book.id)
            if itemID.isEmpty, let last = saved?["item"] as? String,
               await OfflineBookCache.shared.chapter(bookId: book.id, itemId: last) != nil {
                await loadChapter(itemID: last)
            } else {
                await loadChapter(itemID: itemID)
            }
        }
        if let client = store.client {
            async let detTask = try? client.detail(card: book)
            async let tonesTask = try? client.fanqieAudioTones(bookId: book.id)
            if let det = await detTask {
                toc = det.routes.first?.episodes ?? []
                schedulePrefetch()
            }
            if let toneResp = await tonesTask {
                officialTones = toneResp.tones
            }
        }
    }

    private func schedulePrefetch() {
        guard let chapter, !chapter.paragraphs.isEmpty else { return }
        let count = settings.prefetchChapterCount
        guard count > 0 else {
            store.cancelFanqiePrefetch()
            return
        }
        store.prefetchFanqieChapters(
            book: book,
            currentChapter: chapter,
            toc: toc,
            count: count
        ) { cachedID in
            cachedChapterIDs.insert(cachedID)
        }
    }

    private func startBatchCache(count: Int?) {
        guard !isBatchCaching, !toc.isEmpty else { return }
        let startIdx: Int
        if let currentID = chapter?.itemId,
           let pos = toc.firstIndex(where: { $0.id == currentID }) {
            startIdx = count == nil ? 0 : min(toc.count, pos + 1)
        } else {
            startIdx = 0
        }
        isBatchCaching = true
        Task {
            await store.cacheFanqieChapters(book: book, chapters: toc, startIndex: startIdx, count: count)
            let targetBookID = (chapter?.bookId.isEmpty == false ? chapter?.bookId : nil) ?? book.id
            cachedChapterIDs = await OfflineBookCache.shared.cachedItemIDs(bookId: targetBookID)
            isBatchCaching = false
        }
    }

    private func retryChapter() async {
        await store.checkConnection()
        await loadChapter(itemID: requestedID)
    }

    private func loadChapter(itemID: String, landAtEnd: Bool = false, targetParagraph: Int? = nil) async {
        let ticket = UUID()
        loadID = ticket
        requestedID = itemID
        isLoading = true
        loadError = nil
        defer { if ticket == loadID { isLoading = false } }
        do {
            let loaded: CoreReadChapter
            if !itemID.isEmpty, let cached = await OfflineBookCache.shared.chapter(bookId: book.id, itemId: itemID) {
                loaded = cached
            } else {
                guard let client = store.client else { throw URLError(.cannotConnectToHost) }
                loaded = try await client.fanqieChapter(bookId: book.id, itemId: itemID)
                if !loaded.paragraphs.isEmpty {
                    await OfflineBookCache.shared.saveChapter(loaded, author: book.author, cover: book.cover)
                }
            }
            guard ticket == loadID, !Task.isCancelled else { return }
            guard loaded.locked || !loaded.paragraphs.isEmpty else {
                loadError = loaded.notice.isEmpty ? "本章暂无正文" : loaded.notice
                return
            }
            if !loaded.paragraphs.isEmpty {
                cachedChapterIDs.insert(loaded.itemId)
            }
            chapter = loaded
            repaginate(for: containerSize)
            let key = "reader.position." + book.id
            let saved = UserDefaults.standard.dictionary(forKey: key)
            let sameChapter = saved?["item"] as? String == loaded.itemId
            let paragraph = targetParagraph
                ?? (isTTSActiveForCurrentChapter ? store.ttsEngine.currentParagraphIndex : nil)
                ?? (sameChapter ? saved?["paragraph"] as? Int : nil)
                ?? loaded.paragraph
            let progress = isTTSActiveForCurrentChapter ? store.ttsEngine.currentParagraphProgress : 0
            currentPageIndex = landAtEnd ? max(0, pages.count - 1) : pageIndex(forParagraph: paragraph, progress: progress)
            #if os(iOS)
            if targetParagraph == nil, !isTTSActiveForCurrentChapter, !landAtEnd, sameChapter, let layout, let offset = saved?["offset"] as? Int,
               let index = layout.starts.lastIndex(where: { $0 <= offset }) {
                currentPageIndex = index
            }
            #endif
            scrollParagraph = landAtEnd ? max(0, loaded.paragraphs.count - 1) : (paragraph > 0 || targetParagraph != nil ? paragraph : nil)
            showHUD = false
            schedulePrefetch()
        } catch {
            if ticket == loadID && !Task.isCancelled { loadError = error.localizedDescription }
        }
    }

    private func followTTSPosition(animated: Bool) {
        guard isTTSActiveForCurrentChapter, let chapter, !isLoading else { return }
        let para = max(0, min(store.ttsEngine.currentParagraphIndex, max(0, chapter.paragraphs.count - 1)))
        let progress = store.ttsEngine.currentParagraphProgress
        if settings.pageTurnMode == .verticalScroll {
            if scrollParagraph != para {
                let anim: Animation? = (animated && !reduceMotion) ? .easeInOut(duration: 0.25) : nil
                withAnimation(anim) {
                    scrollParagraph = para
                }
            }
            return
        }
        guard !pages.isEmpty else { return }
        let targetPage = pageIndex(forParagraph: para, progress: progress)
        let dual = isDualColumn(for: containerSize.width)
        if dual {
            if targetPage == currentPageIndex || targetPage == currentPageIndex + 1 {
                return
            }
            let spreadStart = max(0, min(pages.count - 1, targetPage - (targetPage % 2)))
            if spreadStart != currentPageIndex {
                let anim: Animation? = (animated && !reduceMotion && settings.pageTurnMode != .instant) ? .easeOut(duration: 0.2) : nil
                withAnimation(anim) {
                    currentPageIndex = spreadStart
                }
            }
        } else if targetPage != currentPageIndex {
            let anim: Animation? = (animated && !reduceMotion && settings.pageTurnMode != .instant) ? .easeOut(duration: 0.2) : nil
            withAnimation(anim) {
                currentPageIndex = targetPage
            }
        }
    }

    private func pageIndex(forParagraph targetParagraph: Int, progress: Double = 0) -> Int {
        #if os(iOS)
        if let layout, !isDualColumn(for: containerSize.width) {
            return layout.pageIndex(forParagraph: targetParagraph, progress: progress)
        }
        #endif
        return CoreTextPaginator.pageIndex(in: pages, forParagraph: targetParagraph, progress: progress)
    }

    private func persistProgress() async {
        guard let chapter, !chapter.paragraphs.isEmpty else { return }
        let para = isTTSActiveForCurrentChapter ? store.ttsEngine.currentParagraphIndex :
            (settings.pageTurnMode == .verticalScroll ? (scrollParagraph ?? 0) :
                (pages.indices.contains(currentPageIndex) ? pages[currentPageIndex].firstParagraphIndex : 0))
        var position: [String: Any] = ["item": chapter.itemId, "paragraph": para]
        #if os(iOS)
        if settings.pageTurnMode != .verticalScroll, let layout, layout.starts.indices.contains(currentPageIndex) {
            position["offset"] = layout.starts[currentPageIndex]
        }
        #endif
        UserDefaults.standard.set(position, forKey: "reader.position." + book.id)
        guard let client = store.client else { return }
        try? await client.saveFanqieProgress(CoreReadProgress(bookId: chapter.bookId, itemId: chapter.itemId, paragraph: para))
    }
}
