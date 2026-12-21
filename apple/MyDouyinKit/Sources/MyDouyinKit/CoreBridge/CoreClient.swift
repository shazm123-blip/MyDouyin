import Foundation
import Synchronization
#if canImport(MyDouyinCore)
import MyDouyinCore
#endif

public enum CoreClientError: Error, Sendable, Equatable, LocalizedError {
    case server(status: Int, detail: CoreErrorDetail)
    case invalidURL(String)
    case invalidResponse

    public var errorDescription: String? {
        switch self {
        case .server(let status, let detail):
            return detail.message.isEmpty ? "HTTP \(status)" : detail.message
        case .invalidURL:
            return "无效的内核地址"
        case .invalidResponse:
            return "内核未返回有效 HTTP 响应"
        }
    }
}

/// Typed Swift 6 async/await client for the in-process Go core loopback API (127.0.0.1).
/// Always bypasses system/VPN proxies so loopback calls never stall.
public final class CoreClient: Sendable {
    public let endpoint: CoreEndpoint
    public let apiBaseURL: URL
    public let session: URLSession

    private let embedded: Bool

    public init(endpoint: CoreEndpoint, configuration: URLSessionConfiguration = .ephemeral, embedded: Bool = false) throws {
        self.embedded = embedded
        let trimmed = endpoint.apiBaseUrl.hasSuffix("/") ? String(endpoint.apiBaseUrl.dropLast()) : endpoint.apiBaseUrl
        guard let base = URL(string: trimmed), NetworkPrivacy.isCoreAddress(base), base.query == nil, base.fragment == nil else {
            throw CoreClientError.invalidURL(endpoint.apiBaseUrl)
        }
        self.endpoint = endpoint
        self.apiBaseURL = base
        self.session = URLSession(configuration: Self.loopbackConfiguration(configuration), delegate: PrivateRequestDelegate.shared, delegateQueue: nil)
    }

    deinit {
        session.finishTasksAndInvalidate()
    }

    public func invalidate() {
        session.finishTasksAndInvalidate()
    }

    public static func loopbackConfiguration(_ base: URLSessionConfiguration = .ephemeral) -> URLSessionConfiguration {
        let config = base
        config.connectionProxyDictionary = [:]
        config.timeoutIntervalForRequest = 45
        config.waitsForConnectivity = false
        config.requestCachePolicy = .reloadIgnoringLocalCacheData
        config.urlCache = nil
        return config
    }

    public func isCoreURL(_ url: URL) -> Bool {
        url.user == nil && url.password == nil && url.scheme?.lowercased() == apiBaseURL.scheme?.lowercased()
            && url.host?.lowercased() == apiBaseURL.host?.lowercased()
            && url.port == apiBaseURL.port
    }

    public func imageURL(for rawURL: String, source: String) -> URL? {
        guard !rawURL.isEmpty, let parsed = URL(string: rawURL) else { return nil }
        if isCoreURL(parsed) { return parsed }
        guard let scheme = parsed.scheme?.lowercased(), scheme == "http" || scheme == "https" else {
            return parsed
        }
        return try? url(["image"], query: ["url": rawURL, "source": source, "token": endpoint.token])
    }

    public func tokenizedURL(_ pathOrURL: String) -> URL? {
        guard let resolved = try? resolve(pathOrURL) else { return nil }
        guard isCoreURL(resolved) else { return resolved }
        return Self.setting("token", to: endpoint.token, in: resolved)
    }

    // MARK: - Modes & browsing

    public func health() async throws -> CoreHealth {
        var probe = request(try url(["health"]), method: "GET")
        probe.timeoutInterval = 3
        return try decode(await execute(probe))
    }

    public func modes() async throws -> [CoreModeInfo] {
        try await (get(["modes"]) as CoreModesResponse).modes
    }

    public func channels(mode: AppleMode) async throws -> [CoreChannelTab] {
        try await (get(["modes", mode.rawValue, "channels"]) as CoreChannelsResponse).channels
    }

