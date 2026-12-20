"""Isolated macOS guest boot. Count non-loopback TCP bytes inside the disposable Go archive.
Run from the repository root with python3 engineering/cache/netprobe/cold_batch.py.
"""
import argparse
import json
import os
import re
from pathlib import Path
import shutil
import subprocess
import tempfile
import time

parser = argparse.ArgumentParser()
focused = parser.add_mutually_exclusive_group()
focused.add_argument("--wide-drama", action="store_true", help="Check the 10-column Hongguo grid and automatic continuation")
focused.add_argument("--discovery-window", action="store_true", help="Check Hongguo and Fanqie home preload and refill")
focused.add_argument("--youtube-window", action="store_true", help="Only exercise public YouTube windows in an isolated guest session")
focused.add_argument("--youtube-home", action="store_true", help="Warm and open YouTube home twice across a process restart")
parser.add_argument("--mobile", action="store_true", help="Use iOS layout, cache budgets and category filters on macOS")
parser.add_argument("--first-only", action="store_true", help="Stop after the first readable drama and book batches, skipping coverage checks")
parser.add_argument("--writes", action="store_true", help="Measure empty boot, cached restart and scrolling in the same guest profile")
parser.add_argument("--defer-ranks", action="store_true", help="Keep Bilibili ranking requests paused if another run has already received a challenge")
args = parser.parse_args()
discovery = args.discovery_window or args.wide_drama
focused_only = args.youtube_window or args.youtube_home or discovery
if args.wide_drama and args.mobile:
    parser.error("--wide-drama uses the Mac layout")
if focused_only and (args.first_only or args.writes):
    parser.error("Focused measurements are standalone probes")
if args.writes and args.first_only:
    parser.error("--writes requires the full queue")
