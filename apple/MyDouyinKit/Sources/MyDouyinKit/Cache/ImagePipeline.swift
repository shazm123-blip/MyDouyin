import CoreGraphics
import CryptoKit
import Foundation
import ImageIO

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
    private final class Decoded: NSCache<NSString, Box>, @unchecked Sendable {}
    private nonisolated let cache: Decoded = {
        let c = Decoded()
        c.countLimit = 180
        #if os(macOS)
        c.totalCostLimit = 60 * 1024 * 1024
        #else
        c.totalCostLimit = 28 * 1024 * 1024
        #endif
        return c
    }()

    private var endpoint: CoreEndpoint?
    private var embedded = false
    private let session: URLSession
    private let loopbackSession: URLSession
    private let encodedCache: URLCache
    private let persistClearFloor: Bool
    private struct Flight {
        let id = UUID()
        let task: Task<CGImage?, Never>
        var consumers = Set<UUID>()
        var prefetch: Bool
    }
    private struct DataFlight {
        let id = UUID()
        let task: Task<Data?, Never>
        var consumers = Set<UUID>()
        var prefetch: Bool
    }
    private var inFlight: [String: Flight] = [:]
    private var dataInFlight: [String: DataFlight] = [:]

    public init(cacheDirectory: URL? = nil) {
        let cfg = CoreClient.loopbackConfiguration(.default)
        cfg.timeoutIntervalForRequest = 20
        cfg.requestCachePolicy = .useProtocolCachePolicy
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
        encodedCache = URLCache(
            memoryCapacity: encodedMemCapacity,
            diskCapacity: 50 * 1024 * 1024,
            directory: cachesDir
        )
        persistClearFloor = (cacheDirectory == nil)
        if persistClearFloor {
            let saved = UserDefaults.standard.double(forKey: Self.persistedClearFloorKey)
            if saved > 0 {
                Self.restoreClearFloor(saved, for: encodedCache)
            }
        }
        cfg.urlCache = encodedCache
        self.session = URLSession(configuration: cfg, delegate: PrivateRequestDelegate.shared, delegateQueue: nil)
        // Loopback fetches carry ephemeral ports, Bearer tokens, and prefetch=1
        // query params; keep them out of URLCache and persist validated bytes
        // explicitly under clean digest keys via storeCover.
        let loopbackCfg = CoreClient.loopbackConfiguration(.ephemeral)
        loopbackCfg.timeoutIntervalForRequest = 20
        loopbackCfg.requestCachePolicy = .reloadIgnoringLocalCacheData
        loopbackCfg.urlCache = nil
        self.loopbackSession = URLSession(configuration: loopbackCfg, delegate: PrivateRequestDelegate.shared, delegateQueue: nil)
    }

    public func configure(endpoint: CoreEndpoint?, embedded: Bool = false) {
        self.embedded = embedded
        self.endpoint = endpoint.flatMap { value in
            guard let base = URL(string: value.apiBaseUrl), NetworkPrivacy.isCoreAddress(base),
                  base.query == nil, base.fragment == nil else { return nil }
            return value
        }
    }

    public var diskUsageBytes: Int64 {
        Self.isClearedEmpty(encodedCache) ? 0 : Int64(encodedCache.currentDiskUsage)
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
        Self.storeCover(data, key: key, cache: encodedCache)
    }

    public func clearDiskCache() {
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
        Self.markCleared(encodedCache, persist: persistClearFloor)
        Self.urlCacheLock.withLock {
            encodedCache.removeAllCachedResponses()
        }
    }

    func clearEncodedCache() {
        Self.markCleared(encodedCache, persist: persistClearFloor)
        Self.urlCacheLock.withLock {
            encodedCache.removeAllCachedResponses()
        }
    }

    nonisolated static func coverCandidates(_ rawURL: String, source: String, mediaID: String, previous: String) -> [String] {
        // A recommendation snapshot is cache-only, including on YouTube.
        if rawURL.hasPrefix("cached-cover:") || URL(string: rawURL).map({ thumbnailMode($0) == .preview }) == true {
            return [rawURL]
        }
        var result: [String] = []
        for value in [rawURL, previous] {
            let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty && !result.contains(trimmed) { result.append(trimmed) }
        }
        if source == AppleMode.youtube.rawValue, mediaID.utf8.count == 11,
           mediaID.utf8.allSatisfy({ (65...90).contains($0) || (97...122).contains($0) || (48...57).contains($0) || $0 == 45 || $0 == 95 }) {
            for size in ["hqdefault", "mqdefault"] {
                let url = "https://i.ytimg.com/vi/\(mediaID)/\(size).jpg"
                if !result.contains(where: { unwrapProxyURL($0) == url }) { result.append(url) }
            }
        }
        return result
    }

    public func loadCover(rawURL: String, source: String, mediaID: String, previous: String, maxPixels: Int) async -> CGImage? {
        let candidates = Self.coverCandidates(rawURL, source: source, mediaID: mediaID, previous: previous)
        for (idx, candidate) in candidates.enumerated() {
            guard !Task.isCancelled else { return nil }
            if let image = await loadImage(rawURL: candidate, source: source, maxPixelDimension: maxPixels) {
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
        !covers.isEmpty && covers.allSatisfy { raw in
            guard !Task.isCancelled, raw.hasPrefix("cached-cover:") else { return false }
            let key = String(raw.dropFirst("cached-cover:".count))
            return Self.isCoverKey(key) && Self.hasCachedCover(key: key, cache: encodedCache)
        }
    }

    private nonisolated static func memoryDigest(rawURL: String, source: String) -> String {
        if rawURL.hasPrefix("cached-cover:") {
            return String(rawURL.dropFirst("cached-cover:".count))
        }
        if let url = URL(string: rawURL) {
            if let ck = Self.coverKey(url) { return ck }
            if let pid = Self.publicCoverDigest(url, source: source) { return pid }
        }
        if let cdn = Self.staticCDNDigest(forRawURL: rawURL, source: source) {
            return cdn
        }
        return rawURL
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
    nonisolated static func displayCoverURL(_ raw: String) -> String {
        guard let url = URL(string: raw),
              thumbnailMode(url) == .preview,
              var parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              var items = parts.queryItems else {
            return raw
        }
        let source = items.first(where: { $0.name == "source" })?.value ?? ""
        let cover = items.first(where: { $0.name == "cover" })?.value ?? ""
        guard !cover.isEmpty else { return raw }
        if ["hongguo", "fanqie", "ximalaya"].contains(source) {
            items.removeAll { $0.name == "preview" }
            parts.queryItems = items
            return parts.url?.absoluteString ?? raw
        }
        if (source == "bili" || source == "youtube"),
           !items.contains(where: { $0.name == "repair" && $0.value == "1" }) {
            items.append(URLQueryItem(name: "repair", value: "1"))
            parts.queryItems = items
            return parts.url?.absoluteString ?? raw
        }
        return raw
    }

    // Fill encoded storage only. The foreground decodes just the viewport.
    func warmPublicPoster(_ card: CoreMediaCard) async -> Bool {
        #if canImport(MyDouyinCore)
        guard embedded, !Task.isCancelled, ["hongguo", "fanqie", "ximalaya"].contains(card.source), !card.isLive,
              let endpoint, let base = URL(string: endpoint.apiBaseUrl),
              let url = URL(string: card.cover), Self.thumbnailMode(url) != nil,
              url.scheme == base.scheme, url.host == base.host, url.port == base.port,
              var parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              let items = parts.queryItems, items.contains(URLQueryItem(name: "token", value: endpoint.token)),
              items.contains(URLQueryItem(name: "source", value: card.source)),
              items.contains(URLQueryItem(name: "cover", value: card.id)) else { return false }
        if let legacy = Self.legacyKey(url), Self.hasCachedCover(key: legacy, cache: encodedCache) { return true }
        parts.queryItems = items.filter { ["cache", "ck", "token", "source", "cover"].contains($0.name) }
            + [URLQueryItem(name: "prefetch", value: "1"), URLQueryItem(name: "warm", value: "1")]
        guard let target = parts.url else { return false }
        var request = URLRequest(url: target)
        request.setValue("Bearer " + endpoint.token, forHTTPHeaderField: "Authorization")
        return (try? await CoreClient.embeddedData(for: request).1) == 200
        #else
        return false
        #endif
    }

    nonisolated static func pixelBucket(_ maxPixelDimension: Int) -> Int {
        let clamped = max(120, min(maxPixelDimension, 1440))
        if clamped <= 256 { return 256 }
        if clamped <= 520 { return 520 }
        if clamped <= 640 { return 640 }
        if clamped <= 1024 { return 1024 }
        return 1440
    }

    // Prefer the smallest sufficient decoded cover. Larger views still
    // decode at their own resolution and previews never start a live fetch.
    private nonisolated func decodedCover(source: String, digest: String, minimum: Int) -> CGImage? {
        for size in [256, 520, 640, 1024, 1440] where size >= minimum {
            if let hit = cache.object(forKey: "\(source)|\(size)|\(digest)" as NSString) {
                return hit.image
            }
        }
        return nil
    }

    public func loadImage(rawURL: String, source: String, maxPixelDimension: Int = 520, prefetch: Bool = false) async -> CGImage? {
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
                      let data = Self.cachedCover(key: key, cache: encodedCache),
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
        // For non-ck static HTTPS CDN covers or cover-ID proxy URLs (publicCoverURL / dramaCoverURL),
        // derive a stable digest so they still hit encodedCache across restarts and port rebinds.
        let derivedDigest: String? = (explicitDigest == nil && mode == nil && local)
            ? (Self.publicCoverDigest(targetURL, source: source) ?? Self.staticCDNDigest(targetURL, source: source))
            : nil
        let digest = explicitDigest ?? derivedDigest
        // Keep preview misses out of live flights. Go owns the only encoded copy.
        let nativeDigest = mode == nil ? digest : nil
        let legacy = mode != nil ? Self.legacyKey(targetURL) : nil
        // Share decoded CGImage across preview and live hits for the same key and pixel bucket.
        let cacheID = digest ?? rawURL
        let memoryKey = "\(source)|\(bucketPx)|\(cacheID)"
        if let image = decodedCover(source: source, digest: cacheID, minimum: bucketPx) {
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
            let clearGen = Self.clearGeneration(for: encodedCache)
            let session = local ? self.loopbackSession : self.session

            // Only tag our own loopback requests. Never forward credentials to a CDN.
            guard !prefetch || local else { return nil }
            let requestURL = prefetch ? targetURL.appending(queryItems: [URLQueryItem(name: "prefetch", value: "1")]) : targetURL
            let fetchTask = Task.detached(priority: prefetch ? .utility : .userInitiated) { () -> Data? in
                guard !Task.isCancelled else { return nil }
                var req = URLRequest(url: requestURL)
                req.setValue("image/heic, image/heif, image/webp, image/*;q=0.8", forHTTPHeaderField: "Accept")
                if !token.isEmpty {
                    req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
                }
                if local, let key = nativeDigest ?? legacy,
                   let data = Self.cachedCover(key: key, cache: encodedCache) {
                    return data
                }
                #if canImport(MyDouyinCore)
                if direct {
                    guard !Task.isCancelled, let (data, status) = try? await CoreClient.embeddedData(for: req),
                          (200..<300).contains(status), !data.isEmpty, !Task.isCancelled else { return nil }
                    // Validate decodability before persisting to encoded cache.
                    guard Self.isValidEncodedImage(data) else { return nil }
                    if let digest = nativeDigest, !Task.isCancelled {
                        Self.storeCover(data, key: digest, cache: encodedCache, expectedClearGen: clearGen)
                    }
                    return data
                }
                #endif
                guard let (data, response) = try? await session.data(for: req),
                      let http = response as? HTTPURLResponse,
                      (200..<300).contains(http.statusCode),
                      !data.isEmpty, !Task.isCancelled,
                      Self.isValidEncodedImage(data) else {
                    return nil
                }
                if local, let digest = nativeDigest, !Task.isCancelled {
                    Self.storeCover(data, key: digest, cache: encodedCache, expectedClearGen: clearGen)
                } else if !local, !Task.isCancelled {
                    Self.markPopulated(encodedCache, expectedClearGen: clearGen)
                }
                return data
            }
            let created = DataFlight(task: fetchTask, prefetch: prefetch)
            dataInFlight[dataFlightKey] = created
            dataFlight = created
        }

        guard let encodedData = await receiveData(dataFlight, flightKey: dataFlightKey), !Task.isCancelled else {
            // If the embedded Go core rebound its port/token while a foreground
            // image request was in flight, re-resolve once against the new endpoint.
            if direct, !prefetch, mode != .preview, !Task.isCancelled,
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
        let decodeTask = Task.detached(priority: prefetch ? .utility : .userInitiated) { () -> CGImage? in
            guard !Task.isCancelled else { return nil }
            return Self.downsample(data: encodedData, maxPixelDimension: bucketPx)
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

    private func receiveData(_ flight: DataFlight, flightKey: String) async -> Data? {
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

    private nonisolated static func isValidEncodedImage(_ data: Data) -> Bool {
        guard let source = CGImageSourceCreateWithData(data as CFData, [kCGImageSourceShouldCache: false] as CFDictionary) else {
            return false
        }
        return CGImageSourceGetCount(source) > 0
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

    // Serialize URLCache reads, stores, and removeAllCachedResponses() so
    // concurrent CFNetwork cache mutations never race or invalidate entries mid-read.
    private static let urlCacheLock = NSLock()
    private static let clearFloorLock = NSLock()
    private static let persistedClearFloorKey = "MyDouyinKit.ImagePipeline.clearFloor"
    private nonisolated(unsafe) static var clearFloors: [ObjectIdentifier: TimeInterval] = [:]
    private nonisolated(unsafe) static var clearGenerations: [ObjectIdentifier: UInt64] = [:]
    private nonisolated(unsafe) static var clearedEmptyCaches: Set<ObjectIdentifier> = []

    private nonisolated static func restoreClearFloor(_ ts: TimeInterval, for cache: URLCache) {
        let id = ObjectIdentifier(cache)
        clearFloorLock.withLock {
            clearFloors[id] = max(clearFloors[id] ?? 0, ts)
        }
    }

    private nonisolated static func markCleared(_ cache: URLCache, now: Date = Date(), persist: Bool = false) {
        let id = ObjectIdentifier(cache)
        let ts = now.timeIntervalSince1970
        clearFloorLock.withLock {
            clearFloors[id] = max(clearFloors[id] ?? 0, ts)
            clearGenerations[id, default: 0] &+= 1
            clearedEmptyCaches.insert(id)
        }
        if persist {
            UserDefaults.standard.set(ts, forKey: persistedClearFloorKey)
        }
    }

    private nonisolated static func clearGeneration(for cache: URLCache) -> UInt64 {
        let id = ObjectIdentifier(cache)
        return clearFloorLock.withLock { clearGenerations[id] ?? 0 }
    }

    private nonisolated static func markPopulated(_ cache: URLCache, expectedClearGen: UInt64? = nil) {
        let id = ObjectIdentifier(cache)
        clearFloorLock.withLock {
            if let expectedClearGen, (clearGenerations[id] ?? 0) != expectedClearGen { return }
            _ = clearedEmptyCaches.remove(id)
        }
    }

    private nonisolated static func isClearedEmpty(_ cache: URLCache) -> Bool {
        let id = ObjectIdentifier(cache)
        return clearFloorLock.withLock { clearedEmptyCaches.contains(id) }
    }

    private nonisolated static func clearFloor(for cache: URLCache) -> TimeInterval {
        let id = ObjectIdentifier(cache)
        return clearFloorLock.withLock { clearFloors[id] ?? 0 }
    }

    nonisolated static func hasCachedCover(key: String, cache: URLCache, now: Date? = nil) -> Bool {
        guard let url = URL(string: "https://covers.invalid/\(key)") else { return false }
        let request = URLRequest(url: url)
        let floor = clearFloor(for: cache)
        return urlCacheLock.withLock {
            guard let entry = cache.cachedResponse(for: request) else { return false }
            guard let response = entry.response as? HTTPURLResponse,
                  let value = response.value(forHTTPHeaderField: "X-Cover-Time"),
                  let time = Double(value),
                  time > floor,
                  (0..<86400).contains((now ?? Date()).timeIntervalSince1970 - time)
            else {
                cache.removeCachedResponse(for: request)
                return false
            }
            return !entry.data.isEmpty
        }
    }

    nonisolated static func cachedCover(key: String, cache: URLCache, now: Date? = nil) -> Data? {
        guard let url = URL(string: "https://covers.invalid/\(key)") else { return nil }
        let request = URLRequest(url: url)
        let floor = clearFloor(for: cache)
        return urlCacheLock.withLock {
            guard let entry = cache.cachedResponse(for: request) else { return nil }
            guard let response = entry.response as? HTTPURLResponse,
                  let value = response.value(forHTTPHeaderField: "X-Cover-Time"),
                  let time = Double(value),
                  time > floor,
                  (0..<86400).contains((now ?? Date()).timeIntervalSince1970 - time)
            else {
                cache.removeCachedResponse(for: request)
                return nil
            }
            return entry.data
        }
    }

    nonisolated static func storeCover(_ data: Data, key: String, cache: URLCache, now: Date = Date(), expectedClearGen: UInt64? = nil) {
        guard !data.isEmpty, data.count <= 2 * 1024 * 1024,
              let url = URL(string: "https://covers.invalid/\(key)")
        else { return }
        let ts = now.timeIntervalSince1970
        guard let response = HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil,
                  headerFields: ["X-Cover-Time": String(ts), "Cache-Control": "private, max-age=86400"])
        else { return }
        urlCacheLock.withLock {
            // Abort if clearDiskCache() ran after this fetch began.
            if let expectedClearGen, clearGeneration(for: cache) != expectedClearGen { return }
            let floor = clearFloor(for: cache)
            if expectedClearGen != nil && ts <= floor { return }
            let request = URLRequest(url: url)
            if let old = cache.cachedResponse(for: request),
               let http = old.response as? HTTPURLResponse,
               let value = http.value(forHTTPHeaderField: "X-Cover-Time"),
               let time = Double(value),
               time > floor,
               (0..<86400).contains(ts - time),
               old.data.count == data.count {
                markPopulated(cache, expectedClearGen: expectedClearGen)
                return
            }
            cache.storeCachedResponse(CachedURLResponse(response: response, data: data), for: request)
            markPopulated(cache, expectedClearGen: expectedClearGen)
        }
    }

    public nonisolated static func unwrapProxyURL(_ rawURL: String) -> String {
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

    public nonisolated static func downsample(data: Data, maxPixelDimension: Int) -> CGImage? {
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