    public func feed(mode: AppleMode, channel: String, cursor: String = "", filter: [String: String] = [:],
                     prefetch: Bool = false, refresh: Bool = false) async throws -> CoreFeedPage {
        var query = [
            "channel": channel,
            "cache": refresh ? "refresh" : "prefer",
            "cursor": cursor,
            "filter": Self.encodeFilter(filter),
        ]
        if prefetch { query["prefetch"] = "1" }
        return try await get(["modes", mode.rawValue, "feed"], query: query)
    }

    public func recommendations(mode: AppleMode, channel: String, filter: [String: String],
                                previewOnly: Bool, batch: UUID? = nil, refresh: Bool = false, resume: Bool = false, prefetch: Bool = false) async throws -> CoreFeedPage {
        var query = ["channel": channel, "filter": Self.encodeFilter(filter), "preview": previewOnly ? "read" : "save"]
        if !previewOnly {
            query["cache"] = refresh ? "refresh" : (resume ? "resume" : "prefer")
        } else if !prefetch {
            query["cache"] = "display"
        }
        if prefetch { query["prefetch"] = "1" }
        if let batch { query["batch"] = batch.uuidString }
        return try await get(["modes", mode.rawValue, "feed"], query: query)
    }

    func publicBookRecommendations(prefetch: Bool = false) async throws -> CoreFeedPage {
        try await get(["modes", "fanqie", "feed"], query: ["channel": "discover", "preview": "public", "prefetch": prefetch ? "1" : "0"])
    }

    func warmPlan(preferred: AppleMode?, light: Bool, stage: String = "", mode: AppleMode? = nil) async throws -> [CatalogJob] {
        try await get(["catalog", "warmup"], query: ["preferred": preferred?.rawValue ?? "", "light": light ? "1" : "0", "stage": stage, "mode": mode?.rawValue ?? ""])
    }

    func warmBookCategory(directory: String = "", filter: [String: String] = [:], covers: Bool = true) async throws -> WarmBooks {
        try await send("POST", ["fanqie", "category", "warm"],
                       query: ["directory": directory, "filter": Self.encodeFilter(filter), "covers": covers ? "1" : "0"],
                       body: [String: String]())
    }

    func dramaCoverURL(_ card: CoreMediaCard) -> String? {
        guard card.source == "hongguo", UInt64(card.id) != nil else { return nil }
        var query = ["source": card.source, "cover": card.id, "token": endpoint.token]
        if card.cover.hasPrefix("cached-cover:") {
            query["ck"] = String(card.cover.dropFirst("cached-cover:".count))
        }
        return try? url(["image"], query: query).absoluteString
    }

    public func publicCoverURL(source: String, mediaID: String) -> String? {
        guard !source.isEmpty, !mediaID.isEmpty else { return nil }
        return try? url(["image"], query: ["source": source, "cover": mediaID, "token": endpoint.token]).absoluteString
    }

    // Read-only. Display binding allows a missing poster to be repaired
    // individually, without fetching another page of IDs.
    public func catalogWindow(mode: AppleMode, channel: String, filter: [String: String]) async throws -> CoreFeedPage {
        try await get(["modes", mode.rawValue, "feed"], query: ["channel": channel, "filter": Self.encodeFilter(filter), "preview": "read", "cache": "display"])
    }

    func warmDrama(id: String, channel: String, positionKey: String) async throws -> Bool {
        let response: [String: Bool] = try await get(["modes", "hongguo", "detail"], query: [
            "id": id, "prefetch": "1", "channel": channel, "positionKey": positionKey
        ])
        return response["ok"] == true
    }

    public func detail(card: CoreMediaCard) async throws -> CoreDetail {
        var extraJSON = ""
        if !card.extra.isEmpty {
            extraJSON = String(decoding: try CoreJSON.encoder().encode(card.extra), as: UTF8.self)
        }
        return try await get(["modes", card.source, "detail"], query: [
            "id": card.id,
            "cache": "prefer",
            "extra": extraJSON,
        ])
    }

    private struct BookmarkList: Decodable {
        var items: [ReaderBookmark]?
    }

    public func bookmarks(book: String) async throws -> [ReaderBookmark] {
        let result: BookmarkList = try await get(["fanqie", "bookmarks"], query: ["book": book])
        return result.items ?? []
    }

