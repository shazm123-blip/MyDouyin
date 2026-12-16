import MyDouyinKit
import SwiftUI

/// Apple Books-caliber native Fanqie Novel Reader:
/// - Zero idle render loop (ProMotion LTPO naturally drops refresh rate when still)
/// - Full user customization: 4 page-turn modes, 5 paper/OLED themes, 4 fonts, font size, line/paragraph spacing, margins, auto dual-column
/// - Auto-read (characters/min), inline paragraph comment badge toggle, chapter comments drawer
/// - Dual-engine TTS (Apple offline `AVSpeechSynthesizer` + OpenAI-compatible `/audio/speech` with fallback)
/// - Seamless offline reading from `OfflineBookCache`.
public struct FanqieReaderView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var systemScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    public let book: CoreMediaCard
    public let onClose: () -> Void

    @State private var chapter: CoreReadChapter?
    @State private var toc: [CoreEpisode] = []
    @State private var officialTones: [CoreFanqieAudioTone] = []
    @State private var pages: [ReaderPageSlice] = []
    @State private var currentPageIndex: Int = 0
    @State private var showHUD = false
    @State private var showTypographySheet = false
    @State private var showTOCSheet = false
    @State private var showCommentsSheet = false
    @State private var chapterComments: [CoreComment] = []
    @State private var isAutoReading = false
    @State private var autoReadTask: Task<Void, Never>?
    @State private var isLoading = true
    @State private var containerSize: CGSize = .zero
    @State private var paginationTask: Task<Void, Never>?

    private struct ReaderLayoutKey: Equatable {
        let itemId: String
        let width: Int
        let height: Int
        let fontSize: Double
        let lineSpacingMultiplier: Double
        let paragraphSpacing: Double
        let horizontalMargin: Double
        let columnMode: ReaderColumnMode
        let pageTurnMode: ReaderPageTurnMode
    }

    private func layoutKey(for size: CGSize) -> ReaderLayoutKey {
        ReaderLayoutKey(
            itemId: chapter?.itemId ?? "",
            width: Int(size.width.rounded()),
            height: Int(size.height.rounded()),
            fontSize: settings.fontSize,
            lineSpacingMultiplier: settings.lineSpacingMultiplier,
            paragraphSpacing: settings.paragraphSpacing,
            horizontalMargin: settings.horizontalMargin,
            columnMode: settings.columnMode,
            pageTurnMode: settings.pageTurnMode
        )
    }

    public init(book: CoreMediaCard, onClose: @escaping () -> Void) {
        self.book = book
        self.onClose = onClose
    }

    private var settings: ReaderSettings { store.preferences.reader }
    /// Respects system Dark Mode automatically when `autoNightDarkTheme` is enabled and a light paper is selected.
    private var theme: ReaderPaperTheme {
        if settings.autoNightDarkTheme && systemScheme == .dark && !settings.paperTheme.isDark {
            return .charcoal
        }
        return settings.paperTheme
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
                        pagedReader(chapter: chapter, size: geo.size, dualColumn: dual)
                    }
                } else {
                    ContentUnavailableView("章节加载失败", systemImage: "book.closed")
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
                        if let ch = chapter, ch.total > 0 {
                            Text("第 \(ch.index + 1)/\(ch.total) 章")
                                .font(.caption2.monospacedDigit())
                                .foregroundStyle(theme.secondaryColor)
                        }
                    }
                    .padding(.horizontal, max(20, settings.horizontalMargin))
                    .padding(.bottom, 10)
                }
                .allowsHitTesting(false)

                if showHUD {
                    readerHUDOverlay
                        .transition(.opacity)
                }
            }
            .onChange(of: layoutKey(for: geo.size), initial: true) { _, _ in
                containerSize = geo.size
                repaginate(for: geo.size)
            }
        }
        .toolbarColorScheme(theme.isDark ? .dark : .light, for: .automatic)
        .sheet(isPresented: $showTypographySheet) {
            typographySheet
                .task {
                    guard officialTones.isEmpty, let client = store.client else { return }
                    if let toneResp = try? await client.fanqieAudioTones(bookId: book.id) {
                        officialTones = toneResp.tones
                    }
                }
        }
        .sheet(isPresented: $showTOCSheet) { tocSheet }
        .sheet(isPresented: $showCommentsSheet) {
            commentsSheet
                .task {
                    guard chapterComments.isEmpty, let client = store.client else { return }
                    if let page = try? await client.comments(mode: .fanqie, id: book.id) {
                        chapterComments = page.items
                    }
                }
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
            chapter = synced
            currentPageIndex = 0
            repaginate(for: containerSize)
        }
        .onDisappear {
            autoReadTask?.cancel()
            paginationTask?.cancel()
            Task { await persistProgress() }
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
                    .accessibilityHidden(true)
                Color.clear
                    .contentShape(Rectangle())
                    .onTapGesture {
                        withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.16)) { showHUD.toggle() }
                    }
                    .accessibilityHidden(true)
                Color.clear
                    .contentShape(Rectangle())
                    .onTapGesture { turnPage(forward: true, step: step) }
                    .accessibilityHidden(true)
            }
        }
        .accessibilityAction(named: "上一页") { turnPage(forward: false, step: step) }
        .accessibilityAction(named: "下一页") { turnPage(forward: true, step: step) }
        .accessibilityAction(named: showHUD ? "隐藏阅读工具栏" : "显示阅读工具栏") { showHUD.toggle() }
    }

    private func verticalScrollReader(chapter: CoreReadChapter) -> some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: settings.paragraphSpacing) {
                Text(chapter.title)
                    .font(readerFont(size: settings.fontSize + 5, weight: .bold))
                    .foregroundStyle(theme.textColor)
                    .padding(.bottom, 8)

                ForEach(Array(chapter.paragraphs.enumerated()), id: \.offset) { idx, para in
                    let speakingThis = store.ttsEngine.isSpeaking && store.ttsEngine.currentParagraphIndex == idx
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text("　　\(para)")
                            .font(readerFont(size: settings.fontSize, weight: .regular))
                            .lineSpacing(settings.fontSize * max(0.2, settings.lineSpacingMultiplier - 1.0))
                            .foregroundStyle(speakingThis ? Color.orange : theme.textColor)
                        if settings.showParagraphCommentBadges {
                            Button {
                                showCommentsSheet = true
                            } label: {
                                Image(systemName: "text.bubble")
                                    .font(.caption2)
                                    .foregroundStyle(theme.secondaryColor.opacity(0.65))
                                    .frame(minWidth: 32, minHeight: 32)
                                    .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel("查看本段评论")
                        }
                    }
                }

                HStack(spacing: 14) {
                    if !chapter.prevId.isEmpty {
                        Button("上一章") { Task { await loadChapter(itemID: chapter.prevId) } }
                            .buttonStyle(.bordered)
                    }
                    Spacer()
                    Button("本章评论") { showCommentsSheet = true }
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
            .padding(.horizontal, settings.horizontalMargin)
            .padding(.top, 28)
        }
        .onTapGesture {
            withAnimation(.easeInOut(duration: 0.16)) { showHUD.toggle() }
        }
    }

    private func pageTextView(_ slice: ReaderPageSlice) -> some View {
        Text(slice.text)
            .font(readerFont(size: settings.fontSize, weight: .regular))
            .lineSpacing(settings.fontSize * max(0.2, settings.lineSpacingMultiplier - 1.0))
            .foregroundStyle(theme.textColor)
            .multilineTextAlignment(.leading)
    }

    private var pageTransition: AnyTransition {
        if reduceMotion { return .identity }
        switch settings.pageTurnMode {
        case .instant, .verticalScroll: return .identity
        case .slide: return .asymmetric(insertion: .move(edge: .trailing), removal: .move(edge: .leading))
        case .cover: return .move(edge: .trailing)
        }
    }

    private var readerHUDOverlay: some View {
        VStack {
            // Top bar
            HStack(spacing: 12) {
                Button {
                    onClose()
                } label: {
                    Label("返回", systemImage: "chevron.backward")
                        .font(.subheadline.weight(.medium))
                }
                .buttonStyle(.bordered)
                .clipShape(Capsule())

                VStack(alignment: .leading, spacing: 2) {
                    Text(book.title)
                        .font(.subheadline.weight(.semibold))
                        .lineLimit(1)
                    if let ch = chapter {
                        Text(ch.title)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                }

                Spacer()

                Button {
                    store.preferences.reader.showParagraphCommentBadges.toggle()
                } label: {
                    Label(settings.showParagraphCommentBadges ? "段评开" : "段评隐", systemImage: settings.showParagraphCommentBadges ? "text.bubble.fill" : "text.bubble")
                        .font(.caption.weight(.medium))
                }
                .buttonStyle(.bordered)
                .clipShape(Capsule())

                Button {
                    showCommentsSheet = true
                } label: {
                    Label("章评", systemImage: "bubble.left.and.bubble.right")
                        .font(.caption.weight(.medium))
                }
                .buttonStyle(.bordered)
                .clipShape(Capsule())
            }
            .padding(.horizontal, 20)
            .padding(.vertical, 12)
            .background(.regularMaterial)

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

                HStack(spacing: 18) {
                    Button { showTOCSheet = true } label: {
                        VStack(spacing: 4) {
                            Image(systemName: "list.bullet")
                            Text("目录").font(.caption)
                        }
                        .frame(minWidth: 56, minHeight: 44)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)

                    Spacer()

                    Button { toggleTTS() } label: {
                        VStack(spacing: 4) {
                            Image(systemName: store.ttsEngine.isSpeaking ? "stop.circle.fill" : "headphones")
                                .foregroundStyle(store.ttsEngine.isSpeaking ? .orange : .primary)
                            Text(store.ttsEngine.isSpeaking ? "停止听书" : "听书").font(.caption)
                        }
                        .frame(minWidth: 56, minHeight: 44)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)

                    Spacer()

                    Button { toggleAutoRead() } label: {
                        VStack(spacing: 4) {
                            Image(systemName: isAutoReading ? "pause.circle.fill" : "play.circle")
                                .foregroundStyle(isAutoReading ? Color.accentColor : .primary)
                            Text(isAutoReading ? "停止自动" : "自动阅读").font(.caption)
                        }
                        .frame(minWidth: 56, minHeight: 44)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)

                    Spacer()

                    Button { showTypographySheet = true } label: {
                        VStack(spacing: 4) {
                            Image(systemName: "textformat.size")
                            Text("排版与主题").font(.caption)
                        }
                        .frame(minWidth: 64, minHeight: 44)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                }
                .padding(.horizontal, 12)
            }
            .padding(.horizontal, 20)
            .padding(.vertical, 14)
            .background(.regularMaterial)
        }
        .environment(\.colorScheme, theme.isDark ? .dark : .light)
    }

    private var typographySheet: some View {
        NavigationStack {
            Form {
                Section("纸张与深色主题") {
                    Toggle("深色模式下自动切换深炭灰", isOn: Binding(
                        get: { store.preferences.reader.autoNightDarkTheme },
                        set: { store.preferences.reader.autoNightDarkTheme = $0 }
                    ))
                    HStack(spacing: 10) {
                        ForEach(ReaderPaperTheme.allCases) { item in
                            Button {
                                store.preferences.reader.paperTheme = item
                                if !item.isDark && systemScheme == .dark {
                                    store.preferences.reader.autoNightDarkTheme = false
                                }
                            } label: {
                                VStack(spacing: 4) {
                                    Circle()
                                        .fill(item.backgroundColor)
                                        .frame(width: 36, height: 36)
                                        .overlay(
                                            Circle().strokeBorder(
                                                theme == item ? Color.accentColor : Color.primary.opacity(0.25),
                                                lineWidth: theme == item ? 2.5 : 1
                                            )
                                        )
                                    Text(item.displayName)
                                        .font(.caption2)
                                        .foregroundStyle(.primary)
                                }
                                .frame(minHeight: 54)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .frame(maxWidth: .infinity)
                            .accessibilityAddTraits(theme == item ? .isSelected : [])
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
                    Picker("双栏排版", selection: Binding(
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
                        ), in: 1.2...2.2, step: 0.05) {
                            Text("行距")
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

                Section("自动阅读与听书") {
                    Stepper("自动翻页速度：\(settings.autoReadCPM) 字/分", value: Binding(
                        get: { store.preferences.reader.autoReadCPM },
                        set: { store.preferences.reader.autoReadCPM = $0 }
                    ), in: 200...900, step: 30)

                    Picker("语音引擎", selection: Binding(
                        get: { store.preferences.reader.ttsEngine },
                        set: { store.preferences.reader.ttsEngine = $0 }
                    )) {
                        ForEach(ReaderTTSEngine.allCases) { e in Text(e.displayName).tag(e) }
                    }

                    if settings.ttsEngine == .fanqieOfficial {
                        if !officialTones.isEmpty {
                            Picker("番茄官方音色", selection: Binding(
                                get: { store.preferences.reader.fanqieToneID },
                                set: { store.preferences.reader.fanqieToneID = $0 }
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
                                Text(String(format: "%.2fx", settings.fanqiePlaybackRate))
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
                        }
                    }

                    Toggle("显示行尾段评气泡", isOn: Binding(
                        get: { store.preferences.reader.showParagraphCommentBadges },
                        set: { store.preferences.reader.showParagraphCommentBadges = $0 }
                    ))
                }
            }
            .navigationTitle("排版与听书设置")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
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

    private var tocSheet: some View {
        NavigationStack {
            List(toc) { ep in
                Button {
                    showTOCSheet = false
                    Task { await loadChapter(itemID: ep.id) }
                } label: {
                    HStack {
                        Text(ep.title)
                            .fontWeight(ep.id == chapter?.itemId ? .bold : .regular)
                            .foregroundStyle(ep.id == chapter?.itemId ? Color.accentColor : .primary)
                        Spacer()
                    }
                }
            }
            .navigationTitle("目录（共 \(toc.count) 章）")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("关闭") { showTOCSheet = false }
                }
            }
        }
        #if os(macOS)
        .frame(minWidth: 380, minHeight: 480)
        #endif
    }

    private var commentsSheet: some View {
        NavigationStack {
            Group {
                if chapterComments.isEmpty {
                    ContentUnavailableView("暂无章评/段评", systemImage: "text.bubble")
                } else {
                    List(chapterComments) { c in
                        VStack(alignment: .leading, spacing: 6) {
                            HStack {
                                Text(c.author).font(.subheadline.weight(.semibold))
                                Spacer()
                                Text(c.timeText).font(.caption).foregroundStyle(.secondary)
                            }
                            Text(c.text).font(.body)
                        }
                        .padding(.vertical, 4)
                    }
                }
            }
            .navigationTitle("章节与段落评论")
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("关闭") { showCommentsSheet = false }
                }
            }
        }
        .frame(minWidth: 400, minHeight: 460)
    }

    private func readerFont(size: Double, weight: Font.Weight) -> Font {
        switch settings.fontFamily {
        case .systemSans: .system(size: size, weight: weight, design: .default)
        case .serif: .system(size: size, weight: weight, design: .serif)
        case .rounded: .system(size: size, weight: weight, design: .rounded)
        case .kaiti: .custom("STKaiti", size: size)
        }
    }

    private func repaginate(for size: CGSize, landAtEnd: Bool = false, targetParagraph: Int? = nil) {
        paginationTask?.cancel()
        guard settings.pageTurnMode != .verticalScroll else { return }
        guard let chapter, size.width >= 100, size.height >= 160 else { return }
        let dual = isDualColumn(for: size.width)
        let horizontalPad = settings.horizontalMargin * 2 + (dual ? 37 : 0)
        let colWidth = dual ? (size.width - horizontalPad) / 2.0 : (size.width - horizontalPad)
        let colHeight = max(120, size.height - 80)
        let title = chapter.title
        let paragraphs = chapter.paragraphs
        let itemId = chapter.itemId
        let fontSize = settings.fontSize
        let lineSpacing = settings.lineSpacingMultiplier
        let paraSpacing = settings.paragraphSpacing
        let pageSize = CGSize(width: colWidth, height: colHeight)

        paginationTask = Task {
            let computed = await Task.detached(priority: .userInitiated) {
                CoreTextPaginator.paginate(
                    chapterTitle: title,
                    paragraphs: paragraphs,
                    pageSize: pageSize,
                    fontSize: fontSize,
                    lineSpacingMultiplier: lineSpacing,
                    paragraphSpacing: paraSpacing
                )
            }.value
            guard !Task.isCancelled, self.chapter?.itemId == itemId else { return }
            self.pages = computed
            if landAtEnd {
                self.currentPageIndex = max(0, computed.count - 1)
            } else if let targetParagraph {
                self.currentPageIndex = self.pageIndex(forParagraph: targetParagraph)
            } else {
                self.currentPageIndex = min(self.currentPageIndex, max(0, computed.count - 1))
            }
        }
    }

    private func turnPage(forward: Bool, step: Int = 1) {
        guard let chapter else { return }
        let anim: Animation? = settings.pageTurnMode == .instant ? nil : .easeOut(duration: 0.2)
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
        guard let chapter else { return }
        let startPara = pages.indices.contains(currentPageIndex) ? pages[currentPageIndex].firstParagraphIndex : 0
        let activeBookId = chapter.bookId.isEmpty ? book.id : chapter.bookId
        store.startFanqieTTS(bookID: activeBookId, chapter: chapter, fromParagraph: startPara)
    }

    private func loadBookAndChapter(itemID: String) async {
        async let chapterTask: Void = loadChapter(itemID: itemID)
        if let client = store.client {
            async let detTask = try? client.detail(card: book)
            if let det = await detTask {
                toc = det.routes.first?.episodes ?? []
            }
        }
        await chapterTask
    }

    private func loadChapter(itemID: String, landAtEnd: Bool = false) async {
        isLoading = true
        defer { isLoading = false }

        // 1) Try local offline cache first for instant zero-network reading!
        if !itemID.isEmpty, let cached = await OfflineBookCache.shared.chapter(bookId: book.id, itemId: itemID) {
            chapter = cached
            repaginate(for: containerSize, landAtEnd: landAtEnd, targetParagraph: landAtEnd ? nil : cached.paragraph)
            return
        }

        guard let client = store.client else { return }
        do {
            let loaded = try await client.fanqieChapter(bookId: book.id, itemId: itemID)
            chapter = loaded
            repaginate(for: containerSize, landAtEnd: landAtEnd, targetParagraph: landAtEnd ? nil : loaded.paragraph)
            if !loaded.paragraphs.isEmpty {
                await OfflineBookCache.shared.saveChapter(loaded, author: book.author, cover: book.cover)
            }
        } catch {
            store.showToast(error.localizedDescription)
        }
    }

    private func pageIndex(forParagraph targetParagraph: Int) -> Int {
        guard targetParagraph > 0, !pages.isEmpty else { return 0 }
        if let match = pages.lastIndex(where: { $0.firstParagraphIndex <= targetParagraph }) {
            return match
        }
        return 0
    }

    private func persistProgress() async {
        guard let client = store.client, let chapter else { return }
        let para = pages.indices.contains(currentPageIndex) ? pages[currentPageIndex].firstParagraphIndex : 0
        try? await client.saveFanqieProgress(CoreReadProgress(bookId: chapter.bookId, itemId: chapter.itemId, paragraph: para))
    }
}
