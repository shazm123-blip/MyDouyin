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
    private let session: URLSession
    private var inFlight: [String: Task<CGImage?, Never>] = [:]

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
        cfg.urlCache = URLCache(
            memoryCapacity: 4 * 1024 * 1024,
            diskCapacity: 50 * 1024 * 1024,
            directory: cachesDir
        )
        self.session = URLSession(configuration: cfg)
    }

    public func configure(endpoint: CoreEndpoint?) {
        self.endpoint = endpoint
    }

    public func clearMemory() {
        cache.removeAllObjects()
    }

    public func loadImage(rawURL: String, source: String, maxPixelDimension: Int = 520) async -> CGImage? {
        guard !rawURL.isEmpty else { return nil }
        let clampedPx = max(120, min(maxPixelDimension, 1440))
        let cacheKey = "\(source)|\(clampedPx)|\(rawURL)"
        if let hit = cache.object(forKey: cacheKey as NSString) {
            return hit.image
        }
        if let existing = inFlight[cacheKey] {
            return await existing.value
        }

        let resolvedURL = resolveURL(rawURL: rawURL, source: source)
        guard let targetURL = resolvedURL else { return nil }
        let token = endpoint?.token ?? ""
        let session = self.session

        let task = Task.detached(priority: .userInitiated) { () -> CGImage? in
            var req = URLRequest(url: targetURL)
            req.setValue("image/heic, image/heif, image/webp, image/*;q=0.8", forHTTPHeaderField: "Accept")
            if !token.isEmpty {
                req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
            }
            guard let (data, response) = try? await session.data(for: req),
                  let http = response as? HTTPURLResponse,
                  (200..<300).contains(http.statusCode),
                  !data.isEmpty else {
                return nil
            }
            return Self.downsample(data: data, maxPixelDimension: clampedPx)
        }

        inFlight[cacheKey] = task
        let decoded = await task.value
        inFlight[cacheKey] = nil

        if let decoded {
            let cost = decoded.bytesPerRow * decoded.height
            cache.setObject(Box(decoded), forKey: cacheKey as NSString, cost: cost)
        }
        return decoded
    }

    /// Unwraps ephemeral Go Core loopback `/api/v1/image?url=...` proxy URLs back to their
    /// original upstream URL so persisted covers (e.g. OfflineBookCache) survive port/token changes.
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
        let candidate = Self.unwrapProxyURL(rawURL)
        guard let parsed = URL(string: candidate) else { return nil }
        if let endpoint,
           let base = URL(string: endpoint.apiBaseUrl),
           let scheme = parsed.scheme?.lowercased(),
           scheme == "http" || scheme == "https" {
            if parsed.host == base.host && parsed.port == base.port {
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
