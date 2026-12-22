//go:build !applecore && !tvcore

package media

import "testing"

func TestMKVMalformedInputsNoPanic(t *testing.T) {
	// 1. E-AC-3 syncframe with strmtyp=0 (independent) and substreamid=1 (non-zero):
	//    must not divide by zero when samples == 0.
	eac3 := make([]byte, 16)
	eac3[0], eac3[1] = 0x0B, 0x77
	eac3[2] = 0x08 // strmtyp=0, substreamid=1, frmsiz high=0
	eac3[3] = 0x07 // frmsiz=7 -> (7+1)*2 = 16 bytes
	eac3[4] = 0x34 // fscod=0, numblkscod=3, acmod=2, lfeon=0
	eac3[5] = 16 << 3
	tr := mkvTrack{}
	configureDolbyAudio(&tr, eac3)

	// 2. EBML lacing with huge 5-byte VINT size must return nil without panic.
	laced := []byte{0x01, 0x08, 0x7F, 0xFF, 0xFF, 0xFF, 0x00, 0x00}
	if frames := splitMKVLacedFrames(laced, 3); frames != nil {
		t.Fatalf("expected nil for oversized EBML lacing, got %d frames", len(frames))
	}
}
