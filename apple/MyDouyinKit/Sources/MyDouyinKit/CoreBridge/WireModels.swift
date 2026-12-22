import Foundation
import VideoToolbox

// Wire JSON types matching Go Core's loopback API (internal/core/model.go & server.go).
// Uses @Lenient so Go's `null` slices/maps and omitted `omitempty` fields decode safely.

// MARK: - Lenient decoding

public protocol WireDefaultable: Codable, Hashable {
    init()
}

extension String: WireDefaultable {}
extension Int: WireDefaultable {}
extension Int64: WireDefaultable {}
extension Double: WireDefaultable {}
extension Bool: WireDefaultable {}
extension Array: WireDefaultable where Element: Codable & Hashable {}
extension Dictionary: WireDefaultable where Key == String, Value: Codable & Hashable {}

@propertyWrapper
public struct Lenient<Value: WireDefaultable & Sendable>: Codable, Sendable, Hashable {
    public var wrappedValue: Value

    public init(wrappedValue: Value) {
        self.wrappedValue = wrappedValue
    }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.singleValueContainer()
        wrappedValue = container.decodeNil() ? Value() : try container.decode(Value.self)
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(wrappedValue)
    }
}

public extension KeyedDecodingContainer {
    func decode<Value: WireDefaultable & Sendable>(_ type: Lenient<Value>.Type, forKey key: Key) throws -> Lenient<Value> {
        try decodeIfPresent(type, forKey: key) ?? Lenient(wrappedValue: Value())
    }
}

// MARK: - Dynamic JSON value

public enum JSONValue: Codable, Sendable, Hashable {
    case string(String)
    case int(Int)
    case double(Double)
    case bool(Bool)
    case array([JSONValue])
    case object([String: JSONValue])
    case null

    public init(from decoder: any Decoder) throws {
        let container = try decoder.singleValueContainer()
        if container.decodeNil() {
            self = .null
        } else if let value = try? container.decode(Bool.self) {
            self = .bool(value)
        } else if let value = try? container.decode(Int.self) {
            self = .int(value)
        } else if let value = try? container.decode(Double.self) {
            self = .double(value)
        } else if let value = try? container.decode(String.self) {
            self = .string(value)
        } else if let value = try? container.decode([JSONValue].self) {
            self = .array(value)
        } else {
            self = .object(try container.decode([String: JSONValue].self))
        }
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.singleValueContainer()
        switch self {
        case .string(let value): try container.encode(value)
        case .int(let value): try container.encode(value)
        case .double(let value): try container.encode(value)
        case .bool(let value): try container.encode(value)
        case .array(let value): try container.encode(value)
        case .object(let value): try container.encode(value)
        case .null: try container.encodeNil()
        }
    }

    public var stringValue: String? {
        if case .string(let v) = self { return v }
        return nil
    }

    public var boolValue: Bool? {
        if case .bool(let v) = self { return v }
        return nil
    }

    public var intValue: Int? {
        switch self {
        case .int(let v): v
        case .double(let v) where v.isFinite: Int(v)
        case .string(let v): Int(v)
        default: nil
        }
    }

    public subscript(key: String) -> JSONValue? {
        if case .object(let dict) = self { return dict[key] }
        return nil
    }
}

// MARK: - Core lifecycle & errors

public struct CoreErrorDetail: Codable, Sendable, Hashable {
    @Lenient public var code: String = ""
    @Lenient public var message: String = ""
    @Lenient public var action: String = "none"

    public init(code: String = "", message: String = "", action: String = "none") {
        self.code = code
        self.message = message
        self.action = action
    }
}

public struct CoreErrorEnvelope: Codable, Sendable, Hashable {
    public var error: CoreErrorDetail
}

public struct CoreStartConfig: Codable, Sendable, Hashable {
    public var applePlayback = true
    public var appleAV1 = VTIsHardwareDecodeSupported(kCMVideoCodecType_AV1)
    public var deviceId: String
    public var deviceName: String
    public var appVersion: String
    public var systemProxy: String = ""
    public var enableRemoteWeb: Bool = false
    public var apiPort: Int = 0
    public var remotePort: Int = 0
    public var enabledModes: [String] = AppleMode.allCoreModeIDs
    public var disablePlugins: Bool = true
    public var disableWebView: Bool = true

    public init(
        deviceId: String,
        deviceName: String,
        appVersion: String,
        systemProxy: String = "",
        enabledModes: [String] = AppleMode.allCoreModeIDs
    ) {
        self.deviceId = deviceId
        self.deviceName = deviceName
        self.appVersion = appVersion
        self.systemProxy = systemProxy
        self.enabledModes = enabledModes
        self.disablePlugins = true
        self.disableWebView = true
    }
}

public struct CoreEndpoint: Codable, Sendable, Hashable {
    @Lenient public var apiBaseUrl: String = ""
    @Lenient public var mediaBaseUrl: String = ""
    @Lenient public var remoteWebUrl: String = ""
    @Lenient public var token: String = ""
    @Lenient public var error: String = ""

