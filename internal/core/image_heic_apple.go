//go:build applecore

package core

// Apple macOS 15+ and iOS 18+ natively decode HEIC/HEIF in hardware via ImageIO;
// returning nil serves original HEIC bytes without bundling a pure-Go H.265 decoder.
func heicToJPEG([]byte) []byte { return nil }