    public func addBookmark(book: String, mark: ReaderBookmark) async throws -> [ReaderBookmark] {
        let result: BookmarkList = try await send("POST", ["fanqie", "bookmarks"], query: ["book": book], body: mark)
        return result.items ?? []
    }

    public func deleteBookmark(book: String, id: String) async throws {
        try await send("DELETE", ["fanqie", "bookmarks"], query: ["book": book, "id": id])
    }

    public func comments(mode: AppleMode, id: String, cursor: String = "", replyId: String = "", item: String = "", paragraph: Int? = nil, sort: Int = 1, prefetch: Bool = false) async throws -> CoreCommentPage {
        var query = ["id": id, "cursor": cursor]
        if prefetch { query["prefetch"] = "1" }
        if !replyId.isEmpty {
            query["replyId"] = replyId
        }
        if mode == .fanqie {
            query["item"] = item
            query["paragraph"] = paragraph.map(String.init)
            query["sort"] = String(sort)
        }
        return try await get(["modes", mode.rawValue, "comments"], query: query)
    }

    // MARK: - Search

    public func search(query: String, mode: AppleMode?, cursor: String = "", prefetch: Bool = false) async throws -> CoreSearchResponse {
        var params = ["q": query, "mode": mode?.rawValue ?? "all", "cursor": cursor]
        if prefetch { params["prefetch"] = "1" }
        return try await get(["search"], query: params)
    }

    public func globalSearchPart(query: String, mode: AppleMode) async throws -> CoreSearchResponse {
        try await get(["search"], query: ["q": query, "mode": mode.rawValue,
                                         "aggregate": mode == AppleMode.allCases.first ? "first" : "part"])
    }

    public func suggest(query: String, mode: AppleMode) async throws -> CoreSuggestResponse {
        try await get(["search", "suggest"], query: ["q": query, "mode": mode.rawValue])
    }

    public func deleteRecent(query: String = "") async throws {
        try await send("DELETE", ["search", "recent"], query: ["q": query])
    }

    // MARK: - Playback & Danmaku / Subtitles

    public func play(request: CorePlayRequest) async throws -> CorePlaySession {
        try await play(request: request, transport: nil)
    }

    func play(
        request: CorePlayRequest,
        transport: (@Sendable (URLRequest) async throws -> Data)?
    ) async throws -> CorePlaySession {
        try Task.checkCancellation()
        let target = try url(["play"])
        var req = self.request(target, method: "POST")
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try CoreJSON.encoder().encode(request)
        let data: Data
        if let transport {
            data = try await transport(req)
        } else {
            data = try await execute(req, allowCancelledResult: true)
        }
        if Task.isCancelled {
            struct SessionIDEnvelope: Decodable { let sessionId: String? }
            if let envelope = try? CoreJSON.decoder().decode(SessionIDEnvelope.self, from: data),
               let sessionID = envelope.sessionId, !sessionID.isEmpty {
                Task.detached(priority: .utility) { [self] in
                    try? await self.closePlay(sessionId: sessionID)
                }
            }
            throw CancellationError()
        }
        return try decode(data)
    }

    public func closePlay(sessionId: String) async throws {
        try await send("DELETE", ["play", sessionId])
    }

    public func reportProgress(_ report: CoreProgressReport) async throws {
        try await send("POST", ["play", "progress"], body: report)
    }

    public func interact(_ interaction: CoreInteraction) async throws -> CorePlayActions {
        try await send("POST", ["play", "interact"], body: interaction)
    }

    public func danmaku(endpoint: String, segment: Int) async throws -> [CoreDanmakuItem] {
        guard let url = Self.setting("seg", to: String(segment), in: try resolve(endpoint)) else {
            throw CoreClientError.invalidURL(endpoint)
        }
        let page: CoreDanmakuPage = try decode(try await execute(request(url, method: "GET")))
        return page.items
    }

    public func subtitleText(url: String) async throws -> String {
        let data = try await execute(request(try resolve(url), method: "GET"))
        return String(decoding: data, as: UTF8.self)
    }

    // MARK: - History & Hub (0-network local read)