    public init(apiBaseUrl: String = "", mediaBaseUrl: String = "", token: String = "", error: String = "") {
        self.apiBaseUrl = apiBaseUrl
        self.mediaBaseUrl = mediaBaseUrl
        self.token = token
        self.error = error
    }
}

public struct CoreHealth: Codable, Sendable, Hashable {
    @Lenient public var ok: Bool = false
    @Lenient public var version: String = ""
}

public struct CoreOK: Codable, Sendable, Hashable {
    @Lenient public var ok: Bool = false
}

// MARK: - Modes & browsing

public struct CoreModeInfo: Codable, Sendable, Hashable, Identifiable {
    public var id: String
    @Lenient public var name: String = ""
    @Lenient public var label: String = ""
    @Lenient public var group: String = ""
    @Lenient public var accentColor: String = ""
    @Lenient public var isVertical: Bool = false
    @Lenient public var ready: Bool = false
    @Lenient public var signedIn: Bool = false
    @Lenient public var needsLogin: Bool = false
    @Lenient public var needsProxy: Bool = false
    @Lenient public var capabilities: [String] = []

    public var appleMode: AppleMode? { AppleMode(rawValue: id) }
}

public struct CoreModesResponse: Codable, Sendable, Hashable {
    @Lenient public var modes: [CoreModeInfo] = []
}

public struct CoreMediaCard: Codable, Sendable, Hashable, Identifiable, WireDefaultable {
    @Lenient public var source: String = ""
    @Lenient public var id: String = ""
    @Lenient public var title: String = ""
    @Lenient public var subtitle: String = ""
    @Lenient public var author: String = ""
    @Lenient public var authorId: String = ""
    @Lenient public var cover: String = ""
    @Lenient public var coverFormat: String = ""
    @Lenient public var aspect: String = ""
    @Lenient public var badge: String = ""
    @Lenient public var score: String = ""
    @Lenient public var durationSec: Int = 0
    @Lenient public var progressSec: Int = 0
    @Lenient public var episode: Int = 0
    @Lenient public var totalEpisodes: Int = 0
    @Lenient public var ref: Int64 = 0
    @Lenient public var isLive: Bool = false
    @Lenient public var isVertical: Bool = false
    public var watchedAt: String? = nil
    @Lenient public var extra: [String: JSONValue] = [:]

    public init() {
        self.init(source: "", id: "")
    }

    public init(
        source: String,
        id: String,
        title: String = "",
        subtitle: String = "",
        author: String = "",
        authorId: String = "",
        cover: String = "",
        aspect: String = "",
        badge: String = "",
        score: String = "",
        durationSec: Int = 0,
        progressSec: Int = 0,
        episode: Int = 0,
        totalEpisodes: Int = 0,
        isVertical: Bool = false,
        extra: [String: JSONValue] = [:]
    ) {
        self.source = source
        self.id = id
        self.title = title
        self.subtitle = subtitle
        self.author = author
        self.authorId = authorId
        self.cover = cover
        self.aspect = aspect
        self.badge = badge
        self.score = score
        self.durationSec = durationSec
        self.progressSec = progressSec
        self.episode = episode
        self.totalEpisodes = totalEpisodes
        self.isVertical = isVertical
        self.extra = extra
    }

    public var appleMode: AppleMode? { AppleMode(rawValue: source) }

    public var stableKey: String { "\(source)::\(id)" }

    public var progressFraction: Double {
        guard durationSec > 0, progressSec > 0 else { return 0 }
        return min(1.0, max(0.0, Double(progressSec) / Double(durationSec)))
    }

    /// True when this Hongguo related item belongs to the same work (season / same novel / same title)
    /// rather than generic recommendations.
    public var isHongguoSameWork: Bool {
        if let kind = extra["adaptationKind"]?.stringValue, !kind.isEmpty {
            return kind == "season" || kind == "same_novel" || kind == "same_title"
        }
        if extra["kind"]?.stringValue == "adaptation" {
            return true
        }
        return badge == "同系列" || badge == "同原著" || badge == "同名改编"
            || (badge.hasPrefix("第") && badge.hasSuffix("季"))
    }

    /// True when a Hongguo season/adaptation card is announced but not yet released ("待上线").
    /// Note: Go sets `extra["isReservation"] = true` for ALL reservation cards (both already
    /// online and unreleased), and sets `extra["reservationOnly"] = true` only when unplayable.
    public var isReservationOnly: Bool {
        if badge == "待上线" || subtitle.contains("待上线") {
            return true
        }
        for key in ["reservationOnly", "reservation"] {
            guard let value = extra[key] else { continue }
            if value.boolValue == true { return true }
            if let raw = value.stringValue?.lowercased(), raw == "true" || raw == "1" {
                return true
            }
        }
        if extra["isReservation"]?.boolValue == true, extra["reservationOnline"]?.boolValue == false {
            return true
        }
        return false
    }

    /// When a Hongguo drama carries an associated Fanqie original book ID.
    public var fanqieOriginalBookID: String? {
        for key in ["fanqieBookId", "originalBookId", "bookId"] {
            if let v = extra[key]?.stringValue, !v.isEmpty {
                return v
            }
        }
        return nil
    }

