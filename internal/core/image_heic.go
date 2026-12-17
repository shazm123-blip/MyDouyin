//go:build !applecore

package core

import (
	"bytes"
	"image"
	"image/jpeg"

	"github.com/gen2brain/h265/heic"
	"golang.org/x/image/draw"
)

// maxCoverPixels bounds the picture heicToJPEG decodes, 64 MB as RGBA, as
// decodeNativeImage bounds the desktop's: the core runs on the TV.
const maxCoverPixels = 16 << 20

var heicTranscodeSm = make(chan struct{}, 2)

// heicToJPEG re-encodes a HEIC cover as JPEG, or returns nil when it does not
// decode, and the route serves the original bytes as before.
func heicToJPEG(data []byte) []byte {
	cfg, err := heic.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxCoverPixels {
		return nil
	}
	heicTranscodeSm <- struct{}{}
	defer func() { <-heicTranscodeSm }()

	img, err := heic.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	var src image.Image = img
	switch img.(type) {
	case *image.YCbCr, *image.RGBA:
		// jpeg.Encode already has fast paths for YCbCr and RGBA without allocating a copy.
	default:
		// Decode may give NRGBA; copy to RGBA so jpeg avoids At() per pixel.
		b := img.Bounds()
		rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Copy(rgba, image.Point{}, img, b, draw.Src, nil)
		src = rgba
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: 82}); err != nil {
		return nil
	}
	return buf.Bytes()
}