    public func history(limit: Int = 60) async throws -> [CoreMediaCard] {
        try await (get(["hub", "history"], query: ["limit": String(limit)]) as CoreHistoryResponse).items
    }

    public func deleteHistory(source: String, id: String) async throws {
        try await send("DELETE", ["hub", "history"], query: ["source": source, "id": id])
    }

    // MARK: - Fanqie Reader & Official AI Audio

    public func fanqieChapter(bookId: String, itemId: String = "") async throws -> CoreReadChapter {
        try await get(["fanqie", "chapter"], query: ["book": bookId, "item": itemId])
    }

    public func saveFanqieProgress(_ progress: CoreReadProgress) async throws {
        try await send("POST", ["fanqie", "progress"], body: progress)
    }

    public func fanqieAudioTones(bookId: String) async throws -> CoreFanqieAudioTones {
        try await get(["fanqie", "audio", "tones"], query: ["book": bookId])
    }

    public func fanqieAudioPlay(bookId: String, itemId: String, toneId: Int64 = 0) async throws -> CoreFanqieAudioPlay {
        var query: [String: String] = ["book": bookId, "item": itemId]
        if toneId > 0 {
            query["tone"] = String(toneId)
        }
        return try await get(["fanqie", "audio", "play"], query: query)
    }

    public func fanqieAudioStream(_ request: CoreFanqieAudioStreamRequest) async throws -> CoreFanqieAudioStream {
        try await send("POST", ["fanqie", "audio", "stream"], body: request)
    }

    // MARK: - Downloads

    public func downloads() async throws -> [CoreDownloadItem] {
        try await (get(["downloads"]) as CoreDownloadsResponse).items
    }

    public func enqueueDownload(_ request: CoreDownloadRequest) async throws -> CoreDownloadItem {
        try await send("POST", ["downloads"], body: request)
    }

    public func cancelDownload(jobId: String) async throws {
        let _: CoreDownloadItem = try await send("POST", ["downloads", jobId, "cancel"], body: [String: String]())
    }

    public func retryDownload(jobId: String) async throws {
        let _: CoreDownloadItem = try await send("POST", ["downloads", jobId, "retry"], body: [String: String]())
    }

    public func deleteDownload(jobId: String) async throws {
        try await send("DELETE", ["downloads", jobId])
    }

    // MARK: - Auth & Multi-Account (100% pure Go, 0 WebView)

    public func authStatus() async throws -> CoreAuthStatus {
        try await get(["auth", "status"])
    }

    public func startQR(mode: AppleMode) async throws -> CoreQRStart {
        try await send("POST", ["auth", mode.rawValue, "qr", "start"], body: [String: String]())
    }

    public func pollQR(mode: AppleMode, sessionId: String) async throws -> CoreQRPoll {
        try await get(["auth", mode.rawValue, "qr", "poll"], query: ["sessionId": sessionId])
    }

    public func sendSMSCode(mode: AppleMode, mobile: String) async throws -> CoreSMSSendResponse {
        try await send("POST", ["auth", mode.rawValue, "sms", "send"], body: CoreSMSSendRequest(mobile: mobile))
    }

    public func verifySMSCode(mode: AppleMode, code: String) async throws -> CoreSMSVerifyResponse {
        try await send("POST", ["auth", mode.rawValue, "sms", "verify"], body: CoreSMSVerifyRequest(code: code))
    }

    public func importAuth(mode: AppleMode, cookieHeader: String) async throws -> CoreAuthState {
        let trimmed = cookieHeader.trimmingCharacters(in: .whitespacesAndNewlines)
        let u = try url(["auth", mode.rawValue, "import"])
        var req = request(u, method: "POST")
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        if trimmed.hasPrefix("[") || trimmed.hasPrefix("{") {
            req.httpBody = Data(trimmed.utf8)
        } else {
            req.httpBody = try CoreJSON.encoder().encode(["cookie": trimmed])
        }
        return try decode(await execute(req))
    }

    public func logout(mode: AppleMode) async throws {
        let _: CoreOK = try await send("POST", ["auth", mode.rawValue, "logout"], body: [String: String]())
    }