    public var resolvedAspectRatio: Double {
        switch aspect {
        case "16:9": 16.0 / 9.0
        case "2:3": 2.0 / 3.0
        case "3:4": 3.0 / 4.0
        case "9:16": 9.0 / 16.0
        case "1:1": 1.0
        default: appleMode?.defaultAspectRatio ?? (16.0 / 9.0)
        }
    }
}

public struct CoreChannelTab: Codable, Sendable, Hashable, Identifiable {
    public var id: String
    @Lenient public var title: String = ""
    @Lenient public var kind: String = "shelves"

    public init(id: String, title: String = "", kind: String = "shelves") {
        self.id = id
        self.title = title
        self.kind = kind
    }
}

public struct CoreChannelsResponse: Codable, Sendable, Hashable {
    @Lenient public var channels: [CoreChannelTab] = []
}

public struct CoreFilterOption: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var value: String = ""
    @Lenient public var label: String = ""
    public var id: String { "\(value)-\(label)" }
}

public struct CoreFilterGroup: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var key: String = ""
    @Lenient public var label: String = ""
    @Lenient public var options: [CoreFilterOption] = []
    public var id: String { key }
}

public struct CoreShelf: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var id: String = ""
    @Lenient public var title: String = ""
    @Lenient public var aspect: String = ""
    @Lenient public var items: [CoreMediaCard] = []
    @Lenient public var hasMore: Bool = false
    @Lenient public var cursor: String = ""
}

public struct CoreFeedPage: Codable, Sendable, Hashable {
    @Lenient public var warmFresh: Bool = false
    @Lenient public var needsCursor: Bool = false
    @Lenient public var positionKey: String = ""
    @Lenient public var cachedAt: Int64 = 0
    public var hero: CoreMediaCard? = nil
    @Lenient public var shelves: [CoreShelf] = []
    @Lenient public var items: [CoreMediaCard] = []
    @Lenient public var filters: [CoreFilterGroup] = []
    @Lenient public var nextCursor: String = ""
    @Lenient public var hasMore: Bool = false

    var cachedAtDate: Date? {
        cachedAt > 0 ? Date(timeIntervalSince1970: TimeInterval(cachedAt)) : nil
    }

    public init() {}
}

public struct CoreEpisode: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var index: Int = 0
    @Lenient public var id: String = ""
    @Lenient public var title: String = ""
    @Lenient public var ref: Int64 = 0
    @Lenient public var durationSec: Int = 0
    @Lenient public var url: String = ""
    @Lenient public var watched: Bool = false
    @Lenient public var extra: [String: JSONValue] = [:]

    public var stableID: String {
        if !id.isEmpty { return id }
        if ref != 0 { return "ref:\(ref):\(index)" }
        return "ep:\(index):\(title)"
    }

    public init(index: Int = 0, id: String = "", title: String = "", durationSec: Int = 0) {
        self.index = index
        self.id = id.isEmpty ? "\(index)" : id
        self.title = title
        self.durationSec = durationSec
    }
}

public struct CoreRoute: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var id: String = ""
    @Lenient public var name: String = ""
    @Lenient public var episodes: [CoreEpisode] = []
}

public struct CoreDetail: Codable, Sendable, Hashable {
    @Lenient public var card: CoreMediaCard = CoreMediaCard()
    @Lenient public var description: String = ""
    @Lenient public var postBody: String = ""
    @Lenient public var tags: [String] = []
    @Lenient public var year: String = ""
    @Lenient public var area: String = ""
    @Lenient public var actors: [String] = []
    @Lenient public var routes: [CoreRoute] = []
    @Lenient public var resumeRouteId: String = ""
    @Lenient public var resumeEpisodeIndex: Int = 0
    @Lenient public var resumePositionSec: Int = 0
    @Lenient public var related: [CoreMediaCard] = []
    @Lenient public var canCollect: Bool = false
    @Lenient public var collected: Bool = false
    @Lenient public var canFollow: Bool = false
    @Lenient public var followed: Bool = false
}

// MARK: - Comments

public struct CoreCommentReply: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var id: String = ""
    @Lenient public var author: String = ""
    @Lenient public var avatar: String = ""
    @Lenient public var replyTo: String = ""
    @Lenient public var text: String = ""
    @Lenient public var timeText: String = ""
    @Lenient public var location: String = ""
    @Lenient public var likeCount: Int64 = 0
    @Lenient public var liked: Bool = false
    @Lenient public var images: [String] = []

    public var stableID: String {
        if !id.isEmpty { return id }
        return "reply:\(author)|\(timeText)|\(text.prefix(48))"
    }
}

