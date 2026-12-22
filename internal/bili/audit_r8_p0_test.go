package bili

import (
	"encoding/binary"
	"testing"
)

func TestDecodeLiveFramesRejectsOverflowPacketLength(t *testing.T) {
	// First valid 16-byte frame so pos advances to 16, followed by a second
	// frame whose pktLen is 0x7FFFFFFF (would wrap pos+pktLen negative on 32-bit).
	raw := make([]byte, 32)
	binary.BigEndian.PutUint32(raw[0:4], 16)
	binary.BigEndian.PutUint16(raw[4:6], 16)
	binary.BigEndian.PutUint16(raw[6:8], 0)
	binary.BigEndian.PutUint32(raw[8:12], 3)

	binary.BigEndian.PutUint32(raw[16:20], 0x7FFFFFFF)
	binary.BigEndian.PutUint16(raw[20:22], 16)
	binary.BigEndian.PutUint16(raw[22:24], 0)
	binary.BigEndian.PutUint32(raw[24:28], 5)

	budget := 1 << 20
	frames, err := decodeLiveFramesDepth(raw, 0, &budget)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(frames) != 1 {
		t.Fatalf("got %d frames, want 1", len(frames))
	}
}
