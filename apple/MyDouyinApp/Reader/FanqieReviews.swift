import MyDouyinKit
import SwiftUI

struct FanqieReviews: View {
    @Environment(AppStore.self) private var store
    let bookID: String
    var itemID = ""
    var paragraph: Int?
    @State private var sort = 1
    @State private var reviews: [CoreComment] = []
    @State private var next = ""
    @State private var busy = false
    @State private var failed = false
    @State private var ticket = UUID()

    var body: some View {
        LazyVStack(alignment: .leading, spacing: 14) {
            Picker("排序", selection: $sort) {
                Text("热门").tag(1)
                Text("最新").tag(2)
            }.pickerStyle(.segmented).frame(maxWidth: 200)
            ForEach(reviews, id: \.stableID) { comment in
                VStack(alignment: .leading, spacing: 6) {
                    HStack {
                        Text(comment.author).font(.subheadline.bold())
                        Spacer()
                        Text(comment.timeText).font(.caption).foregroundStyle(.secondary)
                    }
                    Text(comment.text)
                    if comment.likeCount > 0 {
                        Label("\(comment.likeCount)", systemImage: "hand.thumbsup").font(.caption)
                    }
                }
                .background {
                    if !failed, !next.isEmpty, comment.id == reviews.last?.id {
                        let cursor = next
                        PageBoundary {
                            guard !busy, cursor == next else { return }
                            await load(cursor)
                        }
                        .id(cursor)
                    }
                }
                Divider()
            }
            if busy { ProgressView() }
            else if failed {
                Text("暂时无法获取番茄评论").foregroundStyle(.secondary)
                Button {
                    Task { await load(next) }
                } label: {
                    Text("重试")
                        .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.bordered)
            } else if reviews.isEmpty {
                ContentUnavailableView("暂无评论", systemImage: "text.bubble")
            }
        }
        .task(id: sort) { await load("") }
    }

    private func load(_ cursor: String) async {
        let id = UUID()
        ticket = id
        busy = true
        failed = false
        if cursor.isEmpty { reviews = []; next = "" }
        defer { if id == ticket { busy = false } }
        do {
            guard let client = store.client else { throw CoreClientError.invalidResponse }
            let page = try await client.comments(mode: .fanqie, id: bookID, cursor: cursor,
                                                 item: itemID, paragraph: paragraph, sort: sort)
            guard ticket == id, !Task.isCancelled else { return }
            var seen = Set(reviews.map(\.id))
            let fresh = page.items.filter { seen.insert($0.id).inserted }
            reviews += fresh
            next = page.hasMore && !fresh.isEmpty && page.nextCursor != cursor ? page.nextCursor : ""
        } catch {
            if id == ticket && !Task.isCancelled { failed = true }
        }
    }
}