public struct CoreComment: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var id: String = ""
    @Lenient public var author: String = ""
    @Lenient public var avatar: String = ""
    @Lenient public var text: String = ""
    @Lenient public var timeText: String = ""
    @Lenient public var location: String = ""
    @Lenient public var replyTo: String = ""
    @Lenient public var score: String = ""
    @Lenient public var likeCount: Int64 = 0
    @Lenient public var liked: Bool = false
    @Lenient public var replyCount: Int64 = 0
    @Lenient public var pinned: Bool = false
    @Lenient public var level: Int = 0
    @Lenient public var vip: Bool = false
    @Lenient public var isAuthor: Bool = false
    @Lenient public var images: [String] = []
    @Lenient public var replies: [CoreCommentReply] = []

    public var stableID: String {
        if !id.isEmpty { return id }
        return "comment:\(author)|\(timeText)|\(text.prefix(48))"
    }
}

public struct CoreCommentPage: Codable, Sendable, Hashable {
    @Lenient public var items: [CoreComment] = []
    @Lenient public var nextCursor: String = ""
    @Lenient public var hasMore: Bool = false
    @Lenient public var canPost: Bool = false
    @Lenient public var total: Int64 = 0
}

// MARK: - Search

public struct CoreSearchSection: Codable, Sendable, Hashable, Identifiable {
    public var source: String
    @Lenient public var kind: String = ""
    @Lenient public var label: String = ""
    @Lenient public var items: [CoreMediaCard] = []
    @Lenient public var error: String = ""
    @Lenient public var errorCode: String = ""
    @Lenient public var nextCursor: String = ""

    public var id: String { "\(source)-\(kind)-\(label)" }

    public mutating func appendPage(_ page: CoreSearchSection) {
        var seen = Set(items.map(\.stableKey))
        let fresh = page.items.filter { seen.insert($0.stableKey).inserted }
        items.append(contentsOf: fresh)
        // Hongguo can repeat a whole page with a new offset and has_more set.
        nextCursor = fresh.isEmpty || page.nextCursor == nextCursor ? "" : page.nextCursor
    }
}

public struct CoreSearchResponse: Codable, Sendable, Hashable {
    @Lenient public var sections: [CoreSearchSection] = []
}

public struct CoreSuggestResponse: Codable, Sendable, Hashable {
    @Lenient public var suggestions: [String] = []
    @Lenient public var hot: [String] = []
    @Lenient public var recent: [String] = []
}

// MARK: - Playback

public struct CorePlayRequest: Codable, Sendable, Hashable {
    public var source: String
    public var id: String
    @Lenient public var routeId: String = ""
    @Lenient public var episodeIndex: Int = 0
    @Lenient public var episodeId: String = ""
    @Lenient public var quality: String = ""
    @Lenient public var audioQuality: String = ""
    @Lenient public var audioTrack: String = ""
    @Lenient public var extra: [String: JSONValue] = [:]
    @Lenient public var maxHeight: Int = 0

    public init() {
        self.init(source: "", id: "")
    }

    public init(
        source: String,
        id: String,
        routeId: String = "",
        episodeIndex: Int = 0,
        episodeId: String = "",
        quality: String = "",
        audioQuality: String = "",
        audioTrack: String = "",
        extra: [String: JSONValue] = [:],
        maxHeight: Int = 0
    ) {
        self.source = source
        self.id = id
        self.routeId = routeId
        self.episodeIndex = episodeIndex
        self.episodeId = episodeId
        self.quality = quality
        self.audioQuality = audioQuality
        self.audioTrack = audioTrack
        self.extra = extra
        self.maxHeight = maxHeight
    }
}

public struct CoreQuality: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var id: String = ""
    @Lenient public var label: String = ""
    @Lenient public var active: Bool = false
}

public struct CoreRouteRef: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var id: String = ""
    @Lenient public var name: String = ""
    @Lenient public var active: Bool = false
    @Lenient public var episodes: [CoreEpisode] = []
}

public struct CoreSubtitle: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var id: String = ""
    @Lenient public var label: String = ""
    @Lenient public var lang: String = ""
    @Lenient public var url: String = ""
    @Lenient public var format: String = ""
    @Lenient public var bilingual: Bool = false
}

public struct CoreDanmakuInfo: Codable, Sendable, Hashable, WireDefaultable {
    @Lenient public var supported: Bool = false
    @Lenient public var mode: String = ""
    @Lenient public var endpoint: String = ""
    @Lenient public var wsEndpoint: String = ""

    public init() {}
}

public struct CorePlayActions: Codable, Sendable, Hashable, WireDefaultable {
    @Lenient public var canLike: Bool = false
    @Lenient public var liked: Bool = false
    @Lenient public var canCollect: Bool = false
    @Lenient public var collected: Bool = false
    @Lenient public var canFollow: Bool = false
    @Lenient public var followed: Bool = false
    @Lenient public var coined: Bool = false
    @Lenient public var likeCount: Int64 = 0
    @Lenient public var coinCount: Int64 = 0
    @Lenient public var favoriteCount: Int64 = 0
    @Lenient public var shareCount: Int64 = 0
    @Lenient public var commentCount: Int64 = 0

    public init() {}
}

public struct CoreChapter: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var title: String = ""
    @Lenient public var startSec: Int = 0
    @Lenient public var endSec: Int = 0
    @Lenient public var cover: String = ""

    public var id: String { "\(startSec)-\(title)" }
}

