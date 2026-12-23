module douyin

go 1.27.3

require (
	github.com/andybalholm/brotli v1.3.0
	github.com/beilunyang/openhongguo v0.4.1
	github.com/coder/websocket v1.8.17
	github.com/gen2brain/h265 v0.2.7
	golang.org/x/crypto/x509roots/fallback v0.0.0-20261222204925-9fdfd382df7f
	golang.org/x/net v0.65.0
	golang.org/x/sys v0.51.0
	golang.org/x/text v0.45.0
)

// Temporary: upstream v0.4.2 merged x-medusa retention on playback and
// zeroed medusaDeviceFlags (PR #30), but still lacks PR #26 (search series
// cards keep series_cover) and filtering discussion posts/readers out of
// series search tabs (blank cards), carried on margbug01/openhongguo's
// mydouyin branch. Remove once upstream releases them.
replace github.com/beilunyang/openhongguo => github.com/margbug01/openhongguo v0.4.2-0.20261203031615-37a904767800
