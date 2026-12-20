package core

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestServeEmbeddedConcurrentWithRebindAPI(t *testing.T) {
	c := startCore(t, Config{DisablePlugins: true})
	var wg sync.WaitGroup
	stop := make(chan struct{})

	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
				req.Header.Set("Authorization", "Bearer "+c.Info().Token)
				rec := httptest.NewRecorder()
				c.ServeEmbedded(rec, req)
				if rec.Code != http.StatusOK {
					t.Errorf("ServeEmbedded status = %d, want 200", rec.Code)
					return
				}
			}
		}()
	}

	for range 5 {
		c.rebindAPI(c.Info().APIBaseURL)
	}
	close(stop)
	wg.Wait()
}

func TestValidRasterStructuralPNGAndWebP(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	fullPNG := pngBuf.Bytes()
	if !validRaster(fullPNG, 2<<20) {
		t.Fatal("valid PNG rejected")
	}
	if validRaster(fullPNG[:len(fullPNG)-4], 2<<20) {
		t.Fatal("truncated PNG accepted")
	}

	// Minimal valid WebP RIFF framing check.
	vp8x := make([]byte, 30)
	copy(vp8x[0:4], "RIFF")
	binary.LittleEndian.PutUint32(vp8x[4:8], uint32(len(vp8x)-8))
	copy(vp8x[8:12], "WEBP")
	if !validWebPStructure(vp8x) {
		t.Fatal("valid WebP RIFF header rejected")
	}
	if validWebPStructure(vp8x[:len(vp8x)-1]) {
		t.Fatal("truncated WebP RIFF accepted")
	}

	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	fullJPG := jpgBuf.Bytes()
	if !validRaster(fullJPG, 2<<20) {
		t.Fatal("valid JPEG rejected")
	}
	if validRaster(fullJPG[:len(fullJPG)-2], 2<<20) {
		t.Fatal("truncated JPEG without EOI accepted")
	}
}

func BenchmarkValidRasterStructural(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for i := range img.Pix {
		img.Pix[i] = byte(i*13 + i/257)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		b.Fatal(err)
	}
	data := buf.Bytes()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if !validRaster(data, 2<<20) {
			b.Fatal("unexpected invalid")
		}
	}
}

func BenchmarkValidRasterFullDecodeBaseline(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for i := range img.Pix {
		img.Pix[i] = byte(i*13 + i/257)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		b.Fatal(err)
	}
	data := buf.Bytes()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCatalogHashBytesVsCatalogKey(b *testing.B) {
	card := MediaCard{
		ID:          "BV1xx411c7mD",
		Source:      ModeBili,
		Title:       "Performance Benchmark Sample Video Title 性能基准测试标题",
		Author:      "TestCreator",
		Cover:       "https://i0.hdslb.com/bfs/archive/abcdef1234567890.jpg",
		DurationSec: 615,
	}
	raw, _ := json.Marshal(card)
	b.Run("catalogKey_legacy", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			_ = catalogKey("bili", string(raw))
		}
	})
	b.Run("catalogHashBytes_new", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			_ = catalogHashBytes("bili", raw)
		}
	})
}