public struct CorePlaySession: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var sessionId: String = ""
    public var source: String
    @Lenient public var id: String = ""
    @Lenient public var title: String = ""
    @Lenient public var subtitle: String = ""
    @Lenient public var author: String = ""
    @Lenient public var authorId: String = ""
    @Lenient public var authorAvatar: String = ""
    @Lenient public var cover: String = ""
    @Lenient public var isLive: Bool = false
    @Lenient public var isVertical: Bool = false
    @Lenient public var aspectRatio: Double = 0
    @Lenient public var streamUrl: String = ""
    @Lenient public var streamType: String = ""
    @Lenient public var videoCodec: String = ""
    @Lenient public var headers: [String: String] = [:]
    @Lenient public var audioUrl: String = ""
    @Lenient public var volumeGain: Double = 0
    @Lenient public var durationSec: Int = 0
    @Lenient public var resumePositionSec: Int = 0
    @Lenient public var skipIntroSec: Int = 0
    @Lenient public var skipOutroSec: Int = 0
    @Lenient public var qualities: [CoreQuality] = []
    @Lenient public var audioQualities: [CoreQuality] = []
    @Lenient public var audioTracks: [CoreQuality] = []
    @Lenient public var routes: [CoreRouteRef] = []
    @Lenient public var episodes: [CoreEpisode] = []
    @Lenient public var currentEpisodeIndex: Int = 0
    @Lenient public var chapters: [CoreChapter] = []
    @Lenient public var subtitles: [CoreSubtitle] = []
    @Lenient public var danmaku: CoreDanmakuInfo = CoreDanmakuInfo()
    @Lenient public var actions: CorePlayActions = CorePlayActions()
    public var nextCard: CoreMediaCard? = nil

    public var appleMode: AppleMode? { AppleMode(rawValue: source) }

    // YouTube exposes numeric heights. Prefer a compatible full-HD rendition
    // after an UHD failure, and only move down to avoid looping on bad streams.
    func lowerYouTubeQuality(excluding attempted: Set<String>) -> String? {
        guard source == "youtube", let current = qualities.first(where: \.active),
              let height = Int(current.id) else { return nil }
        let lower = qualities.compactMap { quality -> Int? in
            guard !attempted.contains(quality.id), let h = Int(quality.id), h > 0, h < height else { return nil }
            return h
        }
        return (lower.filter { $0 <= 1080 }.max() ?? lower.max()).map(String.init)
    }

    public static func didFinish(source: String, position: Int, duration: Int) -> Bool {
        guard duration > 0, position > 0 else { return false }
        if source == AppleMode.hongguo.rawValue { return position >= duration - 5 }
        return Double(position) / Double(duration) >= 0.92
    }

    public var asCard: CoreMediaCard {
        CoreMediaCard(
            source: source,
            id: id,
            title: title,
            subtitle: subtitle,
            author: author,
            authorId: authorId,
            cover: cover,
            durationSec: durationSec,
            episode: currentEpisodeIndex + 1,
            totalEpisodes: episodes.count,
            isVertical: isVertical
        )
    }
}

public struct CoreProgressReport: Codable, Sendable, Hashable {
    public var localOnly: Bool?
    public var sessionId: String
    public var source: String
    public var id: String
    public var episodeIndex: Int
    @Lenient public var episodeId: String = ""
    @Lenient public var ref: Int64 = 0
    public var positionSec: Int
    public var durationSec: Int
    @Lenient public var finished: Bool = false
    @Lenient public var flush: Bool = false
    public var card: CoreMediaCard

    public init(
        sessionId: String,
        source: String,
        id: String,
        episodeIndex: Int,
        episodeId: String = "",
        ref: Int64 = 0,
        positionSec: Int,
        durationSec: Int,
        finished: Bool = false,
        flush: Bool = false,
        card: CoreMediaCard
    ) {
        self.sessionId = sessionId
        self.source = source
        self.id = id
        self.episodeIndex = episodeIndex
        self.episodeId = episodeId
        self.ref = ref
        self.positionSec = positionSec
        self.durationSec = durationSec
        self.finished = finished
        self.flush = flush
        self.card = card
    }
}

public enum PlayInteractionAction: String, Codable, Sendable, Hashable {
    case like
    case collect
    case follow
    case coin
    case triple
}

public struct CoreInteraction: Codable, Sendable, Hashable {
    public var source: String
    public var id: String
    public var authorId: String
    public var action: PlayInteractionAction
    public var on: Bool

    public init(source: String, id: String, authorId: String = "", action: PlayInteractionAction, on: Bool) {
        self.source = source
        self.id = id
        self.authorId = authorId
        self.action = action
        self.on = on
    }
}

public struct CoreDanmakuItem: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var timeSec: Double = 0
    @Lenient public var text: String = ""
    @Lenient public var color: String = ""
    @Lenient public var mode: Int = 1
    @Lenient public var size: Int = 25
    @Lenient public var user: String = ""
    @Lenient public var badge: String = ""

    public var id: String { "\(timeSec)-\(mode)-\(text.prefix(16))" }
}

