import Foundation
#if canImport(ActivityKit) && os(iOS)
import ActivityKit

/// Shared ActivityKit attributes for both the main app and the zero-App-Groups
/// `MyDouyinLiveActivity` Widget Extension.
public struct MyDouyinActivityAttributes: ActivityAttributes {
    public enum ActivityKind: String, Codable, Hashable, Sendable {
        case audio
        case download
    }

    public struct ContentState: Codable, Hashable, Sendable {
        public var title: String
        public var subtitle: String
        public var progress: Double
        public var isPlaying: Bool
        public var trailingText: String
        public var accentHex: UInt32
        public var timerStartDate: Date?
        public var timerEndDate: Date?

        public init(
            title: String,
            subtitle: String,
            progress: Double,
            isPlaying: Bool,
            trailingText: String,
            accentHex: UInt32,
            timerStartDate: Date? = nil,
            timerEndDate: Date? = nil
        ) {
            self.title = title
            self.subtitle = subtitle
            self.progress = min(1.0, max(0.0, progress))
            self.isPlaying = isPlaying
            self.trailingText = trailingText
            self.accentHex = accentHex
            self.timerStartDate = timerStartDate
            self.timerEndDate = timerEndDate
        }
    }

    public var kind: ActivityKind
    public var source: String

    public init(kind: ActivityKind, source: String) {
        self.kind = kind
        self.source = source
    }
}
#endif
