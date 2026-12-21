import Foundation
import Synchronization

/// Keep the clear barrier and the responses it protects on the same lifetime.
final class CoverResponseCache: @unchecked Sendable {
    // Even different URLCache objects can refer to the same CFNetwork database
    // during a pipeline restart. Serialize their calls, keeping state per owner.
    private static let lock = NSLock()
    private static let floorKey = "MyDouyinKit.ImagePipeline.clearFloor"
    // Tracks directories written in this process so a restarted pipeline on the
    // same directory does not prematurely latch `.empty` while SQLite flushes.
    // Access only under Self.lock.
    private nonisolated(unsafe) static var populatedDirectories: Set<URL> = []

    private static let stateUnknown: UInt8 = 0
    private static let stateEmpty: UInt8 = 1
    private static let statePopulated: UInt8 = 2

    private struct State {
        var floor: TimeInterval
        var generation: UInt64 = 0
        var emptyAfterClear = false
    }

    let urlCache: URLCache
    private let directory: URL?
    private let persistClearFloor: Bool
    private let entriesState = Atomic<UInt8>(0)
    private var state: State // Access only under Self.lock.

    init(urlCache: URLCache, directory: URL? = nil, persistClearFloor: Bool = false) {
        self.urlCache = urlCache
        self.directory = directory?.standardizedFileURL
        self.persistClearFloor = persistClearFloor
        let saved = persistClearFloor ? UserDefaults.standard.double(forKey: Self.floorKey) : 0
        state = State(floor: max(0, saved))
    }

    var generation: UInt64 { Self.lock.withLock { state.generation } }
    var diskUsageBytes: Int64 {
        Self.lock.withLock { state.emptyAfterClear ? 0 : Int64(urlCache.currentDiskUsage) }
    }

    /// Lock-free fast check once initialized from `urlCache` usage or `store`/`clear`.
    var isEmpty: Bool {
        switch entriesState.load(ordering: .acquiring) {
        case Self.stateEmpty: return true
        case Self.statePopulated: return false
        default:
            return Self.lock.withLock {
                switch entriesState.load(ordering: .relaxed) {
                case Self.stateEmpty: return true
                case Self.statePopulated: return false
                default: break
                }
                if state.emptyAfterClear {
                    entriesState.store(Self.stateEmpty, ordering: .releasing)
                    return true
                }
                let populated = urlCache.currentDiskUsage > 0
                    || urlCache.currentMemoryUsage > 0
                    || directory.map { Self.populatedDirectories.contains($0) } == true
                entriesState.store(populated ? Self.statePopulated : Self.stateEmpty, ordering: .releasing)
                return !populated
            }
        }
    }

    func clear(now: Date = Date()) {
        Self.lock.withLock {
            state.floor = max(state.floor, now.timeIntervalSince1970)
            state.generation &+= 1
            state.emptyAfterClear = true
            if let directory { Self.populatedDirectories.remove(directory) }
            entriesState.store(Self.stateEmpty, ordering: .releasing)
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
        if isEmpty { return nil }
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
            if entriesState.load(ordering: .relaxed) != Self.stateEmpty,
               let old = urlCache.cachedResponse(for: request),
               valid(old, floor: state.floor, at: ts), old.data == data {
                // An identical completion must not extend the original TTL.
                state.emptyAfterClear = false
                if let directory { Self.populatedDirectories.insert(directory) }
                entriesState.store(Self.statePopulated, ordering: .releasing)
                return
            }
            guard let response = HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil,
                headerFields: ["X-Cover-Time": String(ts), "Cache-Control": "private, max-age=86400"])
            else { return }
            urlCache.storeCachedResponse(CachedURLResponse(response: response, data: data), for: request)
            state.emptyAfterClear = false
            if let directory { Self.populatedDirectories.insert(directory) }
            entriesState.store(Self.statePopulated, ordering: .releasing)
        }
    }
}