public struct CoreDanmakuPage: Codable, Sendable, Hashable {
    @Lenient public var items: [CoreDanmakuItem] = []
}

public struct CoreHistoryResponse: Codable, Sendable, Hashable {
    @Lenient public var items: [CoreMediaCard] = []
}

// MARK: - Fanqie

public struct CoreReadChapter: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var bookId: String = ""
    @Lenient public var bookTitle: String = ""
    @Lenient public var itemId: String = ""
    @Lenient public var title: String = ""
    @Lenient public var index: Int = 0
    @Lenient public var total: Int = 0
    @Lenient public var prevId: String = ""
    @Lenient public var nextId: String = ""
    @Lenient public var paragraphs: [String] = []
    @Lenient public var paragraph: Int = 0
    @Lenient public var locked: Bool = false
    @Lenient public var notice: String = ""

    public var id: String { "\(bookId)::\(itemId)" }

    public init(
        bookId: String = "",
        bookTitle: String = "",
        itemId: String = "",
        title: String = "",
        index: Int = 0,
        total: Int = 0,
        prevId: String = "",
        nextId: String = "",
        paragraphs: [String] = [],
        paragraph: Int = 0,
        locked: Bool = false,
        notice: String = ""
    ) {
        self.bookId = bookId
        self.bookTitle = bookTitle
        self.itemId = itemId
        self.title = title
        self.index = index
        self.total = total
        self.prevId = prevId
        self.nextId = nextId
        self.paragraphs = paragraphs
        self.paragraph = paragraph
        self.locked = locked
        self.notice = notice
    }
}

public struct CoreReadProgress: Codable, Sendable, Hashable {
    public var bookId: String
    public var itemId: String
    public var paragraph: Int

    public init(bookId: String, itemId: String, paragraph: Int) {
        self.bookId = bookId
        self.itemId = itemId
        self.paragraph = paragraph
    }
}

// MARK: - Accounts, Settings, WebDAV & Downloads

public struct CoreAuthState: Codable, Sendable, Hashable {
    @Lenient public var signedIn: Bool = false
    @Lenient public var account: String = ""
    @Lenient public var canQr: Bool = false
    @Lenient public var canSms: Bool = false
    @Lenient public var canImport: Bool = false
    @Lenient public var multiAccount: Bool = false
}

public struct CoreSMSSendRequest: Codable, Sendable, Hashable {
    public var mobile: String

    public init(mobile: String) {
        self.mobile = mobile
    }
}

public struct CoreSMSSendResponse: Codable, Sendable, Hashable {
    @Lenient public var success: Bool = false
    @Lenient public var maskedMobile: String = ""
    @Lenient public var retrySeconds: Int = 0
    @Lenient public var captchaRequired: Bool = false
    @Lenient public var errorCode: Int64 = 0
    @Lenient public var notice: String = ""
}

public struct CoreSMSVerifyRequest: Codable, Sendable, Hashable {
    public var code: String

    public init(code: String) {
        self.code = code
    }
}

public struct CoreSMSVerifyResponse: Codable, Sendable, Hashable {
    @Lenient public var success: Bool = false
    public var auth: CoreAuthState?
    @Lenient public var canRetryCode: Bool = false
    @Lenient public var captchaRequired: Bool = false
    @Lenient public var retrySeconds: Int = 0
    @Lenient public var errorCode: Int64 = 0
    @Lenient public var notice: String = ""
}

public struct CoreAuthStatus: Codable, Sendable, Hashable {
    @Lenient public var modes: [String: CoreAuthState] = [:]
}

public struct CoreAccountInfo: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var id: String = ""
    @Lenient public var name: String = ""
    @Lenient public var handle: String = ""
    @Lenient public var avatar: String = ""
    @Lenient public var active: Bool = false
    @Lenient public var vip: Bool = false
}

public struct CoreAccountsResponse: Codable, Sendable, Hashable {
    @Lenient public var accounts: [CoreAccountInfo] = []
}

public struct CoreQRStart: Codable, Sendable, Hashable {
    @Lenient public var sessionId: String = ""
    @Lenient public var qrUrl: String = ""
    @Lenient public var userCode: String = ""
    @Lenient public var verificationUrl: String = ""
    @Lenient public var expiresInSec: Int = 180
    @Lenient public var pollIntervalSec: Int = 2
    @Lenient public var hint: String = ""
}

public struct CoreQRPoll: Codable, Sendable, Hashable {
    @Lenient public var qrUrl: String = ""
    @Lenient public var slowDown: Bool = false
    @Lenient public var status: String = "waiting"
    @Lenient public var account: String = ""
    @Lenient public var message: String = ""
}

