import CryptoKit
import Foundation
import Synchronization

/// Keep the clear barrier and the responses it protects on the same lifetime.
/// All SQLite / URLCache I/O and payload hashing run outside the metadata lock.
final class CoverResponseCache: @unchecked Sendable {
    private static let lock = NSLock()
    private static let floorKey = "MyDouyinKit.ImagePipeline.clearFloor"
    private static let maxTrackedEntries = 512
    // Tracks directories written in this process so a restarted pipeline on the
    // same directory does not prematurely latch `.empty` while SQLite flushes.
    // Access only under Self.lock.
    private nonisolated(unsafe) static var populatedDirectories: Set<URL> = []

    private static let stateUnknown: UInt8 = 0
    private static let stateEmpty: UInt8 = 1
    private static let statePopulated: UInt8 = 2

    private struct EntryMeta {
        let savedAt: TimeInterval
        let byteCount: Int
        let digestPrefix: UInt64
    }

    private struct State {
        var floor: TimeInterval
        var generation: UInt64 = 0
        var emptyAfterClear = false
        var entryMeta: [String: EntryMeta] = [:]
    }

    let urlCache: URLCache
    private let directory: URL?
    private let persistClearFloor: Bool
    private let entriesState = Atomic<UInt8>(CoverResponseCache.stateUnknown)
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
        let isEmptyAfterClear = Self.lock.withLock { state.emptyAfterClear }
        return isEmptyAfterClear ? 0 : Int64(urlCache.currentDiskUsage)
    }

    private func hasOnDiskDatabase() -> Bool {
        guard let directory else { return false }
        let db = directory.appendingPathComponent("Cache.db", isDirectory: false)
        return FileManager.default.fileExists(atPath: db.path)
    }

    private func evictOldestMetaLocked(nowTS: TimeInterval) {
        let floor = state.floor
        state.entryMeta = state.entryMeta.filter { _, meta in
            meta.savedAt > floor && (0..<86400).contains(nowTS - meta.savedAt)
        }
        guard state.entryMeta.count >= Self.maxTrackedEntries else { return }
        let dropCount = max(1, Self.maxTrackedEntries / 4)
        let oldestKeys = state.entryMeta
            .sorted { $0.value.savedAt < $1.value.savedAt }
            .prefix(dropCount)
            .map(\.key)
        for k in oldestKeys {
            state.entryMeta.removeValue(forKey: k)
        }
    }

    /// Lock-free fast check once initialized from `urlCache` usage or `store`/`clear`.
    var isEmpty: Bool {
        switch entriesState.load(ordering: .acquiring) {
        case Self.stateEmpty: return true
        case Self.statePopulated: return false
        default:
            let (emptyAfterClear, dirPopulated) = Self.lock.withLock { () -> (Bool, Bool) in
                let dp = directory.map { Self.populatedDirectories.contains($0) } == true
                return (state.emptyAfterClear, dp)
            }
            if emptyAfterClear {
                entriesState.store(Self.stateEmpty, ordering: .releasing)
                return true
            }
            let populated = dirPopulated || urlCache.currentDiskUsage > 0 || urlCache.currentMemoryUsage > 0
            if populated {
                entriesState.store(Self.statePopulated, ordering: .releasing)
                return false
            }
            // URLCache opens SQLite asynchronously on cold start and can briefly
            // report currentDiskUsage == 0 while Cache.db already holds entries.
            // Never latch .empty when an existing database is present on disk.
            if hasOnDiskDatabase() {
                return false
            }
            entriesState.store(Self.stateEmpty, ordering: .releasing)
            return true
        }
    }

    func clear(now: Date = Date()) {
        let floorToPersist: TimeInterval = Self.lock.withLock {
            state.floor = max(state.floor, now.timeIntervalSince1970)
            state.generation &+= 1
            state.emptyAfterClear = true
            state.entryMeta.removeAll(keepingCapacity: false)
            if let directory { Self.populatedDirectories.remove(directory) }
            entriesState.store(Self.stateEmpty, ordering: .releasing)
            return state.floor
        }
        if persistClearFloor { UserDefaults.standard.set(floorToPersist, forKey: Self.floorKey) }
        urlCache.removeAllCachedResponses()
    }

    // URLSession also writes public, non-proxied responses directly to URLCache.
    func markPopulated(expectedClearGen: UInt64) {
        Self.lock.withLock {
            if state.generation == expectedClearGen {
                state.emptyAfterClear = false
                entriesState.store(Self.statePopulated, ordering: .releasing)
            }
        }
    }

    private static func contentDigestPrefix(_ data: Data) -> UInt64 {
        let digest = SHA256.hash(data: data)
        return digest.withUnsafeBytes { raw in
            raw.loadUnaligned(as: UInt64.self)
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
        let floor = Self.lock.withLock { state.floor }
        guard let entry = urlCache.cachedResponse(for: request) else { return nil }
        let nowTS = (now ?? Date()).timeIntervalSince1970
        guard valid(entry, floor: floor, at: nowTS) else {
            urlCache.removeCachedResponse(for: request)
            _ = Self.lock.withLock { state.entryMeta.removeValue(forKey: key) }
            return nil
        }
        // Re-verify clear barrier in case clear() raced with the disk read.
        let currentFloor = Self.lock.withLock { () -> TimeInterval in
            if state.floor <= floor {
                state.emptyAfterClear = false
                if let directory { Self.populatedDirectories.insert(directory) }
                entriesState.store(Self.statePopulated, ordering: .releasing)
            }
            return state.floor
        }
        guard currentFloor <= floor || valid(entry, floor: currentFloor, at: nowTS) else {
            return nil
        }
        return entry.data
    }

    func store(_ data: Data, key: String, now: Date = Date(), expectedClearGen: UInt64? = nil) {
        guard !data.isEmpty, data.count <= 2 * 1024 * 1024,
              let url = URL(string: "https://covers.invalid/\(key)") else { return }
        let ts = now.timeIntervalSince1970
        let request = URLRequest(url: url)
        let prefix = Self.contentDigestPrefix(data)

        // Phase 1: fast metadata pre-check under lock (no SQLite I/O, no whole-buffer memcmp).
        let (capturedGen, floor, hadMemoryDuplicate, needsDiskDuplicateCheck): (UInt64, TimeInterval, Bool, Bool) = Self.lock.withLock {
            if let expectedClearGen, state.generation != expectedClearGen {
                return (0, 0, true, false)
            }
            guard ts > state.floor else { return (0, 0, true, false) }
            if let meta = state.entryMeta[key],
               meta.savedAt > state.floor,
               (0..<86400).contains(ts - meta.savedAt),
               meta.byteCount == data.count,
               meta.digestPrefix == prefix {
                // An identical completion must not extend the original TTL.
                state.emptyAfterClear = false
                if let directory { Self.populatedDirectories.insert(directory) }
                entriesState.store(Self.statePopulated, ordering: .releasing)
                return (state.generation, state.floor, true, false)
            }
            let checkDisk = entriesState.load(ordering: .relaxed) != Self.stateEmpty && state.entryMeta[key] == nil
            return (state.generation, state.floor, false, checkDisk)
        }
        if hadMemoryDuplicate { return }

        // Phase 2: optional cold-start disk dedup + SQLite write completely outside Self.lock.
        if needsDiskDuplicateCheck,
           let old = urlCache.cachedResponse(for: request),
           valid(old, floor: floor, at: ts),
           old.data.count == data.count,
           Self.contentDigestPrefix(old.data) == prefix {
            let oldTime = (old.response as? HTTPURLResponse)
                .flatMap { $0.value(forHTTPHeaderField: "X-Cover-Time") }
                .flatMap(Double.init) ?? ts
            Self.lock.withLock {
                guard state.generation == capturedGen else { return }
                if state.entryMeta.count >= Self.maxTrackedEntries { evictOldestMetaLocked(nowTS: ts) }
                state.entryMeta[key] = EntryMeta(savedAt: oldTime, byteCount: data.count, digestPrefix: prefix)
                state.emptyAfterClear = false
                if let directory { Self.populatedDirectories.insert(directory) }
                entriesState.store(Self.statePopulated, ordering: .releasing)
            }
            return
        }

        guard let response = HTTPURLResponse(
            url: url,
            statusCode: 200,
            httpVersion: nil,
            headerFields: ["X-Cover-Time": String(ts), "Cache-Control": "private, max-age=86400"]
        ) else { return }
        urlCache.storeCachedResponse(CachedURLResponse(response: response, data: data), for: request)

        // Phase 3: commit metadata under lock; if clear() raced while writing, evict stale write.
        let racedWithClear = Self.lock.withLock { () -> Bool in
            if state.generation != capturedGen {
                return true
            }
            if state.entryMeta.count >= Self.maxTrackedEntries {
                evictOldestMetaLocked(nowTS: ts)
            }
            state.entryMeta[key] = EntryMeta(savedAt: ts, byteCount: data.count, digestPrefix: prefix)
            state.emptyAfterClear = false
            if let directory { Self.populatedDirectories.insert(directory) }
            entriesState.store(Self.statePopulated, ordering: .releasing)
            return false
        }
        if racedWithClear {
            urlCache.removeCachedResponse(for: request)
        }
    }
}
