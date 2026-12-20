//go:build !applecore

package core

import (
	"bytes"
	"image"
	"image/draw"
	"image/jpeg"
	"runtime"

	"github.com/gen2brain/h265/heic"
)

// maxCoverPixels bounds the picture heicToJPEG decodes (2048x2048 = 16 MB RGBA),
// matching validPublicPoster so 32-bit Android TV stays well within GOMEMLIMIT.
const maxCoverPixels = 4 << 20

var heicTranscodeSm = func() chan struct{} {
	if runtime.GOARCH == "arm" {
		return make(chan struct{}, 1)
	}
	return make(chan struct{}, 2)
}()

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
		draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
		src = rgba
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: 82}); err != nil {
		return nil
	}
	return buf.Bytes()
}
