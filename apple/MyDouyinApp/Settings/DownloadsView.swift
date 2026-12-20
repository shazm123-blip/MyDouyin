import MyDouyinKit
import SwiftUI
#if canImport(AppKit)
import AppKit
#endif

public struct DownloadsView: View {
    @Environment(AppStore.self) private var store

    public init() {}

    private var videoBytes: Int64 {
        store.downloads.reduce(0) { $0 + $1.bytesDone }
    }

    private var bookBytes: Int64 {
        store.offlineBooks.reduce(0) { $0 + $1.sizeBytes }
    }

    public var body: some View {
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
                    }

                    HStack(spacing: 16) {
                        Label("B 站离线视频：\(MediaFormatting.byteCount(videoBytes))", systemImage: "film")
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                        Label("番茄离线小说：\(MediaFormatting.byteCount(bookBytes))", systemImage: "book.closed")
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                    }
                }
                .padding(.vertical, 4)
            }

            Section("B 站离线下载任务 (\(store.downloads.count))") {
                if store.downloads.isEmpty {
                    Text("暂无视频下载任务，可在 B 站视频详情页选择单集或多 P 批量缓存。")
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
                        let coverURL = book.cover.isEmpty
                            ? (store.client?.publicCoverURL(source: AppleMode.fanqie.rawValue, mediaID: book.bookId) ?? "")
                            : book.cover
                        HStack(spacing: 12) {
                            AsyncCoverImage(url: coverURL, source: AppleMode.fanqie.rawValue, mediaID: book.bookId, maxPixels: 180)
                                .frame(width: 40, height: 56)
                                .clipShape(RoundedRectangle(cornerRadius: 6, style: .continuous))
                            VStack(alignment: .leading, spacing: 3) {
                                Text(book.bookTitle)
                                    .font(.subheadline.weight(.semibold))
                                Text("已缓存 \(book.cachedChapterCount) / \(max(book.totalChapters, book.cachedChapterCount)) 章 · \(MediaFormatting.byteCount(book.sizeBytes))")
                                    .font(.caption.monospacedDigit())
                                    .foregroundStyle(.secondary)
                            }
                            Spacer()
                            Button("离线阅读") {
                                let card = CoreMediaCard(source: AppleMode.fanqie.rawValue, id: book.bookId, title: book.bookTitle, author: book.author, cover: book.cover)
                                Task { await store.openCardForPlayback(card) }
                            }
                            .buttonStyle(.bordered)
                            .clipShape(Capsule())

                            Button(role: .destructive) {
                                Task {
                                    store.cancelFanqiePrefetch()
                                    await OfflineBookCache.shared.removeBook(bookId: book.bookId)
                                    await store.refreshDownloads()
                                }
                            } label: {
                                Image(systemName: "trash")
                                    .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                                    .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .foregroundStyle(.red)
                            .accessibilityLabel("删除离线书本")
                        }
                    }
                }
            }
        }
        .navigationTitle("离线缓存与下载")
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
        HStack(spacing: 12) {
            AsyncCoverImage(url: item.cover, source: item.source, maxPixels: 200)
                .frame(width: 72, height: 44)
                .clipShape(RoundedRectangle(cornerRadius: 6, style: .continuous))

            VStack(alignment: .leading, spacing: 4) {
                Text(item.title)
                    .font(.subheadline.weight(.semibold))
                    .lineLimit(1)
                if item.phase == .active {
                    ProgressView(value: item.progress)
                    Text("\(Int(item.progress * 100))% · \(MediaFormatting.byteCount(item.bytesDone))")
                        .font(.caption2.monospacedDigit())
                        .foregroundStyle(.secondary)
                } else if item.phase == .completed {
                    Text("\(item.quality.isEmpty ? "已完成" : item.quality) · \(MediaFormatting.byteCount(item.bytesDone))")
                        .font(.caption.monospacedDigit())
                        .foregroundStyle(.green)
                } else {
                    Text(item.error.isEmpty ? "下载失败" : item.error)
                        .font(.caption)
                        .foregroundStyle(.red)
                        .lineLimit(1)
                }
            }

            Spacer()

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
                        try? await store.client?.cancelDownload(jobId: item.jobId)
                        await store.refreshDownloads()
                    }
                }
                .buttonStyle(.bordered)
            } else {
                Button("重试") {
                    Task {
                        try? await store.client?.retryDownload(jobId: item.jobId)
                        await store.refreshDownloads()
                    }
                }
                .buttonStyle(.bordered)
            }

            Button(role: .destructive) {
                Task {
                    try? await store.client?.deleteDownload(jobId: item.jobId)
                    await store.refreshDownloads()
                }
            } label: {
                Image(systemName: "trash")
                    .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .foregroundStyle(.red)
            .accessibilityLabel("删除下载任务")
        }
        .padding(.vertical, 4)
    }
}
