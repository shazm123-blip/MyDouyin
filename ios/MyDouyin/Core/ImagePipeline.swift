import CryptoKit
import Foundation
import ImageIO
import UIKit

enum ImagePipelineError: Error, Equatable {
    case badStatus(Int)
    case undecodable
}

/// Decoded images by cache key. NSCache is thread-safe (Apple's NSCache docs), which
/// lets cells read it synchronously from the main thread while the pipeline fills it.
private final class ImageMemoryCache: @unchecked Sendable {
    private let cache = NSCache<NSString, UIImage>()

    init(costLimit: Int) {
        cache.totalCostLimit = costLimit
    }

    subscript(key: String) -> UIImage? {
        cache.object(forKey: key as NSString)
    }

    func set(_ image: UIImage, for key: String, cost: Int) {
        cache.setObject(image, forKey: key as NSString, cost: cost)
    }

    func removeAll() {
        cache.removeAllObjects()
    }
}

/// Loads cover and avatar images: core image-proxy URLs on loopback without the
/// system proxy and with the core's token, HEIC decoded & downsampled natively
/// via ImageIO, a real-RGBA-byte-budgeted memory cache, and a bounded disk cache
/// in Caches/ImageCache.
actor ImagePipeline {
    static let shared = ImagePipeline()

    /// HEIC first: the core then sends Hongguo's HEIC covers as they are instead of transcoding them.
    static let acceptHeader = "image/heic, image/jpeg, image/png, */*"

    /// Caps default decode dimensions so giant 4K covers never trigger iOS Jetsam kills.
    static let defaultMaxPixelDimension = 1600

    /// Standard decoded pixel tiers shared by views and collection prefetchers so
    /// prefetched bitmaps hit memory without duplicating nearly identical sizes.
    static let standardPixelTiers = [160, 320, 640, 960, defaultMaxPixelDimension]

    static func bucketedPixelSize(for targetPixelSize: CGSize?) -> CGSize? {
        guard let targetPixelSize else { return nil }
        let longest = max(targetPixelSize.width, targetPixelSize.height)
        guard longest.isFinite, longest > 0 else { return nil }
        let needed = Int(min(ceil(longest), CGFloat(defaultMaxPixelDimension)))
        let bucket = standardPixelTiers.first { $0 >= needed } ?? defaultMaxPixelDimension
        return CGSize(width: bucket, height: bucket)
    }

    static func cardPrefetchPixelSize(scale: CGFloat) -> CGSize {
        let longest = 300 * max(scale, 2.0)
        return bucketedPixelSize(for: CGSize(width: longest, height: longest))
            ?? CGSize(width: defaultMaxPixelDimension, height: defaultMaxPixelDimension)
    }

    static func avatarPrefetchPixelSize(scale: CGFloat) -> CGSize {
        let side = 48 * max(scale, 2.0)
        return bucketedPixelSize(for: CGSize(width: side, height: side))
            ?? CGSize(width: 160, height: 160)
    }

    private var endpoint: CoreEndpoint?
    private var loopbackSession: URLSession
    private let remoteSession: URLSession
    private let memory = ImageMemoryCache(costLimit: 64 << 20)
    private let diskDirectory: URL
    private let diskLimitBytes: Int
    private var diskBytes: Int?
    private var inFlight: [String: Task<UIImage, any Error>] = [:]
    private var activeCallers: [String: Int] = [:]
    private var prefetchKeys: [String: String] = [:]

    init(
        diskDirectory: URL? = nil,
        diskLimitBytes: Int = 200 << 20,
        configuration: URLSessionConfiguration = .default
    ) {
        let caches = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0]
        self.diskDirectory = diskDirectory ?? caches.appending(path: "ImageCache", directoryHint: .isDirectory)
        self.diskLimitBytes = diskLimitBytes
        remoteSession = URLSession(configuration: configuration)
        let loopbackCopy = (configuration.copy() as? URLSessionConfiguration) ?? .default
        loopbackSession = URLSession(configuration: CoreClient.loopbackConfiguration(loopbackCopy))
    }

    /// The running core, whose image URLs get its bearer token.
    func configure(endpoint: CoreEndpoint?) {
        self.endpoint = endpoint
    }

    /// Replaces the loopback `URLSession` after foreground core recovery so image loads
    /// never wait on dead keep-alive sockets left behind by iOS suspension.
    func resetLoopbackSession() {
        let old = loopbackSession
        let copied = (old.configuration.copy() as? URLSessionConfiguration) ?? .default
        loopbackSession = URLSession(configuration: CoreClient.loopbackConfiguration(copied))
        old.finishTasksAndInvalidate()
    }

    /// The image if it is already in memory, for a cell to show at once without a fade.
    nonisolated func cachedImage(for url: URL, targetPixelSize: CGSize? = nil) -> UIImage? {
        let base = Self.cacheKey(url)
        let want = Self.maxPixelDimension(for: targetPixelSize)
        if let exact = memory["\(base):\(want)"] {
            return exact
        }
        for tier in Self.standardPixelTiers where tier > want {
            if let larger = memory["\(base):\(tier)"] {
                return larger
            }
        }
        return nil
    }

    func image(for url: URL, targetPixelSize: CGSize? = nil) async throws -> UIImage {
        if let image = cachedImage(for: url, targetPixelSize: targetPixelSize) { return image }

        let base = Self.cacheKey(url)
        let want = Self.maxPixelDimension(for: targetPixelSize)
        let key = "\(base):\(want)"
        let activeKey = Self.matchingInFlightKey(in: inFlight, base: base, want: want) ?? key

        activeCallers[activeKey, default: 0] += 1
        defer {
            let remaining = (activeCallers[activeKey] ?? 1) - 1
            if remaining <= 0 {
                activeCallers.removeValue(forKey: activeKey)
            } else {
                activeCallers[activeKey] = remaining
            }
        }

        if let running = inFlight[activeKey] {
            return try await running.value
        }

        // Not tied to the caller: a cell scrolled away still fills the cache for the next one.
        let task = Task { try await self.load(url, key: key, targetPixelSize: targetPixelSize) }
        inFlight[key] = task
        defer {
            if inFlight[key] == task {
                inFlight[key] = nil
            }
        }
        return try await task.value
    }

    /// Warms memory and disk caches ahead of scrolling or swiping.
    func prefetch(urls: [URL], targetPixelSize: CGSize? = nil) {
        let want = Self.maxPixelDimension(for: targetPixelSize)
        for url in urls {
            let base = Self.cacheKey(url)
            let key = "\(base):\(want)"
            guard cachedImage(for: url, targetPixelSize: targetPixelSize) == nil,
                  Self.matchingInFlightKey(in: inFlight, base: base, want: want) == nil else { continue }
            let task = Task<UIImage, any Error>(priority: .utility) {
                try await self.load(url, key: key, targetPixelSize: targetPixelSize)
            }
            inFlight[key] = task
            prefetchKeys[key] = base
            Task(priority: .utility) {
                _ = try? await task.value
                self.finishPrefetch(key: key, task: task)
            }
        }
    }

    /// Cancels prefetch downloads that are not currently awaited by any visible view.
    func cancelPrefetch(urls: [URL]) {
        let cancelled = Set(urls.map(Self.cacheKey))
        for (key, diskKey) in prefetchKeys where cancelled.contains(diskKey) {
            prefetchKeys[key] = nil
            guard (activeCallers[key] ?? 0) == 0 else { continue }
            inFlight.removeValue(forKey: key)?.cancel()
        }
    }

    /// Total on-disk image cache size in bytes.
    func diskCacheSizeBytes() -> Int {
        if let diskBytes { return diskBytes }
        let total = measureDisk()
        diskBytes = total
        return total
    }

    /// Clears both the in-memory decoded cache and on-disk image files.
    func clearCache() {
        for key in prefetchKeys.keys where (activeCallers[key] ?? 0) == 0 {
            inFlight.removeValue(forKey: key)?.cancel()
        }
        prefetchKeys.removeAll()
        memory.removeAll()
        let fm = FileManager.default
        if let files = try? fm.contentsOfDirectory(at: diskDirectory, includingPropertiesForKeys: nil) {
            for file in files {
                try? fm.removeItem(at: file)
            }
        }
        diskBytes = nil
    }

    private func finishPrefetch(key: String, task: Task<UIImage, any Error>) {
        if inFlight[key] == task {
            prefetchKeys[key] = nil
            inFlight[key] = nil
        }
    }

    private func load(_ url: URL, key: String, targetPixelSize: CGSize?) async throws -> UIImage {
        let file = diskDirectory.appending(path: Self.cacheKey(url))
        if let data = try? Data(contentsOf: file),
           let image = await Self.decode(data, targetPixelSize: targetPixelSize) {
            try Task.checkCancellation()
            try? FileManager.default.setAttributes([.modificationDate: Date()], ofItemAtPath: file.path)
            memory.set(image, for: key, cost: Self.decodedByteCost(image))
            return image
        }
        try Task.checkCancellation()
        var request = URLRequest(url: url)
        request.setValue(Self.acceptHeader, forHTTPHeaderField: "Accept")
        let loopback = Self.isLoopback(url)
        if loopback, let endpoint, isCoreURL(url, endpoint: endpoint) {
            request.setValue("Bearer \(endpoint.token)", forHTTPHeaderField: "Authorization")
        }
        let (data, response) = try await (loopback ? loopbackSession : remoteSession).data(for: request)
        if let http = response as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
            throw ImagePipelineError.badStatus(http.statusCode)
        }
        guard let image = await Self.decode(data, targetPixelSize: targetPixelSize) else {
            throw ImagePipelineError.undecodable
        }
        try Task.checkCancellation()
        memory.set(image, for: key, cost: Self.decodedByteCost(image))
        store(data, at: file)
        return image
    }

    /// Real decoded RGBA bitmap footprint in bytes for `NSCache.totalCostLimit`.
    static func decodedByteCost(_ image: UIImage) -> Int {
        func cost(_ frame: UIImage) -> Int {
            if let bitmap = frame.cgImage {
                return bitmap.bytesPerRow * bitmap.height
            }
            return max(1, Int(frame.size.width * frame.size.height * frame.scale * frame.scale * 4))
        }
        guard let frames = image.images, !frames.isEmpty else { return cost(image) }
        return frames.reduce(0) { $0 + cost($1) }
    }

    private static func matchingInFlightKey(
        in flights: [String: Task<UIImage, any Error>],
        base: String,
        want: Int
    ) -> String? {
        let exact = "\(base):\(want)"
        if flights[exact] != nil { return exact }
        for tier in standardPixelTiers where tier > want {
            let candidate = "\(base):\(tier)"
            if flights[candidate] != nil { return candidate }
        }
        return nil
    }

    private static func maxPixelDimension(for targetPixelSize: CGSize?) -> Int {
        guard let targetPixelSize else { return defaultMaxPixelDimension }
        let longest = max(targetPixelSize.width, targetPixelSize.height)
        guard longest.isFinite, longest > 0 else { return defaultMaxPixelDimension }
        return Int(min(ceil(longest), CGFloat(defaultMaxPixelDimension)))
    }

    private static func frameDelay(source: CGImageSource, index: Int) -> TimeInterval {
        guard let props = CGImageSourceCopyPropertiesAtIndex(source, index, nil) as? [CFString: Any] else {
            return 0.1
        }
        let dict = (props[kCGImagePropertyGIFDictionary] as? [CFString: Any])
            ?? (props[kCGImagePropertyWebPDictionary] as? [CFString: Any])
            ?? (props[kCGImagePropertyPNGDictionary] as? [CFString: Any])
        let unclamped = (dict?[kCGImagePropertyGIFUnclampedDelayTime] as? Double)
            ?? (dict?[kCGImagePropertyWebPUnclampedDelayTime] as? Double)
        let clamped = (dict?[kCGImagePropertyGIFDelayTime] as? Double)
            ?? (dict?[kCGImagePropertyWebPDelayTime] as? Double)
            ?? (dict?[kCGImagePropertyAPNGDelayTime] as? Double)
        let raw = unclamped ?? clamped ?? 0.1
        return raw >= 0.02 ? raw : 0.1
    }

    private static func decode(_ data: Data, targetPixelSize: CGSize?) async -> UIImage? {
        let maxPixel = maxPixelDimension(for: targetPixelSize)
        let sourceOptions: [CFString: Any] = [kCGImageSourceShouldCache: false]
        if let source = CGImageSourceCreateWithData(data as CFData, sourceOptions as CFDictionary) {
            let count = CGImageSourceGetCount(source)
            if count > 1 {
                let capFrames = min(count, 48)
                let stride = max(1, count / capFrames)
                let animMaxPixel = min(maxPixel, 320)
                let animOptions: [CFString: Any] = [
                    kCGImageSourceCreateThumbnailFromImageAlways: true,
                    kCGImageSourceShouldCacheImmediately: true,
                    kCGImageSourceCreateThumbnailWithTransform: true,
                    kCGImageSourceThumbnailMaxPixelSize: animMaxPixel,
                ]
                var frames: [UIImage] = []
                frames.reserveCapacity(capFrames)
                var totalDuration: TimeInterval = 0
                var idx = 0
                while idx < count && frames.count < capFrames {
                    if let cg = CGImageSourceCreateThumbnailAtIndex(source, idx, animOptions as CFDictionary) {
                        frames.append(UIImage(cgImage: cg))
                        totalDuration += frameDelay(source: source, index: idx) * Double(stride)
                    }
                    idx += stride
                }
                if frames.count > 1, let animated = UIImage.animatedImage(with: frames, duration: max(totalDuration, 0.2)) {
                    return animated
                }
                if let first = frames.first {
                    return first
                }
            }
            let thumbnailOptions: [CFString: Any] = [
                kCGImageSourceCreateThumbnailFromImageAlways: true,
                kCGImageSourceShouldCacheImmediately: true,
                kCGImageSourceCreateThumbnailWithTransform: true,
                kCGImageSourceThumbnailMaxPixelSize: maxPixel,
            ]
            if let cgImage = CGImageSourceCreateThumbnailAtIndex(source, 0, thumbnailOptions as CFDictionary) {
                return UIImage(cgImage: cgImage)
            }
        }
        guard let image = UIImage(data: data) else { return nil }
        return await image.byPreparingForDisplay() ?? image
    }

    // MARK: - Disk

    private func store(_ data: Data, at file: URL) {
        let fm = FileManager.default
        try? fm.createDirectory(at: diskDirectory, withIntermediateDirectories: true)
        let previous = (try? file.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0
        guard (try? data.write(to: file, options: .atomic)) != nil else { return }
        let total = diskBytes.map { $0 - previous + data.count } ?? measureDisk()
        diskBytes = total
        if total > diskLimitBytes {
            trimDisk()
        }
    }

    private func measureDisk() -> Int {
        diskEntries().reduce(0) { $0 + $1.size }
    }

    private func diskEntries() -> [(url: URL, size: Int, date: Date)] {
        let keys: [URLResourceKey] = [.fileSizeKey, .contentModificationDateKey]
        let files = (try? FileManager.default.contentsOfDirectory(at: diskDirectory, includingPropertiesForKeys: keys)) ?? []
        return files.compactMap { file in
            guard let values = try? file.resourceValues(forKeys: Set(keys)) else { return nil }
            return (file, values.fileSize ?? 0, values.contentModificationDate ?? .distantPast)
        }
    }

    /// Deletes the least recently used files down to three quarters of the limit.
    private func trimDisk() {
        let entries = diskEntries().sorted { $0.date < $1.date }
        var total = entries.reduce(0) { $0 + $1.size }
        let target = diskLimitBytes / 4 * 3
        for oldest in entries {
            guard total > target else { break }
            guard (try? FileManager.default.removeItem(at: oldest.url)) != nil else { continue }
            total -= oldest.size
        }
        diskBytes = total
    }

    // MARK: - URLs

    private func isCoreURL(_ url: URL, endpoint: CoreEndpoint) -> Bool {
        guard let base = URL(string: endpoint.apiBaseUrl) else { return false }
        return url.host == base.host && url.port == base.port
    }

    private static func isLoopback(_ url: URL) -> Bool {
        switch url.host?.lowercased() {
        case "127.0.0.1", "localhost", "::1", "[::1]": return true
        default: return false
        }
    }

    /// The URL without its `token`, which changes on every core start, hashed into a file name.
    static func cacheKey(_ url: URL) -> String {
        var stable = url.absoluteString
        if var components = URLComponents(url: url, resolvingAgainstBaseURL: false),
           let items = components.percentEncodedQueryItems {
            let kept = items.filter { $0.name != "token" }
            components.percentEncodedQueryItems = kept.isEmpty ? nil : kept
            stable = components.string ?? stable
        }
        return SHA256.hash(data: Data(stable.utf8)).map { String(format: "%02x", $0) }.joined()
    }
}