    public func accounts(mode: AppleMode) async throws -> [CoreAccountInfo] {
        try await (get(["auth", mode.rawValue, "accounts"]) as CoreAccountsResponse).accounts
    }

    // MARK: - Settings, Proxy & WebDAV

    public struct CacheUsage: Decodable, Sendable {
        public let usedBytes: Int64
        public let pageBytes: Int64
        public let thumbnailBytes: Int64
        public let bookCacheBytes: Int64
        public let unusedPrefetchBytes: Int64
        public let thumbnailPrefetchWrites: UInt64
        public let thumbnailPrefetchConsumed: UInt64
        public let thumbnailPrefetchQuotaSkips: UInt64

        enum CodingKeys: String, CodingKey {
            case usedBytes, pageBytes, thumbnailBytes, bookCacheBytes, unusedPrefetchBytes
            case thumbnailPrefetchWrites, thumbnailPrefetchConsumed, thumbnailPrefetchQuotaSkips
        }

        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            usedBytes = try c.decodeIfPresent(Int64.self, forKey: .usedBytes) ?? 0
            pageBytes = try c.decodeIfPresent(Int64.self, forKey: .pageBytes) ?? 0
            thumbnailBytes = try c.decodeIfPresent(Int64.self, forKey: .thumbnailBytes) ?? 0
            bookCacheBytes = try c.decodeIfPresent(Int64.self, forKey: .bookCacheBytes) ?? 0
            unusedPrefetchBytes = try c.decodeIfPresent(Int64.self, forKey: .unusedPrefetchBytes) ?? 0
            thumbnailPrefetchWrites = try c.decodeIfPresent(UInt64.self, forKey: .thumbnailPrefetchWrites) ?? 0
            thumbnailPrefetchConsumed = try c.decodeIfPresent(UInt64.self, forKey: .thumbnailPrefetchConsumed) ?? 0
            thumbnailPrefetchQuotaSkips = try c.decodeIfPresent(UInt64.self, forKey: .thumbnailPrefetchQuotaSkips) ?? 0
        }
    }

    public func cacheUsage() async throws -> CacheUsage {
        try await get(["cache", "usage"])
    }

    public func clearCache(scope: String = "all") async throws -> CacheUsage {
        let target = try url(["cache"], query: ["scope": scope])
        return try decode(try await execute(request(target, method: "DELETE")))
    }

    public func cacheUsageBytes() async throws -> Int64 {
        try await cacheUsage().usedBytes
    }

    public func settings() async throws -> CoreSettings {
        try await get(["settings"])
    }

    public func updateSettings(_ patch: [String: JSONValue]) async throws -> CoreSettings {
        try await send("PUT", ["settings"], body: patch)
    }

    public func webdav() async throws -> CoreWebDAVView {
        try await get(["webdav"])
    }

    public func updateWebDAV(_ patch: CoreWebDAVPatch) async throws -> CoreWebDAVView {
        try await send("PUT", ["webdav"], body: patch)
    }

    public func testWebDAV() async throws -> CoreOK {
        try await send("POST", ["webdav", "test"], body: [String: String]())
    }

    public func uploadWebDAV() async throws -> CoreWebDAVResult {
        try await send("POST", ["webdav", "upload"], body: [String: String]())
    }

    public func restoreWebDAV() async throws -> CoreWebDAVResult {
        try await send("POST", ["webdav", "restore"], body: [String: String]())
    }

    // MARK: - Events WebSocket

    public func eventsWebSocket() throws -> URLSessionWebSocketTask {
        let httpURL = try url(["events"], query: ["token": endpoint.token])
        guard var components = URLComponents(url: httpURL, resolvingAgainstBaseURL: false) else {
            throw CoreClientError.invalidURL(httpURL.absoluteString)
        }
        components.scheme = components.scheme == "https" ? "wss" : "ws"
        guard let wsURL = components.url else {
            throw CoreClientError.invalidURL(httpURL.absoluteString)
        }
        var req = URLRequest(url: wsURL)
        req.setValue("Bearer \(endpoint.token)", forHTTPHeaderField: "Authorization")
        let task = session.webSocketTask(with: req)
        task.resume()
        return task
    }

    // MARK: - HTTP internals

    private func get<T: Decodable>(_ path: [String], query: [String: String] = [:]) async throws -> T {
        let target = try url(path, query: query)
        return try decode(try await execute(request(target, method: "GET")))
    }

    private func send<Body: Encodable, T: Decodable>(_ method: String, _ path: [String], query: [String: String] = [:], body: Body) async throws -> T {
        let target = try url(path, query: query)
        var req = request(target, method: method)
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try CoreJSON.encoder().encode(body)
        return try decode(try await execute(req))
    }

    private func send<Body: Encodable>(_ method: String, _ path: [String], query: [String: String] = [:], body: Body) async throws {
        let target = try url(path, query: query)
        var req = request(target, method: method)
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try CoreJSON.encoder().encode(body)
        _ = try await execute(req)
    }

    private func send(_ method: String, _ path: [String], query: [String: String] = [:]) async throws {
        let target = try url(path, query: query)
        _ = try await execute(request(target, method: method))
    }

    private func url(_ path: [String], query: [String: String] = [:]) throws -> URL {
        var u = apiBaseURL
        if !u.path.hasSuffix("/api/v1") {
            u.appendPathComponent("api", isDirectory: true)
            u.appendPathComponent("v1", isDirectory: true)
        }
        for segment in path {
            u.appendPathComponent(segment, isDirectory: false)
        }
        guard var components = URLComponents(url: u, resolvingAgainstBaseURL: false) else {
            throw CoreClientError.invalidURL(u.absoluteString)
        }
        let nonEmpty = query.filter { !$0.value.isEmpty }.sorted { $0.key < $1.key }
        if !nonEmpty.isEmpty {
            components.percentEncodedQueryItems = nonEmpty.map {
                URLQueryItem(name: $0.key, value: Self.escape($0.value))
            }
        }
        guard let built = components.url else {
            throw CoreClientError.invalidURL(u.absoluteString)
        }
        return built
    }

    private func resolve(_ pathOrURL: String) throws -> URL {
        let trimmed = pathOrURL.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { throw CoreClientError.invalidURL(pathOrURL) }
        if let parsed = URL(string: trimmed), parsed.scheme != nil {
            return parsed
        }
        guard let root = URL(string: "/", relativeTo: apiBaseURL),
              let resolved = URL(string: trimmed, relativeTo: root)?.absoluteURL else {
            throw CoreClientError.invalidURL(pathOrURL)
        }
        return resolved
    }

    private func request(_ url: URL, method: String) -> URLRequest {
        var req = URLRequest(url: url)
        req.httpMethod = method
        if isCoreURL(url) {
            req.setValue("Bearer \(endpoint.token)", forHTTPHeaderField: "Authorization")
        }
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        return req
    }

    /// Classifies 0-network / pure-local Core API requests so slow remote network calls
    /// never starve instant local reads, settings, bookmarks, cache snapshots, or session closes.
    static func isLocalFastPath(_ request: URLRequest) -> Bool {
        guard let url = request.url else { return false }
        let path = url.path
        let method = (request.httpMethod ?? "GET").uppercased()
        if path == "/api/v1/cache" || path.hasPrefix("/api/v1/cache/") {
            return true
        }
        switch path {
        case "/api/v1/health",
             "/api/v1/modes",
             "/api/v1/hub/history",
             "/api/v1/settings",
             "/api/v1/webdav",
             "/api/v1/fanqie/bookmarks",
             "/api/v1/fanqie/progress",
             "/api/v1/auth/status",
             "/api/v1/search/recent":
            return true
        case "/api/v1/downloads":
            return method == "GET"
        default:
            break
        }
        if method == "DELETE", path.hasPrefix("/api/v1/play/") {
            return true
        }
        if method == "GET", path.hasPrefix("/api/v1/auth/"), path.hasSuffix("/accounts") {
            return true
        }
        if method == "GET", path.hasPrefix("/api/v1/modes/"), path.hasSuffix("/feed") {
            let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
            return items.contains(URLQueryItem(name: "preview", value: "read"))
        }
        return false
    }

    #if canImport(MyDouyinCore)
    // Pure-local 0ms Core reads/writes run on a dedicated lane so slow remote calls cannot stall them.
    private static let localWorkers: OperationQueue = {
        let queue = OperationQueue()
        queue.name = "MyDouyinCore.localWorkers"
        queue.maxConcurrentOperationCount = 4
        queue.qualityOfService = .userInitiated
        return queue
    }()

    // Bound concurrent blocking remote C calls and keep them off Swift's cooperative pool.
    private static let remoteWorkers: OperationQueue = {
        let queue = OperationQueue()
        queue.name = "MyDouyinCore.remoteWorkers"
        queue.maxConcurrentOperationCount = 6
        queue.qualityOfService = .userInitiated
        return queue
    }()

    // A slow artwork host must not monopolize the workers needed for navigation.
    private static let artworkWorkers: OperationQueue = {
        let queue = OperationQueue()
        queue.name = "MyDouyinCore.artworkWorkers"
        queue.maxConcurrentOperationCount = 6
        queue.qualityOfService = .userInitiated
        return queue
    }()

    // A slow network miss cannot block a local-only viewport read.
    private static let localArtworkWorkers: OperationQueue = {
        let queue = OperationQueue()
        queue.name = "MyDouyinCore.localArtworkWorkers"
        queue.maxConcurrentOperationCount = 4
        queue.qualityOfService = .userInitiated
        return queue
    }()

    static func embeddedData(for request: URLRequest, allowCancelledResult: Bool = false) async throws -> (Data, Int) {
        guard let url = request.url, let method = request.httpMethod,
              let auth = request.value(forHTTPHeaderField: "Authorization") else {
            throw CoreClientError.invalidResponse
        }
        let body = request.httpBody ?? Data()
        guard body.count <= 4 << 20 else { throw URLError(.dataLengthExceedsMaximum) }
        try Task.checkCancellation()
        if method == "GET", url.path == "/api/v1/image" {
            let id = MyDouyinCoreBeginImage()
            guard id != 0 else { throw URLError(.cannotConnectToHost) }
            defer { MyDouyinCoreCancelImage(id) }
            return try await withTaskCancellationHandler {
                try Task.checkCancellation()
                do {
                    let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
                    let localOnly = items.contains(URLQueryItem(name: "preview", value: "1"))
                        && !items.contains(URLQueryItem(name: "repair", value: "1"))
                    let result = try await bridgeResponse(on: localOnly ? localArtworkWorkers : artworkWorkers) { status, length in
                        MyDouyinCoreImage(id, url.absoluteString, auth, status, length)
                    }
                    try Task.checkCancellation()
                    return result
                } catch {
                    // A cancelled Go request returns nil just like a stopped core.
                    try Task.checkCancellation()
                    throw error
                }
            } onCancel: {
                // Removing the slot also prevents queued work from starting.
                MyDouyinCoreCancelImage(id)
            }
        }
        let queue = isLocalFastPath(request) ? localWorkers : remoteWorkers
        return try await executeEmbeddedAPIRequest(
            method: method,
            url: url,
            auth: auth,
            body: body,
            on: queue,
            allowCancelledResult: allowCancelledResult
        )
    }

    private static func executeEmbeddedAPIRequest(
        method: String,
        url: URL,
        auth: String,
        body: Data,
        on queue: OperationQueue,
        allowCancelledResult: Bool
    ) async throws -> (Data, Int) {
        let id = MyDouyinCoreBeginRequest()
        guard id != 0 else { throw URLError(.cannotConnectToHost) }
        defer { MyDouyinCoreCancelRequest(id) }
        return try await withTaskCancellationHandler {
            try Task.checkCancellation()
            do {
                let result = try await bridgeResponse(on: queue) { status, length in
                    body.withUnsafeBytes { bytes in
                        MyDouyinCoreRequestHandle(
                            id,
                            method,
                            url.absoluteString,
                            auth,
                            bytes.baseAddress,
                            Int32(body.count),
                            status,
                            length
                        )
                    }
                }
                if !allowCancelledResult {
                    try Task.checkCancellation()
                }
                return result
            } catch {
                // A cancelled Go request returns nil just like a stopped core.
                try Task.checkCancellation()
                throw error
            }
        } onCancel: {
            // Cancelling the slot interrupts Go's in-flight context and prevents queued work from starting.
            MyDouyinCoreCancelRequest(id)
        }
    }

    private static func bridgeResponse(
        on queue: OperationQueue,
        call: @escaping @Sendable (UnsafeMutablePointer<Int32>, UnsafeMutablePointer<Int32>) -> UnsafeMutablePointer<CChar>?
    ) async throws -> (Data, Int) {
        let cancelled = Atomic<Bool>(false)
        return try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { continuation in
                queue.addOperation {
                    if cancelled.load(ordering: .acquiring) {
                        continuation.resume(throwing: CancellationError())
                        return
                    }
                    var status: Int32 = 0
                    var length: Int32 = 0
                    guard let raw = call(&status, &length) else {
                        continuation.resume(throwing: URLError(.cannotConnectToHost))
                        return
                    }
                    // C.CBytes owns a malloc allocation. Data releases it exactly once,
                    // even when cancellation discards the result before decoding.
                    let data = Data(bytesNoCopy: raw, count: Int(length), deallocator: .custom { ptr, _ in
                        MyDouyinCoreFreeString(ptr.assumingMemoryBound(to: CChar.self))
                    })
                    continuation.resume(returning: (data, Int(status)))
                }
            }
        } onCancel: {
            cancelled.store(true, ordering: .releasing)
        }
    }
    #endif

    private func execute(_ req: URLRequest, allowCancelledResult: Bool = false) async throws -> Data {
        #if canImport(MyDouyinCore)
        if embedded, let url = req.url, isCoreURL(url), url.path.hasPrefix("/api/v1/") {
            let (data, status) = try await Self.embeddedData(for: req, allowCancelledResult: allowCancelledResult)
            return try validate(data, status: status)
        }
        #endif
        let (data, response): (Data, URLResponse)
        do {
            (data, response) = try await session.data(for: req)
        } catch let error as URLError where req.httpMethod == "GET"
            && [.cannotConnectToHost, .networkConnectionLost].contains(error.code)
            && req.url?.host == "127.0.0.1" {
            // Suspended sockets can fail on the first read after waking. Never replay writes.
            try await Task.sleep(for: .milliseconds(250))
            (data, response) = try await session.data(for: req)
        }
        guard let http = response as? HTTPURLResponse else {
            throw CoreClientError.invalidResponse
        }
        return try validate(data, status: http.statusCode)
    }

    private func validate(_ data: Data, status: Int) throws -> Data {
        guard (200..<300).contains(status) else {
            if let envelope = try? CoreJSON.decoder().decode(CoreErrorEnvelope.self, from: data) {
                throw CoreClientError.server(status: status, detail: envelope.error)
            }
            let message = String(decoding: data, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
            throw CoreClientError.server(status: status, detail: CoreErrorDetail(message: message))
        }
        return data
    }

    private func decode<T: Decodable>(_ data: Data) throws -> T {
        try CoreJSON.decoder().decode(T.self, from: data)
    }

    private static func setting(_ name: String, to value: String, in url: URL) -> URL? {
        guard var components = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return nil }
        var items = components.percentEncodedQueryItems ?? []
        items.removeAll { $0.name == name }
        items.append(URLQueryItem(name: name, value: escape(value)))
        components.percentEncodedQueryItems = items
        return components.url
    }

    private static func escape(_ value: String) -> String {
        var allowed = CharacterSet.urlQueryAllowed
        allowed.remove(charactersIn: "&+=?#")
        return value.addingPercentEncoding(withAllowedCharacters: allowed) ?? value
    }

    public static func encodeFilter(_ filter: [String: String]) -> String {
        let clean = filter.filter { !$0.key.isEmpty && !$0.value.isEmpty }
        guard !clean.isEmpty else { return "" }
        return clean
            .sorted { $0.key < $1.key }
            .map { "\(escape($0.key))=\(escape($0.value))" }
            .joined(separator: "&")
    }
}
