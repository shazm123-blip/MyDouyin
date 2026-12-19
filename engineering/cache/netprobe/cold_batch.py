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
parser.add_argument("--mobile", action="store_true", help="Use iOS layout, cache budgets and category filters on macOS")
mobile = parser.parse_args().mobile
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
    (work / "plan.go").write_text(plan.read_text().replace('"net/http"', '"net/http"\n "net"\n "fmt"')
        .replace("q := r.URL.Query()", 'fmt.Println("COLD_TCP_RX_TX",net.WarmRead.Load(),net.WarmWrite.Load())\n q := r.URL.Query()'))
    overlay = {str(net): str(work / "net.go"), str(plan): str(work / "plan.go")}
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
    if mobile:
        data = data.replace("static var mobileBookDirectory: Bool {\n        #if os(macOS)", "static var mobileBookDirectory: Bool {\n        #if false")
        data = data.replace("#if os(iOS)\n            let pixels", "#if true\n            let pixels")
        assert "static var mobileBookDirectory: Bool {\n        #if false" in data
    data = data.replace("_ = await ImagePipeline.shared.loadImage(rawURL: card.cover, source: card.source, maxPixelDimension: pixels, prefetch: true)",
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
    data = data.replace("_ = await preparedPage(client, job.mode, job.channel, filter)", """let sample = await preparedPage(client, job.mode, job.channel, filter)
                if sample?.items.isEmpty != false && sample?.shelves.isEmpty != false {
                    print("COLD_EMPTY", job.mode.rawValue, job.channel, filter, sample == nil)
                }""")
    store.write_text(data)
    # Use a separate defaults domain even when run several times from the same checkout.
    for path in src.rglob("*.swift"):
        data = path.read_text()
        if "UserDefaults.standard" in data:
            path.write_text(data.replace("UserDefaults.standard", 'UserDefaults(suiteName: "cold.' + work.name + '")!'))
    (src / "ColdProbe.swift").write_text('''import Foundation
func probeDirectory() throws -> URL {
    URL(fileURLWithPath: ProcessInfo.processInfo.environment["TMPDIR"]!, isDirectory: true)
}
@MainActor enum ProbeImages {
    static let birth = Double(ProcessInfo.processInfo.environment["BIRTH"]!)!
    static var pending = Set<String>()
    static var attempts = [String:Int]()
    static var hits = [String:Int]()
}
@main struct ColdProbe {
    @MainActor static func main() async throws {
        let birth = Double(ProcessInfo.processInfo.environment["BIRTH"]!)!
        func elapsed() -> Double { (Date().timeIntervalSince1970 - birth) * 1000 }
        let store = AppStore()
        let mobile = AppStore.mobileBookDirectory
        let window = mobile ? CGSize(width: 390, height: 844) : CGSize(width: 940, height: 700)
        store.updateCatalogSize(window)
        await store.bootstrap()
        print("COLD_BOOT_MS", elapsed())
        guard let client = store.client else { fatalError("Failed to start core") }
        var seen = Set<String>()
        var previews = [String: Int]()
        var firstBook = false
        while !store.finishedCatalogBatch && elapsed() < 420000 {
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
            try await Task.sleep(for: .milliseconds(20))
        }
        print("COLD_END_MS", elapsed(), store.finishedCatalogBatch, store.warmBookCount)
        var jobs = try await client.warmPlan(preferred: nil, light: false)
        jobs += try await client.warmPlan(preferred: nil, light: false, stage: "channels")
        var sections = try await client.warmPlan(preferred: nil, light: false, stage: "filters")
            .filter { mobile || $0.mode != .fanqie }
        sections += try await client.warmPlan(preferred: nil, light: false, stage: "boards")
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
                if !jobs.contains(where: { $0.mode == mode && $0.channel == channel }) {
                    print("COLD_OMITTED", mode.rawValue, channel)
                    omitted += 1
                }
            }
        }
        var verified = 0
        for mode in AppleMode.allCases {
            let subset = sections.filter { $0.mode == mode }
            var hits = 0
            for job in subset {
                let filter = job.filter ?? [:]
                let p = try await client.recommendations(mode: mode, channel: job.channel, filter: filter, previewOnly: true, prefetch: true)
                if mode == .hongguo, let content = filter["content"], filter["board"] == nil {
                    for opt in p.filters.first(where: { $0.key == "board" })?.options ?? [] where !opt.value.isEmpty {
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
            let p = try await client.recommendations(mode: job.mode, channel: job.channel, filter: filter, previewOnly: true)
            let keys = ["bili.home":["tid"], "bili.hot":["rid"], "bili.pgc":["type"],
                        "hongguo.rank":["content","board"], "ximalaya.rank":["board"], "ximalaya.filter":["category"]]
            if let required = keys[job.mode.rawValue + "." + job.channel] {
                for key in required {
                    let options = p.filters.first { $0.key == key }?.options ?? []
                    if options.isEmpty { print("COLD_MISSING_FILTER", job.mode.rawValue, job.channel, key); omitted += 1 }
                    for opt in options where !opt.value.isEmpty { checkSection(job.mode, job.channel, [key:opt.value]) }
                }
            }
            if job.mode == .ximalaya {
                for opt in p.filters.first(where: { $0.key == "tab" })?.options ?? [] where !opt.value.isEmpty {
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
                            checkSection(.fanqie, "charts", ["board":board])
                        }
                    }
                }
            }
            if !p.items.isEmpty || !p.shelves.isEmpty || !p.filters.isEmpty { pages += 1 }
            else { print("COLD_MISSING", job.mode.rawValue, job.channel) }
            if job.channel == "category" {
                for gender in (mobile ? ["-1","1","0"] : ["-1"]) {
                    let directory = try await client.recommendations(mode: .fanqie, channel: "category", filter: ["gender":gender], previewOnly: true)
                    guard let options = directory.filters.first?.options, !options.isEmpty else { print("COLD_MISSING_GROUP", gender); omitted += 1; continue }
                    for option in options {
                        expected += 1
                        let filter = AppStore.bookFilter(option.value, gender: gender)
                        let list = try await client.recommendations(mode: .fanqie, channel: "category", filter: filter, previewOnly: true)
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
    subprocess.run(["swift", "build", "--package-path", str(pkg)], check=True)
    binary = pkg / ".build/debug/MyDouyinKit"
    guest = work / "guest"
    guest.mkdir()
    env = dict(os.environ, TMPDIR=str(guest)+"/", CFFIXED_USER_HOME=str(guest), HOME=str(guest))
    env["BIRTH"] = str(time.time())
    result = subprocess.run([str(binary)], env=env, stdout=subprocess.PIPE, text=True, timeout=460)
    # Go writes counters directly, potentially in the middle of a buffered Swift line.
    counters = re.compile(r"COLD_TCP_RX_TX (\d+) (\d+)\n")
    samples = [tuple(map(int, pair)) for pair in counters.findall(result.stdout)]
    for rx, tx in samples:
        print("COLD_TCP_RX_TX", rx, tx)
    print(counters.sub("", result.stdout), end="")
    # End-of-queue query, directory, filters, nested boards and final check.
    if len(samples) < 6 or samples[-5][0] == 0 or samples[-5] != samples[-1]:
        raise RuntimeError("Invalid traffic counters or unexpected network transfer during local verification")
    print("COLD_TOTAL_BYTES", sum(samples[-5]))
    if result.returncode:
        raise SystemExit("Incomplete cold coverage. See COLD_MISSING / COLD_OMITTED / COLD_SECTION_MISSING above.")
