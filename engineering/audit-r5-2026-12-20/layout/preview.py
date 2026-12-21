"""Prepare an isolated simulator preview from this checkout. Never edit app sources in place."""
from pathlib import Path
import argparse
import shutil
import subprocess

folder = Path(__file__).resolve().parent
root = folder.parents[2]
parser = argparse.ArgumentParser()
parser.add_argument("--source", type=Path, default=root)
parser.add_argument("--core", type=Path, required=True, help="XCFramework with an iOS simulator slice")
args = parser.parse_args()
baseline = args.source.resolve() != root
out = root / "build.noindex/ui-r5" / ("preview-before" if baseline else "preview") / "apple"
src = args.source.resolve() / "apple"
if not (args.core / "ios-arm64-simulator").is_dir() or src == out.resolve():
    parser.error("Use a source checkout and a core with an iOS simulator slice")
out.mkdir(parents=True, exist_ok=True)
for name in ("MyDouyinApp", "MyDouyinLiveActivity", "MyDouyinKit"):
    shutil.copytree(src/name, out/name, dirs_exist_ok=True,
                    ignore=shutil.ignore_patterns(".build", ".swiftpm", "*.xcodeproj"))
shutil.copytree(args.core, out/"MyDouyinCore.xcframework", dirs_exist_ok=True)
project = (src/"project.yml").read_text().replace("dev.margbug.mydouyin.ios", "dev.margbug.mydouyin.layoutqa")
(out/"project.yml").write_text(project)
app = out / "MyDouyinApp"
main = app / "App/MyDouyinApp.swift"
main.write_text(main.read_text().replace("@main\nstruct MyDouyinAppleApp", "struct MyDouyinAppleApp", 1))
fixture = (folder/"Preview.swift.txt").read_text()
if baseline:
    # The old client exposes both system commands at the ends of the album.
    # Measure its layout without requiring the new command behavior.
    fixture = fixture.replace("await checkRemoteQueue()", "store.audioEngine.previewTrack(session)")
(app/"App/LayoutPreview.swift").write_text(fixture)
reader = app/"Reader/FanqieReaderView.swift"
s = reader.read_text()
assert 'await loadBookAndChapter(itemID: initial)' in s
reader.write_text(s.replace("let initial = store.activeReaderInitialItemID", "").replace(
    "await loadBookAndChapter(itemID: initial)", '''let data = Data(#"{"bookId":"1","itemId":"1","title":"第十二章 远方的灯塔与一封信","index":11,"total":120,"prevId":"0","nextId":"2","paragraphs":["潮水悄悄漫过石阶，一只白色帆船从雾里驶出。"]}"#.utf8)
            chapter = try? JSONDecoder().decode(CoreReadChapter.self, from: data)
            toc = [CoreEpisode(index: 11, id: "1", title: "第十二章")]
            isLoading = false
            showHUD = true
            repaginate(for: containerSize)'''))
for engine in ["AudioPlaybackEngine", "VideoPlaybackEngine"]:
    path = out / "MyDouyinKit/Sources/MyDouyinKit/Media" / (engine+".swift")
    with path.open("a") as file:
        file.write(f"""
extension {engine} {{
    public func previewTrack(_ track: CorePlaySession) {{
        session = track
        currentTimeSec = 4200
        durationSec = Double(track.durationSec)
    }}
}}
""")
subprocess.run(["xcodegen", "generate"], cwd=out, check=True)
print(out)
