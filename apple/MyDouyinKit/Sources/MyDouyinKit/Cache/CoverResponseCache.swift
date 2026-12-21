import Foundation

/// Keep the clear barrier and the responses it protects on the same lifetime.
final class CoverResponseCache: @unchecked Sendable {
    // Even different URLCache objects can refer to the same CFNetwork database
    // during a pipeline restart. Serialize their calls, keeping state per owner.
    private static let lock = NSLock()
    private static let floorKey = "MyDouyinKit.ImagePipeline.clearFloor"
    private struct State {
        var floor: TimeInterval
        var generation: UInt64 = 0
        var emptyAfterClear = false
    }

    let urlCache: URLCache
    private let persistClearFloor: Bool
    private var state: State // Access only under Self.lock.

    init(urlCache: URLCache, persistClearFloor: Bool = false) {
        self.urlCache = urlCache
        self.persistClearFloor = persistClearFloor
        let saved = persistClearFloor ? UserDefaults.standard.double(forKey: Self.floorKey) : 0
        state = State(floor: max(0, saved))
    }

    var generation: UInt64 { Self.lock.withLock { state.generation } }
    var diskUsageBytes: Int64 {
        Self.lock.withLock { state.emptyAfterClear ? 0 : Int64(urlCache.currentDiskUsage) }
    }

    func clear(now: Date = Date()) {
        Self.lock.withLock {
            state.floor = max(state.floor, now.timeIntervalSince1970)
            state.generation &+= 1
            state.emptyAfterClear = true
            if persistClearFloor { UserDefaults.standard.set(state.floor, forKey: Self.floorKey) }
            urlCache.removeAllCachedResponses()
        }
    }

    // URLSession also writes public, non-proxied responses directly to URLCache.
    func markPopulated(expectedClearGen: UInt64) {
        Self.lock.withLock {
            if state.generation == expectedClearGen { state.emptyAfterClear = false }
        }
    }

    private func valid(_ entry: CachedURLResponse, floor: TimeInterval, at timestamp: TimeInterval) -> Bool {
        guard let response = entry.response as? HTTPURLResponse,
              let value = response.value(forHTTPHeaderField: "X-Cover-Time"),
              let time = Double(value) else { return false }
        return time > floor && (0..<86400).contains(timestamp - time) && !entry.data.isEmpty
    }

    func data(key: String, now: Date? = nil) -> Data? {
        guard let url = URL(string: "https://covers.invalid/\(key)") else { return nil }
        let request = URLRequest(url: url)
        return Self.lock.withLock {
            guard let entry = urlCache.cachedResponse(for: request) else { return nil }
            guard valid(entry, floor: state.floor, at: (now ?? Date()).timeIntervalSince1970) else {
                urlCache.removeCachedResponse(for: request)
                return nil
            }
            return entry.data
        }
    }

    func store(_ data: Data, key: String, now: Date = Date(), expectedClearGen: UInt64? = nil) {
        guard !data.isEmpty, data.count <= 2 * 1024 * 1024,
              let url = URL(string: "https://covers.invalid/\(key)") else { return }
        let ts = now.timeIntervalSince1970
        let request = URLRequest(url: url)
        Self.lock.withLock {
            if let expectedClearGen, state.generation != expectedClearGen { return }
            guard ts > state.floor else { return }
            if let old = urlCache.cachedResponse(for: request),
               valid(old, floor: state.floor, at: ts), old.data == data {
                // An identical completion must not extend the original TTL.
                state.emptyAfterClear = false
                return
            }
            guard let response = HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil,
                headerFields: ["X-Cover-Time": String(ts), "Cache-Control": "private, max-age=86400"])
            else { return }
            urlCache.storeCachedResponse(CachedURLResponse(response: response, data: data), for: request)
            state.emptyAfterClear = false
        }
    }
}
