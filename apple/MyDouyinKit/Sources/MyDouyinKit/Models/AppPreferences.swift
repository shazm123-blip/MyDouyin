import Foundation
import Security

// MARK: - Fanqie Reader Preferences (Apple Books caliber, 100% user-configurable)

public enum ReaderPaperTheme: String, CaseIterable, Codable, Sendable, Identifiable {
    case paper
    case sepia
    case mistGreen
    case charcoal
    case oledBlack

    public var id: String { rawValue }

    public var displayName: String {
        switch self {
        case .paper: "素纸白"
        case .sepia: "暖羊皮"
        case .mistGreen: "护眼青"
        case .charcoal: "深炭灰"
        case .oledBlack: "纯黑 OLED"
        }
    }

    public var isDark: Bool {
        self == .charcoal || self == .oledBlack
    }

    public var backgroundHex: UInt32 {
        switch self {
        case .paper: 0xFAF9F6
        case .sepia: 0xF4ECD8
        case .mistGreen: 0xE6F0E6
        case .charcoal: 0x1C1C1E
        case .oledBlack: 0x000000
        }
    }

    public var textHex: UInt32 {
        switch self {
        case .paper: 0x1C1C1E
        case .sepia: 0x3B2E1E
        case .mistGreen: 0x1D2B22
        case .charcoal: 0xD1D1D6
        case .oledBlack: 0xB8B8BE
        }
    }

    public var secondaryHex: UInt32 {
        switch self {
        case .paper: 0x616166
        case .sepia: 0x635544
        case .mistGreen: 0x475C4E
        case .charcoal: 0x98989D
        case .oledBlack: 0x8E8E93
        }
    }

    /// WCAG AA (>= 5.1:1) accent color for TTS active paragraph highlight & badge.
    public var ttsAccentHex: UInt32 {
        isDark ? 0xFF9F0A : 0xB54708
    }
}

public enum ReaderPageTurnMode: String, CaseIterable, Codable, Sendable, Identifiable {
    #if os(iOS)
    case curl
    public static let standard: Self = .curl
    #else
    public static let standard: Self = .slide
    #endif
    case slide
    case cover
    case instant
    case verticalScroll

    public var id: String { rawValue }

    public var displayName: String {
        switch self {
        #if os(iOS)
        case .curl: "仿真卷页"
        #endif
        case .slide: "左右平移"
        case .cover: "覆盖翻页"
        case .instant: "无动画极速"
        case .verticalScroll: "上下连续滚动"
        }
    }
}

public enum ReaderFontFamily: String, CaseIterable, Codable, Sendable, Identifiable {
    case systemSans
    case serif
    case kaiti
    case rounded

    public var id: String { rawValue }

    public var displayName: String {
        switch self {
        case .systemSans: "苹方默认"
        case .serif: "雅致宋体"
        case .kaiti: "手写楷体"
        case .rounded: "柔和圆体"
        }
    }
}

public enum ReaderColumnMode: String, CaseIterable, Codable, Sendable, Identifiable {
    case automatic
    case single
    case dual

    public var id: String { rawValue }

    public var displayName: String {
        switch self {
        case .automatic: "宽屏自动双栏"
        case .single: "始终单栏"
        case .dual: "始终双栏"
        }
    }
}

public enum ReaderTTSEngine: String, CaseIterable, Codable, Sendable, Identifiable {
    case fanqieOfficial
    case appleSystem
    case openAI

    public var id: String { rawValue }

    public var displayName: String {
        switch self {
        case .fanqieOfficial: "番茄官方 AI 朗读"
        case .appleSystem: "Apple 离线语音"
        case .openAI: "OpenAI 兼容 TTS"
        }
    }
}

public struct OpenAITTSConfig: Codable, Sendable, Hashable {
    public var baseURL: String = "https://api.openai.com/v1"
    public var apiKey: String = ""
    public var model: String = "tts-1"
    public var voice: String = "alloy"
    public var speed: Double = 1.0

    public init() {}

    private enum CodingKeys: String, CodingKey {
        case baseURL, apiKey, model, voice, speed
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        baseURL = try c.decodeIfPresent(String.self, forKey: .baseURL) ?? "https://api.openai.com/v1"
        // Legacy plaintext UserDefaults values are still decoded so AppStore can migrate them to Keychain.
        apiKey = try c.decodeIfPresent(String.self, forKey: .apiKey) ?? ""
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? "tts-1"
        voice = try c.decodeIfPresent(String.self, forKey: .voice) ?? "alloy"
        speed = try c.decodeIfPresent(Double.self, forKey: .speed) ?? 1.0
    }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(baseURL, forKey: .baseURL)
        // Never persist apiKey in plaintext UserDefaults; AppStore stores it in Keychain.
        try c.encode(model, forKey: .model)
        try c.encode(voice, forKey: .voice)
        try c.encode(speed, forKey: .speed)
    }

    public var isConfigured: Bool {
        !baseURL.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
        !model.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
}

