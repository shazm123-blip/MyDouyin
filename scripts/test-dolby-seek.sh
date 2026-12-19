#!/usr/bin/env bash
# Opt-in. Requires curl, FFmpeg with Dolby Vision frame side data, and Go.
# Apple TV Trailer Advanced, https://developer.apple.com/streaming/examples/
# Cache only the opening ~72 seconds. Never package the sample with the app.
set -euo pipefail
cd "$(dirname "$0")/.."
export MYDOUYIN_DOLBY_FIXTURE="$PWD/build.noindex/dolby-seek"
base=https://devstreaming-cdn.apple.com/videos/streaming/examples/adv_dv_atmos
mkdir -p "$MYDOUYIN_DOLBY_FIXTURE"
(
    cd "$MYDOUYIN_DOLBY_FIXTURE"
    work=$(mktemp -d ./prepare.XXXXXXXX)
    trap 'rm -rf "$work"' EXIT
    track() {
        local name=$1 path=$2 segments=$3 i ext
        if [[ -s "$name.mp4" ]]; then return; fi
        for ((i=0; i<=segments; i++)); do
            ext=m4s
            if (( i == 0 )); then ext=mp4; fi
            curl -fsSL --retry 3 --max-time 90 "$base/$path/fileSequence$i.$ext" -o "$work/part"
            cat "$work/part" >> "$work/$name-frag.mp4"
        done
        ffmpeg -nostdin -v error -i "$work/$name-frag.mp4" -c copy -strict unofficial -movflags +faststart "$work/$name.mp4"
        mv "$work/$name.mp4" .
    }
    track video Job2dae5735-d6ca-48ca-91be-0ec0bead535c-107702578-hls_bundle_hdrhls797_dolbyvision 13
    track audio Job932393e2-1e4f-4fdb-ab59-0d201f752656-107660254-Transcode_audio_full_en_atmos_0_1-en_audio 12
    # Produce a second, ordinary 5.1 E-AC-3 track without the JOC extension.
    ffmpeg -nostdin -v error -i audio.mp4 -c:a eac3 -b:a 384k -ac 6 -movflags +faststart "$work/plain.mp4"
    mv "$work/plain.mp4" .
)
go test ./internal/yt -count=1 -run '^Test(DirectSurroundKeepsHDRAndStereo|DirectSurroundPrimarySeek|DolbySeek)$' -v
