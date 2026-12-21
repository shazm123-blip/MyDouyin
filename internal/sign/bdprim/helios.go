package bdprim

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"strconv"
)

// Diffuse expands 4 64-bit seed words into a 35-entry ARX round-key table.
func Diffuse(words []uint64) []uint64 {
	table := []uint64{words[0]}
	b0 := words[0]
	b8 := words[1]
	queue := append([]uint64{}, words[2:]...)
	for i := uint64(0); i < 34; i++ {
		x8 := (Ror64(b8, 8) + b0) ^ i
		queue = append(queue, x8)
		x8 ^= Ror64(b0, 61)
		table = append(table, x8)
		b0 = x8
		b8 = queue[0]
		queue = queue[1:]
	}
	return table
}

// Helios builds an x-helios header: a 34-round ARX cipher over
// "<ts>-<license>-<appID>", keyed from md5(le32(random) || appID).
func Helios(ts, random uint32, license, appID string) string {
	seed := MD5Raw(append(LE32(random), []byte(appID)...))
	ascii := []byte(hex.EncodeToString(seed[:]))
	words := make([]uint64, 4)
	for i := range words {
		words[i] = binary.LittleEndian.Uint64(ascii[i*8:])
	}
	table := Diffuse(words)
	text := []byte(strconv.FormatUint(uint64(ts), 10) + "-" + license + "-" + appID)
	padding := byte(16 - len(text)%16)
	for range int(padding) {
		text = append(text, padding)
	}
	out := LE32(random)
	for at := 0; at < len(text); at += 16 {
		a := binary.LittleEndian.Uint64(text[at:])
		b := binary.LittleEndian.Uint64(text[at+8:])
		for _, key := range table[:34] {
			b = key ^ (a + Ror64(b, 8))
			a = b ^ Ror64(a, 61)
		}
		var block [16]byte
		binary.LittleEndian.PutUint64(block[:8], a)
		binary.LittleEndian.PutUint64(block[8:], b)
		out = append(out, block[:]...)
	}
	return base64.StdEncoding.EncodeToString(out)
}
