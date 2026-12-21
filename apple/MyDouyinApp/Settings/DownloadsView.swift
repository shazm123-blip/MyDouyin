import MyDouyinKit
import SwiftUI
#if canImport(AppKit)
import AppKit
#endif

public struct DownloadsView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    public let scrollToTopTrigger: Int
    @State private var pendingDeleteBook: CachedBookSummary?
    @State private var pendingDeleteDownload: CoreDownloadItem?

    public init(scrollToTopTrigger: Int = 0) {
        self.scrollToTopTrigger = scrollToTopTrigger
    }

    private var videoBytes: Int64 {
        store.downloads.reduce(0) { $0 + $1.bytesDone }
    }

    private var bookBytes: Int64 {
        store.offlineBooks.reduce(0) { $0 + $1.sizeBytes }
    }

    public var body: some View {
        ScrollViewReader { proxy in
            List {
                Section("离线存储空间统计") {
                    VStack(alignment: .leading, spacing: 10) {
                    HStack {
                        Text("总占用 \(MediaFormatting.byteCount(videoBytes + bookBytes))")
                            .font(.headline.monospacedDigit())
                        Spacer()
                        Toggle("仅 Wi-Fi 下载", isOn: Binding(
                            get: { store.preferences.wifiOnlyDownloads },
                            set: { store.preferences.wifiOnlyDownloads = $0 }
                        ))
                        .toggleStyle(.switch)
                        .labelsHidden()
                        Text("仅 Wi-Fi")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .accessibilityHidden(true)
                    }

                    let breakdownLayout = dynamicTypeSize.isAccessibilitySize
                        ? AnyLayout(VStackLayout(alignment: .leading, spacing: 6))
                        : AnyLayout(HStackLayout(spacing: 16))
                    breakdownLayout {
                        Label("B站离线视频：\(MediaFormatting.byteCount(videoBytes))", systemImage: "film")
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                        Label("番茄离线小说：\(MediaFormatting.byteCount(bookBytes))", systemImage: "book.closed")
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                    }
                }
                .padding(.vertical, 4)
                .id("downloads-top")
            }

            Section("B站离线下载任务 (\(store.downloads.count))") {
                if store.downloads.isEmpty {
                    Text("暂无视频下载任务，可在B站视频详情页选择单集或多 P 批量缓存。")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                } else {
                    ForEach(store.downloads) { item in
                        downloadRow(item)
                    }
                }
            }

            Section("番茄离线书籍 (\(store.offlineBooks.count))") {
                if store.offlineBooks.isEmpty {
                    Text("暂无已离线缓存的小说，可在番茄详情页缓存后 50/100 章或全本。")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                } else {
                    ForEach(store.offlineBooks) { book in
                        let coverURL = book.resolvedCoverURL(client: store.client)
                        let bookRowLayout = dynamicTypeSize.isAccessibilitySize
                            ? AnyLayout(VStackLayout(alignment: .leading, spacing: 10))
                            : AnyLayout(HStackLayout(alignment: .center, spacing: 12))
                        bookRowLayout {
                            HStack(spacing: 12) {
                                AsyncCoverImage(url: coverURL, source: AppleMode.fanqie.rawValue, mediaID: book.bookId, maxPixels: 256)
                                    .frame(width: 40, height: 56)
                                    .clipShape(RoundedRectangle(cornerRadius: 6, style: .continuous))
                                VStack(alignment: .leading, spacing: 3) {
                                    Text(book.bookTitle)
                                        .font(.subheadline.weight(.semibold))
                                    Text("已缓存 \(book.cachedChapterCount) / \(max(book.totalChapters, book.cachedChapterCount)) 章 · \(MediaFormatting.byteCount(book.sizeBytes))")
                                        .font(.caption.monospacedDigit())
                                        .foregroundStyle(.secondary)
                                }
                            }
                            if !dynamicTypeSize.isAccessibilitySize { Spacer() }
                            HStack(spacing: 8) {
                                Button("离线阅读") {
                                    let card = CoreMediaCard(source: AppleMode.fanqie.rawValue, id: book.bookId, title: book.bookTitle, author: book.author, cover: coverURL)
                                    Task { await store.openCardForPlayback(card) }
                                }
                                .buttonStyle(.bordered)
                                .clipShape(Capsule())

                                Button(role: .destructive) {
                                    pendingDeleteBook = book
                                } label: {
                                    Image(systemName: "trash")
                                        .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                                        .contentShape(Rectangle())
                                }
                                .buttonStyle(.plain)
                                .foregroundStyle(Color.semanticError(for: scheme))
                                .accessibilityLabel("删除离线书本")
                            }
                        }
                    }
                }
            }
        }
        .navigationTitle("离线缓存与下载")
        .onChange(of: scrollToTopTrigger) { _, _ in
            withAnimation(reduceMotion ? nil : .easeOut(duration: 0.22)) {
                proxy.scrollTo("downloads-top", anchor: .top)
            }
        }
        }
        .confirmationDialog(
            "删除离线书籍？",
            isPresented: Binding(
                get: { pendingDeleteBook != nil },
                set: { if !$0 { pendingDeleteBook = nil } }
            ),
            titleVisibility: .visible,
            presenting: pendingDeleteBook
        ) { book in
            Button("删除「\(book.bookTitle)」的离线章节", role: .destructive) {
                pendingDeleteBook = nil
                Task {
                    store.cancelFanqiePrefetch()
                    await OfflineBookCache.shared.removeBook(bookId: book.bookId)
                    await store.refreshDownloads()
                    store.showToast("已删除离线书籍")
                }
            }
            Button("取消", role: .cancel) { pendingDeleteBook = nil }
        } message: { book in
            Text("将释放 \(MediaFormatting.byteCount(book.sizeBytes)) 空间，阅读进度与书签会保留。")
        }
        .confirmationDialog(
            "删除离线视频？",
            isPresented: Binding(
                get: { pendingDeleteDownload != nil },
                set: { if !$0 { pendingDeleteDownload = nil } }
            ),
            titleVisibility: .visible,
            presenting: pendingDeleteDownload
        ) { item in
            Button("删除「\(item.title)」", role: .destructive) {
                pendingDeleteDownload = nil
                Task {
                    do {
                        try await store.client?.deleteDownload(jobId: item.jobId)
                        await store.refreshDownloads()
                        store.showToast("已删除下载任务")
                    } catch {
                        store.showToast(error.localizedDescription)
                    }
                }
            }
            Button("取消", role: .cancel) { pendingDeleteDownload = nil }
        } message: { item in
            Text("删除后将移除已下载的本地文件（\(MediaFormatting.byteCount(item.bytesDone))）。")
        }
        .toolbar {
            ToolbarItem(placement: .automatic) {
                Button {
                    Task { await store.refreshDownloads() }
                } label: {
                    Label("刷新", systemImage: "arrow.clockwise")
                }
            }
        }
        .task {
            await store.refreshDownloads()
        }
    }

    private func downloadRow(_ item: CoreDownloadItem) -> some View {
        let rowLayout = dynamicTypeSize.isAccessibilitySize
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: 10))
            : AnyLayout(HStackLayout(alignment: .center, spacing: 12))
        return rowLayout {
            HStack(spacing: 12) {
                AsyncCoverImage(url: item.cover, source: item.source, mediaID: item.mediaId, maxPixels: 256)
                    .frame(width: 72, height: 44)
                    .clipShape(RoundedRectangle(cornerRadius: 6, style: .continuous))

                VStack(alignment: .leading, spacing: 4) {
                    Text(item.title)
                        .font(.subheadline.weight(.semibold))
                        .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                    if item.phase == .active {
                        ProgressView(value: item.progress)
                        Text("\(Int(item.progress * 100))% · \(MediaFormatting.byteCount(item.bytesDone))")
                            .font(.caption2.monospacedDigit())
                            .foregroundStyle(.secondary)
                    } else if item.phase == .completed {
                        Text("\(item.quality.isEmpty ? "已完成" : item.quality) · \(MediaFormatting.byteCount(item.bytesDone))")
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(Color.semanticSuccess(for: scheme))
                    } else {
                        Text(item.error.isEmpty ? "下载失败" : item.error)
                            .font(.caption)
                            .foregroundStyle(Color.semanticError(for: scheme))
                            .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                    }
                }
            }

            if !dynamicTypeSize.isAccessibilitySize { Spacer() }

            HStack(spacing: 8) {
                if item.phase == .completed {
                    Button("播放") {
                        let card = CoreMediaCard(source: item.source, id: item.mediaId.isEmpty ? item.id : item.mediaId, title: item.title, subtitle: item.subtitle, author: item.author, cover: item.cover)
                        Task { await store.openCardForPlayback(card, episodeIndex: item.episodeIndex, episodeId: item.episodeId) }
                    }
                    .buttonStyle(.borderedProminent)
                    .clipShape(Capsule())

                    #if os(macOS)
                    if let fileURL = item.localFileURL() {
                        Button {
                            NSWorkspace.shared.activateFileViewerSelecting([fileURL])
                        } label: {
                            Image(systemName: "folder")
                        }
                        .buttonStyle(.bordered)
                        .help("在 Finder 中显示 / 导出 MP4")
                        .accessibilityLabel("在 Finder 中显示")
                    }
                    #endif
                } else if item.phase == .active {
                    Button("取消") {
                        Task {
                            do {
                                try await store.client?.cancelDownload(jobId: item.jobId)
                                await store.refreshDownloads()
                            } catch {
                                store.showToast(error.localizedDescription)
                            }
                        }
                    }
                    .buttonStyle(.bordered)
                } else {
                    Button("重试") {
                        Task {
                            do {
                                try await store.client?.retryDownload(jobId: item.jobId)
                                await store.refreshDownloads()
                            } catch {
                                store.showToast(error.localizedDescription)
                            }
                        }
                    }
                    .buttonStyle(.bordered)
                }

                Button(role: .destructive) {
                    pendingDeleteDownload = item
                } label: {
                    Image(systemName: "trash")
                        .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .foregroundStyle(Color.semanticError(for: scheme))
                .accessibilityLabel("删除下载任务")
            }
        }
        .padding(.vertical, 4)
    }
}
