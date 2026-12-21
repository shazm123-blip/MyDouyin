package core

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"testing"
)

func makeTestWebPVP8(w, h int) []byte {
	// RIFF + size + WEBP + "VP8 " + chunkSize(10) + 3-byte frame tag + 9d 01 2a + w + h
	buf := make([]byte, 30)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(buf)-8))
	copy(buf[8:12], "WEBP")
	copy(buf[12:16], "VP8 ")
	binary.LittleEndian.PutUint32(buf[16:20], 10)
	buf[20] = 0x00 // keyframe bit 0
	buf[23], buf[24], buf[25] = 0x9D, 0x01, 0x2A
	binary.LittleEndian.PutUint16(buf[26:28], uint16(w))
	binary.LittleEndian.PutUint16(buf[28:30], uint16(h))
	return buf
}

func makeTestWebPVP8L(w, h int) []byte {
	buf := make([]byte, 25)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(buf)-8))
	copy(buf[8:12], "WEBP")
	copy(buf[12:16], "VP8L")
	binary.LittleEndian.PutUint32(buf[16:20], 5)
	buf[20] = 0x2F
	bits := uint32(w-1) | (uint32(h-1) << 14)
	binary.LittleEndian.PutUint32(buf[21:25], bits)
	return buf
}

func makeTestWebPVP8X(w, h int) []byte {
	buf := make([]byte, 30)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(buf)-8))
	copy(buf[8:12], "WEBP")
	copy(buf[12:16], "VP8X")
	binary.LittleEndian.PutUint32(buf[16:20], 10)
	w1, h1 := uint32(w-1), uint32(h-1)
	buf[24], buf[25], buf[26] = byte(w1), byte(w1>>8), byte(w1>>16)
	buf[27], buf[28], buf[29] = byte(h1), byte(h1>>8), byte(h1>>16)
	return buf
}

func TestValidRasterHeaderParserHandlesJPEG_PNG_WebP(t *testing.T) {
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, image.NewRGBA(image.Rect(0, 0, 320, 180)), nil); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	if !validRaster(jpgBuf.Bytes(), 2<<20) {
		t.Fatal("valid 320x180 JPEG rejected")
	}
	if validRaster(jpgBuf.Bytes()[:len(jpgBuf.Bytes())-4], 2<<20) {
		t.Fatal("truncated JPEG accepted")
	}

	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 240, 160))); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	if !validRaster(pngBuf.Bytes(), 2<<20) {
		t.Fatal("valid 240x160 PNG rejected")
	}
	if validRaster(pngBuf.Bytes()[:len(pngBuf.Bytes())-8], 2<<20) {
		t.Fatal("truncated PNG accepted")
	}

	for name, data := range map[string][]byte{
		"VP8":  makeTestWebPVP8(480, 270),
		"VP8L": makeTestWebPVP8L(480, 270),
		"VP8X": makeTestWebPVP8X(480, 270),
	} {
		if !validRaster(data, 2<<20) {
			t.Fatalf("valid %s WebP rejected", name)
		}
		if validRaster(data[:len(data)-2], 2<<20) {
			t.Fatalf("truncated %s WebP accepted", name)
		}
	}

	// Too small (< 121x68) and too large (> 2048) must be rejected.
	if validRaster(makeTestWebPVP8(80, 45), 2<<20) {
		t.Fatal("undersized WebP accepted")
	}
	if validRaster(makeTestWebPVP8(2500, 1400), 2<<20) {
		t.Fatal("oversized WebP accepted")
	}
}

func TestYTModeCloseClearsLocalCaches(t *testing.T) {
	m := &ytMode{
		devCodes: map[string]string{"s1": "code"},
		windows:  map[string]ytWindowCursor{"w1": {}},
		sign:     &ytSigner{},
	}
	m.noteComments("v1", "tok")
	m.noteReplyToken("c1", "tok")
	if m.comments.Len() != 1 || m.replies.Len() != 1 {
		t.Fatal("missing tokens before Close")
	}
	m.Close()
	if m.comments.Len() != 0 || m.replies.Len() != 0 || len(m.devCodes) != 0 || len(m.windows) != 0 {
		t.Fatalf("ytMode.Close did not clear internal maps")
	}
}
