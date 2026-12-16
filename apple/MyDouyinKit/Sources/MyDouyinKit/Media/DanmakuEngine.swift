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
    public private(set) var items: [CoreDanmakuItem] = []
    private var parsedColors: [UInt32] = []

    public init(items: [CoreDanmakuItem] = []) {
        let sorted = items.sorted { $0.timeSec < $1.timeSec }
        self.items = sorted
        self.parsedColors = sorted.map { Self.parseColorHex($0.color) }
    }

    public mutating func append(_ newItems: [CoreDanmakuItem]) {
        guard !newItems.isEmpty else { return }
        items.append(contentsOf: newItems)
        items.sort { $0.timeSec < $1.timeSec }
        parsedColors = items.map { Self.parseColorHex($0.color) }
    }

    public func activeFrames(at timeSec: Double, prefs: DanmakuPreferences, maxLanes: Int) -> [ActiveDanmakuFrame] {
        guard prefs.enabled, !items.isEmpty, maxLanes > 0 else { return [] }
        let scrollDuration = max(3.5, 8.0 / max(0.5, prefs.speedMultiplier))
        let pinnedDuration = 4.0
        let windowStart = timeSec - scrollDuration

        var frames: [ActiveDanmakuFrame] = []
        frames.reserveCapacity(32)

        // Binary search first item >= windowStart
        var lo = 0
        var hi = items.count
        while lo < hi {
            let mid = (lo + hi) / 2
            if items[mid].timeSec < windowStart {
                lo = mid + 1
            } else {
                hi = mid
            }
        }

        for idx in lo..<items.count {
            let item = items[idx]
            if item.timeSec > timeSec { break }
            let isPinned = item.mode == 4 || item.mode == 5
            if prefs.blockTopBottom && isPinned { continue }
            let color = parsedColors[idx]
            if prefs.blockColored && color != 0xFFFFFF { continue }

            let elapsed = timeSec - item.timeSec
            if isPinned {
                guard elapsed <= pinnedDuration else { continue }
                let lane = idx % maxLanes
                frames.append(ActiveDanmakuFrame(
                    text: item.text,
                    colorHex: color,
                    normalizedX: 0.5,
                    lane: lane,
                    isPinned: true
                ))
            } else {
                guard elapsed <= scrollDuration else { continue }
                let progress = elapsed / scrollDuration
                let x = 1.08 - progress * 1.38
                let lane = idx % maxLanes
                frames.append(ActiveDanmakuFrame(
                    text: item.text,
                    colorHex: color,
                    normalizedX: x,
                    lane: lane,
                    isPinned: false
                ))
            }
            if frames.count >= 48 { break }
        }
        return frames
    }

    private static func parseColorHex(_ raw: String) -> UInt32 {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines).replacingOccurrences(of: "#", with: "")
        guard !trimmed.isEmpty, let value = UInt32(trimmed, radix: 16) else { return 0xFFFFFF }
        return value & 0xFFFFFF
    }
}
