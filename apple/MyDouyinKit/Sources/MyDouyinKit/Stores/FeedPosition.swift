import CryptoKit
import Foundation
import SwiftUI

struct FeedAnchor: Codable {
    let saved: Date
    let digest: String
    let index: Int
    let width: CGFloat
    let offset: CGFloat

    static func hash(_ id: String) -> String {
        Data(SHA256.hash(data: Data(id.utf8))).base64EncodedString()
    }

    func target(in ids: [String], now: Date, fallbackIndex: Int? = nil) -> Int? {
        let age = now.timeIntervalSince(saved)
        guard age >= 0, age < 86400, !ids.isEmpty else { return nil }
        if ids.indices.contains(index), Self.hash(ids[index]) == digest { return index }
        return ids.firstIndex { Self.hash($0) == digest } ?? min(max(0, index), fallbackIndex ?? ids.count - 1, ids.count - 1)
    }

    func canUseOffset(in ids: [String], width: CGFloat) -> Bool {
        abs(self.width - width) < 1 && ids.indices.contains(index) && Self.hash(ids[index]) == digest
    }
}

@MainActor
struct FeedPositionStore {
    private static var memoryCache: [ObjectIdentifier: [String: FeedAnchor]] = [:]
    private static var pendingWrites: [ObjectIdentifier: Task<Void, Never>] = [:]
    private static let keyName = "catalog.positions.v1"
    private let name = FeedPositionStore.keyName
    let defaults: UserDefaults

    private var entries: [String: FeedAnchor] {
        let key = ObjectIdentifier(defaults)
        if let cached = Self.memoryCache[key] { return cached }
        guard let data = defaults.data(forKey: name),
              let decoded = try? JSONDecoder().decode([String: FeedAnchor].self, from: data) else {
            Self.memoryCache[key] = [:]
            return [:]
        }
        Self.memoryCache[key] = decoded
        return decoded
    }

    func read(_ key: String) -> FeedAnchor? { key.isEmpty ? nil : entries[key] }

    func hasScrolled(_ key: String) -> Bool {
        guard let entry = read(key), entry.index > 0 || entry.offset > 0 else { return false }
        return (0..<86400).contains(Date().timeIntervalSince(entry.saved))
    }

    func clear() {
        let storeID = ObjectIdentifier(defaults)
        Self.pendingWrites.removeValue(forKey: storeID)?.cancel()
        Self.memoryCache[storeID] = [:]
        defaults.removeObject(forKey: name)
    }

    func save(_ entry: FeedAnchor, for key: String) {
        guard !key.isEmpty else { return }
        var records = entries.filter { entry.saved.timeIntervalSince($0.value.saved) < 86400 }
        records[key] = entry
        if records.count > 64, let oldest = records.min(by: { $0.value.saved < $1.value.saved }) {
            records[oldest.key] = nil
        }
        let storeID = ObjectIdentifier(defaults)
        Self.memoryCache[storeID] = records
        let snapshot = records
        let targetDefaults = defaults
        let storageKey = name
        Self.pendingWrites[storeID]?.cancel()
        Self.pendingWrites[storeID] = Task { @MainActor in
            do { try await Task.sleep(for: .milliseconds(250)) } catch { return }
            let encoded = await Task.detached(priority: .utility) {
                try? JSONEncoder().encode(snapshot)
            }.value
            guard !Task.isCancelled else { return }
            Self.pendingWrites.removeValue(forKey: storeID)
            if let encoded { targetDefaults.set(encoded, forKey: storageKey) }
        }
    }

    static func flush(defaults: UserDefaults = .standard) {
        let storeID = ObjectIdentifier(defaults)
        pendingWrites.removeValue(forKey: storeID)?.cancel()
        guard let records = memoryCache[storeID],
              let data = try? JSONEncoder().encode(records) else { return }
        defaults.set(data, forKey: keyName)
    }
}

/// Non-observable container for scroll-viewport item IDs so visibility churn
/// during scrolling never invalidates SwiftUI view bodies.
@MainActor
public final class VisibilityBox {
    public var ids: Set<String> = []
    public init() {}
}

private struct FeedPositionModifier: ViewModifier {
    let key: String
    let ids: [String]
    let fallbackIndex: Int?
    let cursor: String
    let onWindow: ((Set<String>) -> Void)?
    let onUserScroll: ((Set<String>) -> Void)?
    let restoreSaved: Bool
    @State private var position = ScrollPosition(idType: String.self)
    @State private var restored = ""
    @State private var width: CGFloat = 0
    @State private var visible = VisibilityBox()
    private let storage = FeedPositionStore(defaults: .standard)

    func body(content: Content) -> some View {
        content
            .scrollPosition($position)
            .onScrollGeometryChange(for: CGFloat.self) { $0.containerSize.width } action: { _, w in width = w }
            .onScrollTargetVisibilityChange(idType: String.self, threshold: 0.1) {
                visible.ids = Set($0)
                onWindow?(visible.ids)
            }
            .onChange(of: cursor) { _, _ in
                if !visible.ids.isEmpty { onWindow?(visible.ids) }
            }
            .task(id: key.isEmpty || ids.isEmpty || width <= 0 ? "" : key) {
                guard !key.isEmpty, !ids.isEmpty, width > 0, restored != key else { return }
                restored = key
                guard restoreSaved else { return }
                guard let entry = storage.read(key), let index = entry.target(in: ids, now: Date(), fallbackIndex: fallbackIndex) else {
                    position.scrollTo(edge: .top)
                    return
                }
                if entry.canUseOffset(in: ids, width: width) {
                    position.scrollTo(y: entry.offset)
                } else {
                    position.scrollTo(id: ids[index], anchor: .top)
                }
            }
            .onScrollPhaseChange { _, phase, context in
                guard phase == .idle, position.isPositionedByUser, !key.isEmpty, restored == key,
                      let index = ids.firstIndex(where: { visible.ids.contains($0) }) ??
                        position.viewID(type: String.self).flatMap({ ids.firstIndex(of: $0) }) else { return }
                let geometry = context.geometry
                let y = max(0, geometry.contentOffset.y + geometry.contentInsets.top)
                if restoreSaved {
                    storage.save(FeedAnchor(saved: Date(), digest: FeedAnchor.hash(ids[index]), index: index,
                                            width: geometry.containerSize.width, offset: y), for: key)
                }
                if y > 0, !visible.ids.isEmpty { onUserScroll?(visible.ids) }
            }
    }
}

private struct UnpositionedWindow: ViewModifier {
    let cursor: String
    let onWindow: ((Set<String>) -> Void)?
    @State private var visible = VisibilityBox()

    func body(content: Content) -> some View {
        content.onScrollTargetVisibilityChange(idType: String.self, threshold: 0.1) {
            visible.ids = Set($0)
            onWindow?(visible.ids)
        }
        .onChange(of: cursor) { _, _ in
            if !visible.ids.isEmpty { onWindow?(visible.ids) }
        }
    }
}

public extension View {
    @ViewBuilder
    func restoringFeedPosition(key: String, ids: [String], cursor: String = "", fallbackIndex: Int? = nil, restoreSaved: Bool = true, onWindow: ((Set<String>) -> Void)? = nil, onUserScroll: ((Set<String>) -> Void)? = nil) -> some View {
        if key.isEmpty || ids.isEmpty {
            modifier(UnpositionedWindow(cursor: cursor, onWindow: onWindow))
        }
        else { modifier(FeedPositionModifier(key: key, ids: ids, fallbackIndex: fallbackIndex, cursor: cursor, onWindow: onWindow, onUserScroll: onUserScroll, restoreSaved: restoreSaved)) }
    }
}
