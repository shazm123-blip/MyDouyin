package bdprim

import (
	"crypto/rand"
	"encoding/binary"
)

// Entropy holds the per-request random inputs shared by ByteDance mobile
// signers. Tests supply fixed values for deterministic signature verification.
type Entropy struct {
	EnvLaunch     int64
	EnvPID        int64
	NowSecs       int64
	MessageRandom uint32
	Random        uint32
	PackedRandom  uint32
	GorgonRandom  uint32
	HeliosRandom  uint32
}

// DrawEntropy generates fresh cryptographic entropy for one signed request.
func DrawEntropy(nowMillis int64) Entropy {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic(err)
	}
	n := binary.LittleEndian.Uint64(buf[:8])
	return Entropy{
		EnvLaunch:     100 + int64(n%21),
		EnvPID:        10001 + int64(binary.LittleEndian.Uint16(buf[8:10])%2000),
		NowSecs:       nowMillis / 1000,
		MessageRandom: binary.LittleEndian.Uint32(buf[0:4]),
		Random:        binary.LittleEndian.Uint32(buf[4:8]),
		PackedRandom:  binary.LittleEndian.Uint32(buf[8:12]),
		GorgonRandom:  uint32(binary.LittleEndian.Uint16(buf[12:14])),
		HeliosRandom:  binary.LittleEndian.Uint32(buf[12:16]),
	}
}

// Xmxor applies the reversible byte-mixing transform used on x-medusa messages.
func Xmxor(data, key []byte) []byte {
	n := len(data)
	encoded := make([]byte, n)
	for i := 0; i < n; i++ {
		at := (i * 4) & 28
		d0 := key[at]
		d1 := key[at+1]
		d2 := ((data[i] << 4) | (data[i] >> 4)) + d0
		d2 = (^d2) ^ d1
		d2 = (d2 << 3) | (d2 >> 5)
		d2 += d1
		d2 ^= d0
		encoded[n-i-1] = ^d2
	}
	last := encoded[n-1] ^ encoded[n-2]
	first := encoded[0]
	encoded[0] = (^last) + first
	encoded[1] = (encoded[0] ^ encoded[n-1] ^ 254) + encoded[1]
	shifted := (encoded[1] << 3) | (encoded[1] >> 5)
	fix2 := (last - first) ^ (shifted ^ 2)
	encoded[2] += fix2
	for i := 0; i < n-4; i++ {
		sh := (encoded[i+2] << 3) | (encoded[i+2] >> 5)
		temp := sh ^ encoded[i+1] ^ byte(i+3)
		encoded[i+3] = (^temp) + encoded[i+3]
	}
	encoded[n-1] ^= encoded[n-2]
	var sum uint32
	for _, item := range encoded[1:] {
		sum += uint32(item)
	}
	encoded[0] = (encoded[0] ^ encoded[1]) + byte(sum)
	return encoded
}

// KeyHash derives the 32-byte xmxor key and 4-byte post-mask seed from signKey and random.
func KeyHash(signKey []byte, random uint32) ([32]byte, [4]byte) {
	buf := make([]byte, 0, len(signKey)*2+4)
	buf = append(buf, signKey...)
	buf = append(buf, LE32(random)...)
	buf = append(buf, signKey...)
	hash := SM3Sum(buf)
	d1 := byte((random >> 16) & 255)
	d2 := (uint32(d1) << 11) | (random >> 24)
	d2 ^= uint32(d1) >> 5
	d2 ^= uint32(d1)
	d2 = ^d2
	var seed [4]byte
	copy(seed[:], LE32(d2))
	return hash, seed
}
