#!/bin/bash
# Build only. This test copy never replaces the distribution project or core.
set -euo pipefail
cd "$(dirname "$0")/../.."
: "${DEVELOPMENT_TEAM:?set DEVELOPMENT_TEAM to your signing team}"
: "${PROBE_BUNDLE_ID:?set PROBE_BUNDLE_ID to a provisioned test bundle}"
[[ "$PROBE_BUNDLE_ID" =~ ^[a-zA-Z0-9.-]+$ ]] || exit 2
mkdir -p build.noindex
logdir="$(mktemp -d "$PWD/build.noindex/guest-XXXXXXXX")"
echo "Isolated test build in $logdir"
out="$logdir/apple";mkdir -p "$out";rsync -a --exclude '.build' --exclude xcuserdata apple/ "$out/"
sed -i '' "s/dev\\.margbug\\.mydouyin\\.ios/$PROBE_BUNDLE_ID/g" "$out/MyDouyinApple.xcodeproj/project.pbxproj"
kit="$out/MyDouyinKit/Sources/MyDouyinKit"
sed '/#if SWIFT_PACKAGE/,/#endif/d' "$out/MyDouyinKit/Tests/MyDouyinKitTests/GuestCatalogProbe.swift" > "$kit/GuestCatalogProbe.swift"
python3 - "$kit" <<'PY'
import pathlib,sys
d=pathlib.Path(sys.argv[1])
p=d/'GuestCatalogProbe.swift'
p.write_text(p.read_text().replace('    @Sendable func report(_ line:', '''    let outputURL = URL(fileURLWithPath: NSHomeDirectory()).appendingPathComponent("tmp/guest-catalog.tsv")
    try? Data().write(to: outputURL)
    let file = try? FileHandle(forWritingTo: outputURL)
    defer { try? file?.close() }
    @Sendable func report(_ line:''').replace('FileHandle.standardOutput.write','file?.write'))
s = p.read_text().replace('func probeGuestCatalog(_ client: CoreClient)', 'func probeGuestCatalog(_ client: CoreClient, endpoint: CoreEndpoint, elapsed: Double)')
s = s.replace('        await probeActions(client, report: report)', r'''        report("NATIVE\tcore\tstart\tfirst\t\(String(format: "%.2f", elapsed))\t1")
        if let url = URL(string: endpoint.apiBaseUrl + "/api/v1/companion/status") {
            var request = URLRequest(url: url)
            request.setValue("Bearer \(endpoint.token)", forHTTPHeaderField: "Authorization")
            let since = ProcessInfo.processInfo.systemUptime
            let reply = try? await CoreClient.embeddedData(for: request)
            let ms = (ProcessInfo.processInfo.systemUptime - since) * 1000
            report("NATIVE\tcore\tcompanion/status\tfirst\t\(String(format: "%.2f", ms))\t\(reply?.1 == 200 ? 1 : -1)")
        }
        await probeActions(client, report: report)''')
p.write_text(s)
p=d/'Stores/AppStore.swift'
s=p.read_text().replace('        let state = await CoreRuntime.shared.start()', '''        let probeStart = ProcessInfo.processInfo.systemUptime
        let state = await CoreRuntime.shared.start()
        let probeElapsed = (ProcessInfo.processInfo.systemUptime - probeStart) * 1000''',1)
p.write_text(s.replace('        replaceClient(coreClient)','''        if (ProcessInfo.processInfo.environment["GUEST_SWEEP"] == "1" || ProcessInfo.processInfo.arguments.contains("--guest-probe")) {
            await probeGuestCatalog(coreClient, endpoint: endpoint, elapsed: probeElapsed)
            await CoreRuntime.shared.stop()
            return
        }
        replaceClient(coreClient)''',1))
p=d/'CoreBridge/CoreRuntime.swift'
p.write_text(p.read_text().replace('        return (appData.path, caches.path)','''        if (ProcessInfo.processInfo.environment["GUEST_SWEEP"] == "1" || ProcessInfo.processInfo.arguments.contains("--guest-probe")) {
            let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString).appendingPathComponent("Library/Application Support")
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            return (dir.path, dir.appendingPathComponent("cache").path)
        }
        return (appData.path, caches.path)'''))
assert 'guest-catalog.tsv' in (d/'GuestCatalogProbe.swift').read_text()
assert 'await probeGuestCatalog(coreClient, endpoint: endpoint, elapsed: probeElapsed)' in (d/'Stores/AppStore.swift').read_text()
assert 'GUEST_SWEEP' in p.read_text()
PY
python3 - "$logdir" <<'PY'
from pathlib import Path
import json,sys
d=Path(sys.argv[1])
p=Path('cmd/ioscore/main.go').absolute()
alt=d/'guest_main.go'
alt.write_text(p.read_text().replace('c, err := core.Start(dataDir, cacheDir, cfg)','''if filepath.Base(filepath.Dir(dataDir)) == "Library" && filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(dataDir)))) == "tmp" {
    os.Setenv("HOME", filepath.Dir(filepath.Dir(dataDir)))
}
c, err := core.Start(dataDir, cacheDir, cfg)'''))
assert 'os.Setenv("HOME"' in alt.read_text()
(d/'qa-overlay.json').write_text(json.dumps({"Replace":{str(p):str(alt)}}))
PY
GOFLAGS="-overlay=$logdir/qa-overlay.json" ./scripts/build-apple-core.sh --out "$logdir/qa-core" --slice device --copy-to "$out" >"$logdir/device-core.log" 2>&1
xcodebuild -project "$out/MyDouyinApple.xcodeproj" -configuration Release -derivedDataPath "$logdir/device" CURRENT_PROJECT_VERSION="${PROBE_BUILD:-1}" -scheme MyDouyinMobile -destination generic/platform=iOS DEVELOPMENT_TEAM="$DEVELOPMENT_TEAM" CODE_SIGN_STYLE=Automatic "CODE_SIGN_IDENTITY=Apple Development" build >"$logdir/qa.log" 2>&1 || { tail -25 "$logdir/qa.log"; exit 1; }
echo "$logdir/device/Build/Products/Release-iphoneos/MyMedia.app"
