import Foundation

public struct ActiveDanmakuFrame: Sendable, Hashable {
    public let text: String
    public let colorHex: UInt32
    /// Normalized x coordinate: 0.0 (left) ... 1.0 (right) for scroll; 0.5 for top/bottom.
    public let normalizedX: Double
    public let lane: Int
    public let isPinned: Bool
}

/// Time-indexed lightweight danmaku layout engine designed for single-layer SwiftUI `Canvas` rendering.
/// Allocates zero view nodes and computes active visible items purely from `(currentTime, preferences)`.
public struct DanmakuEngine: Sendable {
    static let segmentSeconds = 360.0

    struct Segment: Sendable {
        let items: [CoreDanmakuItem]
        let colors: [UInt32]

        init(_ batch: [CoreDanmakuItem]) {
            items = batch.sorted { $0.timeSec < $1.timeSec }
            colors = items.map { DanmakuEngine.parseColorHex($0.color) }
        }

        // Prepare just the incoming page on the generic executor, away from the player.
        static func prepare(_ batch: [CoreDanmakuItem]) async -> Segment {
            Segment(batch)
        }
    }

    private var segments: [Int: Segment] = [:]
    private var totalItemCount: Int = 0

    /// O(1) indicator for whether any retained danmaku segment contains items.
    public var isEmpty: Bool {
        totalItemCount == 0
    }

    /// Snapshot for callers inspecting the retained window. Rendering reads pages directly.
    public var items: [CoreDanmakuItem] {
        segments.keys.sorted().flatMap { segments[$0]?.items ?? [] }
    }

    public init(items: [CoreDanmakuItem] = []) {
        append(items)
    }

    public mutating func append(_ newItems: [CoreDanmakuItem]) {
        let batches = Dictionary(grouping: newItems) { Self.segmentIndex(at: $0.timeSec) }
        guard let latest = batches.keys.max() else { return }
        retain(around: latest)
        for (index, batch) in batches where index >= latest - 1 {
            install(Segment((segments[index]?.items ?? []) + batch), at: index)
        }
    }

    static func segmentIndex(at timeSec: Double) -> Int {
        guard timeSec.isFinite, timeSec > 0, timeSec < Double(Int.max) else { return 0 }
        return Int(timeSec / segmentSeconds)
    }

    mutating func retain(around index: Int) {
        var removedCount = 0
        segments = segments.filter { key, segment in
            let keep = abs(key - index) <= 1
            if !keep { removedCount += segment.items.count }
            return keep
        }
        totalItemCount = max(0, totalItemCount - removedCount)
    }

    func contains(_ index: Int) -> Bool { segments[index] != nil }

    mutating func install(_ segment: Segment, at index: Int) {
        let previousCount = segments[index]?.items.count ?? 0
        segments[index] = segment
        totalItemCount = max(0, totalItemCount - previousCount + segment.items.count)
    }

    public func activeFrames(at timeSec: Double, prefs: DanmakuPreferences, maxLanes: Int) -> [ActiveDanmakuFrame] {
        guard prefs.enabled, !isEmpty, maxLanes > 0 else { return [] }
        let scrollDuration = max(3.5, 8.0 / max(0.5, prefs.speedMultiplier))
        let pinnedDuration = 4.0
        let windowStart = timeSec - max(scrollDuration, pinnedDuration)
        var frames: [ActiveDanmakuFrame] = []
        frames.reserveCapacity(32)
        for index in Self.segmentIndex(at: windowStart)...Self.segmentIndex(at: timeSec) {
            guard let page = segments[index] else { continue }
            var lo = 0
            var hi = page.items.count
            while lo < hi {
                let mid = (lo + hi) / 2
                if page.items[mid].timeSec < windowStart {
                    lo = mid + 1
                } else {
                    hi = mid
                }
            }
            for idx in lo..<page.items.count {
                let item = page.items[idx]
                if item.timeSec > timeSec { break }
                let pinned = item.mode == 4 || item.mode == 5
                if prefs.blockTopBottom && pinned { continue }
                let color = page.colors[idx]
                if prefs.blockColored && color != 0xFFFFFF { continue }
                let elapsed = timeSec - item.timeSec
                guard elapsed <= (pinned ? pinnedDuration : scrollDuration) else { continue }
                frames.append(ActiveDanmakuFrame(
                    text: item.text,
                    colorHex: color,
                    normalizedX: pinned ? 0.5 : 1.08 - elapsed / scrollDuration * 1.38,
                    lane: idx % maxLanes,
                    isPinned: pinned
                ))
                if frames.count >= 48 { return frames }
            }
        }
        return frames
    }

    private static func parseColorHex(_ raw: String) -> UInt32 {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines).replacingOccurrences(of: "#", with: "")
        guard !trimmed.isEmpty, let value = UInt32(trimmed, radix: 16) else { return 0xFFFFFF }
        return value & 0xFFFFFF
    }
}