mobile = args.mobile
root = Path.cwd()
kit = root / "apple/MyDouyinKit"
goroot = Path(subprocess.check_output(["go", "env", "GOROOT"], text=True).strip())
with tempfile.TemporaryDirectory(prefix="warm-") as tmp:
    work = Path(tmp)
    net = goroot / "src/net/net.go"
    source = net.read_text().replace('"sync"', '"sync"\n "sync/atomic"', 1)
    for op in ("Read", "Write"):
        marker = f"n, err := c.fd.{op}(b)"
        assert source.count(marker) == 1
        source = source.replace(marker, marker + '''
        if peer,ok:=c.fd.raddr.(*TCPAddr); ok && !peer.IP.IsLoopback() {
            Warm''' + op + '''.Add(int64(n))
        }''')
    (work / "net.go").write_text(source + "\nvar WarmRead, WarmWrite atomic.Int64\n")
    plan = root / "internal/core/catalog_warm.go"
    instrumented = plan.read_text().replace('"net/http"', '"net/http"\n "net"\n "fmt"')
    if args.writes or focused_only:
        instrumented = instrumented.replace('"fmt"', '"fmt"\n "os"')
        counter = """if q.Get("stage")=="measure" {
            p, a := c.env.catalog.disk.Stats(), c.env.thumbnails.Stats()
            fmt.Fprintln(os.Stderr, "CACHE_SAMPLE", net.WarmRead.Load(), net.WarmWrite.Load(),
                p.WrittenBytes, a.WrittenBytes, p.Writes, a.Writes, p.Used, a.Used, p.WriteErrors+a.WriteErrors)
            return []warmJob{},nil
        }"""
    else:
        counter = """p, a := c.env.catalog.disk.Stats(), c.env.thumbnails.Stats()
        fmt.Println("COLD_TCP_RX_TX",net.WarmRead.Load(),net.WarmWrite.Load(),p.WrittenBytes,a.WrittenBytes,p.WriteErrors+a.WriteErrors)"""
    marker = "q := r.URL.Query()"
    (work / "plan.go").write_text(instrumented.replace(marker, marker + "\n" + counter))
    overlay = {str(net): str(work / "net.go"), str(plan): str(work / "plan.go")}
    # Trace board outcomes separately from Swift stdout. Never log request
    # headers, account identifiers, full errors, or response bodies.
    bili = root / "internal/core/mode_bili.go"
    code = bili.read_text()
    marker = 'if paused {'
    assert code.count(marker) == 1
    code = code.replace(marker, 'if paused { fmt.Fprintln(os.Stderr, "AUDIT_BILI", rid, "backoff")')
    if args.defer_ranks:
        pause = "paused := time.Now().Before(b.rankWarmAfter)"
        assert code.count(pause) == 1
        code = code.replace(pause, "paused := true").replace('"backoff"', '"prior_backoff"')
    marker = 'vs, err = svc.Ranking(ctx, id)'
    assert code.count(marker) == 1
    code = code.replace(marker, marker + """
            outcome:="ok"
            if err!=nil {
                outcome="error"
                if bili.IsRateLimited(err) {
                    outcome="challenge"
                    for _, code:=range []string{"v_voucher","-352","-412","429"} {
                        if strings.Contains(err.Error(),code) {outcome=code;break}
                    }
                }
            } else if len(vs)==0 {outcome="empty"}
            if outcome=="ok" {
                var newest time.Time
                for _,v:=range vs {if v.PubDate.After(newest) {newest=v.PubDate}}
                fmt.Fprintln(os.Stderr,"AUDIT_NEWEST",rid,newest.Format(time.DateOnly))
            }
            fmt.Fprintln(os.Stderr,"AUDIT_BILI",rid,outcome)""")
    (work / "audit_bili.go").write_text(code)
    overlay[str(bili)] = str(work / "audit_bili.go")
    xm = root / "internal/xm/endpoints.go"
    code = xm.read_text().replace('"net/url"', '"net/url"\n "os"')
    marker = 'for _, e := range payload.RankList {'
    assert code.count(marker) == 1
    code = code.replace(marker, """
    if typeID==14 && clusterID==346 {
        var evidence struct {
            RankList []struct { Count *int; Albums,Ids,Anchors []json.RawMessage }
        }
        if json.Unmarshal(env.Data,&evidence)==nil && len(evidence.RankList)==1 {
            v:=evidence.RankList[0]
            if v.Count!=nil && v.Albums!=nil && v.Ids!=nil && v.Anchors!=nil {
                fmt.Fprintln(os.Stderr,"AUDIT_XM",*v.Count,len(v.Albums),len(v.Ids),len(v.Anchors))
            }
        }
    }
    """ + marker)
    (work / "audit_xm.go").write_text(code)
    overlay[str(xm)] = str(work / "audit_xm.go")
    if mobile:
        for filename in ["settings.go", "catalog.go"]:
            path = root / "internal/core" / filename
            original = path.read_text()
            data = original.replace("defaultCacheMiB(runtime.GOOS)", 'defaultCacheMiB("ios")')
            data = data.replace('if runtime.GOOS == "darwin" {', 'if false {')
            assert data != original, f"Failed to apply mobile budget to {filename}"
            if "runtime." not in data:
                data = data.replace('"runtime"', '')
            (work / filename).write_text(data)
            overlay[str(path)] = str(work / filename)
    (work / "overlay.json").write_text(json.dumps({"Replace": overlay}))
    subprocess.run(["./scripts/build-apple-core.sh", "--slice", "macos", "--out", str(work)],
                   env=dict(os.environ, GOFLAGS=f"-overlay={work}/overlay.json"), check=True)
    pkg = work / "probe"
    shutil.copytree(kit / "Sources", pkg / "Sources")
    (pkg / "Package.swift").write_text('''// swift-tools-version: 6.0
import PackageDescription
let package = Package(name: "ColdBatch", platforms: [.macOS(.v15)], targets: [
    .binaryTarget(name: "MyDouyinCore", path: "../MyDouyinCore.xcframework"),
    .target(name: "MyDouyinActivityShared"),
    .executableTarget(name: "MyDouyinKit", dependencies: ["MyDouyinCore","MyDouyinActivityShared"])
])
''')
    src = pkg / "Sources/MyDouyinKit"
    # Force application support, URLCache and offline book lookups into unique paths.
    for path in (src / "CoreBridge/CoreRuntime.swift", src / "Cache/ImagePipeline.swift", src / "Reader/OfflineBookCache.swift"):
        data = path.read_text()
        data, count = re.subn(r"(?:fm|FileManager\.default)\.url\(\s*for: \.(?:applicationSupportDirectory|cachesDirectory),[^)]*?create: true\s*\)",
                              'probeDirectory()', data)
        assert count == (2 if path.name == "CoreRuntime.swift" else 1)
        path.write_text(data)
    store = src / "Stores/AppStore.swift"
    data = store.read_text()
    # Instrument only the copied sources. Each timestamp is relative to process launch.
    for marker, label in [
        ("let state = await CoreRuntime.shared.start()", "runtime_ready"),
        ("replaceClient(coreClient)", "health_ready"),
        ("offlineBooks = await books", "local_reads_done"),
        ("let lanes = CatalogBatch.lanes(jobs)", "plan_ready"),
    ]:
        assert data.count(marker) == 1, marker
        indent = " " * (12 if label == "plan_ready" else 8)
        data = data.replace(marker, marker + f'\n{indent}probePhase("{label}")')
    runtime = src / "CoreBridge/CoreRuntime.swift"
    bridge = runtime.read_text()
    for marker, label in [('let raw = paths.data.withCString', 'go_start'), ('guard let raw else', 'go_return')]:
        assert bridge.count(marker) == 1, marker
        bridge = bridge.replace(marker, f'probePhase("{label}")\n            ' + marker)
    runtime.write_text(bridge)
    if mobile:
        data = data.replace("static var mobileBookDirectory: Bool {\n        #if os(macOS)", "static var mobileBookDirectory: Bool {\n        #if false")
        data = data.replace("#if os(iOS)\n            let pixels", "#if true\n            let pixels")
        assert "static var mobileBookDirectory: Bool {\n        #if false" in data
    data = data.replace("let decoded = await ImagePipeline.shared.loadImage(rawURL: card.cover, source: card.source, maxPixelDimension: pixels, prefetch: true)",
                        """let decoded = await ImagePipeline.shared.loadImage(rawURL: card.cover, source: card.source, maxPixelDimension: pixels, prefetch: true)
            ProbeImages.attempts[mode.rawValue,default:0] += 1
            if decoded != nil { ProbeImages.hits[mode.rawValue,default:0] += 1 }
            if mode == .hongguo, decoded != nil, ProbeImages.pending.remove(card.id) != nil {
                let elapsed = (Date().timeIntervalSince1970 - ProbeImages.birth) * 1000
                print("COLD_DRAMA_COVER", elapsed, ProbeImages.pending.count)
            }""")
    assert "ProbeImages.attempts" in data
    data = data.replace('            feedPreviews[key] = page\n            touchFeedLRU(key)\n        case CoreEvent.downloadUpdated:',
                        '            if channel == "recommend", feedPreviews[key] == nil { ProbeImages.pending = Set(CatalogWindow.cards(page, count: 3).map { $0.id }) }\n            feedPreviews[key] = page\n            touchFeedLRU(key)\n        case CoreEvent.downloadUpdated:')
    assert 'ProbeImages.pending = Set' in data
    data = data.replace("_ = await preparedPage(client, job.mode, job.channel, filter)", """let started = Date()
                let sample = await preparedPage(client, job.mode, job.channel, filter)
                if job.mode == .bili, job.channel == "hot", let rid = filter["rid"], let sample, !sample.items.isEmpty {
                    ProbeImages.ranks[rid] = sample.items.map { $0.id }
                }
                print("AUDIT_FETCH", job.mode.rawValue, job.channel, CoreClient.encodeFilter(filter),
                      Int(Date().timeIntervalSince(started) * 1000), sample.map { $0.items.count + $0.shelves.count } ?? -1)
                if sample?.items.isEmpty != false && sample?.shelves.isEmpty != false {
                    print("COLD_EMPTY", job.mode.rawValue, job.channel, filter, sample == nil)
                }""")
    data = data.replace("let page: CoreFeedPage?\n            if job.secondary", "let rootStart = Date()\n            let page: CoreFeedPage?\n            if job.secondary")
    data = data.replace("if let page { await prepareWindow(page, mode: mode, home: mode == .hongguo && channel == \"recommend\") }", """
            print("AUDIT_FETCH", mode.rawValue, channel, "-", Int(Date().timeIntervalSince(rootStart) * 1000),
                  page.map { $0.items.count + $0.shelves.count + $0.filters.count } ?? -1)
            if let page { await prepareWindow(page, mode: mode, home: mode == .hongguo && channel == \"recommend\") }""")
    assert "let rootStart = Date()" in data and "timeIntervalSince(rootStart)" in data
    data = data.replace("private var windowTask:", "var windowTask:")
    data = data.replace("private func prepareWindow(", "func prepareWindow(")
    if focused_only:
        data = data.replace("func scheduleLaunchWarmup() {", 'func scheduleLaunchWarmup() { if CommandLine.arguments.contains("--focused") { return }')
    store.write_text(data)
    # Use a separate defaults domain even when run several times from the same checkout.
    for path in src.rglob("*.swift"):
        data = path.read_text()
        if "UserDefaults.standard" in data:
            path.write_text(data.replace("UserDefaults.standard", 'UserDefaults(suiteName: "cold.' + work.name + '")!'))
    (src / "ColdProbe.swift").write_text('''import Foundation
func probePhase(_ name: String) {
    let birth = Double(ProcessInfo.processInfo.environment["BIRTH"]!)!
    print("COLD_PHASE_MS", name, (Date().timeIntervalSince1970 - birth) * 1000)
}
func probeDirectory() throws -> URL {
    URL(fileURLWithPath: ProcessInfo.processInfo.environment["TMPDIR"]!, isDirectory: true)
}
@MainActor enum ProbeImages {
    static let birth = Double(ProcessInfo.processInfo.environment["BIRTH"]!)!
    static var pending = Set<String>()
    static var ranks = [String:[String]]()
    static var attempts = [String:Int]()
    static var hits = [String:Int]()
}
@main struct ColdProbe {
    @MainActor static func main() async throws {
        let birth = Double(ProcessInfo.processInfo.environment["BIRTH"]!)!
        func elapsed() -> Double { (Date().timeIntervalSince1970 - birth) * 1000 }
        probePhase("main")
        let store = AppStore()
        probePhase("store_ready")
        let mobile = AppStore.mobileBookDirectory
        let window = mobile ? CGSize(width: 390, height: 844) : CGSize(width: 940, height: 700)
        store.updateCatalogSize(window)
        await store.bootstrap()
        print("COLD_BOOT_MS", elapsed())
        guard let client = store.client else { fatalError("Failed to start core") }
        var seen = Set<String>()
        var previews = [String: Int]()
        var firstBook = false
        let firstOnly = CommandLine.arguments.contains("--first-only")
        let targets = ["hongguo::discover", "fanqie::discover"]
        while !store.finishedCatalogBatch && elapsed() < (firstOnly ? 15000 : 420000) {
            for (key, page) in store.feedPreviews where page.items.count > previews[key, default: 0] {
                print("COLD_PREVIEW", key, elapsed(), page.items.count)
                previews[key] = page.items.count
            }
            if !firstBook && store.warmBookCount > 0 {
                print("COLD_FIRST_BOOK_MS", elapsed())
                firstBook = true
            }
            for (key, page) in store.feedByModeChannel where seen.insert(key).inserted {
                print("COLD_PAGE", key, elapsed(), page.items.count)
            }
            if firstOnly && targets.allSatisfy({ previews[$0] != nil || store.feedByModeChannel[$0]?.items.isEmpty == false }) {
                print("COLD_FIRST_ONLY_MS", elapsed())
                await store.shutdown()
                return
            }
            try await Task.sleep(for: .milliseconds(20))
        }
        if firstOnly {
            await store.shutdown()
            exit(1)
        }
        print("COLD_END_MS", elapsed(), store.finishedCatalogBatch, store.warmBookCount)
        if CommandLine.arguments.contains("--writes") {
            func measure(_ label: String) async throws {
                try await Task.sleep(for: .milliseconds(500))
                _ = try await client.warmPlan(preferred: nil, light: false, stage: "measure")
                let counted = try await client.cacheUsage()
                let native = await ImagePipeline.shared.diskUsageBytes
                precondition(counted.usedBytes == counted.pageBytes + counted.thumbnailBytes)
                print("SETTINGS_USAGE", label, store.coreSettings.cacheMiB, counted.usedBytes + native,
                      counted.pageBytes, counted.thumbnailBytes, native, counted.unusedPrefetchBytes)
                var usage = rusage_info_v4()
                let status = withUnsafeMutablePointer(to: &usage) { ptr in
                    ptr.withMemoryRebound(to: rusage_info_t?.self, capacity: 1) {
                        proc_pid_rusage(getpid(), RUSAGE_INFO_V4, $0)
                    }
                }
                precondition(status == 0)
                print("WRITE_PHASE", label, usage.ri_logical_writes, usage.ri_diskio_byteswritten, usage.ri_phys_footprint)
            }
            guard store.finishedCatalogBatch else { exit(2) }
            try await measure("launch")
            if CommandLine.arguments.contains("--scroll") {
                for mode in [AppleMode.youtube, .bili] {
                    let key = store.feedKey(mode: mode, channel: "home")
                    await store.ensureFeedLoaded(mode: mode, channel: "home")
                    let screen = CatalogWindow.count(mode: mode, size: window, light: true)
                    try await measure(mode.rawValue + "_open")
                    for step in [0,1,2,3,0,1,2,3] {
                        let offset = step * screen
                        for _ in 0..<5 {
                            guard let page = store.feedByModeChannel[key], page.items.count > offset else { exit(3) }
                            let visible = Set(page.items.dropFirst(offset).prefix(screen).map { $0.stableKey })
                            let refill = store.prepareVisibleCards(page.items, visible: visible, mode: mode, pageKey: key)
                            if refill && page.hasMore {
                                store.prepareContinuation(mode: mode, channel: "home", cursor: page.nextCursor,
                                                          visible: visible, fillingWindow: true)
                            }
                            await store.windowTask?.value
                            while store.loadingFeedKeys.contains(key) { try await Task.sleep(for: .milliseconds(20)) }
                            print("SCROLL_ITEMS", key, step, page.items.count, refill, store.loadMoreErrors[key] ?? "ok")
                            if store.feedByModeChannel[key]?.nextCursor == page.nextCursor { break }
                        }
                        try await measure(mode.rawValue + "_" + String(step))
                    }
                }
            }
            await store.shutdown()
            return
        }
        var jobs = try await client.warmPlan(preferred: nil, light: false)
        jobs += try await client.warmPlan(preferred: nil, light: false, stage: "channels")
        var sections = try await client.warmPlan(preferred: nil, light: false, stage: "filters")
            .filter { mobile || $0.mode != .fanqie }
        sections += try await client.warmPlan(preferred: nil, light: false, stage: "boards")
        func describe(_ mode: AppleMode, _ channel: String, _ filter: [String:String], _ label: String) {
            print("AUDIT_LABEL", mode.rawValue, channel, filter.isEmpty ? "-" : CoreClient.encodeFilter(filter),
                  Data(label.utf8).base64EncodedString())
        }
        // Check the adapters' actual directory separately from the scheduler.
        var omitted = 0
        func checkSection(_ mode: AppleMode, _ channel: String, _ filter: [String:String]) {
            if !sections.contains(where: { $0.mode == mode && $0.channel == channel && $0.filter == filter }) {
                print("COLD_OMITTED_SECTION", mode.rawValue, channel, filter)
                omitted += 1
            }
        }
        for mode in AppleMode.allCases {
            let tabs = try await client.channels(mode: mode)
            for tab in tabs where mode.supportsPreview(tab.id) && tab.id != "live" {
                let channel = mode == .hongguo && tab.id == "discover" ? "recommend" : tab.id
                describe(mode, channel, [:], tab.title)
                if !jobs.contains(where: { $0.mode == mode && $0.channel == channel }) {
                    print("COLD_OMITTED", mode.rawValue, channel)
                    omitted += 1
                }
            }
        }
        var verified = 0
        var distinctRanks = Set<[String]>()
        for mode in AppleMode.allCases {
            let subset = sections.filter { $0.mode == mode }
            var hits = 0
            for job in subset {
                let filter = job.filter ?? [:]
                let p = try await client.recommendations(mode: mode, channel: job.channel, filter: filter, previewOnly: true, prefetch: true)
                if mode == .bili, job.channel == "hot", let rid = filter["rid"], !p.items.isEmpty {
                    let ids = p.items.map { $0.id }
                    if ids != ProbeImages.ranks[rid] || !distinctRanks.insert(ids).inserted {
                        print("COLD_MISSING_RANK_IDENTITY", rid)
                        omitted += 1
                    } else {
                        print("AUDIT_MATCH", rid, ids.count)
                    }
                }
                if mode == .hongguo, let content = filter["content"], filter["board"] == nil {
                    for opt in p.filters.first(where: { $0.key == "board" })?.options ?? [] where !opt.value.isEmpty {
                        describe(mode, "rank", ["content":content, "board":opt.value], opt.label)
                        checkSection(mode, "rank", ["content": content, "board": opt.value])
                    }
                }
                print("COLD_ENTRY", mode.rawValue, job.channel, CoreClient.encodeFilter(filter), p.items.count + p.shelves.count)
                if !p.items.isEmpty || !p.shelves.isEmpty { hits += 1 }
                else { print("COLD_SECTION_MISSING", mode.rawValue, job.channel, filter) }
            }
            print("COLD_SECTIONS", mode.rawValue, hits, subset.count)
            verified += hits
        }
        for key in ProbeImages.attempts.keys.sorted() {
            print("COLD_IMAGES", key, ProbeImages.hits[key] ?? 0, ProbeImages.attempts[key]!)
        }
        var pages = 0, books = 0, expected = 0, thumbs = 0, hits = 0
        for job in jobs {
            let filter = job.channel == "category" ? ["gender":"-1"] : [:]
            let p = try await client.recommendations(mode: job.mode, channel: job.channel, filter: filter, previewOnly: true, prefetch: true)
            let keys = ["bili.home":["tid"], "bili.hot":["rid"], "bili.pgc":["type"],
                        "hongguo.rank":["content","board"], "ximalaya.rank":["board"], "ximalaya.filter":["category"]]
            if let required = keys[job.mode.rawValue + "." + job.channel] {
                for key in required {
                    let options = p.filters.first { $0.key == key }?.options ?? []
                    if options.isEmpty { print("COLD_MISSING_FILTER", job.mode.rawValue, job.channel, key); omitted += 1 }
                    for opt in options where !opt.value.isEmpty {
                        describe(job.mode, job.channel, [key:opt.value], opt.label)
                        checkSection(job.mode, job.channel, [key:opt.value])
                    }
                }
            }
            if job.mode == .ximalaya {
                for opt in p.filters.first(where: { $0.key == "tab" })?.options ?? [] where !opt.value.isEmpty {
                    describe(job.mode, job.channel, ["tab":opt.value], opt.label)
                    checkSection(job.mode, job.channel, ["tab":opt.value])
                }
            }
            print("COLD_ENTRY", job.mode.rawValue, job.channel, "-", p.items.count + p.shelves.count + p.filters.count)
            if job.channel == "charts" && mobile {
                if p.filters.isEmpty { print("COLD_MISSING_BOARDS"); omitted += 1 }
                for group in p.filters {
                    for option in group.options {
                        for kind in ["1", "2"] {
                            let board = (group.key == "1" ? "1" : "0") + "_" + kind + "_" + option.value
                            describe(.fanqie, "charts", ["board":board], group.label + " · " + option.label + (kind == "1" ? " 新书" : " 在读"))
                            checkSection(.fanqie, "charts", ["board":board])
                        }
                    }
                }
            }
            if !p.items.isEmpty || !p.shelves.isEmpty || !p.filters.isEmpty { pages += 1 }
            else { print("COLD_MISSING", job.mode.rawValue, job.channel) }
            if job.channel == "category" {
                for gender in (mobile ? ["-1","1","0"] : ["-1"]) {
                    let directory = try await client.recommendations(mode: .fanqie, channel: "category", filter: ["gender":gender], previewOnly: true, prefetch: true)
                    guard let options = directory.filters.first?.options, !options.isEmpty else { print("COLD_MISSING_GROUP", gender); omitted += 1; continue }
                    for option in options {
                        expected += 1
                        let filter = AppStore.bookFilter(option.value, gender: gender)
                        describe(.fanqie, "category", filter, option.label)
                        let list = try await client.recommendations(mode: .fanqie, channel: "category", filter: filter, previewOnly: true, prefetch: true)
                        print("COLD_ENTRY", "fanqie", "category", CoreClient.encodeFilter(filter), list.items.count)
                        if !list.items.isEmpty { books += 1 }
                    }
                }
            }
            let count = CatalogWindow.count(mode: job.mode, size: window)
            for card in CatalogWindow.cards(p, count: count) where card.cover.contains("thumb-v1") {
                thumbs += 1
                if await ImagePipeline.shared.loadImage(rawURL: card.cover, source: card.source, maxPixelDimension: 640) != nil { hits += 1 }
            }
        }
        print("COLD_LOCAL", pages, jobs.count, books, expected, hits, thumbs)
        _ = try await client.warmPlan(preferred: nil, light: false)
        await store.shutdown()
        guard omitted == 0 && verified == sections.count && !sections.isEmpty && store.finishedCatalogBatch && pages == jobs.count && books == expected && expected > 0 && hits == thumbs && thumbs > 0 else { exit(1) }
    }
}
''')
    if focused_only:
        for probe in ["YouTubeWindowProbe.swift", "DiscoveryWindowProbe.swift"]:
            shutil.copyfile(Path(__file__).with_name(probe), src / probe)
        entry = src / "ColdProbe.swift"
        code = entry.read_text()
        marker = "var seen = Set<String>()"
        assert code.count(marker) == 1
        entry.write_text(code.replace(marker, """if CommandLine.arguments.contains("--focused") {
            if CommandLine.arguments.contains("--wide-drama") {
                try await checkDiscovery(store, client, mobile: false, wide: true)
            } else if CommandLine.arguments.contains("--discovery-window") {
                try await checkDiscovery(store, client, mobile: mobile)
            } else if CommandLine.arguments.contains("--youtube-home") {
                try await checkYouTubeHome(store, client)
            } else {
                try await checkYouTubeWindows(store, client, mobile: mobile)
            }
            await store.shutdown()
            return
        }
        """ + marker))
    subprocess.run(["swift", "build", "--package-path", str(pkg)], check=True)
    binary = pkg / ".build/debug/MyDouyinKit"
    guest = work / "guest"
    guest.mkdir()
    env = dict(os.environ, TMPDIR=str(guest)+"/", CFFIXED_USER_HOME=str(guest), HOME=str(guest))
    if args.youtube_home:
        for run in ("cold", "restart"):
            env["BIRTH"] = str(time.time())
            result = subprocess.run([str(binary), "--focused", "--youtube-home"], env=env,
                                    capture_output=True, text=True, timeout=120)
            phases = re.findall(r"^YT_HOME (.*)$", result.stdout, re.M)
            samples = re.findall(r"^CACHE_SAMPLE (.*)$", result.stderr, re.M)
            if result.returncode or len(phases) != 3 or len(samples) != 3:
                raise SystemExit(f"Incomplete home probe at {run}: {result.returncode}, {phases}")
            previous = [0] * 9
            for phase, sample in zip(phases, samples):
                current = list(map(int, sample.split()))
                delta = [n - p for n, p in zip(current, previous)]
                print("YT_HOME", run, phase, "tcp/page/cover", sum(delta[:2]), *delta[2:4], flush=True)
                if current[8] or ((run == "cold" and phase.startswith("open ")) or
                                  (run == "restart" and phase.startswith("warm "))) and any(delta[:6]):
                    raise SystemExit(f"Unexpected transfer or write at {run} {phase}")
                previous = current
        raise SystemExit(0)
    if args.youtube_window or discovery:
        prefix = "DISCOVERY" if discovery else "YT"
        flags = ["--wide-drama"] if args.wide_drama else (["--discovery-window"] if discovery else [])
        env["BIRTH"] = str(time.time())
        result = subprocess.run([str(binary), "--focused", *flags], env=env, capture_output=True, text=True, timeout=480)
        print(result.stdout, flush=True)
        phases = re.findall(rf"^{prefix}_PHASE (.*)$", result.stdout, re.M)
        samples = re.findall(r"^CACHE_SAMPLE (.*)$", result.stderr, re.M)
        if result.returncode or not samples or len(samples) != len(phases):
            raise SystemExit(f"Invalid {prefix} measurement: {result.returncode}, {len(samples)} counters")
        previous = [0] * 9
        print(f"{prefix}_FIELDS phase tcp_bytes page_bytes cover_bytes page_files cover_files")
        for name, row in zip(phases, samples):
            current = list(map(int, row.split()))
            delta = [n - p for n, p in zip(current, previous)]
            print(f"{prefix}_DELTA", name, sum(delta[:2]), *delta[2:6])
            memory_only = not name.endswith("_warm") if discovery else name.endswith(("_0", "_1", "_2", "_fast"))
            if current[8] or (memory_only and (delta[2] or delta[4])):
                raise SystemExit(f"Write error or continuation persisted at {name}")
            repeat = name.endswith(("_repeat", "_open")) if discovery else name.endswith("_1")
            if repeat and any(delta[:6]):
                raise SystemExit(f"Unexpected transfer or write on repeat at {name}")
            previous = current
        raise SystemExit(0)
    if args.writes:
        print("WRITE_DELTA phase rx tx page_bytes cover_bytes page_files cover_files page_used cover_used errors logical disk footprint", flush=True)
        for run in ["cold", "restart"]:
            env["BIRTH"] = str(time.time())
            result = subprocess.run([str(binary), "--writes"] + (["--scroll"] if run == "restart" else []),
                                    env=env, capture_output=True, text=True, timeout=650)
            print(result.stdout, flush=True)
            samples = re.findall(r"^CACHE_SAMPLE (.*)$", result.stderr, re.M)
            phases = re.findall(r"^WRITE_PHASE (.*)$", result.stdout, re.M)
            if result.returncode or len(samples) != len(phases) or not samples:
                print(result.stderr[-3000:])
                raise SystemExit(f"Failed {run} measurement: {result.returncode}")
            prior = [0] * 12
            for sample, phase in zip(samples, phases):
                label, *process = phase.split()
                current = list(map(int, sample.split() + process))
                delta = [v if i in (6,7,11) else v - prior[i] for i, v in enumerate(current)]
                print("WRITE_DELTA", run + "_" + label, *delta, flush=True)
                prior = current
        raise SystemExit(0)
    if args.first_only:
        env["BIRTH"] = str(time.time())
        subprocess.run([str(binary), "--first-only"], env=env, check=True, timeout=40)
        raise SystemExit(0)
    env["BIRTH"] = str(time.time())
    result = subprocess.run([str(binary)], env=env, stdout=subprocess.PIPE, text=True, timeout=460)
    # Go writes counters directly, potentially in the middle of a buffered Swift line.
    counters = re.compile(r"COLD_TCP_RX_TX (\d+) (\d+) (\d+) (\d+) (\d+)\n")
    samples = [tuple(map(int, pair)) for pair in counters.findall(result.stdout)]
    for rx, tx, *_ in samples:
        print("COLD_TCP_RX_TX", rx, tx)
    print(counters.sub("", result.stdout), end="")
    # End-of-queue query, directory, filters, nested boards and final check.
    if len(samples) < 6 or samples[-5][0] == 0 or samples[-5][:2] != samples[-1][:2]:
        raise RuntimeError("Invalid traffic counters or unexpected network transfer during local verification")
    print("COLD_TOTAL_BYTES", sum(samples[-5][:2]))
    print("COLD_CORE_BYTES", *samples[-5][2:4])
    print("COLD_READBACK_WRITES", *(samples[-1][i] - samples[-5][i] for i in (2, 3)))
    if samples[-1][4] or samples[-5][2:] != samples[-1][2:]:
        raise RuntimeError("Core file write error or new writes during readback")
    if result.returncode:
        raise SystemExit("Incomplete cold coverage. See COLD_MISSING / COLD_OMITTED / COLD_SECTION_MISSING above.")
