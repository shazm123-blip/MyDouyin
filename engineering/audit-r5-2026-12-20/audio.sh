#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
kit="$scratch/MyDouyinKit"
mkdir -p "$kit/Tests/MyDouyinKitTests"
cp apple/MyDouyinKit/Package.swift "$kit/"
cp -R apple/MyDouyinKit/Sources "$kit/"
ln -s "$PWD/apple/MyDouyinCore.xcframework" "$scratch/MyDouyinCore.xcframework"
cp engineering/audit-r5-2026-12-20/AudioProbe.swift.txt "$kit/Tests/MyDouyinKitTests/AudioProbe.swift"
export R5_WAV="$scratch/blank.wav"
python3 - <<'PY'
import os,wave
with wave.open(os.environ['R5_WAV'],'wb') as f:
    f.setparams((1,2,16000,0,'NONE','NONE'))
    f.writeframes(bytes(16000*2*60))
PY
# Optional experiment only touches the disposable package copied above.
if [ "${1:-}" = --trial ]; then
    python3 - "$kit/Sources/MyDouyinKit/Media/AudioPlaybackEngine.swift" <<'TRIAL'
from pathlib import Path
import sys
f = Path(sys.argv[1])
src = f.read_text()
pause = "let wasPlaying = isPlaying\n        player.pause()"
skip = "seek(to: currentTimeSec + delta)"
if src.count(pause) != 1 or src.count(skip) != 1:
    raise SystemExit("Audio engine changed, review the experiment first")
src = src.replace(pause, pause + """
        let actual = player.currentTime().seconds
        if actual.isFinite && actual >= 0 { currentTimeSec = actual }""")
src = src.replace(skip, """let actual = player.currentTime().seconds
        seek(to: (actual.isFinite && actual >= 0 ? actual : currentTimeSec) + delta)""")
f.write_text(src)
TRIAL
fi
swift test --package-path "$kit" --filter r5SilentPause
