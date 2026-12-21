package bdprim

import "encoding/binary"

// aes.go implements the custom "AES v3" bit-scatter cipher that encrypts the
// x-medusa payload: a bespoke key schedule followed by a 31-byte bit
// transposition keyed by two cipher blocks.

var (
	aesCon2 = [4][4]int{
		{1, 0, 2, 3},
		{2, 0, 3, 1},
		{0, 1, 3, 2},
		{1, 0, 2, 3},
	}
	aesOrder = [4][16]int{
		{0, 9, 14, 11, 4, 13, 2, 7, 8, 1, 6, 15, 12, 5, 10, 3},
		{0, 9, 14, 15, 4, 13, 2, 7, 8, 1, 6, 3, 12, 5, 10, 11},
		{0, 9, 14, 7, 4, 13, 2, 11, 8, 1, 6, 3, 12, 5, 10, 15},
		{0, 9, 14, 11, 4, 13, 2, 7, 8, 1, 6, 15, 12, 5, 10, 3},
	}
	aesInitWord = [4]uint32{0xca025ddc, 0x823dc546, 0xc9420583, 0xc298225f}
)

type AESV3 struct {
	box   []byte
	con2  [4]int
	order [16]int
	keys  [12][4]byte
}

func NewAESV3(key []byte, khronos uint32) AESV3 {
	word := int(khronos & 3)
	all := SBox()
	start := word * 256
	box := append([]byte{}, all[start:start+256]...)
	return AESV3{
		box:   box,
		con2:  aesCon2[word],
		order: aesOrder[word],
		keys:  ExpandAESWith(key, aesInitWord[word], box),
	}
}

func NewCustomAESV3(box []byte, con2 [4]int, order [16]int, key []byte, initWord uint32) AESV3 {
	return AESV3{
		box:   box,
		con2:  con2,
		order: order,
		keys:  ExpandAESWith(key, initWord, box),
	}
}

func ExpandAES(key []byte, word int) [12][4]byte {
	all := SBox()
	return ExpandAESWith(key, aesInitWord[word], all[word*256:word*256+256])
}

func ExpandAESWith(key []byte, init uint32, box []byte) [12][4]byte {
	initial := make([]byte, 0, 16)
	var le [4]byte
	binary.LittleEndian.PutUint32(le[:], init)
	for i := 0; i < 4; i++ {
		initial = append(initial, le[:]...)
	}
	expanded := XORBytes(initial, key)
	expanded = append(expanded, make([]byte, 32)...)
	rounds := uint32(8)
	for i := 4; i < 12; i++ {
		at := 4 * (i - 1)
		a, b, c, d := expanded[at], expanded[at+1], expanded[at+2], expanded[at+3]
		if i&3 == 0 {
			t := ((init >> (rounds & 24)) ^ uint32(box[b])) & 255
			b = box[c]
			c = box[d]
			d = box[a]
			a = byte(t)
		}
		rounds += 2
		expanded[at+4] = a ^ expanded[at-12]
		expanded[at+5] = b ^ expanded[at-11]
		expanded[at+6] = c ^ expanded[at-10]
		expanded[at+7] = d ^ expanded[at-9]
	}
	var keys [12][4]byte
	for i := range keys {
		copy(keys[i][:], expanded[i*4:i*4+4])
	}
	return keys
}

func addCon(state *[4][4]byte, keys [][4]byte, con2 [4]int) {
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			state[i][j] ^= keys[i][con2[j]]
		}
	}
}

func (a AESV3) sub(state *[4][4]byte) {
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			state[i][j] = a.box[state[i][j]]
		}
	}
	old := *state
	for i := 0; i < 4; i++ {
		state[i] = old[a.con2[i]]
	}
}

func (a AESV3) shift(state *[4][4]byte) {
	var flat [16]byte
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			flat[i*4+j] = state[i][j]
		}
	}
	for i := 0; i < 16; i++ {
		state[i/4][i%4] = flat[a.order[i]]
	}
}

func shiftCon(state *[4][4]byte, con2 [4]int) {
	old := *state
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			state[i][j] = old[i][con2[j]]
		}
	}
}

func mixColumns(state *[4][4]byte) {
	xt := func(x byte) byte {
		v := x << 1
		if x&128 != 0 {
			v ^= 0x1b
		}
		return v
	}
	for i := 0; i < 4; i++ {
		t := state[0][i] ^ state[1][i] ^ state[2][i] ^ state[3][i]
		u := state[0][i]
		state[0][i] ^= t ^ xt(state[0][i]^state[1][i])
		state[1][i] ^= t ^ xt(state[1][i]^state[2][i])
		state[2][i] ^= t ^ xt(state[2][i]^state[3][i])
		state[3][i] ^= t ^ xt(state[3][i]^u)
	}
}

func (a AESV3) Block(value []byte) []byte {
	var state [4][4]byte
	for i := 0; i < 4; i++ {
		copy(state[i][:], value[i*4:i*4+4])
	}
	keys := a.keys[:]
	addCon(&state, keys[0:4], a.con2)
	for i := 1; i < 3; i++ {
		a.sub(&state)
		a.shift(&state)
		if i == 1 {
			shiftCon(&state, a.con2)
			mixColumns(&state)
		}
		addCon(&state, keys[i*4:i*4+4], a.con2)
	}
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			state[i][j] ^= keys[4+i][j]
		}
	}
	out := make([]byte, 0, 16)
	for i := 0; i < 4; i++ {
		out = append(out, state[i][:]...)
	}
	return out
}

func (a AESV3) Encrypt(data, iv []byte) []byte {
	source := append([]byte{}, data...)
	var plaintext [32]byte
	for i := 0; i < 31; i++ {
		at := i * 8
		n0 := (source[at] >> 4) & 2
		n1 := n0 | (source[at+1] & 64)
		n2 := n1 | ((source[at+2] >> 2) & 1)
		n3 := n2 | ((source[at+3] << 3) & 128)
		n4 := n3 | ((source[at+4] >> 1) & 4)
		n5 := n4 | ((source[at+5] << 3) & 16)
		n6 := n5 | ((source[at+6] << 5) & 32)
		plaintext[i] = n6 | ((source[at+7] >> 4) & 8)
	}
	plaintext[31] = 1
	var blocks []byte
	previous := append([]byte{}, iv...)
	for off := 0; off < 32; off += 16 {
		value := a.Block(XORBytes(plaintext[off:off+16], previous))
		blocks = append(blocks, value...)
		previous = value
	}
	out := source
	for i := 0; i < 31; i++ {
		at := i * 8
		k := blocks[i]
		out[at] = (out[at] & 0xdf) | ((k << 4) & 32)
		out[at+1] = (out[at+1] & 0xbf) | (k & 64)
		out[at+2] = (out[at+2] & 0xfb) | ((k << 2) & 4)
		out[at+3] = (out[at+3] & 0xef) | ((k >> 3) & 16)
		out[at+4] = (out[at+4] & 0xf7) | ((k + k) & 8)
		out[at+5] = (out[at+5] & 0xfd) | ((k >> 3) & 2)
		out[at+6] = (out[at+6] & 0xfe) | ((k >> 5) & 1)
		out[at+7] = (out[at+7] & 0x7f) | ((k << 4) & 128)
	}
	return append([]byte{blocks[31]}, out...)
}
