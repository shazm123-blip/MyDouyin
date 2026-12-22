import MyDouyinKit
import SwiftUI

// A single scroll view can contain several grids with repeated video IDs.
// Each grid owns its own non-observable VisibilityBox so scroll visibility
// updates never trigger a full SwiftUI grid body recomputation.
extension View {
    @ViewBuilder
    func trackYouTube(_ id: String, in visible: VisibilityBox, enabled: Bool = true, onChange: @escaping () -> Void) -> some View {
        if enabled {
            onScrollVisibilityChange(threshold: 0.1) { shown in
                let changed = shown ? visible.ids.insert(id).inserted : (visible.ids.remove(id) != nil)
                if changed { onChange() }
            }
            .onDisappear {
                if visible.ids.remove(id) != nil { onChange() }
            }
        } else { self }
    }
}

struct YouTubeLibraryGrid: View {
    @Environment(AppStore.self) private var store
    @State private var visible = VisibilityBox()
    @State private var buffer: YouTubeShelfWindow
    let shelf: CoreShelf
    let onOpen: (CoreMediaCard) -> Void
    let onWindow: ((CoreMediaCard) -> Void)?

    init(shelf: CoreShelf, onOpen: @escaping (CoreMediaCard) -> Void, onWindow: ((CoreMediaCard) -> Void)?) {
        _buffer = State(initialValue: YouTubeShelfWindow(shelf))
        self.shelf = shelf
        self.onOpen = onOpen
        self.onWindow = onWindow
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(shelf.title).font(.title3.weight(.semibold))
            LazyVGrid(columns: MediaCardView.gridColumns(for: .youtube), spacing: 20) {
                ForEach(buffer.items.prefix(buffer.shown), id: \.stableKey) { card in
                    MediaCardView(card: card, onSelect: { onOpen(card) }, onPlayDirect: {
                        Task { await store.openCardForPlayback(card) }
                    }, onOpenNewWindow: onWindow.map { handler in { handler(card) } })
                    .trackYouTube(card.stableKey, in: visible) {
                        buffer.update(store, visible: visible.ids)
                    }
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
        .onChange(of: shelf) { _, updated in
            buffer.sync(with: updated)
            buffer.update(store, visible: visible.ids)
        }
        .onChange(of: buffer.cursor) { _, _ in buffer.update(store, visible: visible.ids) }
        .onDisappear { buffer.stop() }
    }
}
