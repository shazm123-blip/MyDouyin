module douyin

go 1.27.3

require (
	github.com/MoeForge/moejs v0.1.1
	github.com/andybalholm/brotli v1.3.0
	github.com/beilunyang/openhongguo v0.4.1
	github.com/coder/websocket v1.8.15
	github.com/ebitengine/purego v0.11.1
	github.com/egoist/mygo v0.11.1
	github.com/gen2brain/h265 v0.2.7
	golang.org/x/crypto/x509roots/fallback v0.0.0-20261202032733-168022f7de66
	golang.org/x/image v0.46.0
	golang.org/x/net v0.59.0
	golang.org/x/text v0.43.0
)

require (
	github.com/MoeForge/moego v0.1.0-alpha.3 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	github.com/hajimehoshi/go-mp3 v0.3.4 // indirect
	golang.org/x/sys v0.48.0 // indirect
)

// Temporary: upstream PR #25 (keep x-medusa on /novel/player/video_model/v1/,
// required by Hongguo since 2026-11-23), PR #26 (search series cards keep
// their series_cover), plus zeroing x-medusa device flags (playback rejects
// bit 8 in 04 05 since 2026-12-02), and series search tabs leaving out the
// discussion posts and readers interleaved in them (blank cards), on
// margbug01/openhongguo's mydouyin branch. Remove once openhongguo releases
// them.
replace github.com/beilunyang/openhongguo => github.com/margbug01/openhongguo v0.4.2-0.20261203031615-37a904767800

replace github.com/egoist/mygo => github.com/margbug01/mygo v0.11.2-0.20261215104506-1c354b0262ef