public struct CoreSettings: Codable, Sendable, Hashable {
    #if os(macOS)
    public static let defaultCacheMiB = 2048
    #else
    public static let defaultCacheMiB = 1024
    #endif
    public static let cacheOptions = [256, 384, 512, 768, 1024, 1536, 2048, 3072, 4096, 6144, 8192]
    @Lenient public var adaptiveCache: Bool = true
    @Lenient public var cacheMiB: Int = CoreSettings.defaultCacheMiB
    @Lenient public var proxyUrl: String = ""
    @Lenient public var autoNext: Bool = true
    @Lenient public var danmaku: Bool = false
    @Lenient public var danmakuDensity: Double = 1
    @Lenient public var danmakuSize: Double = 1
    @Lenient public var danmakuOpacity: Double = 0.82
    @Lenient public var danmakuArea: Double = 0.35
    @Lenient public var subtitles: Bool = true
    @Lenient public var subtitleBilingual: Bool = true
    @Lenient public var subtitleSize: Double = 1
    @Lenient public var skipIntroOutro: Bool = true
    @Lenient public var loudnessNorm: Bool = true
    @Lenient public var defaultSpeed: Double = 1
    @Lenient public var preferredQuality: String = ""
    @Lenient public var biliAudioQuality: String = ""
    @Lenient public var biliSubtitles: Bool = false

    public init() {}
}

public struct CoreWebDAVView: Codable, Sendable, Hashable {
    @Lenient public var url: String = ""
    @Lenient public var dir: String = ""
    @Lenient public var user: String = ""
    @Lenient public var passwordSet: Bool = false
    @Lenient public var passphraseSet: Bool = false

    public init() {}
}

public struct CoreWebDAVPatch: Encodable, Sendable, Hashable {
    public var url: String?
    public var dir: String?
    public var user: String?
    public var password: String?
    public var passphrase: String?

    public init(url: String? = nil, dir: String? = nil, user: String? = nil, password: String? = nil, passphrase: String? = nil) {
        self.url = url
        self.dir = dir
        self.user = user
        self.password = password
        self.passphrase = passphrase
    }
}

public struct CoreWebDAVResult: Codable, Sendable, Hashable {
    @Lenient public var logins: Int = 0
    @Lenient public var unchanged: Bool = false
}

public struct CoreDownloadRequest: Encodable, Sendable, Hashable {
    public var source: String
    public var id: String
    public var title: String
    public var subtitle: String
    public var author: String
    public var cover: String
    public var aspect: String
    public var routeId: String
    public var episodeIndex: Int
    public var episodeId: String
    public var quality: String
    public var audioQuality: String

    public init() {
        self.init(source: "", id: "")
    }

    public init(
        source: String,
        id: String,
        title: String = "",
        subtitle: String = "",
        author: String = "",
        cover: String = "",
        aspect: String = "",
        routeId: String = "",
        episodeIndex: Int = 0,
        episodeId: String = "",
        quality: String = "",
        audioQuality: String = ""
    ) {
        self.source = source
        self.id = id
        self.title = title
        self.subtitle = subtitle
        self.author = author
        self.cover = cover
        self.aspect = aspect
        self.routeId = routeId
        self.episodeIndex = episodeIndex
        self.episodeId = episodeId
        self.quality = quality
        self.audioQuality = audioQuality
    }
}

public struct CoreDownloadItem: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var jobId: String = ""
    @Lenient public var source: String = ""
    @Lenient public var mediaId: String = ""
    @Lenient public var title: String = ""
    @Lenient public var subtitle: String = ""
    @Lenient public var author: String = ""
    @Lenient public var cover: String = ""
    @Lenient public var aspect: String = ""
    @Lenient public var episodeIndex: Int = 0
    @Lenient public var episodeId: String = ""
    @Lenient public var quality: String = ""
    @Lenient public var mediaType: String = ""
    @Lenient public var streamType: String = ""
    @Lenient public var status: String = ""
    @Lenient public var progress: Double = 0
    @Lenient public var bytesDone: Int64 = 0
    @Lenient public var bytesTotal: Int64 = 0
    @Lenient public var filePath: String = ""
    @Lenient public var fileUrl: String = ""
    @Lenient public var error: String = ""
    @Lenient public var createdAt: String = ""
    @Lenient public var updatedAt: String = ""

    public var id: String {
        jobId.isEmpty ? "\(source):\(mediaId):\(episodeIndex)" : jobId
    }

    enum CodingKeys: String, CodingKey {
        case jobId, source, mediaId = "id", title, subtitle, author, cover, aspect
        case episodeIndex, episodeId, quality, mediaType, streamType, status
        case progress, bytesDone, bytesTotal, filePath, fileUrl, error, createdAt, updatedAt
    }

    public enum Phase: Sendable, Equatable { case active, completed, failed }

    public var phase: Phase {
        switch status {
        case "queued", "downloading": .active
        case "completed": .completed
        default: .failed
        }
    }

    public var isAudio: Bool { mediaType == "audio" }

    public func localFileURL(fileExists: (String) -> Bool = FileManager.default.fileExists(atPath:)) -> URL? {
        guard phase == .completed, streamType == "progressive", !filePath.isEmpty, fileExists(filePath) else {
            return nil
        }
        return URL(fileURLWithPath: filePath)
    }

    public func offlinePlaybackURL(
        fileExists: (String) -> Bool = FileManager.default.fileExists(atPath:),
        resolve: (String) -> URL?
    ) -> URL? {
        guard phase == .completed else { return nil }
        if let file = localFileURL(fileExists: fileExists) { return file }
        return fileUrl.isEmpty ? nil : resolve(fileUrl)
    }
}

