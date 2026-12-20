package app

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Generate the other formats from the same screenshot outside the timed loop.
func BenchmarkCoverThumbnail(b *testing.B) {
	webp, err := os.ReadFile("../../docs/screenshots/hero.webp")
	if err != nil {
		b.Fatal(err)
	}
	src, _, err := image.Decode(bytes.NewReader(webp))
	if err != nil {
		b.Fatal(err)
	}
	var photo, alpha bytes.Buffer
	if err := jpeg.Encode(&photo, src, &jpeg.Options{Quality: 88}); err != nil {
		b.Fatal(err)
	}
	img := image.NewNRGBA(src.Bounds())
	draw.Draw(img, img.Bounds(), src, image.Point{}, draw.Src)
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 192
	}
	if err := png.Encode(&alpha, img); err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{{"JPEG", photo.Bytes()}, {"WebP", webp}, {"AlphaPNG", alpha.Bytes()}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				bmp, encoded, err := decodePictureEdgeBytes(tc.data, coverEdge)
				if err != nil || len(encoded) == 0 {
					b.Fatalf("thumbnail: %v", err)
				}
				w, h := bmp.Size()
				b.ReportMetric(float64(w*h*4), "retained-pixel-bytes")
				b.ReportMetric(float64(len(encoded)), "cache-bytes")
			}
		})
	}
}

func TestThumbnailAlphaAndRestore(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 801, 403))
	draw.Draw(src, image.Rect(0, 0, 801, 200), image.NewUniform(color.NRGBA{R: 255, A: 128}), image.Point{}, draw.Src)
	draw.Draw(src, image.Rect(0, 200, 801, 403), image.NewUniform(color.NRGBA{B: 255, A: 255}), image.Point{}, draw.Src)
	var raw bytes.Buffer
	if err := png.Encode(&raw, src); err != nil {
		t.Fatal(err)
	}
	bmp, encoded, err := decodePictureEdgeBytes(raw.Bytes(), 160)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := bmp.Size(); w != 160 || h != 80 {
		t.Fatalf("thumbnail %dx%d", w, h)
	}
	img, err := png.Decode(bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	r, _, _, a := img.At(80, 20).RGBA()
	_, _, blue, _ := img.At(80, 60).RGBA()
	if a < 0x7e00 || a > 0x8200 || r < 0x7800 || blue < 0xf000 {
		t.Fatalf("lost alpha or inverted rows: %x %x %x", r, a, blue)
	}
	render := func(b *ui.Bitmap) []byte {
		tt := ui.NewTester(func(c *ui.Context) { ui.Image(c, b).Size(160, 80) }, 160, 80)
		tt.Frame()
		return bytes.Clone(tt.Image().Pix)
	}
	before := render(bmp)
	bmp.ReleasePixels()
	cached, err := ui.DecodeBitmap(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 160*80*4 || before[(20*160+80)*4] < 100 || before[(60*160+80)*4+2] < 230 || !bytes.Equal(before, render(bmp)) || !bytes.Equal(before, render(cached)) {
		t.Fatal("render changed after releasing pixels or decoding cached bytes")
	}
}

func TestThumbnailBoundsAndCache(t *testing.T) {
	webp, err := os.ReadFile("../../docs/screenshots/hero.webp")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		data   []byte
		across bool
		w, h   int
	}{
		{"jpeg", makeJPEG(801, 403), false, 160, 80},
		{"portrait-reading", makeJPEG(403, 801), true, 160, 318},
		{"webp", webp, false, 160, 105},
		{"small", makeJPEG(127, 90), false, 127, 90},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bmp, encoded, err := decodePictureBytes(tc.data, 160, tc.across)
			if err != nil {
				t.Fatal(err)
			}
			if w, h := bmp.Size(); w != tc.w || h != tc.h {
				t.Fatalf("bitmap %dx%d", w, h)
			}
			cfg, _, err := image.DecodeConfig(bytes.NewReader(encoded))
			if err != nil || cfg.Width != tc.w || cfg.Height != tc.h {
				t.Fatalf("cache: %+v, %v", cfg, err)
			}
			if tc.name == "small" && !bytes.Equal(encoded, tc.data) {
				t.Fatal("unscaled source re-encoded")
			}
		})
	}
	// Advertise an oversized JPEG without allocating the source pixels.
	oversized := makeJPEG(64, 64)
	frame := bytes.Index(oversized, []byte{0xff, 0xc0})
	if frame < 0 {
		t.Fatal("missing JPEG frame")
	}
	copy(oversized[frame+5:], []byte{0x20, 0, 0x20, 0})
	if _, _, err := decodePictureEdgeBytes(oversized, 160); err == nil || !strings.Contains(err.Error(), "dimensions exceed limit") {
		t.Fatalf("size limit: %v", err)
	}
}
