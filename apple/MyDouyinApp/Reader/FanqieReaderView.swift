import MyDouyinKit
import SwiftUI

public struct FanqieReaderView: View {
    @Environment(AppStore.self) private var store

    public let book: CoreMediaCard
    public let onClose: () -> Void

    @Environment(\.colorScheme) private var systemScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.accessibilityVoiceOverEnabled) private var voiceOver
    @Environment(\.scenePhase) private var phase
    @ScaledMetric(relativeTo: .body) private var scale: CGFloat = 1
    #if os(iOS)
    @State private var layout: BookLayout?
    #endif
    @State private var scrollParagraph: Int?
    @State private var loadError: String?
    @AppStorage("reader.showTurnTip") private var showTip = true
    @AppStorage("reader.dayPaper") private var dayPaper: ReaderPaperTheme = .sepia
    @State private var requestedChapter = (id: "", landAtEnd: false, paragraph: Int?.none)
    @State private var loadID = UUID()
    @State private var chapter: CoreReadChapter?
    @State private var toc: [CoreEpisode] = []
    @State private var officialTones: [CoreFanqieAudioTone] = []
    @Environment(\.dynamicTypeSize) private var dynamicType
    @State private var resizeTask: Task<Void, Never>?
    @State private var paginationTask: Task<Void, Never>?
    @State private var paginationGeneration: UInt64 = 0
    @State private var isDraggingTypographySlider = false
    @State private var pages: [ReaderPageSlice] = []
    // Keep the layout and its navigation stride together during debounced resizes.
    @State private var paginatedAsDual = false
    @State private var pagePosition = ReaderPagePosition()
    @State private var paginationRevision = 0
    @State private var showHUD = false
    @State private var showTypographySheet = false
    @State private var showTOCSheet = false
    @State private var showCommentsSheet = false
    @State private var commentParagraph: Int?
    @State private var marks: [ReaderBookmark] = []
    @State private var cachedChapterIDs: Set<String> = []
    @State private var isBatchCaching = false
    @State private var tocQuery = ""
    @State private var debouncedTocQuery = ""
    @State private var filteredTocChapters: [CoreEpisode] = []
    @State private var filteredChapterParagraphs: [Int] = []
    @State private var markError: String?
    @State private var savingMark = false
    @State private var isAutoReading = false
    @State private var isLoading = true
    @State private var containerSize: CGSize = .zero
    @State private var safeAreaInsets: EdgeInsets = .init()

    public init(book: CoreMediaCard, onClose: @escaping () -> Void) {
        self.book = book
        self.onClose = onClose
    }

    private var settings: ReaderSettings { store.preferences.reader }
    private var effectiveFontSize: Double { settings.fontSize * min(2.0, Double(scale)) }
    private var turnTipText: String {
        #if os(macOS)
        settings.pageTurnMode == .verticalScroll ? "点按正文打开阅读菜单" : "左右翻页 · 点按中央打开阅读菜单"
        #else
        settings.pageTurnMode == .verticalScroll ? "轻点正文打开阅读菜单" : "左右翻页 · 轻点中央打开阅读菜单"
        #endif
    }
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

    private var spread: ReaderSpread {
        ReaderSpread(pageIndex: pagePosition.index, pageCount: pages.count, dualColumn: paginatedAsDual)
    }

    private func pageActions(from paragraph: Int? = nil) -> ReaderPageActions {
        ReaderPageActions(turn: { turnPage(forward: $0) }, menu: { showHUD.toggle() },
                          speaking: store.ttsEngine.isSpeaking, toggleSpeech: { toggleTTS(from: paragraph) })
    }

    private var rendersInlinePageFooter: Bool {
        guard let chapter, !(chapter.locked && chapter.paragraphs.isEmpty),
              settings.pageTurnMode != .verticalScroll else { return false }
        #if os(iOS)
        if let layout, !paginatedAsDual, layout.pages.indices.contains(pagePosition.index) {
            return true
        }
        #endif
        return !pages.isEmpty
    }

    private func readerFooterRow(chapter: CoreReadChapter?) -> some View {
        HStack {
            Text(chapter?.title ?? book.title)
                .font(.caption2)
                .foregroundStyle(theme.secondaryColor)
                .lineLimit(1)
            Spacer()
            if store.ttsEngine.isSpeaking {
                Label(store.ttsEngine.activeEngineLabel, systemImage: "waveform")
                    .font(.caption2.weight(.medium))
                    .foregroundStyle(theme.ttsAccentColor)
            }
            if settings.pageTurnMode != .verticalScroll && !pages.isEmpty {
                Text("\(spread.pageNumbers) / \(pages.count) 页")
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

    public var body: some View {
        GeometryReader { geo in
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
                        if let layout, !paginatedAsDual, layout.pages.indices.contains(pagePosition.index) {
                            let mode: ReaderPageTurnMode = reduceMotion ? .instant : settings.pageTurnMode
                            BookPager(layout: layout, mode: mode, index: $pagePosition.index,
                                      pageCount: pages.count,
                                      highlightedParagraph: activeTTSParagraph,
                                      ttsBadge: store.ttsEngine.isSpeaking ? store.ttsEngine.activeEngineLabel : nil,
                                      toggle: { showHUD.toggle() }, boundary: { turnPage(forward: $0) })
                                .ignoresSafeArea()
                                .id(ObjectIdentifier(layout))
                                .id(mode)
                                .modifier(pageActions())
                        } else {
                            pagedReader(chapter: chapter)
                        }
                        #else
                        pagedReader(chapter: chapter)
                        #endif
                    }
                } else {
                    ContentUnavailableView {
                        Label("无法打开章节", systemImage: "book.closed")
                    } description: { Text(loadError ?? "请检查网络后重试") } actions: {
                        Button("重试") { Task { await retryChapter() } }
                    }
                }

                // Minimal persistent footer only when pages do not carry their own full-screen footer
                if !rendersInlinePageFooter {
                    VStack {
                        Spacer()
                        readerFooterRow(chapter: chapter)
                    }
                    .allowsHitTesting(false)
                }

                if showTip && !showHUD && chapter != nil && !isLoading && (settings.pageTurnMode == .verticalScroll || !pages.isEmpty) {
                    VStack {
                        Spacer()
                        Text(turnTipText)
                            .font(.footnote.weight(.medium))
                            .padding(.horizontal, 16).padding(.vertical, 12)
                            .adaptiveChrome(.regularMaterial, in: Capsule())
                            .padding(.bottom, 40)
                    }
                    .allowsHitTesting(false)
                    .onAppear {
                        AccessibilityNotification.Announcement(turnTipText).post()
                    }
                    .task {
                        if voiceOver { return }
                        do { try await Task.sleep(for: .seconds(4)) } catch { return }
                        showTip = false
                    }
                }
                if isLoading && chapter != nil {
                    ProgressView()
                        .accessibilityLabel("正在载入章节")
                        .padding()
                        .adaptiveChrome(.regularMaterial, in: Capsule())
                }
                if let loadError, chapter != nil {
                    VStack(spacing: 12) {
                        Label("章节加载失败", systemImage: "exclamationmark.triangle")
                            .font(.headline)
                        Text(loadError)
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                        HStack(spacing: 12) {
                            Button("取消") { self.loadError = nil }
                                .buttonStyle(.bordered)
                            Button("重试") { Task { await retryChapter() } }
                                .buttonStyle(.borderedProminent)
                        }
                    }
                    .padding(20)
                    .adaptiveChrome(.regularMaterial, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                    .padding(.horizontal, 24)
                }
                if showHUD || chapter == nil || chapter?.paragraphs.isEmpty == true {
                    readerHUDOverlay
                        .transition(.opacity)
                }
            }
            .storeToastHost(bottomInset: 24)
            .onChange(of: geo.size, initial: true) { _, newSize in
                containerSize = newSize
                safeAreaInsets = geo.safeAreaInsets
                if pages.isEmpty {
                    resizeTask?.cancel()
                    repaginate(for: newSize)
                } else {
                    scheduleDebouncedRepaginate(delayMs: 100)
                }
            }
            .onChange(of: geo.safeAreaInsets) { _, newInsets in
                guard safeAreaInsets != newInsets else { return }
                safeAreaInsets = newInsets
                scheduleDebouncedRepaginate(delayMs: 90)
            }
            .onChange(of: store.preferences.reader) { old, new in
                guard old.pageTurnMode != new.pageTurnMode || old.columnMode != new.columnMode ||
                      old.fontSize != new.fontSize || old.fontFamily != new.fontFamily ||
                      old.horizontalMargin != new.horizontalMargin || old.paragraphSpacing != new.paragraphSpacing ||
                      old.lineSpacingMultiplier != new.lineSpacingMultiplier || old.paperTheme != new.paperTheme ||
                      old.autoNightDarkTheme != new.autoNightDarkTheme else { return }
                let position = old.pageTurnMode == .verticalScroll ? scrollParagraph :
                    (pages.indices.contains(pagePosition.index) ? pages[pagePosition.index].firstParagraphIndex : nil)
                let modeSwitched = old.pageTurnMode != new.pageTurnMode || old.columnMode != new.columnMode || old.paperTheme != new.paperTheme
                resizeTask?.cancel()
                if modeSwitched {
                    let explicitAnchor: (paragraph: Int, progress: Double)? =
                        (old.pageTurnMode == .verticalScroll && new.pageTurnMode != .verticalScroll)
                        ? (position ?? 0, 0) : nil
                    repaginate(for: containerSize, explicitAnchor: explicitAnchor)
                    if new.pageTurnMode == .verticalScroll {
                        scrollParagraph = position
                        if isAutoReading { toggleAutoRead() }
                    } else if old.pageTurnMode == .verticalScroll, !pages.isEmpty {
                        pagePosition.index = pageIndex(forParagraph: position ?? 0)
                    }
                } else if !isDraggingTypographySlider {
                    resizeTask = Task { @MainActor in
                        do { try await Task.sleep(for: .milliseconds(80)) } catch { return }
                        repaginate(for: containerSize)
                    }
                }
            }
        }
        .onChange(of: store.ttsEngine.fallbackNotice) { _, notice in
            if let notice, settings.ttsEngine == .fanqieOfficial { store.showToast(notice) }
        }
        .onChange(of: showHUD) { _, visible in if visible { showTip = false } }
        .onChange(of: systemScheme) { _, _ in
            guard settings.autoNightDarkTheme && !settings.paperTheme.isDark else { return }
            scheduleDebouncedRepaginate(delayMs: 80)
        }
        #if os(iOS)
        .onChange(of: isAutoReading) { _, active in
            UIApplication.shared.isIdleTimerDisabled = active
        }
        .onDisappear {
            UIApplication.shared.isIdleTimerDisabled = false
        }
        #endif
        .onChange(of: scale) { _, _ in scheduleDebouncedRepaginate(delayMs: 90) }
        .onChange(of: phase) { _, newPhase in
            #if os(iOS)
            if newPhase != .active {
                UIApplication.shared.isIdleTimerDisabled = false
                if isAutoReading { toggleAutoRead() }
            }
            #endif
            if newPhase == .background { Task { await persistProgress() } }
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
                .toolbar {
                    ToolbarItem(placement: .confirmationAction) {
                        Button("完成") { showCommentsSheet = false }
                    }
                }
            }
        }
        .task {
            // Best-effort initial bookmark sync; never pop a modal alert on book open.
            if let loaded = try? await store.client?.bookmarks(book: book.id) {
                marks = loaded
            }
        }
        .onChange(of: markError) { _, err in
            if let err, !err.isEmpty {
                store.showToast("书签操作失败：\(err)")
                markError = nil
            }
        }
        .task(id: "\(chapter?.itemId ?? "")-\(pagePosition.index)-\(scrollParagraph ?? 0)") {
            guard chapter != nil else { return }
            do { try await Task.sleep(for: .seconds(1)) } catch { return }
            await persistProgress()
        }
        .task(id: autoReadID) {
            guard let id = autoReadID else { return }
            let delay = spread.autoReadSeconds(pages: pages, charactersPerMinute: settings.autoReadCPM)
            do { try await Task.sleep(for: .seconds(delay)) } catch { return }
            guard !Task.isCancelled, autoReadID == id else { return }
            turnPage(forward: true)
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
            scrollParagraph = 0
            pagePosition.index = 0
            repaginate(for: containerSize, preserveAnchor: false)
            followTTSPosition(animated: false)
            schedulePrefetch()
        }
        .background {
            ReaderTTSFollowObserver(engine: store.ttsEngine) {
                followTTSPosition(animated: true)
            }
        }
        .onChange(of: store.preferences.reader.prefetchChapterCount) { _, _ in
            schedulePrefetch()
        }
        .onDisappear {
            resizeTask?.cancel()
            paginationTask?.cancel()
            paginationTask = nil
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

    private static let columnSpacing: CGFloat = 36

    private func pagedReader(chapter: CoreReadChapter) -> some View {
        let leftIndex = spread.indices.lowerBound
        let rightIndex = leftIndex + 1

        return ZStack {
            VStack(spacing: 0) {
                HStack(spacing: Self.columnSpacing) {
                    if leftIndex < pages.count {
                        pageTextView(pages[leftIndex])
                            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                    }
                    if paginatedAsDual {
                        Divider().frame(width: 1).background(theme.secondaryColor.opacity(0.25))
                        if rightIndex < pages.count {
                            pageTextView(pages[rightIndex])
                                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                        } else {
                            Spacer().frame(maxWidth: .infinity)
                        }
                    }
                }
                .padding(.horizontal, settings.horizontalMargin)
                .padding(.top, safeAreaInsets.top + 28)
                .padding(.bottom, 10)

                readerFooterRow(chapter: chapter)
                    .padding(.bottom, safeAreaInsets.bottom)
            }
            .padding(.leading, safeAreaInsets.leading)
            .padding(.trailing, safeAreaInsets.trailing)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(theme.backgroundColor)
            .ignoresSafeArea()
            .id("\(chapter.itemId)-\(leftIndex)-\(paginatedAsDual)")
            .transition(pageTransition)

            // Three-zone tap targets: left (prev), center (HUD), right (next)
            HStack(spacing: 0) {
                Color.clear
                    .contentShape(Rectangle())
                    .onTapGesture { turnPage(forward: false) }
                Color.clear
                    .contentShape(Rectangle())
                    .onTapGesture {
                        withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.16)) { showHUD.toggle() }
                    }
                Color.clear
                    .contentShape(Rectangle())
                    .onTapGesture { turnPage(forward: true) }
            }
            .accessibilityHidden(true)
        }
        #if os(iOS)
        .background {
            if !showHUD && !showTypographySheet && !showTOCSheet && !showCommentsSheet {
                ReaderPageKeys { turnPage(forward: $0) }
            }
        }
        #endif
    }

    private func verticalScrollReader(chapter: CoreReadChapter) -> some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: settings.paragraphSpacing) {
                let speakingTitle = isTTSActiveForCurrentChapter && store.ttsEngine.isSpeakingTitle
                Text(chapter.title)
                    .font(readerFont(size: effectiveFontSize + 5, weight: .bold))
                    .foregroundStyle(speakingTitle ? theme.ttsAccentColor : theme.textColor)
                    .padding(.vertical, speakingTitle ? 6 : 0)
                    .padding(.horizontal, speakingTitle ? 8 : 0)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(
                        speakingTitle ? theme.ttsAccentColor.opacity(0.14) : Color.clear,
                        in: RoundedRectangle(cornerRadius: 8, style: .continuous)
                    )
                    .overlay(alignment: .leading) {
                        if speakingTitle {
                            Capsule()
                                .fill(theme.ttsAccentColor)
                                .frame(width: 3)
                                .padding(.vertical, 4)
                                .accessibilityHidden(true)
                        }
                    }
                    .accessibilityAddTraits(speakingTitle ? .isSelected : [])
                    .padding(.bottom, 8)

                ForEach(chapter.paragraphs.indices, id: \.self) { idx in
                    let para = chapter.paragraphs[idx]
                    let speakingThis = activeTTSParagraph == idx
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text("　　\(para)")
                            .font(readerFont(size: effectiveFontSize, weight: .regular))
                            .lineSpacing(effectiveFontSize * max(0.2, settings.lineSpacingMultiplier - 1.0))
                            .foregroundStyle(speakingThis ? theme.ttsAccentColor : theme.textColor)
                            .padding(.vertical, speakingThis ? 6 : 0)
                            .padding(.leading, speakingThis ? 10 : 0)
                            .padding(.trailing, speakingThis ? 6 : 0)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(
                                speakingThis ? theme.ttsAccentColor.opacity(0.14) : Color.clear,
                                in: RoundedRectangle(cornerRadius: 8, style: .continuous)
                            )
                            .overlay(alignment: .leading) {
                                if speakingThis {
                                    Capsule()
                                        .fill(theme.ttsAccentColor)
                                        .frame(width: 3)
                                        .padding(.vertical, 4)
                                        .accessibilityHidden(true)
                                }
                            }
                            .accessibilityAddTraits(speakingThis ? .isSelected : [])
                        if settings.showParagraphCommentBadges {
                            Button {
                                commentParagraph = idx
                                showCommentsSheet = true
                            } label: {
                                Image(systemName: "text.bubble")
                                    .font(.caption2)
                                    .foregroundStyle(theme.secondaryColor.opacity(0.92))
                                    .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                                    .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel("查看第 \(idx + 1) 段评论")
                        }
                    }
                }

                Group {
                    if dynamicType.isAccessibilitySize {
                        WrappingActionLayout(horizontalSpacing: 10, verticalSpacing: 10) {
                            if !chapter.prevId.isEmpty {
                                Button("上一章") { Task { await loadChapter(itemID: chapter.prevId) } }
                                    .buttonStyle(.bordered)
                            }
                            Button("本章评论") { commentParagraph = nil; showCommentsSheet = true }
                                .buttonStyle(.bordered)
                            if !chapter.nextId.isEmpty {
                                Button("下一章") { Task { await loadChapter(itemID: chapter.nextId) } }
                                    .buttonStyle(.borderedProminent)
                            }
                        }
                    } else {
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
        .modifier(pageActions())
        .onTapGesture {
            withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.16)) { showHUD.toggle() }
        }
    }

    private struct PageBlock: Identifiable {
        let id: Int
        let text: String
        let utf16Location: Int
        let utf16Length: Int
        let isTitle: Bool
    }

    private func pageBlocks(for slice: ReaderPageSlice) -> [PageBlock] {
        let parts = slice.text.split(separator: "\n", omittingEmptySubsequences: false)
        var blocks: [PageBlock] = []
        blocks.reserveCapacity(parts.count)
        var cursor = 0
        for (idx, part) in parts.enumerated() {
            let str = String(part)
            let len = (str as NSString).length
            let isTitle = slice.titleUTF16Length > 0 && cursor < slice.titleUTF16Length
            if !str.isEmpty {
                blocks.append(PageBlock(
                    id: idx,
                    text: str,
                    utf16Location: cursor,
                    utf16Length: len,
                    isTitle: isTitle
                ))
            }
            cursor += len + 1
        }
        return blocks
    }

    private func pageTextView(_ slice: ReaderPageSlice) -> some View {
        let blocks = pageBlocks(for: slice)
        let lineSpacing = effectiveFontSize * max(0.2, settings.lineSpacingMultiplier - 1.0)
        return VStack(alignment: .leading, spacing: settings.paragraphSpacing) {
            ForEach(blocks) { block in
                if block.isTitle {
                    Text(block.text)
                        .font(readerFont(size: effectiveFontSize + 4, weight: .semibold))
                        .lineSpacing(lineSpacing)
                        .foregroundStyle(isTTSActiveForCurrentChapter && store.ttsEngine.isSpeakingTitle ? theme.ttsAccentColor : theme.textColor)
                        .padding(.bottom, 8)
                } else {
                    Text(blockAttributedText(block, slice: slice))
                        .font(readerFont(size: effectiveFontSize, weight: .regular))
                        .lineSpacing(lineSpacing)
                        .foregroundStyle(theme.textColor)
                }
            }
        }
        .multilineTextAlignment(.leading)
        .frame(maxWidth: .infinity, alignment: .leading)
        .modifier(pageActions(from: slice.firstParagraphIndex))
    }

    private func blockAttributedText(_ block: PageBlock, slice: ReaderPageSlice) -> AttributedString {
        var attributed = AttributedString(block.text)
        guard let activePara = activeTTSParagraph,
              let span = slice.paragraphSpans.first(where: { $0.paragraphIndex == activePara }),
              span.utf16Length > 0 else {
            return attributed
        }
        let blockRange = NSRange(location: block.utf16Location, length: block.utf16Length)
        let spanRange = NSRange(location: span.utf16Location, length: span.utf16Length)
        let inter = NSIntersectionRange(blockRange, spanRange)
        guard inter.length > 0 else { return attributed }
        let localRange = NSRange(location: inter.location - block.utf16Location, length: inter.length)
        guard let strRange = Range(localRange, in: block.text),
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
        let short = containerSize.height < 400
        let compact = containerSize.width < 540 || dynamicType >= .xxLarge || short
        let stacked = !short && (containerSize.width < 360 || dynamicType >= .xxLarge)
        let iconsOnly = short || dynamicType.isAccessibilitySize
        return VStack(spacing: 0) {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: compact ? 6 : 12) {
                    Button(action: onClose) {
                        if compact {
                            readerIcon("返回", "chevron.backward")
                        } else {
                            Label("返回", systemImage: "chevron.backward")
                                .font(.subheadline.weight(.medium))
                                .frame(minHeight: PlatformMetrics.minTouchTarget)
                        }
                    }
                    .buttonStyle(.plain)
                    .fixedSize()

                    if stacked {
                        Spacer(minLength: 0)
                    } else {
                        readerTitle(short: short)
                    }
                    Button {
                        Task { await toggleMark() }
                    } label: {
                        readerIcon(currentMark == nil ? "添加书签" : "移除书签",
                                   currentMark == nil ? "bookmark" : "bookmark.fill")
                    }
                    .disabled(savingMark || chapter?.paragraphs.isEmpty != false)

                    if compact {
                        Menu {
                            Button(action: toggleNight) {
                                Label(theme.isDark ? "日间模式" : "夜间模式", systemImage: nightIcon)
                            }
                            cacheMenu
                            commentActions
                        } label: {
                            readerIcon("更多阅读操作", "ellipsis.circle")
                        }
                        .menuIndicator(.hidden)
                    } else {
                        Button(action: toggleNight) {
                            readerIcon(theme.isDark ? "日间模式" : "夜间模式", nightIcon)
                        }
                        cacheMenu
                            .labelStyle(.iconOnly)
                            .menuIndicator(.hidden)
                            .frame(minWidth: 44, minHeight: 44)
                        Menu { commentActions } label: { readerIcon("评论", "text.bubble") }
                            .menuIndicator(.hidden)
                    }
                }
                .buttonStyle(.plain)
                if stacked { readerTitle(short: false) }
            }
            .padding(.horizontal, compact ? 12 : 20)
            .padding(.vertical, short ? 4 : 10)
            .adaptiveChrome(.regularMaterial)

            Spacer(minLength: 0)

            VStack(spacing: short ? 0 : 8) {
                if let ch = chapter {
                    HStack(spacing: 8) {
                        chapterButton("上一章", icon: "chevron.backward", item: ch.prevId, compact: iconsOnly)
                        Spacer(minLength: 0)
                        let position = "第 \(ch.index + 1) / \(max(ch.total, 1)) 章"
                        Text(iconsOnly ? "\(ch.index + 1)/\(max(ch.total, 1))" : position)
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                            .accessibilityLabel(position)
                        Spacer(minLength: 0)
                        chapterButton("下一章", icon: "chevron.forward", item: ch.nextId, compact: iconsOnly)
                    }
                }

                HStack(spacing: 4) {
                    Button { showTOCSheet = true } label: {
                        readerAction("目录", icon: "list.bullet", iconsOnly: iconsOnly)
                    }
                    Spacer(minLength: 0)
                    Button { toggleTTS() } label: {
                        let speaking = store.ttsEngine.isSpeaking
                        readerAction(speaking ? "停听书" : "听书", icon: speaking ? "stop.circle.fill" : "headphones",
                                     iconsOnly: iconsOnly, tint: speaking ? theme.ttsAccentColor : .primary)
                    }
                    Spacer(minLength: 0)
                    Button { toggleAutoRead(); showHUD = false } label: {
                        readerAction(isAutoReading ? "暂停" : "自动", icon: isAutoReading ? "pause.circle.fill" : "play.circle",
                                     iconsOnly: iconsOnly, tint: isAutoReading ? .accentColor : .primary)
                    }
                    .accessibilityLabel(isAutoReading ? "暂停自动翻页" : "自动翻页")
                    .disabled(settings.pageTurnMode == .verticalScroll)
                    Spacer(minLength: 0)
                    Button { showTypographySheet = true } label: {
                        readerAction("排版", icon: "textformat.size", iconsOnly: iconsOnly)
                    }
                }
                .buttonStyle(.plain)
                .padding(.horizontal, compact ? 4 : 12)
            }
            .padding(.horizontal, compact ? 12 : 20)
            .padding(.vertical, short ? 4 : 12)
            .adaptiveChrome(.regularMaterial)
        }
    }

    private func readerTitle(short: Bool) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(book.title)
                .font(.subheadline.weight(.semibold))
                .lineLimit(short ? 1 : 2)
            if !short, let chapter {
                Text(chapter.title)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel([book.title, chapter?.title ?? ""].filter { !$0.isEmpty }.joined(separator: "，"))
    }

    private func readerIcon(_ title: String, _ icon: String) -> some View {
        Label(title, systemImage: icon)
            .labelStyle(.iconOnly)
            .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
            .frame(width: 44, height: 44)
            .contentShape(Rectangle())
    }

    private func readerAction(_ title: String, icon: String, iconsOnly: Bool, tint: Color = .primary) -> some View {
        VStack(spacing: 4) {
            Image(systemName: icon)
                .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                .foregroundStyle(tint)
            if !iconsOnly { Text(title).font(.caption2) }
        }
        .frame(minWidth: 44, minHeight: 44)
        .contentShape(Rectangle())
        .accessibilityLabel(title)
    }

    private func chapterButton(_ title: String, icon: String, item: String, compact: Bool) -> some View {
        Button {
            Task { await loadChapter(itemID: item) }
        } label: {
            if compact {
                readerIcon(title, icon)
            } else {
                Text(title).frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
            }
        }
        .disabled(item.isEmpty)
    }

    private var nightIcon: String { theme.isDark ? "sun.max" : "moon" }

    private var cacheMenu: some View {
        Menu {
            Button("缓存后 10 章") { startBatchCache(count: 10) }
            Button("缓存后 50 章") { startBatchCache(count: 50) }
            Button("缓存后 100 章") { startBatchCache(count: 100) }
            Button("缓存全本") { startBatchCache(count: nil) }
        } label: {
            Label("缓存章节", systemImage: isBatchCaching ? "arrow.down.circle.fill" : "arrow.down.circle")
        }
        .disabled(isBatchCaching || toc.isEmpty)
    }

    @ViewBuilder private var commentActions: some View {
        Button("查看章评") { commentParagraph = nil; showCommentsSheet = true }
        Toggle("滚动模式显示段评", isOn: Bindable(store).preferences.reader.showParagraphCommentBadges)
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
                    Picker("宽屏分栏布局", selection: Binding(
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
                    VStack(alignment: .leading, spacing: 6) {
                        HStack {
                            Text("行距")
                            Spacer()
                            Text(String(format: "%.2fx", settings.lineSpacingMultiplier))
                                .foregroundStyle(.secondary)
                                .monospacedDigit()
                        }
                        Slider(value: Binding(
                            get: { store.preferences.reader.lineSpacingMultiplier },
                            set: { store.preferences.reader.lineSpacingMultiplier = $0 }
                        ), in: 1.2...2.2, step: 0.05, onEditingChanged: { editing in
                            isDraggingTypographySlider = editing
                            if !editing {
                                resizeTask?.cancel()
                                repaginate(for: containerSize)
                            }
                        }) {
                            Text("行距 \(String(format: "%.2fx", settings.lineSpacingMultiplier))")
                        }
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
                        VStack(alignment: .leading, spacing: 6) {
                            HStack {
                                Text("朗读倍速")
                                Spacer()
                                Text(PlaybackSpeed.label(settings.fanqiePlaybackRate))
                                    .accessibilityLabel(PlaybackSpeed.label(settings.fanqiePlaybackRate, spoken: true))
                                    .foregroundStyle(.secondary)
                                    .monospacedDigit()
                            }
                            Slider(value: Binding(
                                get: { store.preferences.reader.fanqiePlaybackRate },
                                set: {
                                    store.preferences.reader.fanqiePlaybackRate = $0
                                    store.ttsEngine.updatePlaybackRate($0)
                                }
                            ), in: 0.75...2.5, step: 0.05) {
                                Text("朗读倍速")
                            }
                            .accessibilityValue(PlaybackSpeed.label(settings.fanqiePlaybackRate, spoken: true))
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

                    WrappingActionLayout(horizontalSpacing: 10, verticalSpacing: 8) {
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
        if let anchor = pagePosition.anchor { return anchor.paragraph }
        return pages.indices.contains(pagePosition.index) ? pages[pagePosition.index].firstParagraphIndex : 0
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
                    if !debouncedTocQuery.isEmpty, let chapter {
                        Section("本章正文") {
                            ForEach(filteredChapterParagraphs, id: \.self) { index in
                                if chapter.paragraphs.indices.contains(index) {
                                    Button { goTo(chapter.itemId, paragraph: index) } label: {
                                        Text(chapter.paragraphs[index]).lineLimit(3)
                                    }
                                }
                            }
                        }
                    }
                    Section(cachedChapterIDs.isEmpty ? "章节（\(toc.count)）" : "章节（\(toc.count) · 已缓存 \(cachedChapterIDs.count)）") {
                        let visibleChapters = debouncedTocQuery.isEmpty ? toc : filteredTocChapters
                        ForEach(visibleChapters, id: \.stableID) { ep in
                            let isCurrentChapter = ep.id == chapter?.itemId
                            Button { goTo(ep.id) } label: {
                                HStack(spacing: 8) {
                                    if isCurrentChapter {
                                        Image(systemName: "checkmark")
                                            .font(.caption.weight(.bold))
                                            .foregroundStyle(Color.accentColor)
                                            .accessibilityHidden(true)
                                    }
                                    Text(ep.title)
                                        .fontWeight(isCurrentChapter ? .bold : .regular)
                                        .foregroundStyle(isCurrentChapter ? Color.accentColor : .primary)
                                    Spacer()
                                    if cachedChapterIDs.contains(ep.id) {
                                        Image(systemName: "arrow.down.circle.fill")
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                            .accessibilityLabel("已缓存")
                                    }
                                }
                            }
                            .accessibilityAddTraits(isCurrentChapter ? .isSelected : [])
                            .id(ep.id)
                        }
                    }
                }
                .onChange(of: toc.count, initial: true) { _, _ in
                    if marks.isEmpty, let id = chapter?.itemId { proxy.scrollTo(id, anchor: .center) }
                }
            }
            .searchable(text: $tocQuery, prompt: "搜索章节或本章正文")
            .task(id: tocQuery) {
                let query = tocQuery.trimmingCharacters(in: .whitespacesAndNewlines)
                if query.isEmpty {
                    debouncedTocQuery = ""
                    filteredTocChapters = []
                    filteredChapterParagraphs = []
                    return
                }
                do { try await Task.sleep(for: .milliseconds(150)) } catch { return }
                guard !Task.isCancelled else { return }
                let chaptersSnapshot = toc
                let paragraphsSnapshot = chapter?.paragraphs ?? []
                let (matchedChapters, matchedParagraphs) = await Task.detached(priority: .userInitiated) {
                    let chs = chaptersSnapshot.filter { $0.title.localizedStandardContains(query) }
                    let paras = paragraphsSnapshot.indices.filter { paragraphsSnapshot[$0].localizedStandardContains(query) }
                    return (chs, paras)
                }.value
                guard !Task.isCancelled else { return }
                debouncedTocQuery = query
                filteredTocChapters = matchedChapters
                filteredChapterParagraphs = matchedParagraphs
            }
            .navigationTitle("目录与书签")
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("关闭") { showTOCSheet = false } }
            }
        }
        .onDisappear {
            tocQuery = ""
            debouncedTocQuery = ""
            filteredTocChapters = []
            filteredChapterParagraphs = []
        }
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

    private func scheduleDebouncedRepaginate(delayMs: Int = 90) {
        resizeTask?.cancel()
        resizeTask = Task { @MainActor in
            do { try await Task.sleep(for: .milliseconds(delayMs)) } catch { return }
            guard !Task.isCancelled else { return }
            repaginate(for: containerSize)
        }
    }

    @discardableResult
    private func repaginate(
        for size: CGSize,
        preserveAnchor: Bool = true,
        explicitAnchor: (paragraph: Int, progress: Double)? = nil
    ) -> Task<Void, Never>? {
        guard let chapter, size.width >= 100, size.height >= 160 else { return nil }
        let anchor = explicitAnchor ?? readingAnchor
        paginationRevision &+= 1
        paginationGeneration &+= 1
        let gen = paginationGeneration
        paginationTask?.cancel()
        paginationTask = nil
        guard settings.pageTurnMode != .verticalScroll else {
            pages = []
            paginatedAsDual = false
            pagePosition.index = 0
            #if os(iOS)
            layout = nil
            #endif
            return nil
        }
        let dual = settings.columnMode.isDual(width: size.width)
        paginatedAsDual = dual
        #if os(iOS)
        if !dual {
            // Lay out only the initial viewport window synchronously (~3ms) so opening or
            // resizing long chapters never stalls @MainActor, then finish remaining pages
            // incrementally across runloop turns with cancellation protection.
            let next = BookLayout(
                chapter: chapter,
                bookTitle: book.title,
                size: size,
                safeAreaInsets: safeAreaInsets,
                settings: settings,
                theme: theme,
                scale: min(2, scale),
                initialPageLimit: 6
            )
            layout = next
            if preserveAnchor {
                pagePosition.reflow(from: anchor) { next.pageIndex(forParagraph: $0, progress: $1) }
            }
            pages = next.pages
            if isTTSActiveForCurrentChapter {
                followTTSPosition(animated: false)
            }
            if !next.isLayoutComplete {
                let itemID = chapter.itemId
                let task = Task { @MainActor in
                    while !Task.isCancelled, paginationGeneration == gen,
                          self.chapter?.itemId == itemID, self.layout === next,
                          !next.isLayoutComplete {
                        await Task.yield()
                        guard !Task.isCancelled, paginationGeneration == gen,
                              self.chapter?.itemId == itemID, self.layout === next else { return }
                        // Advance chunk layout without reassigning @State pages every 8 pages
                        // (which triggers full-screen BookPager setNeedsDisplay() redraws).
                        _ = next.layoutNextChunk(maxPages: 12)
                    }
                    guard !Task.isCancelled, paginationGeneration == gen,
                          self.chapter?.itemId == itemID, self.layout === next else { return }
                    pages = next.pages
                    if isTTSActiveForCurrentChapter {
                        followTTSPosition(animated: false)
                    }
                }
                paginationTask = task
                return task
            }
            return nil
        }
        layout = nil
        #endif
        let horizontalPad = settings.horizontalMargin * 2 + (dual ? 2 * Self.columnSpacing + 1 : 0)
        let colWidth = dual ? (size.width - horizontalPad) / 2.0 : (size.width - horizontalPad)
        let colHeight = max(120, size.height - 80)

        let title = chapter.title
        let paragraphs = chapter.paragraphs
        let itemID = chapter.itemId
        let pageSize = CGSize(width: colWidth, height: colHeight)
        let fontSize = effectiveFontSize
        let lineSpacingMultiplier = settings.lineSpacingMultiplier
        let paragraphSpacing = settings.paragraphSpacing
        let fontFamily = settings.fontFamily

        let task = Task { @MainActor in
            let computed = await Task.detached(priority: .userInitiated) {
                CoreTextPaginator.paginate(
                    chapterTitle: title,
                    paragraphs: paragraphs,
                    pageSize: pageSize,
                    fontSize: fontSize,
                    lineSpacingMultiplier: lineSpacingMultiplier,
                    paragraphSpacing: paragraphSpacing,
                    fontFamily: fontFamily
                )
            }.value
            guard !Task.isCancelled, paginationGeneration == gen, self.chapter?.itemId == itemID else { return }
            pages = computed
            if preserveAnchor {
                pagePosition.reflow(from: anchor) { CoreTextPaginator.pageIndex(in: computed, forParagraph: $0, progress: $1) }
            }
            if isTTSActiveForCurrentChapter {
                followTTSPosition(animated: false)
            }
        }
        paginationTask = task
        return task
    }

    private func turnPage(forward: Bool) {
        guard let chapter, !isLoading else { return }
        switch spread.turn(forward: forward) {
        case .page(let index):
            let anim: Animation? = reduceMotion || settings.pageTurnMode == .instant ? nil : .easeOut(duration: 0.2)
            withAnimation(anim) { pagePosition.index = index }
        case .nextChapter:
            guard !chapter.nextId.isEmpty else {
                isAutoReading = false
                return
            }
            Task { await loadChapter(itemID: chapter.nextId, targetParagraph: 0) }
        case .previousChapter:
            guard !chapter.prevId.isEmpty else { return }
            Task { await loadChapter(itemID: chapter.prevId, landAtEnd: true) }
        }
    }

    // A manual turn, chapter change or reflow gives the new spread its full reading time.
    private var autoReadID: String? {
        guard isAutoReading, !isLoading, loadError == nil, !pages.isEmpty else { return nil }
        return "\(paginationRevision)-\(spread.indices.lowerBound)-\(settings.autoReadCPM)"
    }

    private func toggleAutoRead() {
        isAutoReading.toggle()
        if isAutoReading && store.ttsEngine.isSpeaking { store.ttsEngine.stop() }
    }

    private func toggleTTS(from paragraph: Int? = nil) {
        if store.ttsEngine.isSpeaking {
            store.ttsEngine.stop()
            return
        }
        if isAutoReading {
            toggleAutoRead()
        }
        guard let chapter else { return }
        let startPara = paragraph ?? position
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
               await OfflineBookCache.shared.hasChapter(bookId: book.id, itemId: last) {
                await loadChapter(itemID: last)
            } else {
                await loadChapter(itemID: itemID)
            }
        }
        if let cachedDet = store.cachedDetail(source: book.source, id: book.id) {
            toc = cachedDet.routes.first?.episodes ?? []
            schedulePrefetch()
            if let client = store.client, let toneResp = try? await client.fanqieAudioTones(bookId: book.id) {
                officialTones = toneResp.tones
            }
        } else if let client = store.client {
            async let detTask = try? client.detail(card: book)
            async let tonesTask = try? client.fanqieAudioTones(bookId: book.id)
            if let det = await detTask {
                store.cacheDetail(det, for: book)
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
        await loadChapter(itemID: requestedChapter.id, landAtEnd: requestedChapter.landAtEnd,
                          targetParagraph: requestedChapter.paragraph)
    }

    private func loadChapter(itemID: String, landAtEnd: Bool = false, targetParagraph: Int? = nil) async {
        let ticket = UUID()
        loadID = ticket
        requestedChapter = (itemID, landAtEnd, targetParagraph)
        isLoading = true
        loadError = nil
        defer { if ticket == loadID { isLoading = false } }
        do {
            let loaded: CoreReadChapter
            if !itemID.isEmpty, let cached = await OfflineBookCache.shared.chapter(bookId: book.id, itemId: itemID) {
                loaded = cached
            } else {
                guard let client = store.client else { throw URLError(.cannotConnectToHost) }
                // Go Core persists fetched chapters in its bounded `bookCacheBytes` LRU;
                // reserve Swift `OfflineBookCache` strictly for user-initiated offline downloads.
                loaded = try await client.fanqieChapter(bookId: book.id, itemId: itemID)
            }
            guard ticket == loadID, !Task.isCancelled else { return }
            guard loaded.locked || !loaded.paragraphs.isEmpty else {
                loadError = loaded.notice.isEmpty ? "本章暂无正文" : loaded.notice
                return
            }
            chapter = loaded
            let pagination = repaginate(for: containerSize, preserveAnchor: false)
            #if os(iOS)
            if paginatedAsDual || layout == nil {
                await pagination?.value
            } else if landAtEnd, let layout {
                layout.ensureLayoutComplete()
                pages = layout.pages
            }
            #else
            await pagination?.value
            #endif
            guard ticket == loadID, !Task.isCancelled else { return }
            let key = "reader.position." + book.id
            let saved = UserDefaults.standard.dictionary(forKey: key)
            let sameChapter = saved?["item"] as? String == loaded.itemId
            let paragraph = targetParagraph
                ?? (isTTSActiveForCurrentChapter ? store.ttsEngine.currentParagraphIndex : nil)
                ?? (sameChapter ? saved?["paragraph"] as? Int : nil)
                ?? loaded.paragraph
            let progress = isTTSActiveForCurrentChapter ? store.ttsEngine.currentParagraphProgress : 0
            if landAtEnd {
                pagePosition.index = ReaderSpread(pageIndex: pages.count - 1, pageCount: pages.count,
                                               dualColumn: paginatedAsDual).indices.lowerBound
            } else {
                pagePosition.index = pageIndex(forParagraph: paragraph, progress: progress)
                #if os(iOS)
                if let layout, !paginatedAsDual { pages = layout.pages }
                #endif
            }
            #if os(iOS)
            if targetParagraph == nil, !isTTSActiveForCurrentChapter, !landAtEnd, sameChapter, let layout, let offset = saved?["offset"] as? Int {
                layout.ensureLayoutThrough(offset: offset)
                pages = layout.pages
                if let index = layout.starts.lastIndex(where: { $0 <= offset }) {
                    pagePosition.index = index
                }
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
        guard targetPage != pagePosition.index else { return }
        let changingSpread = !spread.indices.contains(targetPage)
        let anim: Animation? = animated && changingSpread && !reduceMotion && settings.pageTurnMode != .instant
            ? .easeOut(duration: 0.2) : nil
        withAnimation(anim) { pagePosition.index = targetPage }
    }

    private var readingAnchor: (paragraph: Int, progress: Double) {
        guard pages.indices.contains(pagePosition.index) else { return (position, 0) }
        #if os(iOS)
        if let layout {
            let paragraph = pages[pagePosition.index].firstParagraphIndex
            if layout.starts.indices.contains(pagePosition.index), layout.paragraphRanges.indices.contains(paragraph) {
                let range = layout.paragraphRanges[paragraph]
                let offset = max(0, layout.starts[pagePosition.index] - range.location)
                let progress = offset > 0 ? (Double(offset) + 0.5) / Double(max(1, range.length - 1)) : 0
                return (paragraph, min(1, progress))
            }
        }
        #endif
        return pages[pagePosition.index].readingAnchor
    }

    private func pageIndex(forParagraph targetParagraph: Int, progress: Double = 0) -> Int {
        #if os(iOS)
        if let layout, !paginatedAsDual {
            return layout.pageIndex(forParagraph: targetParagraph, progress: progress)
        }
        #endif
        return CoreTextPaginator.pageIndex(in: pages, forParagraph: targetParagraph, progress: progress)
    }

    private func persistProgress() async {
        guard let chapter, !chapter.paragraphs.isEmpty else { return }
        let para = isTTSActiveForCurrentChapter ? store.ttsEngine.currentParagraphIndex : position
        var position: [String: Any] = ["item": chapter.itemId, "paragraph": para]
        #if os(iOS)
        if settings.pageTurnMode != .verticalScroll, let layout, layout.starts.indices.contains(pagePosition.index) {
            position["offset"] = layout.starts[pagePosition.index]
        }
        #endif
        let posKey = "reader.position." + book.id
        UserDefaults.standard.set(position, forKey: posKey)
        Self.pruneReaderPositionDefaults(keeping: posKey)
        guard let client = store.client else { return }
        try? await client.saveFanqieProgress(CoreReadProgress(bookId: chapter.bookId, itemId: chapter.itemId, paragraph: para))
    }

    private static let readerPositionIndexKey = "reader.position._lru"
    private static let maxReaderPositionEntries = 128

    private static func pruneReaderPositionDefaults(keeping key: String, defaults: UserDefaults = .standard) {
        var order = defaults.stringArray(forKey: readerPositionIndexKey) ?? []
        order.removeAll { $0 == key }
        order.append(key)
        while order.count > maxReaderPositionEntries {
            let evicted = order.removeFirst()
            defaults.removeObject(forKey: evicted)
        }
        defaults.set(order, forKey: readerPositionIndexKey)
    }
}

/// Keep each column's text independently readable and expose the same controls on both.
private struct ReaderPageActions: ViewModifier {
    let turn: (Bool) -> Void
    let menu: () -> Void
    let speaking: Bool
    let toggleSpeech: () -> Void

    func body(content: Content) -> some View {
        content
            .accessibilityAction(named: "阅读菜单", menu)
            .accessibilityAction(named: "上一页") { turn(false) }
            .accessibilityAction(named: "下一页") { turn(true) }
            .accessibilityAction(named: Text(speaking ? "停止朗读" : "开始朗读"), toggleSpeech)
    }
}

#if os(iOS)
/// On iPad the focus system otherwise consumes the first arrow to enter the reader.
private struct ReaderPageKeys: UIViewRepresentable {
    let turn: (Bool) -> Void

    final class Responder: UIView {
        var turn: ((Bool) -> Void)?
        override var canBecomeFirstResponder: Bool { true }

        override func didMoveToWindow() {
            super.didMoveToWindow()
            if window != nil { becomeFirstResponder() }
        }

        override var keyCommands: [UIKeyCommand]? {
            [UIKeyCommand.inputLeftArrow, UIKeyCommand.inputRightArrow].map {
                let key = UIKeyCommand(input: $0, modifierFlags: [], action: #selector(arrow(_:)))
                key.wantsPriorityOverSystemBehavior = true
                return key
            }
        }

        @objc private func arrow(_ key: UIKeyCommand) {
            turn?(key.input == UIKeyCommand.inputRightArrow)
        }
    }

    func makeUIView(context: Context) -> Responder { Responder() }
    func updateUIView(_ view: Responder, context: Context) { view.turn = turn }
}
#endif

/// Isolates high-frequency TTS progress observation (4 Hz) into a zero-layout
/// leaf view so FanqieReaderView.body only re-evaluates when pagination or the
/// active paragraph changes.
private struct ReaderTTSFollowObserver: View {
    let engine: DualEngineTTS
    let onFollow: () -> Void

    var body: some View {
        Color.clear
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            .onChange(of: engine.currentParagraphIndex) { _, _ in onFollow() }
            .onChange(of: engine.currentParagraphProgress) { _, _ in onFollow() }
            .onChange(of: engine.isSpeakingTitle) { _, _ in onFollow() }
            .onChange(of: engine.isSpeaking) { _, speaking in
                if speaking { onFollow() }
            }
    }
}
