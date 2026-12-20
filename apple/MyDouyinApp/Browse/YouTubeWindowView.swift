import MyDouyinKit
import SwiftUI

// A single scroll view can contain several grids with repeated video IDs.
// Each grid owns its own visible set, including when only part of it is onscreen.
extension View {
    @ViewBuilder
    func trackYouTube(_ id: String, in visible: Binding<Set<String>>, enabled: Bool = true) -> some View {
        if enabled {
            onScrollVisibilityChange(threshold: 0.1) { shown in
                if shown { visible.wrappedValue.insert(id) }
                else { visible.wrappedValue.remove(id) }
            }
            .onDisappear { visible.wrappedValue.remove(id) }
        } else { self }
    }
}

struct YouTubeLibraryGrid: View {
    @Environment(AppStore.self) private var store
    @State private var visible: Set<String> = []
    @State private var buffer: YouTubeShelfWindow
    let title: String
    let onOpen: (CoreMediaCard) -> Void
    let onWindow: ((CoreMediaCard) -> Void)?

    init(shelf: CoreShelf, onOpen: @escaping (CoreMediaCard) -> Void, onWindow: ((CoreMediaCard) -> Void)?) {
        _buffer = State(initialValue: YouTubeShelfWindow(shelf))
        title = shelf.title
        self.onOpen = onOpen
        self.onWindow = onWindow
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(title).font(.title3.weight(.semibold))
            LazyVGrid(columns: MediaCardView.gridColumns(for: .youtube), spacing: 20) {
                ForEach(buffer.items.prefix(buffer.shown), id: \.stableKey) { card in
                    MediaCardView(card: card, onSelect: { onOpen(card) }, onPlayDirect: {
                        Task { await store.openCardForPlayback(card) }
                    }, onOpenNewWindow: onWindow.map { handler in { handler(card) } })
                    .trackYouTube(card.stableKey, in: $visible)
                }
            }
            if buffer.hasMore {
                if buffer.failed {
                    Button("重试加载") { buffer.expand(store) }.buttonStyle(.bordered)
                } else if !buffer.loading {
                    PageBoundary { buffer.expand(store) }
                        .frame(height: 1).id(buffer.shown)
                }
            }
        }
        .onChange(of: visible) { _, ids in buffer.update(store, visible: ids) }
        .onChange(of: buffer.cursor) { _, _ in buffer.update(store, visible: visible) }
        .onDisappear { buffer.stop() }
    }
}
