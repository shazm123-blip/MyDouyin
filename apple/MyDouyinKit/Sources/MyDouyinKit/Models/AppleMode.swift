import Foundation

/// The 5 native content modes enabled on Apple platforms (macOS 15+, iPadOS 18+, iOS 18+).
/// Strictly excludes TVBox, Renren, Dongpian, Douyin, TikTok, Live, and third-party plugins.
public enum AppleMode: String, CaseIterable, Codable, Sendable, Hashable, Identifiable {
    case bili
    case youtube
    case hongguo
    case fanqie
    case ximalaya

    public var id: String { rawValue }

    /// The exact mode list passed to Go Core `Config.EnabledModes`.
    public static let allCoreModeIDs: [String] = allCases.map(\.rawValue)

    public var displayName: String {
        switch self {
        case .bili: "哔哩哔哩"
        case .youtube: "YouTube"
        case .hongguo: "红果短剧"
        case .fanqie: "番茄小说"
        case .ximalaya: "喜马拉雅"
        }
    }

    public var shortName: String {
        switch self {
        case .bili: "B站"
        case .youtube: "YouTube"
        case .hongguo: "红果"
        case .fanqie: "番茄"
        case .ximalaya: "喜马拉雅"
        }
    }

    public var sfSymbol: String {
        switch self {
        case .bili: "play.tv.fill"
        case .youtube: "play.rectangle.fill"
        case .hongguo: "rectangle.portrait.on.rectangle.portrait.fill"
        case .fanqie: "book.closed.fill"
        case .ximalaya: "headphones"
        }
    }

    public var categoryLabel: String {
        switch self {
        case .bili, .youtube: "长视频"
        case .hongguo: "竖屏短剧"
        case .fanqie: "沉浸阅读"
        case .ximalaya: "有声听书"
        }
    }

    public var isVideoMode: Bool {
        switch self {
        case .bili, .youtube, .hongguo: true
        case .fanqie, .ximalaya: false
        }
    }

    public var isVerticalMedia: Bool {
        self == .hongguo
    }

    public var supportsOfflineDownload: Bool {
        self == .bili || self == .fanqie
    }

    /// Preferred aspect ratio for grid cards when the server omits an explicit aspect.
    public var defaultAspectRatio: Double {
        switch self {
        case .bili, .youtube: 16.0 / 9.0
        case .hongguo, .fanqie: 2.0 / 3.0
        case .ximalaya: 1.0
        }
    }

    /// Restrained light-mode brand accent hex (WCAG AA >= 4.5:1 on both white and #F2F2F7 tinted pills).
    public var lightAccentHex: UInt32 {
        switch self {
        case .bili: 0xB01D4C
        case .youtube: 0xB80012
        case .hongguo: 0xAF280C
        case .fanqie: 0x9E4600
        case .ximalaya: 0xAD2E16
        }
    }

    /// Restrained dark-mode brand accent hex (WCAG AA >= 5.8:1 with dark ink foreground).
    public var darkAccentHex: UInt32 {
        switch self {
        case .bili: 0xFB7299
        case .youtube: 0xFF5A52
        case .hongguo: 0xFF6947
        case .fanqie: 0xFF9F0A
        case .ximalaya: 0xFF6347
        }
    }

    /// High-contrast foreground ink for active filled accent pills (WCAG AA >= 4.9:1 in both modes).
    public func onAccentHex(isDark: Bool) -> UInt32 {
        isDark ? 0x121214 : 0xFFFFFF
    }
}

extension AppleMode {
    // Private snapshots are only populated by explicit visits. Never advertise
    // them as public network warmup targets.
    func usesAccountSnapshot(_ channel: String) -> Bool {
        self == .youtube && (channel == "subs" || channel == "library" || channel.hasPrefix("author:"))
    }

    /// Public catalogs only. The core independently checks the account and channel.
    func supportsPreview(_ channel: String) -> Bool {
        switch self {
        case .bili: ["home", "hot", "pgc"].contains(channel)
        case .youtube: ["home", "music", "news", "courses", "sports", "live"].contains(channel)
        case .hongguo: ["recommend", "discover", "live_action", "comic", "rank"].contains(channel)
        case .fanqie: ["discover", "hot", "publication", "category", "charts", "rank"].contains(channel)
        case .ximalaya: ["home", "filter", "rank"].contains(channel) || channel.hasPrefix("hc:")
        }
    }
}