public enum OpenAITTSKeychain {
    private static let service = "dev.margbug.mydouyin.openai-tts"
    private static let account = "api-key"

    public static func load() -> String? {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne,
        ]
        var item: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &item)
        guard status == errSecSuccess, let data = item as? Data else { return nil }
        return String(data: data, encoding: .utf8)
    }

    public static func save(_ key: String) {
        let trimmed = key.trimmingCharacters(in: .whitespacesAndNewlines)
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
        ]
        if trimmed.isEmpty {
            SecItemDelete(query as CFDictionary)
            return
        }
        let data = Data(trimmed.utf8)
        let attrs: [String: Any] = [
            kSecValueData as String: data,
            kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly,
        ]
        let status = SecItemUpdate(query as CFDictionary, attrs as CFDictionary)
        if status == errSecItemNotFound {
            var addQuery = query
            addQuery[kSecValueData as String] = data
            addQuery[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
            SecItemAdd(addQuery as CFDictionary, nil)
        }
    }
}

public struct ReaderSettings: Codable, Sendable, Hashable {
    public var paperTheme: ReaderPaperTheme = .sepia
    public var autoNightDarkTheme: Bool = true
    public var pageTurnMode: ReaderPageTurnMode = .standard
    public var fontFamily: ReaderFontFamily = .systemSans
    public var fontSize: Double = 19
    public var lineSpacingMultiplier: Double = 1.55
    public var paragraphSpacing: Double = 14
    public var horizontalMargin: Double = 24
    public var columnMode: ReaderColumnMode = .automatic
    public var showParagraphCommentBadges: Bool = true
    /// Auto-read pace in Chinese characters per minute (0 = off when not active; default target 420 cpm).
    public var autoReadCPM: Int = 420
    public var ttsEngine: ReaderTTSEngine = .fanqieOfficial
    public var fanqieToneID: Int64 = 0
    public var fanqiePlaybackRate: Double = 1.0
    public var systemTTSVoiceIdentifier: String = ""
    public var systemTTSRate: Double = 0.52
    public var openAITTS: OpenAITTSConfig = OpenAITTSConfig()
    /// Number of upcoming Fanqie chapters to automatically pre-cache in the background (0 = off).
    public var prefetchChapterCount: Int = 5

    public static let prefetchChapterOptions: [Int] = [0, 3, 5, 10, 20, 50]

    public init() {}

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        paperTheme = try c.decodeIfPresent(ReaderPaperTheme.self, forKey: .paperTheme) ?? .sepia
        autoNightDarkTheme = try c.decodeIfPresent(Bool.self, forKey: .autoNightDarkTheme) ?? true
        pageTurnMode = try c.decodeIfPresent(ReaderPageTurnMode.self, forKey: .pageTurnMode) ?? .standard
        fontFamily = try c.decodeIfPresent(ReaderFontFamily.self, forKey: .fontFamily) ?? .systemSans
        fontSize = try c.decodeIfPresent(Double.self, forKey: .fontSize) ?? 19
        lineSpacingMultiplier = try c.decodeIfPresent(Double.self, forKey: .lineSpacingMultiplier) ?? 1.55
        paragraphSpacing = try c.decodeIfPresent(Double.self, forKey: .paragraphSpacing) ?? 14
        horizontalMargin = try c.decodeIfPresent(Double.self, forKey: .horizontalMargin) ?? 24
        columnMode = try c.decodeIfPresent(ReaderColumnMode.self, forKey: .columnMode) ?? .automatic
        showParagraphCommentBadges = try c.decodeIfPresent(Bool.self, forKey: .showParagraphCommentBadges) ?? true
        autoReadCPM = try c.decodeIfPresent(Int.self, forKey: .autoReadCPM) ?? 420
        ttsEngine = try c.decodeIfPresent(ReaderTTSEngine.self, forKey: .ttsEngine) ?? .fanqieOfficial
        fanqieToneID = try c.decodeIfPresent(Int64.self, forKey: .fanqieToneID) ?? 0
        fanqiePlaybackRate = try c.decodeIfPresent(Double.self, forKey: .fanqiePlaybackRate) ?? 1.0
        systemTTSVoiceIdentifier = try c.decodeIfPresent(String.self, forKey: .systemTTSVoiceIdentifier) ?? ""
        systemTTSRate = try c.decodeIfPresent(Double.self, forKey: .systemTTSRate) ?? 0.52
        openAITTS = try c.decodeIfPresent(OpenAITTSConfig.self, forKey: .openAITTS) ?? OpenAITTSConfig()
        prefetchChapterCount = try c.decodeIfPresent(Int.self, forKey: .prefetchChapterCount) ?? 5
    }
}

// MARK: - Playback, Audio, Download & macOS Preferences

public enum HongguoLandscapeLayout: String, CaseIterable, Codable, Sendable, Identifiable {
    case splitPane
    case centeredPureBlack

    public var id: String { rawValue }

    public var displayName: String {
        switch self {
        case .splitPane: "左右分栏（选集/简介）"
        case .centeredPureBlack: "纯黑居中"
        }
    }
}