public struct CoreDownloadsResponse: Codable, Sendable, Hashable {
    @Lenient public var items: [CoreDownloadItem] = []
}

public struct CoreEvent: Codable, Sendable, Hashable {
    public var type: String
    public var payload: JSONValue = .null

    public static let authUpdated = "auth.updated"
    public static let downloadUpdated = "download.updated"
    public static let toast = "toast"
}

// MARK: - Fanqie Official AI Reading (#832)

public struct CoreFanqieAudioTone: Codable, Sendable, Hashable, Identifiable {
    @Lenient public var id: Int64 = 0
    @Lenient public var title: String = ""
    @Lenient public var displayName: String = ""
    @Lenient public var description: String = ""
    @Lenient public var badge: String = ""
    @Lenient public var multiTone: Bool = false
    @Lenient public var gender: Int = 0

    public var label: String {
        let base = displayName.isEmpty ? title : displayName
        if badge.isEmpty || base.contains(badge) {
            return base
        }
        return "\(base) · \(badge)"
    }
}

public struct CoreFanqieAudioTones: Codable, Sendable, Hashable {
    @Lenient public var bookId: String = ""
    @Lenient public var defaultToneId: Int64 = 0
    @Lenient public var ttsStatus: String = ""
    @Lenient public var tones: [CoreFanqieAudioTone] = []
}

public struct CoreFanqieAudioPlay: Codable, Sendable, Hashable {
    @Lenient public var sessionId: String = ""
    @Lenient public var bookId: String = ""
    @Lenient public var itemId: String = ""
    @Lenient public var toneId: Int64 = 0
    @Lenient public var toneTitle: String = ""
    @Lenient public var streamUrl: String = ""
    @Lenient public var durationMs: Int64 = 0
    @Lenient public var codec: String = ""
    @Lenient public var bitrate: Int = 0
    @Lenient public var size: Int64 = 0
    public var paraStartMs: [String: Int64]? = nil
}

public struct CoreFanqieAudioStreamRequest: Codable, Sendable, Hashable {
    @Lenient public var sessionId: String = ""
    public var bookId: String
    public var itemId: String
    @Lenient public var toneId: Int64 = 0
    @Lenient public var taskId: String = ""
    @Lenient public var isLocalBook: Bool = false
    @Lenient public var blockReaderSentencePart: Bool = false

    public init(
        sessionId: String = "",
        bookId: String,
        itemId: String,
        toneId: Int64 = 0,
        taskId: String = "",
        isLocalBook: Bool = false,
        blockReaderSentencePart: Bool = false
    ) {
        self.sessionId = sessionId
        self.bookId = bookId
        self.itemId = itemId
        self.toneId = toneId
        self.taskId = taskId
        self.isLocalBook = isLocalBook
        self.blockReaderSentencePart = blockReaderSentencePart
    }
}

public struct CoreFanqieAudioStreamSegment: Codable, Sendable, Hashable {
    @Lenient public var partNo: Int = 0
    @Lenient public var sentenceIndex: Int = 0
    @Lenient public var durationMs: Int64 = 0
    @Lenient public var predictDurationMs: Int64 = 0
    @Lenient public var streamUrl: String = ""
    @Lenient public var paraIndex: Int = 0
    @Lenient public var hasParaIndex: Bool = false
    @Lenient public var startOffset: Int = 0
    @Lenient public var endOffset: Int = 0
    @Lenient public var text: String = ""
}

public struct CoreFanqieAudioStream: Codable, Sendable, Hashable {
    @Lenient public var sessionId: String = ""
    @Lenient public var bookId: String = ""
    @Lenient public var itemId: String = ""
    @Lenient public var toneId: Int64 = 0
    @Lenient public var toneTitle: String = ""
    public var offAudio: CoreFanqieAudioPlay? = nil
    @Lenient public var taskId: String = ""
    @Lenient public var segments: [CoreFanqieAudioStreamSegment] = []
    @Lenient public var isEnd: Bool = false
    @Lenient public var status: Int = 0
    @Lenient public var reqGapMs: Int = 0
    @Lenient public var predictDurationMs: Int64 = 0
    @Lenient public var startSentenceIndex: Int = 0
    @Lenient public var notSupportAudioSync: Bool = false
}

// MARK: - Coding

public enum CoreJSON {
    public static func decoder() -> JSONDecoder {
        JSONDecoder()
    }

    public static func encoder() -> JSONEncoder {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        return encoder
    }
}

public struct ReaderBookmark: Codable, Identifiable, Sendable {
    public var id = ""
    public var itemID: String
    public var paragraph: Int
    public var title: String?
    public var snippet: String?

    enum CodingKeys: String, CodingKey {
        case id, snippet
        case itemID = "item_id", paragraph = "paragraph_index", title = "chapter_title"
    }

    public init(itemID: String, paragraph: Int, title: String, snippet: String) {
        self.itemID = itemID
        self.paragraph = paragraph
        self.title = title
        self.snippet = snippet
    }
}
