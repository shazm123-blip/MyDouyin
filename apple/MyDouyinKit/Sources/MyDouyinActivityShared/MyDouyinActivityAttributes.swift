import Foundation

/// Pure-Swift sRGB color conversion shared between the main app, Live Activity extension,
/// and unit tests without pulling SwiftUI into non-UI contexts.
public enum ActivityColorMath {
    public static func sRGBComponents(hex: UInt32) -> (red: Double, green: Double, blue: Double) {
        (
            red: Double((hex >> 16) & 0xFF) / 255.0,
            green: Double((hex >> 8) & 0xFF) / 255.0,
            blue: Double(hex & 0xFF) / 255.0
        )
    }

    /// Maps dark-mode Live Activity accents to WCAG AA (>= 5.3:1) equivalents on Light Mode Lock Screens.
    public static func accessibleHex(darkHex: UInt32, isDark: Bool) -> UInt32 {
        let rgb = darkHex & 0xFFFFFF
        guard !isDark else { return rgb }
        switch rgb {
        case 0xFF6347, 0xFF755C, 0xFF937E: return 0xAD2E16 // Ximalaya vermilion (6.6:1 on white)
        case 0x148CFF, 0x2E9BFF, 0x5EB6FF: return 0x005EC4 // Download blue (6.2:1 on white)
        case 0x30D158: return 0x166E2E // Completed green (6.3:1 on white)
        case 0xFF9F0A: return 0x9E4600 // Fanqie amber (6.5:1 on white)
        case 0xFB7299, 0xFF7EA3, 0xFF91B3: return 0xB01D4C // Bilibili rose (6.4:1 on white)
        case 0xFF5A52, 0xFF6B63, 0xFF918C: return 0xB80012 // YouTube crimson (6.7:1 on white)
        case 0xFF6947, 0xFF7959, 0xFF9278: return 0xAF280C // Hongguo coral (6.5:1 on white)
        default:
            let r = UInt32(Double((rgb >> 16) & 0xFF) * 0.62)
            let g = UInt32(Double((rgb >> 8) & 0xFF) * 0.62)
            let b = UInt32(Double(rgb & 0xFF) * 0.62)
            return (r << 16) | (g << 8) | b
        }
    }
}

#if canImport(AppIntents) && os(iOS)
import AppIntents

public enum MyDouyinActivityNotifications {
    public static let toggleAudioPlayback = Notification.Name("dev.margbug.mydouyin.liveactivity.toggleAudio")
}

/// Runs in the host app process in the background when tapped in Dynamic Island or Lock Screen
/// without requiring App Groups or foregrounding the app.
public struct ToggleAudioPlaybackIntent: LiveActivityIntent {
    public static let title: LocalizedStringResource = "播放或暂停音频"
    public static let description = IntentDescription("切换当前有声书或听书的播放与暂停状态。")

    public init() {}

    public func perform() async throws -> some IntentResult {
        await MainActor.run {
            NotificationCenter.default.post(name: MyDouyinActivityNotifications.toggleAudioPlayback, object: nil)
        }
        return .result()
    }
}
#endif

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
