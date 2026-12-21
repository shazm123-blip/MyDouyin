package bdprim

import "encoding/hex"

// RC4Gorgon runs the obfuscated one-way KSA RC4 stream used by x-gorgon.
func RC4Gorgon(data, key []byte) []byte {
	var s [256]byte
	for i := range s {
		s[i] = byte(i)
	}
	j := 0
	for i := 0; i < 256; i++ {
		j = (j + int(s[i]) + int(key[i%len(key)])) & 255
		// Deliberately one-way assignment (not swap), matching the mobile SDK.
		s[i] = s[j]
	}
	out := make([]byte, len(data))
	i, j := 0, 0
	for n, value := range data {
		i++
		x := s[i&255]
		j += int(x)
		y := s[j&255]
		s[i&255] = y
		out[n] = value ^ s[(int(y)+int(y))&255]
	}
	return out
}

// XGorgonFlags builds an x-gorgon header for the given SDK version code and
// 2-byte flags prefix.
func XGorgonFlags(query string, body []byte, hasBody bool, khronos, random, sdkCode uint32, flags []byte) string {
	queryMD5 := MD5Raw([]byte(query))
	var bodyMD5 [16]byte
	if hasBody {
		bodyMD5 = MD5Raw(body)
	}
	input := make([]byte, 0, 20)
	input = append(input, queryMD5[:4]...)
	input = append(input, bodyMD5[:4]...)
	input = append(input, 0, 0, 0, 0)
	input = append(input, LE32(sdkCode)...)
	input = append(input, BE32(khronos)...)
	key := []byte{0x4a, flags[0], 0x16, byte((random >> 8) & 255), 0x47, 0x6c, flags[1], byte(random & 255)}
	out := RC4Gorgon(input, key)
	n := len(out)
	for i := 0; i < n; i++ {
		value := out[i]
		swapped := (value >> 4) | (value << 4)
		next := out[0]
		if i+1 < n {
			next = out[i+1]
		}
		out[i] = ^(ReverseBits(next^swapped) ^ 20)
	}
	result := make([]byte, 0, 6+len(out))
	result = append(result, 0x84, 0x04, byte(random&255), byte((random>>8)&255), flags[0], flags[1])
	result = append(result, out...)
	return hex.EncodeToString(result)
}
