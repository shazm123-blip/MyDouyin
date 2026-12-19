import CoreGraphics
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

    private let cache: NSCache<NSString, Box> = {
        let c = NSCache<NSString, Box>()
        c.countLimit = 180
        #if os(macOS)
        c.totalCostLimit = 64 * 1024 * 1024
        #else
        c.totalCostLimit = 32 * 1024 * 1024
        #endif
        return c
    }()

    private var endpoint: CoreEndpoint?
    private var embedded = false
    private let session: URLSession
    private let encodedCache: URLCache
    private struct Flight {
        let id = UUID()
        let task: Task<CGImage?, Never>
        var consumers = Set<UUID>()
    }
    private var inFlight: [String: Flight] = [:]

    public init() {
        let cfg = CoreClient.loopbackConfiguration(.default)
        cfg.timeoutIntervalForRequest = 20
        cfg.requestCachePolicy = .useProtocolCachePolicy
        let cachesDir = (try? FileManager.default.url(
            for: .cachesDirectory,
            in: .userDomainMask,
            appropriateFor: nil,
            create: true
        ))?.appending(path: "MyDouyinCovers", directoryHint: .isDirectory)
        encodedCache = URLCache(
            memoryCapacity: 4 * 1024 * 1024,
            diskCapacity: 50 * 1024 * 1024,
            directory: cachesDir
        )
        cfg.urlCache = encodedCache
        self.session = URLSession(configuration: cfg, delegate: PrivateRequestDelegate.shared, delegateQueue: nil)
    }

    public func configure(endpoint: CoreEndpoint?, embedded: Bool = false) {
        self.embedded = embedded
        self.endpoint = endpoint.flatMap { value in
            guard let base = URL(string: value.apiBaseUrl), NetworkPrivacy.isCoreAddress(base),
                  base.query == nil, base.fragment == nil else { return nil }
            return value
        }
    }

    public func clearMemory() {
        cache.removeAllObjects()
        for flight in inFlight.values { flight.task.cancel() }
        inFlight.removeAll()
    }

    nonisolated static func coverCandidates(_ rawURL: String, source: String, mediaID: String, previous: String) -> [String] {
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
        for candidate in Self.coverCandidates(rawURL, source: source, mediaID: mediaID, previous: previous) {
            guard !Task.isCancelled else { return nil }
            if let image = await loadImage(rawURL: candidate, source: source, maxPixelDimension: maxPixels) {
                return image
            }
        }
        return nil
    }

    public func loadImage(rawURL: String, source: String, maxPixelDimension: Int = 520) async -> CGImage? {
        guard !Task.isCancelled, !rawURL.isEmpty else { return nil }
        let clampedPx = max(120, min(maxPixelDimension, 1440))
        guard let targetURL = resolveURL(rawURL: rawURL, source: source) else { return nil }
        let base = endpoint.flatMap { URL(string: $0.apiBaseUrl) }
        let local = NetworkPrivacy.isCoreAddress(targetURL) && base?.scheme == targetURL.scheme && base?.host == targetURL.host && base?.port == targetURL.port
        let direct = embedded && local && targetURL.path == "/api/v1/image"
        let digest = direct ? Self.coverKey(targetURL) : nil
        let cacheKey = "\(source)|\(clampedPx)|\(digest ?? rawURL)"
        if let hit = cache.object(forKey: cacheKey as NSString) {
            return hit.image
        }
        if let existing = inFlight[cacheKey] {
            return await receive(existing, key: cacheKey)
        }

        let token = local ? endpoint?.token ?? "" : ""
        let encodedCache = self.encodedCache
        let session = self.session

        let task = Task.detached(priority: .userInitiated) { () -> CGImage? in
            guard !Task.isCancelled else { return nil }
            var req = URLRequest(url: targetURL)
            req.setValue("image/heic, image/heif, image/webp, image/*;q=0.8", forHTTPHeaderField: "Accept")
            if !token.isEmpty {
                req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
            }
            #if canImport(MyDouyinCore)
            if direct {
                if let digest, let data = Self.cachedCover(key: digest, cache: encodedCache),
                   let image = Self.downsample(data: data, maxPixelDimension: clampedPx) {
                    return image
                }
                guard !Task.isCancelled, let (data, status) = try? await CoreClient.embeddedData(for: req),
                      (200..<300).contains(status), !Task.isCancelled,
                      let image = Self.downsample(data: data, maxPixelDimension: clampedPx) else { return nil }
                if let digest, !Task.isCancelled {
                    Self.storeCover(data, key: digest, cache: encodedCache)
                }
                return image
            }
            #endif
            guard let (data, response) = try? await session.data(for: req),
                  let http = response as? HTTPURLResponse,
                  (200..<300).contains(http.statusCode),
                  !data.isEmpty else {
                return nil
            }
            return Task.isCancelled ? nil : Self.downsample(data: data, maxPixelDimension: clampedPx)
        }

        let flight = Flight(task: task)
        inFlight[cacheKey] = flight
        return await receive(flight, key: cacheKey)
    }

    private func release(_ consumer: UUID, key: String, flightID: UUID) {
        guard inFlight[key]?.id == flightID else { return }
        inFlight[key]?.consumers.remove(consumer)
        if inFlight[key]?.consumers.isEmpty == true {
            inFlight.removeValue(forKey: key)?.task.cancel()
        }
    }

    private func receive(_ flight: Flight, key: String) async -> CGImage? {
        let consumer = UUID()
        inFlight[key]?.consumers.insert(consumer)
        let decoded = await withTaskCancellationHandler {
            await flight.task.value
        } onCancel: {
            Task { await self.release(consumer, key: key, flightID: flight.id) }
        }
        // A memory warning or the final cancelled consumer invalidates this generation.
        if let current = inFlight[key], current.id == flight.id {
            inFlight[key] = nil
            if let decoded, !Task.isCancelled || current.consumers.contains(where: { $0 != consumer }) {
                cache.setObject(Box(decoded), forKey: key as NSString, cost: decoded.bytesPerRow * decoded.height)
            }
        }
        return Task.isCancelled || flight.task.isCancelled ? nil : decoded
    }

    // Embedded calls bypass URLSession. Keep only decoded-successful public covers
    // in the same bounded cache, without persisting local tokens or CDN signatures.
    nonisolated static func coverKey(_ url: URL) -> String? {
        guard NetworkPrivacy.isCoreAddress(url), url.path == "/api/v1/image",
              let key = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?
                .first(where: { $0.name == "ck" })?.value,
              key.utf8.count == 64, key.utf8.allSatisfy({ (48...57).contains($0) || (97...102).contains($0) })
        else { return nil }
        return key
    }

    nonisolated static func cachedCover(key: String, cache: URLCache, now: Date = Date()) -> Data? {
        guard let url = URL(string: "https://covers.invalid/\(key)"),
              let entry = cache.cachedResponse(for: URLRequest(url: url)),
              let response = entry.response as? HTTPURLResponse,
              let value = response.value(forHTTPHeaderField: "X-Cover-Time"),
              let time = Double(value), (0..<86400).contains(now.timeIntervalSince1970 - time)
        else { return nil }
        return entry.data
    }

    nonisolated static func storeCover(_ data: Data, key: String, cache: URLCache, now: Date = Date()) {
        guard data.count <= 2 * 1024 * 1024,
              let url = URL(string: "https://covers.invalid/\(key)"),
              let response = HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil,
                  headerFields: ["X-Cover-Time": String(now.timeIntervalSince1970), "Cache-Control": "private, max-age=86400"])
        else { return }
        cache.storeCachedResponse(CachedURLResponse(response: response, data: data), for: URLRequest(url: url))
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

    private func resolveURL(rawURL: String, source: String) -> URL? {
        // Keep the media ID for renewal. Rebuild stale proxies below without
        // copying their credentials to a different endpoint.
        if let endpoint, let base = URL(string: endpoint.apiBaseUrl),
           let proxy = URL(string: rawURL), NetworkPrivacy.isCoreAddress(proxy),
           proxy.scheme == base.scheme, proxy.host == base.host, proxy.port == base.port,
           proxy.path == "/api/v1/image",
           URLComponents(url: proxy, resolvingAgainstBaseURL: false)?.queryItems?
            .contains(where: { $0.name == "token" && $0.value == endpoint.token }) == true {
            return proxy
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
            comps?.queryItems = [
                URLQueryItem(name: "url", value: candidate),
                URLQueryItem(name: "source", value: source),
                URLQueryItem(name: "token", value: endpoint.token),
            ]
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
