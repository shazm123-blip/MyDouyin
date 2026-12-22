import CoreGraphics
import CryptoKit
import Foundation
import ImageIO
import Synchronization

enum PosterWarmResult: Sendable {
    case stored, refreshing, quota, failed

    init(status: Int, body: Data) {
        switch status {
        case 200 where body.elementsEqual("ok".utf8): self = .stored
        case 202 where body.elementsEqual("refreshing".utf8): self = .refreshing
        case 429 where body.elementsEqual("quota".utf8): self = .quota
        default: self = .failed
        }
    }
}

/// Low-memory cross-platform image pipeline for cover thumbnails.
/// Decodes images at the exact target pixel size using ImageIO so CPU pixel buffers stay tiny.
public actor ImagePipeline {
    public static let shared = ImagePipeline()

    private final class Box: @unchecked Sendable {
        let image: CGImage
        init(_ image: CGImage) { self.image = image }
    }

    // NSCache synchronizes lookups and mutations. SwiftUI can use a decoded
    // hit during body evaluation without waiting for an actor hop or doing I/O.
    private final class Decoded: @unchecked Sendable {
        private let storage: NSCache<NSString, Box> = {
            let c = NSCache<NSString, Box>()
            c.countLimit = 180
            #if os(macOS)
            c.totalCostLimit = 60 * 1024 * 1024
            #else
            c.totalCostLimit = 28 * 1024 * 1024
            #endif
            return c
        }()

        func object(forKey key: NSString) -> Box? {
            storage.object(forKey: key)
        }

        func setObject(_ obj: Box, forKey key: NSString, cost: Int) {
            storage.setObject(obj, forKey: key, cost: cost)
        }

        func removeAllObjects() {
            storage.removeAllObjects()
        }
    }
    private nonisolated let cache = Decoded()

    private var endpoint: CoreEndpoint?
    private var embedded = false
    private let session: URLSession
    private let loopbackSession: URLSession
    private let encodedCache: CoverResponseCache
    private struct Flight {
        let id = UUID()
        let task: Task<CGImage?, Never>
        var consumers = Set<UUID>()
        var prefetch: Bool
    }
    private final class EncodedFetch: Sendable {
        let data: Data
        let clearGen: UInt64
        private let pendingPersist: Atomic<Bool>

        init(data: Data, clearGen: UInt64, needsPersist: Bool) {
            self.data = data
            self.clearGen = clearGen
            self.pendingPersist = Atomic(needsPersist)
        }

        func claimPersist() -> Bool {
            pendingPersist.exchange(false, ordering: .acquiringAndReleasing)
        }
    }

    private struct DataFlight {
        let id = UUID()
        let task: Task<EncodedFetch?, Never>
        var consumers = Set<UUID>()
        var prefetch: Bool
    }
    private var inFlight: [String: Flight] = [:]
    private var dataInFlight: [String: DataFlight] = [:]

    public init(cacheDirectory: URL? = nil) {
        let cfg = CoreClient.loopbackConfiguration(.default)
        cfg.timeoutIntervalForRequest = 20
        // CoverResponseCache is the sole writer to `responses` so direct HTTPS
        // fallback fetches are never double-stored (raw URL + digest key) and
        // every persisted cover obeys CoverResponseCache's clear barrier and TTL.
        cfg.requestCachePolicy = .reloadIgnoringLocalCacheData
        cfg.urlCache = nil
        let cachesDir = cacheDirectory ?? (try? FileManager.default.url(
            for: .cachesDirectory,
            in: .userDomainMask,
            appropriateFor: nil,
            create: true
        ))?.appending(path: "MyDouyinCovers", directoryHint: .isDirectory)
        #if os(macOS)
        let encodedMemCapacity = 4 * 1024 * 1024
        #else
        let encodedMemCapacity = 0
        #endif
        let responses = URLCache(
            memoryCapacity: encodedMemCapacity,
            diskCapacity: 50 * 1024 * 1024,
            directory: cachesDir
        )
        encodedCache = CoverResponseCache(urlCache: responses, directory: cachesDir, persistClearFloor: cacheDirectory == nil)
        self.session = URLSession(configuration: cfg, delegate: PrivateRequestDelegate.shared, delegateQueue: nil)
        // Loopback fetches carry ephemeral ports, Bearer tokens, and prefetch=1
        // query params; keep them out of URLCache and persist validated bytes
        // explicitly under clean digest keys in CoverResponseCache.
        let loopbackCfg = CoreClient.loopbackConfiguration(.ephemeral)
        loopbackCfg.timeoutIntervalForRequest = 20
        loopbackCfg.requestCachePolicy = .reloadIgnoringLocalCacheData
        loopbackCfg.urlCache = nil
        self.loopbackSession = URLSession(configuration: loopbackCfg, delegate: PrivateRequestDelegate.shared, delegateQueue: nil)
    }

    func configure(endpoint: CoreEndpoint?, embedded: Bool = false) {
        self.embedded = embedded
        self.endpoint = endpoint.flatMap { value in
            guard let base = URL(string: value.apiBaseUrl), NetworkPrivacy.isCoreAddress(base),
                  base.query == nil, base.fragment == nil else { return nil }
            return value
        }
    }

    var directSessionUsesURLCache: Bool {
        session.configuration.urlCache != nil
    }

    public var diskUsageBytes: Int64 {
        encodedCache.diskUsageBytes
    }

    public func clearMemory() {
        cache.removeAllObjects()
        for (key, flight) in inFlight where flight.prefetch {
            flight.task.cancel()
            inFlight.removeValue(forKey: key)
        }
        for (key, flight) in dataInFlight where flight.prefetch {
            flight.task.cancel()
            dataInFlight.removeValue(forKey: key)
        }
    }

    func storeEncodedCover(_ data: Data, key: String) {
        encodedCache.store(data, key: key)
    }

    func clearDiskCache() {
        cache.removeAllObjects()
        // Cancel all in-flight image fetches (prefetch + foreground) so none
        // race back into disk cache immediately after an explicit clear.
        for (_, flight) in inFlight {
            flight.task.cancel()
        }
        inFlight.removeAll()
        for (_, flight) in dataInFlight {
            flight.task.cancel()
        }
        dataInFlight.removeAll()
        encodedCache.clear()
    }

    func clearEncodedCache() {
        encodedCache.clear()
    }

    private nonisolated static func isYouTubeVideo(_ source: String, _ id: String) -> Bool {
        source == AppleMode.youtube.rawValue && id.utf8.count == 11 &&
            id.utf8.allSatisfy { (65...90).contains($0) || (97...122).contains($0) || (48...57).contains($0) || $0 == 45 || $0 == 95 }
    }

    private nonisolated static func isBiliVideo(_ id: String) -> Bool {
        id.utf8.count == 12 && id.hasPrefix("BV1") &&
            id.utf8.dropFirst(3).allSatisfy { (65...90).contains($0) || (97...122).contains($0) || (48...57).contains($0) }
    }

    private nonisolated static func isBiliCoverID(_ id: String) -> Bool {
        if isBiliVideo(id) { return true }
        guard id.hasPrefix("ss") || id.hasPrefix("ep") else { return false }
        let digits = id.dropFirst(2)
        guard !digits.isEmpty,
              digits.utf8.allSatisfy({ (48...57).contains($0) }),
              let numeric = Int64(digits), numeric > 0 else { return false }
        return true
    }

    // This matches the core's displaySnapshot binding for native cache keys.
    // loadImage checks the original encoded bytes before asking for metadata.
    private nonisolated static func nativeDisplayURL(_ key: String, source: String, mediaID: String,
                                                     endpoint: CoreEndpoint) -> String? {
        switch AppleMode(rawValue: source) {
        case .bili:
            guard isBiliCoverID(mediaID) else { return nil }
        case .hongguo, .fanqie, .ximalaya:
            guard UInt64(mediaID) != nil else { return nil }
        default: return nil
        }
        guard let base = URL(string: endpoint.apiBaseUrl), NetworkPrivacy.isCoreAddress(base),
              var parts = URLComponents(url: base, resolvingAgainstBaseURL: false) else { return nil }
        parts.path = "/api/v1/image"
        parts.queryItems = [
            URLQueryItem(name: "ck", value: key), URLQueryItem(name: "token", value: endpoint.token),
            URLQueryItem(name: "source", value: source), URLQueryItem(name: "cover", value: mediaID),
            URLQueryItem(name: "repair", value: "1"),
        ]
        return parts.url?.absoluteString
    }

    nonisolated static func coverCandidates(_ rawURL: String, source: String, mediaID: String, previous: String,
                                            displayEndpoint: CoreEndpoint? = nil) -> [String] {
        let youtube = isYouTubeVideo(source, mediaID)
        let native = rawURL.hasPrefix("cached-cover:")
        if native {
            let key = String(rawURL.dropFirst("cached-cover:".count))
            guard let displayEndpoint, isCoverKey(key) else { return [rawURL] }
            if !youtube {
                return [nativeDisplayURL(key, source: source, mediaID: mediaID, endpoint: displayEndpoint) ?? rawURL]
            }
        } else if let url = URL(string: rawURL), thumbnailMode(url) == .preview {
            // A view can adopt a warmup before the foreground page arrives.
            guard displayEndpoint != nil else { return [rawURL] }
            return [displayCoverURL(rawURL, source: source, mediaID: mediaID)]
        }
        var result: [String] = []
        for value in [rawURL, native ? "" : previous] {
            let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty && !result.contains(trimmed) { result.append(trimmed) }
        }
        if youtube {
            for size in ["hqdefault", "mqdefault"] {
                let url = "https://i.ytimg.com/vi/\(mediaID)/\(size).jpg"
                if !result.contains(where: { unwrapProxyURL($0) == url }) { result.append(url) }
            }
        }
        return result
    }

    /// Only a foreground view may opt into repairing a cache-only snapshot.
    public func loadCover(rawURL: String, source: String, mediaID: String, previous: String, maxPixels: Int,
                          allowSnapshotRepair: Bool = false) async -> CGImage? {
        let candidates = Self.coverCandidates(rawURL, source: source, mediaID: mediaID, previous: previous,
                                              displayEndpoint: allowSnapshotRepair ? endpoint : nil)
        let primaryEncodedKey: String? = {
            guard rawURL.hasPrefix("cached-cover:") else { return nil }
            let key = String(rawURL.dropFirst("cached-cover:".count))
            return Self.isCoverKey(key) ? key : nil
        }()
        for (idx, candidate) in candidates.enumerated() {
            guard !Task.isCancelled else { return nil }
            let backfillKey = idx > 0 ? primaryEncodedKey : nil
            if let image = await loadImage(
                rawURL: candidate,
                source: source,
                maxPixelDimension: maxPixels,
                backfillEncodedKey: backfillKey
            ) {
                // Alias successful fallback under primary rawURL key so subsequent
                // memoryCover(rawURL:) lookups hit RAM immediately without retrying failed primary.
                if idx > 0, !rawURL.isEmpty {
                    let bucket = Self.pixelBucket(maxPixels)
                    let primaryDigest = Self.memoryDigest(rawURL: rawURL, source: source)
                    let primaryKey = "\(source)|\(bucket)|\(primaryDigest)" as NSString
                    cache.setObject(Box(image), forKey: primaryKey, cost: image.bytesPerRow * image.height)
                }
                return image
            }
        }
        return nil
    }

    // A fresh native snapshot can outlive the cover bytes. Check only
    // the requested window, without decoding or following any URLs.
    func hasLocalCovers(_ covers: [String]) -> Bool {
        guard !covers.isEmpty, !encodedCache.isEmpty else { return false }
        return covers.allSatisfy { raw in
            guard !Task.isCancelled, raw.hasPrefix("cached-cover:") else { return false }
            let key = String(raw.dropFirst("cached-cover:".count))
            return Self.isCoverKey(key) && encodedCache.data(key: key) != nil
        }
    }

    private final class DigestCache: @unchecked Sendable {
        private let cache: NSCache<NSString, NSString> = {
            let c = NSCache<NSString, NSString>()
            c.countLimit = 512
            return c
        }()

        func object(forKey key: NSString) -> NSString? {
            cache.object(forKey: key)
        }

        func setObject(_ value: NSString, forKey key: NSString) {
            cache.setObject(value, forKey: key)
        }
    }

    private nonisolated static let memoryDigestCache = DigestCache()

    nonisolated static func memoryDigest(rawURL: String, source: String) -> String {
        if rawURL.hasPrefix("cached-cover:") {
            return String(rawURL.dropFirst("cached-cover:".count))
        }
        let cacheKey = "\(source)|\(rawURL)" as NSString
        if let hit = memoryDigestCache.object(forKey: cacheKey) {
            return hit as String
        }
        let computed: String
        if let url = URL(string: rawURL), let ck = Self.coverKey(url) {
            computed = ck
        } else if let url = URL(string: rawURL), let pid = Self.publicCoverDigest(url, source: source) {
            computed = pid
        } else if let cdn = Self.staticCDNDigest(forRawURL: rawURL, source: source) {
            computed = cdn
        } else {
            computed = Self.unwrapProxyURL(rawURL)
        }
        memoryDigestCache.setObject(computed as NSString, forKey: cacheKey)
        return computed
    }

    public nonisolated func memoryCover(rawURL: String, source: String, maxPixels: Int) -> CGImage? {
        guard !rawURL.isEmpty else { return nil }
        let digest = Self.memoryDigest(rawURL: rawURL, source: source)
        return decodedCover(source: source, digest: digest, minimum: Self.pixelBucket(maxPixels))
    }

    private nonisolated static func legacyKey(_ url: URL) -> String? {
        guard let key = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?
            .first(where: { $0.name == "legacy" })?.value, isCoverKey(key) else { return nil }
        return key
    }

    // Strip repair and the upstream URL. This path can only read local data.
    nonisolated static func localCover(_ raw: String) -> String? {
        if raw.hasPrefix("cached-cover:") { return raw }
        guard let url = URL(string: raw), let digest = coverKey(url) else { return nil }
        guard thumbnailMode(url) != nil else { return "cached-cover:" + digest }
        guard var parts = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return nil }
        let keep: Set<String> = ["cache", "ck", "token", "legacy", "source", "cover"]
        parts.queryItems = (parts.queryItems ?? []).filter { keep.contains($0.name) }
            + [URLQueryItem(name: "preview", value: "1")]
        return parts.url?.absoluteString
    }

    // Upgrade a local-only preview binding (from background bindPreview) into
    // a foreground display binding so uncached covers repair on demand instead
    // of sticking on 404 placeholders when carried over into live feeds.
    nonisolated static func displayCoverURL(_ raw: String, source cardSource: String = "", mediaID: String = "") -> String {
        guard let url = URL(string: raw),
              thumbnailMode(url) == .preview,
              var parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              var items = parts.queryItems else {
            return raw
        }
        let source = items.first(where: { $0.name == "source" })?.value ?? ""
        let cover = items.first(where: { $0.name == "cover" })?.value ?? ""
        guard cardSource.isEmpty || source.isEmpty || source == cardSource,
              mediaID.isEmpty || cover.isEmpty || cover == mediaID else { return raw }
        let mode = cardSource.isEmpty ? source : cardSource
        let id = mediaID.isEmpty ? cover : mediaID
        // Public posters already carry an ID-scoped key. Keep the legacy key
        // for installed clients, but never promote a mismatched binding.
        if ["hongguo", "fanqie", "ximalaya"].contains(mode) {
            guard source == mode, !cover.isEmpty else { return raw }
            items.removeAll { ["preview", "prefetch", "warm", "url", "repair"].contains($0.name) }
            parts.queryItems = items
            return parts.url?.absoluteString ?? raw
        }
        // Video warmups carry only cache, ck, token and preview. Keep preview
        // so Go checks the original variant before resolving a missing cover.
        guard isYouTubeVideo(mode, id) || (mode == "bili" && isBiliCoverID(id)) else { return raw }
        parts.queryItems = items.filter { ["cache", "ck", "token", "preview"].contains($0.name) } + [
            URLQueryItem(name: "source", value: mode),
            URLQueryItem(name: "cover", value: id),
            URLQueryItem(name: "repair", value: "1"),
        ]
        return parts.url?.absoluteString ?? raw
    }

    // Fill encoded storage only. The foreground decodes just the viewport.
    func warmPublicPoster(_ card: CoreMediaCard) async -> PosterWarmResult {
        #if canImport(MyDouyinCore)
        guard embedded, !Task.isCancelled, ["hongguo", "fanqie", "ximalaya"].contains(card.source), !card.isLive,
              let endpoint, let base = URL(string: endpoint.apiBaseUrl),
              let url = URL(string: card.cover), Self.thumbnailMode(url) != nil,
              url.scheme == base.scheme, url.host == base.host, url.port == base.port,
              var parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              let items = parts.queryItems, items.contains(URLQueryItem(name: "token", value: endpoint.token)),
              items.contains(URLQueryItem(name: "source", value: card.source)),
              items.contains(URLQueryItem(name: "cover", value: card.id)) else { return .failed }
        if let legacy = Self.legacyKey(url), !encodedCache.isEmpty, encodedCache.data(key: legacy) != nil { return .stored }
        parts.queryItems = items.filter { ["cache", "ck", "token", "source", "cover"].contains($0.name) }
            + [URLQueryItem(name: "prefetch", value: "1"), URLQueryItem(name: "warm", value: "1")]
        guard let target = parts.url else { return .failed }
        var request = URLRequest(url: target)
        request.setValue("Bearer " + endpoint.token, forHTTPHeaderField: "Authorization")
        guard let (body, status) = try? await CoreClient.embeddedData(for: request) else { return .failed }
        return PosterWarmResult(status: status, body: body)
        #else
        return .failed
        #endif
    }

    nonisolated static func pixelBucket(_ maxPixelDimension: Int) -> Int {
        let clamped = max(120, min(maxPixelDimension, 1440))
        if clamped <= 128 { return 128 }
        if clamped <= 256 { return 256 }
        if clamped <= 520 { return 520 }
        if clamped <= 640 { return 640 }
        if clamped <= 1024 { return 1024 }
        return 1440
    }

    // Prefer the smallest sufficient decoded cover. Larger views still
    // decode at their own resolution and previews never start a live fetch.
    private nonisolated func decodedCover(source: String, digest: String, minimum: Int) -> CGImage? {
        for size in [128, 256, 520, 640, 1024, 1440] where size >= minimum {
            if let hit = cache.object(forKey: "\(source)|\(size)|\(digest)" as NSString) {
                return hit.image
            }
        }
        return nil
    }

    func loadImage(rawURL: String, source: String, maxPixelDimension: Int = 520, prefetch: Bool = false) async -> CGImage? {
        await loadImage(rawURL: rawURL, source: source, maxPixelDimension: maxPixelDimension, prefetch: prefetch, backfillEncodedKey: nil)
    }

    private func loadImage(
        rawURL: String,
        source: String,
        maxPixelDimension: Int = 520,
        prefetch: Bool = false,
        backfillEncodedKey: String? = nil
    ) async -> CGImage? {
        guard !Task.isCancelled, !rawURL.isEmpty else { return nil }
        let bucketPx = Self.pixelBucket(maxPixelDimension)
        // Local recommendation previews have no live URL. A miss must not
        // trigger a detail request or share a failed flight with the live cover.
        if rawURL.hasPrefix("cached-cover:") {
            let key = String(rawURL.dropFirst("cached-cover:".count))
            guard Self.isCoverKey(key) else { return nil }
            let memoryKey = "\(source)|\(bucketPx)|\(key)"
            if let image = decodedCover(source: source, digest: key, minimum: bucketPx) { return image }
            let flightKey = "preview|\(memoryKey)"
            if var existing = inFlight[flightKey] {
                if !prefetch && existing.prefetch {
                    existing.prefetch = false
                    inFlight[flightKey] = existing
                }
                return await receive(existing, flightKey: flightKey, memoryKey: memoryKey)
            }
            let encodedCache = self.encodedCache
            let task = Task.detached(priority: prefetch ? .utility : .userInitiated) { () -> CGImage? in
                guard !Task.isCancelled,
                      let data = encodedCache.data(key: key),
                      !Task.isCancelled else { return nil }
                return Self.downsample(data: data, maxPixelDimension: bucketPx)
            }
            let flight = Flight(task: task, prefetch: prefetch)
            inFlight[flightKey] = flight
            return await receive(flight, flightKey: flightKey, memoryKey: memoryKey)
        }
        guard let targetURL = resolveURL(rawURL: rawURL, source: source) else { return nil }
        let base = endpoint.flatMap { URL(string: $0.apiBaseUrl) }
        let local = NetworkPrivacy.isCoreAddress(targetURL) && base?.scheme == targetURL.scheme && base?.host == targetURL.host && base?.port == targetURL.port
        let direct = embedded && local && targetURL.path == "/api/v1/image"
        let mode = local ? Self.thumbnailMode(targetURL) : nil
        let explicitDigest = local ? Self.coverKey(targetURL) : nil
        // Derive the exact same stable digest as memoryDigest(rawURL:source:) for both
        // local core proxy URLs and direct HTTPS CDN fallbacks (local == false).
        let derivedDigest: String? = (explicitDigest == nil && mode == nil)
            ? ((local ? Self.publicCoverDigest(targetURL, source: source) : nil)
                ?? Self.staticCDNDigest(forRawURL: rawURL, source: source))
            : nil
        let digest = explicitDigest ?? derivedDigest
        // Keep preview misses out of live flights. Go owns the only encoded copy.
        let nativeDigest = mode == nil ? digest : nil
        let legacy = mode != nil ? Self.legacyKey(targetURL) : nil
        // Share decoded CGImage across preview and live hits for the same key and pixel bucket.
        let cacheID = digest ?? Self.unwrapProxyURL(rawURL)
        let memoryKey = "\(source)|\(bucketPx)|\(cacheID)"
        if let image = decodedCover(source: source, digest: cacheID, minimum: bucketPx) {
            if let backfillEncodedKey, let existingKey = nativeDigest,
               let encoded = encodedCache.data(key: existingKey) {
                encodedCache.store(encoded, key: backfillEncodedKey)
            }
            return image
        }
        // A strict local preview must never suppress a concurrent visible repair.
        let repairs = mode == .preview && (URLComponents(url: targetURL, resolvingAgainstBaseURL: false)?.queryItems?
            .contains(URLQueryItem(name: "repair", value: "1")) == true) && !prefetch
        let flightScope = repairs ? "repair|" : (mode.map { "\($0.rawValue)|" } ?? "")
        let flightKey = "\(flightScope)\(memoryKey)"
        if var existing = inFlight[flightKey] {
            if !prefetch && existing.prefetch {
                existing.prefetch = false
                inFlight[flightKey] = existing
            }
            return await receive(existing, flightKey: flightKey, memoryKey: memoryKey)
        }

        // Coalesce encoded fetches across pixel buckets so concurrent views at
        // different resolutions share one network/core fetch and downsample independently.
        // Keep local speculative prefetches in their own flight namespace so visible
        // foreground cells never block behind Go's single-slot warmSlot or inherit
        // a throttled/cancelled speculative nil.
        let initialEndpoint = endpoint
        let dataFlightKey = "\(prefetch && local ? "prefetch|" : "")\(flightScope)\(source)|\(cacheID)"
        let dataFlight: DataFlight
        if var existing = dataInFlight[dataFlightKey] {
            if !prefetch && existing.prefetch {
                existing.prefetch = false
                dataInFlight[dataFlightKey] = existing
            }
            dataFlight = existing
        } else {
            let token = local ? endpoint?.token ?? "" : ""
            let encodedCache = self.encodedCache
            let clearGen = encodedCache.generation
            let session = local ? self.loopbackSession : self.session

            // Only tag our own loopback requests. Never forward credentials to a CDN.
            guard !prefetch || local else { return nil }
            let requestURL = prefetch ? targetURL.appending(queryItems: [URLQueryItem(name: "prefetch", value: "1")]) : targetURL
            let fetchTask = Task.detached(priority: prefetch ? .utility : .userInitiated) { () -> EncodedFetch? in
                guard !Task.isCancelled else { return nil }
                var req = URLRequest(url: requestURL)
                req.setValue("image/heic, image/heif, image/webp, image/*;q=0.8", forHTTPHeaderField: "Accept")
                if !token.isEmpty {
                    req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
                }
                if let key = nativeDigest ?? ((local && !encodedCache.isEmpty) ? legacy : nil),
                   let data = encodedCache.data(key: key) {
                    return EncodedFetch(data: data, clearGen: clearGen, needsPersist: false)
                }
                #if canImport(MyDouyinCore)
                if direct {
                    guard !Task.isCancelled, let (data, status) = try? await CoreClient.embeddedData(for: req),
                          (200..<300).contains(status), !data.isEmpty, !Task.isCancelled else { return nil }
                    return EncodedFetch(data: data, clearGen: clearGen, needsPersist: true)
                }
                #endif
                guard let (data, response) = try? await session.data(for: req),
                      let http = response as? HTTPURLResponse,
                      (200..<300).contains(http.statusCode),
                      !data.isEmpty, !Task.isCancelled else {
                    return nil
                }
                return EncodedFetch(data: data, clearGen: clearGen, needsPersist: true)
            }
            let created = DataFlight(task: fetchTask, prefetch: prefetch)
            dataInFlight[dataFlightKey] = created
            dataFlight = created
        }

        guard let fetched = await receiveData(dataFlight, flightKey: dataFlightKey), !Task.isCancelled else {
            // If the embedded Go core rebound its port/token while a foreground
            // image request was in flight, re-resolve once against the new endpoint.
            if direct, !prefetch, mode != .preview || repairs, !Task.isCancelled,
               let current = endpoint, current != initialEndpoint {
                return await loadImage(rawURL: rawURL, source: source, maxPixelDimension: maxPixelDimension, prefetch: false)
            }
            return nil
        }
        if let image = decodedCover(source: source, digest: cacheID, minimum: bucketPx) {
            return image
        }
        if let existing = inFlight[flightKey] {
            if !prefetch && existing.prefetch {
                inFlight[flightKey]?.prefetch = false
            }
            return await receive(existing, flightKey: flightKey, memoryKey: memoryKey)
        }
        let encodedCache = self.encodedCache
        let decodeTask = Task.detached(priority: prefetch ? .utility : .userInitiated) { () -> CGImage? in
            guard !Task.isCancelled else { return nil }
            // Decode/downsample directly via a single CGImageSource and persist only if valid.
            guard let image = Self.downsample(data: fetched.data, maxPixelDimension: bucketPx) else {
                return nil
            }
            if !Task.isCancelled {
                if fetched.claimPersist(), let digest = nativeDigest {
                    encodedCache.store(fetched.data, key: digest, expectedClearGen: fetched.clearGen)
                }
                if let backfillEncodedKey {
                    encodedCache.store(fetched.data, key: backfillEncodedKey, expectedClearGen: fetched.clearGen)
                }
            }
            return image
        }
        let flight = Flight(task: decodeTask, prefetch: prefetch)
        inFlight[flightKey] = flight
        return await receive(flight, flightKey: flightKey, memoryKey: memoryKey)
    }

    private func releaseData(_ consumer: UUID, key: String, flightID: UUID) {
        guard dataInFlight[key]?.id == flightID else { return }
        dataInFlight[key]?.consumers.remove(consumer)
        if dataInFlight[key]?.consumers.isEmpty == true {
            dataInFlight.removeValue(forKey: key)?.task.cancel()
        }
    }

    private func receiveData(_ flight: DataFlight, flightKey: String) async -> EncodedFetch? {
        let consumer = UUID()
        dataInFlight[flightKey]?.consumers.insert(consumer)
        let data = await withTaskCancellationHandler {
            await flight.task.value
        } onCancel: {
            Task { await self.releaseData(consumer, key: flightKey, flightID: flight.id) }
        }
        if let current = dataInFlight[flightKey], current.id == flight.id {
            dataInFlight[flightKey] = nil
        }
        return Task.isCancelled || flight.task.isCancelled ? nil : data
    }

    private func release(_ consumer: UUID, key: String, flightID: UUID) {
        guard inFlight[key]?.id == flightID else { return }
        inFlight[key]?.consumers.remove(consumer)
        if inFlight[key]?.consumers.isEmpty == true {
            inFlight.removeValue(forKey: key)?.task.cancel()
        }
    }

    private func receive(_ flight: Flight, flightKey: String, memoryKey: String) async -> CGImage? {
        let consumer = UUID()
        inFlight[flightKey]?.consumers.insert(consumer)
        let decoded = await withTaskCancellationHandler {
            await flight.task.value
        } onCancel: {
            Task { await self.release(consumer, key: flightKey, flightID: flight.id) }
        }
        // A memory warning or the final cancelled consumer invalidates this generation.
        if let current = inFlight[flightKey], current.id == flight.id {
            inFlight[flightKey] = nil
            if let decoded, !Task.isCancelled || current.consumers.contains(where: { $0 != consumer }) {
                cache.setObject(Box(decoded), forKey: memoryKey as NSString, cost: decoded.bytesPerRow * decoded.height)
            }
        }
        return Task.isCancelled || flight.task.isCancelled ? nil : decoded
    }

    enum ThumbnailMode: String, Sendable { case preview, live }

    nonisolated static func thumbnailMode(_ url: URL) -> ThumbnailMode? {
        guard coverKey(url) != nil,
              let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems,
              items.contains(where: { $0.name == "cache" && $0.value == "thumb-v1" }) else { return nil }
        return items.contains(where: { $0.name == "preview" && $0.value == "1" }) ? .preview : .live
    }

    // Embedded calls bypass URLSession. Keep only decoded-successful public covers
    // in the same bounded cache, without persisting local tokens or CDN signatures.
    nonisolated static func coverKey(_ url: URL) -> String? {
        guard NetworkPrivacy.isCoreAddress(url), url.path == "/api/v1/image",
              let key = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?
                .first(where: { $0.name == "ck" })?.value,
              isCoverKey(key)
        else { return nil }
        return key
    }

    private nonisolated static func isCoverKey(_ key: String) -> Bool {
        key.utf8.count == 64 && key.utf8.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
    }

    private nonisolated static func staticCDNDigest(_ proxyURL: URL, source: String) -> String? {
        guard proxyURL.path == "/api/v1/image",
              let rawUpstream = URLComponents(url: proxyURL, resolvingAgainstBaseURL: false)?.queryItems?
                .first(where: { $0.name == "url" })?.value?.trimmingCharacters(in: .whitespacesAndNewlines) else { return nil }
        return staticCDNDigest(forUpstreamURL: rawUpstream, source: source)
    }

    private nonisolated static func staticCDNDigest(forRawURL rawURL: String, source: String) -> String? {
        let candidate = unwrapProxyURL(rawURL)
        return staticCDNDigest(forUpstreamURL: candidate, source: source)
    }

    private nonisolated static let hexTable: [UInt8] = Array("0123456789abcdef".utf8)

    private nonisolated static func sha256Hex(_ input: String) -> String {
        let digest = SHA256.hash(data: Data(input.utf8))
        var out = [UInt8]()
        out.reserveCapacity(64)
        for byte in digest {
            out.append(hexTable[Int(byte >> 4)])
            out.append(hexTable[Int(byte & 0x0F)])
        }
        return String(decoding: out, as: UTF8.self)
    }

    nonisolated static func publicCoverDigest(_ proxyURL: URL, source: String) -> String? {
        guard NetworkPrivacy.isCoreAddress(proxyURL), proxyURL.path == "/api/v1/image",
              let items = URLComponents(url: proxyURL, resolvingAgainstBaseURL: false)?.queryItems,
              !items.contains(where: { $0.name == "url" }),
              let cover = items.first(where: { $0.name == "cover" })?.value, !cover.isEmpty else {
            return nil
        }
        let src = items.first(where: { $0.name == "source" })?.value ?? source
        guard !src.isEmpty else { return nil }
        return sha256Hex("cover-v1|\(src)|\(cover)")
    }

    private nonisolated static func staticCDNDigest(forUpstreamURL rawUpstream: String, source: String) -> String? {
        guard let upstream = URL(string: rawUpstream),
              upstream.scheme?.lowercased() == "https",
              upstream.user == nil,
              let host = upstream.host?.lowercased(), !host.isEmpty else { return nil }
        // Never cache expiring signed URLs under a static digest.
        let queryNames = Set((URLComponents(url: upstream, resolvingAgainstBaseURL: false)?.queryItems ?? []).map { $0.name.lowercased() })
        if queryNames.contains("x-signature") || queryNames.contains("x-expires") || queryNames.contains("token") || queryNames.contains("auth") {
            return nil
        }
        return sha256Hex("cdn-v1|\(source)|\(rawUpstream)")
    }

    nonisolated static func unwrapProxyURL(_ rawURL: String) -> String {
        let trimmed = rawURL.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty,
              let comps = URLComponents(string: trimmed),
              let host = comps.host?.lowercased(),
              (host == "127.0.0.1" || host == "localhost" || host == "::1"),
              comps.path == "/api/v1/image",
              let upstream = comps.queryItems?.first(where: { $0.name == "url" })?.value?.trimmingCharacters(in: .whitespacesAndNewlines),
              !upstream.isEmpty else {
            return trimmed
        }
        return upstream
    }

    nonisolated static func rebindLocalImageURL(_ proxy: URL, to endpoint: CoreEndpoint, base: URL) -> URL? {
        guard NetworkPrivacy.isCoreAddress(proxy), proxy.path == "/api/v1/image",
              var comps = URLComponents(url: proxy, resolvingAgainstBaseURL: false) else {
            return nil
        }
        comps.scheme = base.scheme
        comps.host = base.host
        comps.port = base.port
        var items = (comps.queryItems ?? []).filter { $0.name != "token" }
        items.append(URLQueryItem(name: "token", value: endpoint.token))
        comps.queryItems = items
        return comps.url
    }

    private func resolveURL(rawURL: String, source: String) -> URL? {
        // Keep the media ID and poster cache parameters across port/token rebinds
        // (e.g. after iOS background resume) without double-wrapping loopback URLs.
        if let endpoint, let base = URL(string: endpoint.apiBaseUrl),
           let proxy = URL(string: rawURL), NetworkPrivacy.isCoreAddress(proxy),
           proxy.path == "/api/v1/image" {
            if proxy.scheme == base.scheme, proxy.host == base.host, proxy.port == base.port,
               URLComponents(url: proxy, resolvingAgainstBaseURL: false)?.queryItems?
                .contains(where: { $0.name == "token" && $0.value == endpoint.token }) == true {
                return proxy
            }
            if let rebound = Self.rebindLocalImageURL(proxy, to: endpoint, base: base) {
                return rebound
            }
        }
        let candidate = Self.unwrapProxyURL(rawURL)
        guard let parsed = URL(string: candidate) else { return nil }
        if let endpoint,
           let base = URL(string: endpoint.apiBaseUrl),
           let scheme = parsed.scheme?.lowercased(),
           scheme == "http" || scheme == "https" {
            if NetworkPrivacy.isCoreAddress(parsed), parsed.scheme == base.scheme, parsed.host == base.host, parsed.port == base.port {
                return parsed
            }
            var imageEndpoint = base
            if !imageEndpoint.path.hasSuffix("/api/v1") {
                imageEndpoint.appendPathComponent("api", isDirectory: true)
                imageEndpoint.appendPathComponent("v1", isDirectory: true)
            }
            imageEndpoint.appendPathComponent("image", isDirectory: false)
            var comps = URLComponents(url: imageEndpoint, resolvingAgainstBaseURL: false)
            var items = [
                URLQueryItem(name: "url", value: candidate),
                URLQueryItem(name: "source", value: source),
                URLQueryItem(name: "token", value: endpoint.token),
            ]
            // Preserve validated ck digest across port/token rewrites so memoryCover
            // and loadImage stay on the exact same NSCache & encodedCache key.
            if let oldProxy = URL(string: rawURL), let ck = Self.coverKey(oldProxy) {
                items.append(URLQueryItem(name: "ck", value: ck))
            }
            comps?.queryItems = items
            return comps?.url ?? parsed
        }
        return parsed
    }

    nonisolated static func downsample(data: Data, maxPixelDimension: Int) -> CGImage? {
        let sourceOpts: [CFString: Any] = [
            kCGImageSourceShouldCache: false,
        ]
        guard let source = CGImageSourceCreateWithData(data as CFData, sourceOpts as CFDictionary) else {
            return nil
        }
        let thumbOpts: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceShouldCacheImmediately: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: maxPixelDimension,
        ]
        return CGImageSourceCreateThumbnailAtIndex(source, 0, thumbOpts as CFDictionary)
    }
}