public enum MenuBarExtraVisibility: String, CaseIterable, Codable, Sendable, Identifiable {
    case whenPlaying
    case always
    case hidden

    public var id: String { rawValue }

    public var displayName: String {
        switch self {
        case .whenPlaying: "听书播放时显示"
        case .always: "始终显示"
        case .hidden: "关闭"
        }
    }
}

public struct DanmakuPreferences: Codable, Sendable, Hashable {
    /// Danmaku is strictly OFF by default per user & design specification.
    public var enabled: Bool = false
    public var fontSize: Double = 18
    public var opacity: Double = 0.82
    public var speedMultiplier: Double = 1.0
    /// Fraction of player height occupied by danmaku tracks (0.30 or 0.50).
    public var areaFraction: Double = 0.35
    public var blockTopBottom: Bool = false
    public var blockColored: Bool = false

    public init() {}
}

public struct AlbumAudioRule: Codable, Sendable, Hashable {
    public var skipIntroSec: Int = 0
    public var skipOutroSec: Int = 0
    public var playbackRate: Double = 1.0

    public init(skipIntroSec: Int = 0, skipOutroSec: Int = 0, playbackRate: Double = 1.0) {
        self.skipIntroSec = skipIntroSec
        self.skipOutroSec = skipOutroSec
        self.playbackRate = playbackRate
    }
}

public struct AppLocalPreferences: Codable, Sendable, Hashable {
    public var defaultPlaybackSpeed: Double = 1.0
    public var seekStepSeconds: Int = 10
    public var youtubeBilingualSubtitles: Bool = true
    /// Bilibili subtitles are OFF by default; users can enable globally in Settings or per-video in the player.
    public var biliSubtitlesEnabled: Bool = false
    public var hongguoLandscapeLayout: HongguoLandscapeLayout = .splitPane
    public var menuBarVisibility: MenuBarExtraVisibility = .whenPlaying
    public var liveActivityEnabled: Bool = true
    public var warmCatalogsOnLaunch: Bool = true
    public var pauseCatalogsOnLowData: Bool = false
    public var wifiOnlyDownloads: Bool = true
    public var preferredBiliDownloadQuality: String = ""
    public var danmaku: DanmakuPreferences = DanmakuPreferences()
    public var reader: ReaderSettings = ReaderSettings()
    public var ximalayaAlbumRules: [String: AlbumAudioRule] = [:]

    public static let maxXimalayaAlbumRules = 128

    public mutating func pruneXimalayaAlbumRules(keeping albumID: String? = nil) {
        guard ximalayaAlbumRules.count > Self.maxXimalayaAlbumRules else { return }
        let overflow = ximalayaAlbumRules.count - Self.maxXimalayaAlbumRules
        let candidates = ximalayaAlbumRules.keys.filter { $0 != albumID }.sorted()
        for key in candidates.prefix(overflow) {
            ximalayaAlbumRules.removeValue(forKey: key)
        }
    }

    public init() {}

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        defaultPlaybackSpeed = try c.decodeIfPresent(Double.self, forKey: .defaultPlaybackSpeed) ?? 1.0
        seekStepSeconds = try c.decodeIfPresent(Int.self, forKey: .seekStepSeconds) ?? 10
        youtubeBilingualSubtitles = try c.decodeIfPresent(Bool.self, forKey: .youtubeBilingualSubtitles) ?? true
        biliSubtitlesEnabled = try c.decodeIfPresent(Bool.self, forKey: .biliSubtitlesEnabled) ?? false
        hongguoLandscapeLayout = try c.decodeIfPresent(HongguoLandscapeLayout.self, forKey: .hongguoLandscapeLayout) ?? .splitPane
        menuBarVisibility = try c.decodeIfPresent(MenuBarExtraVisibility.self, forKey: .menuBarVisibility) ?? .whenPlaying
        liveActivityEnabled = try c.decodeIfPresent(Bool.self, forKey: .liveActivityEnabled) ?? true
        warmCatalogsOnLaunch = try c.decodeIfPresent(Bool.self, forKey: .warmCatalogsOnLaunch) ?? true
        pauseCatalogsOnLowData = try c.decodeIfPresent(Bool.self, forKey: .pauseCatalogsOnLowData) ?? false
        wifiOnlyDownloads = try c.decodeIfPresent(Bool.self, forKey: .wifiOnlyDownloads) ?? true
        preferredBiliDownloadQuality = try c.decodeIfPresent(String.self, forKey: .preferredBiliDownloadQuality) ?? ""
        danmaku = try c.decodeIfPresent(DanmakuPreferences.self, forKey: .danmaku) ?? DanmakuPreferences()
        reader = try c.decodeIfPresent(ReaderSettings.self, forKey: .reader) ?? ReaderSettings()
        ximalayaAlbumRules = try c.decodeIfPresent([String: AlbumAudioRule].self, forKey: .ximalayaAlbumRules) ?? [:]
    }
}
