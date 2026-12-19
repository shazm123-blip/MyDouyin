// Isolated guest. Replay the same cursor and visibility changes as the UI.
import Foundation

@MainActor
func checkDiscovery(_ store: AppStore, _ client: CoreClient, mobile: Bool, wide: Bool = false) async throws {
    let size = wide ? CGSize(width: 1500, height: 820)
        : (mobile ? CGSize(width: 390, height: 844) : CGSize(width: 940, height: 700))
    store.updateCatalogSize(size)
    let started = ContinuousClock.now
    var previousDisk: UInt64 = 0, previousLogical: UInt64 = 0
    func measure(_ phase: String) async throws {
        _ = try await client.warmPlan(preferred: nil, light: false, stage: "measure")
        var usage = rusage_info_v4()
        let status = withUnsafeMutablePointer(to: &usage) { ptr in
            ptr.withMemoryRebound(to: rusage_info_t?.self, capacity: 1) {
                proc_pid_rusage(getpid(), RUSAGE_INFO_V4, $0)
            }
        }
        precondition(status == 0)
        print("DISCOVERY_IO", phase, usage.ri_logical_writes - previousLogical,
              usage.ri_diskio_byteswritten - previousDisk)
        previousLogical = usage.ri_logical_writes
        previousDisk = usage.ri_diskio_byteswritten
        print("DISCOVERY_PHASE", phase)
    }
    try await measure("start")
    let modes: [AppleMode] = wide ? [.hongguo] : [.hongguo, .fanqie]
    for mode in modes {
        let channel = mode == .hongguo ? "recommend" : "discover"
        let key = store.feedKey(mode: mode, channel: channel)
        let name = mode.rawValue
        let n = CatalogWindow.launchTarget(mode: mode, size: size, screens: 1)
        guard !wide || n == 30 else { throw CoreClientError.invalidResponse }
        store.leaveCatalogWindow()
        var previousCount = 0, attempts = 0, hits = 0
        func sample(_ phase: String, offset: Int = 0, target: Int = 0, requests: Int = 0) async throws {
            guard let page = store.feedByModeChannel[key], !page.items.isEmpty,
                  store.loadMoreErrors[key] == nil else { throw CoreClientError.invalidResponse }
            let total = Set(page.items.map(\.stableKey)).count
            let a = ProbeImages.attempts[name, default: 0], h = ProbeImages.hits[name, default: 0]
            let duration = started.duration(to: .now).components
            let ms = duration.seconds * 1000 + duration.attoseconds / 1_000_000_000_000_000
            print("DISCOVERY_STEP", name + "_" + phase, n, total, total - previousCount, offset, target,
                  requests, a - attempts, h - hits, page.hasMore, ms)
            attempts = a
            hits = h
            previousCount = total
            try await measure(name + "_" + phase)
            guard !page.hasMore || total >= target + offset else { throw CoreClientError.invalidResponse }
        }
        await store.beginLaunchFeed(mode, channel: channel)?.value
        guard let initial = store.feedByModeChannel[key] else { throw CoreClientError.invalidResponse }
        await store.prepareWindow(initial, mode: mode, home: true)
        try await sample("warm")
        await store.fillLaunchWindow(client, mode: mode, channel: channel, screens: 1)
        try await sample("screen", target: n)
        await store.fillLaunchWindow(client, mode: mode, channel: channel, screens: 3)
        try await sample("ready", target: 3*n)
        await store.selectChannel(mode: mode, channelID: "discover")
        try await sample("open", target: 3*n)
        for phase in ["enter", "repeat", "fast", "refill"] {
            guard let first = store.feedByModeChannel[key] else { throw CoreClientError.invalidResponse }
            if phase == "fast" || phase == "refill" { store.leaveCatalogWindow() }
            if phase == "fast" {
                let visible = Set(first.items.prefix(n).map(\.stableKey))
                store.prepareVisibleCards(first.items, visible: visible, mode: mode, pageKey: key)
            }
            let offset = phase == "refill" ? max(0, first.items.count - 2*n) : (phase == "fast" ? n : 0)
            let target = (phase == "fast" ? 4 : 3)*n
            var requests = 0
            while let page = store.feedByModeChannel[key] {
                let visible = Set(page.items.dropFirst(offset).prefix(n).map(\.stableKey))
                let fill = store.prepareVisibleCards(page.items, visible: visible, mode: mode, pageKey: key)
                if fill && page.hasMore {
                    store.prepareContinuation(mode: mode, channel: "discover", cursor: page.nextCursor,
                                              visible: visible, fillingWindow: true)
                    if store.loadingFeedKeys.contains(key) { requests += 1 }
                }
                await store.windowTask?.value
                while store.loadingFeedKeys.contains(key) { try await Task.sleep(for: .milliseconds(20)) }
                if page.nextCursor == store.feedByModeChannel[key]?.nextCursor { break }
                guard requests <= target else { throw CoreClientError.invalidResponse }
            }
            try await sample(phase, offset: offset, target: target, requests: requests)
        }
    }
}
