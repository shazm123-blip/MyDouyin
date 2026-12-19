import Foundation

public struct SubtitleCue: Sendable, Hashable, Identifiable {
    public let id: Int
    public let startSec: Double
    public let endSec: Double
    public let primaryText: String
    public let secondaryText: String?

    public init(id: Int, startSec: Double, endSec: Double, primaryText: String, secondaryText: String? = nil) {
        self.id = id
        self.startSec = startSec
        self.endSec = endSec
        self.primaryText = primaryText
        self.secondaryText = secondaryText
    }
}

/// Parses WebVTT and SRT subtitle files (including YouTube bilingual dual-line cues)
/// and performs O(log N) binary lookup for the active cue at any playback timestamp.
public struct SubtitleEngine: Sendable {
    public private(set) var cues: [SubtitleCue] = []

    public init(cues: [SubtitleCue] = []) {
        self.cues = cues
    }

    // Swift 6.0/6.1 already run nonisolated async functions on the generic executor.
    #if compiler(>=6.2)
    @concurrent
    #endif
    static func load(fetch: @Sendable () async throws -> String) async throws -> SubtitleEngine {
        try Task.checkCancellation()
        let raw = try await fetch()
        try Task.checkCancellation()
        let result = parse(raw)
        try Task.checkCancellation()
        return result
    }

    public static func parse(_ raw: String) -> SubtitleEngine {
        let normalized = raw.replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n")
        let blocks = normalized.components(separatedBy: "\n\n")
        var parsed: [SubtitleCue] = []
        parsed.reserveCapacity(blocks.count)

        for block in blocks {
            if Task.isCancelled { return SubtitleEngine() }
            let lines = block
                .split(separator: "\n", omittingEmptySubsequences: false)
                .map { String($0).trimmingCharacters(in: .whitespaces) }
                .filter { !$0.isEmpty }
            guard !lines.isEmpty else { continue }
            if lines[0].hasPrefix("WEBVTT") || lines[0].hasPrefix("NOTE") || lines[0].hasPrefix("STYLE") {
                continue
            }
            guard let timingIdx = lines.firstIndex(where: { $0.contains("-->") }) else { continue }
            let timing = lines[timingIdx]
            let parts = timing.components(separatedBy: "-->")
            guard parts.count >= 2,
                  let start = parseTimestamp(parts[0]),
                  let end = parseTimestamp(parts[1].split(separator: " ").first.map(String.init) ?? parts[1]),
                  start.isFinite, end.isFinite, start >= 0, end > start else {
                continue
            }
            let textLines = lines.dropFirst(timingIdx + 1).map(stripHTMLTags).filter { !$0.isEmpty }
            guard !textLines.isEmpty else { continue }
            let primary = textLines[0]
            let secondary = textLines.count > 1 ? textLines.dropFirst().joined(separator: "\n") : nil
            parsed.append(SubtitleCue(id: parsed.count, startSec: start, endSec: end, primaryText: primary, secondaryText: secondary))
        }

        parsed.sort { $0.startSec < $1.startSec }
        return SubtitleEngine(cues: parsed)
    }

    public func activeCue(at timeSec: Double) -> SubtitleCue? {
        guard !cues.isEmpty else { return nil }
        var lo = 0
        var hi = cues.count - 1
        var candidate = -1
        while lo <= hi {
            let mid = (lo + hi) / 2
            if cues[mid].startSec <= timeSec {
                candidate = mid
                lo = mid + 1
            } else {
                hi = mid - 1
            }
        }
        guard candidate >= 0 else { return nil }
        // Walk backwards a few cues in case of slight overlaps.
        for idx in stride(from: candidate, through: max(0, candidate - 4), by: -1) {
            let cue = cues[idx]
            if timeSec >= cue.startSec && timeSec <= cue.endSec {
                return cue
            }
        }
        return nil
    }

    private static func parseTimestamp(_ raw: String) -> Double? {
        let cleaned = raw.trimmingCharacters(in: .whitespaces).replacingOccurrences(of: ",", with: ".")
        let parts = cleaned.split(separator: ":")
        guard parts.count == 2 || parts.count == 3 else { return nil }
        if parts.count == 3,
           let h = Double(parts[0]),
           let m = Double(parts[1]),
           let s = Double(parts[2]) {
            return h * 3600 + m * 60 + s
        }
        if parts.count == 2,
           let m = Double(parts[0]),
           let s = Double(parts[1]) {
            return m * 60 + s
        }
        return nil
    }

    private static func stripHTMLTags(_ s: String) -> String {
        var result = ""
        result.reserveCapacity(s.count)
        var inside = false
        for ch in s {
            if ch == "<" {
                inside = true
            } else if ch == ">" {
                inside = false
            } else if !inside {
                result.append(ch)
            }
        }
        return result.trimmingCharacters(in: .whitespacesAndNewlines)
    }
}
