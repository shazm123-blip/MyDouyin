// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"encoding/binary"

	"douyin/internal/sign/bdprim"
)

var branch0IV = [6]uint32{0xc4a78580, 0xb3c0fd39, 0xc58c5686, 0xc9aa3ba7, 0xf5a7adf2, 0x963c2ed1}

var branch0Rounds = [6][11]uint32{
	{101, 5, 7, 6, 3, 2, 1, 0, 5, 4, 3},
	{96, 0, 6, 7, 5, 3, 2, 1, 5, 4, 4},
	{96, 7, 6, 2, 1, 4, 0, 5, 4, 3, 5},
	{99, 3, 6, 2, 4, 5, 1, 0, 0, 7, 6},
	{96, 0, 5, 6, 7, 3, 1, 2, 5, 4, 4},
	{100, 2, 0, 3, 5, 4, 6, 7, 2, 1, 5},
}

// branchOf picks the f13 branch for a query/body/timestamp triple; callers
// rotate the ticket until the branch is not 1.
func branchOf(query, bodyMD5, ts []byte) uint32 {
	iv := bdprim.GetIV(0x20230928, query)
	iv = bdprim.GetIV(iv, bodyMD5)
	iv = bdprim.GetIV(iv, ts)
	low := iv & 15
	return low - ((low*171)>>9)*3
}

func branch0F13(querySM3, bodyMD5, ts []byte, khronos, ivV0 uint32) []byte {
	ivIndex := int(ivV0)
	if ivIndex >= len(branch0IV) {
		ivIndex = len(branch0IV) - 1
	}
	ivV1 := branch0IV[ivIndex]
	countV1 := (ivV1 + khronos + 1) & 255
	countV2 := ivV1 + khronos
	tt := make([]uint32, 64)
	for i, v := range bdprim.Branch0TT {
		tt[i] = bdprim.Ror32(v, countV1)
	}
	n0 := (countV2 + 2) & 7
	seed := []byte{0xfa, 0x45, 0x61, 0xd7}
	pad := make([]byte, len(seed))
	for i := range seed {
		combined := uint32(seed[i]) | uint32(seed[i])<<8
		pad[i] = byte(combined >> n0)
	}
	data := bdprim.Concat(querySM3, bodyMD5, ts, pad, []byte{0, 0, 0, 0, 0, 0, 0x01, 0xa0})
	di := bdprim.ExpandWords(data)
	init := make([]uint32, 8)
	for i, v := range bdprim.Branch0Init {
		init[i] = bdprim.Ror32(v, countV2&31)
	}
	d := bdprim.MixRounds(append([]uint32{}, init...), branch0Rounds[ivIndex], di, tt, ivV1)
	ret := make([]byte, 32)
	for i := 0; i < 8; i++ {
		binary.BigEndian.PutUint32(ret[i*4:], d[i]+init[i])
	}
	for i := 0; i < 16; i++ {
		ret[i] ^= ret[16+i]
	}
	return bdprim.Concat(ret[:16], bdprim.LE32(bdprim.SumMD5(ret[:16])))
}

func md5V3Step(kind int, a, b, c, d, m uint32, shift uint32, constant uint32) uint32 {
	var f uint32
	switch kind {
	case 0:
		f = (b & c) | (^b & d)
	case 1:
		f = (b & d) | (c &^ d)
	case 2:
		f = b ^ c ^ d
	default:
		f = c ^ (b | ^d)
	}
	return b + bdprim.Rol32(a+f+m+constant, shift)
}

func md5SumV3(message []byte, countV2 uint32, orders []byte, countV1 uint32) []byte {
	sv := make([]uint32, 64)
	for i, v := range branch2SV {
		sv[i] = bdprim.Ror32(v, countV1)
	}
	start := []uint32{
		bdprim.Ror32(0x79e0f2fb, countV2),
		bdprim.Ror32(0xc8b52570, countV2),
		bdprim.Ror32(0xebc2f8cd, countV2),
		bdprim.Ror32(0x7c104d93, countV2),
	}
	endCount := (countV2 + 6) & 255
	end := []uint32{
		bdprim.Ror32(0x19be4866, endCount),
		bdprim.Ror32(0xe85986b4, endCount),
		bdprim.Ror32(0xe19b326e, endCount),
		bdprim.Ror32(0x71d1d7d4, endCount),
	}
	var m [16]uint32
	for i := 0; i < 16; i++ {
		m[i] = binary.LittleEndian.Uint32(message[i*4:])
	}
	a, b, c, d := start[0], start[1], start[2], start[3]
	run := func(kind int, shifts [16]uint32, offset int) {
		for i := 0; i < 16; i++ {
			w := m[orders[offset+i]]
			k := sv[offset+i]
			switch i & 3 {
			case 0:
				a = md5V3Step(kind, a, b, c, d, w, shifts[i], k)
			case 1:
				d = md5V3Step(kind, d, a, b, c, w, shifts[i], k)
			case 2:
				c = md5V3Step(kind, c, d, a, b, w, shifts[i], k)
			default:
				b = md5V3Step(kind, b, c, d, a, w, shifts[i], k)
			}
		}
	}
	s1 := [16]uint32{7, 12, 17, 22, 7, 12, 17, 22, 7, 12, 17, 22, 7, 12, 17, 22}
	s2 := [16]uint32{5, 9, 14, 20, 5, 9, 14, 20, 5, 9, 14, 20, 5, 9, 14, 20}
	s3 := [16]uint32{4, 11, 16, 23, 4, 11, 16, 23, 4, 11, 16, 23, 4, 11, 16, 23}
	s4 := [16]uint32{6, 10, 15, 21, 6, 10, 15, 21, 6, 10, 15, 21, 6, 10, 15, 21}
	run(0, s1, 0)
	run(1, s2, 16)
	run(2, s3, 32)
	run(3, s4, 48)
	words := bdprim.Concat(
		bdprim.LE32((start[0]+a)^end[0]),
		bdprim.LE32((start[1]+b)^end[1]),
		bdprim.LE32((start[2]+c)^end[2]),
		bdprim.LE32((start[3]+d)^end[3]),
	)
	return bdprim.Concat(words, bdprim.LE32(bdprim.SumMD5(words)))
}

func branch2F13(iv uint32, querySM3, bodyMD5, ts []byte, khronos uint32) []byte {
	v := (iv & 13) * 86
	ivV0 := ((v >> 15) & 255) + ((v >> 8) & 255)
	n1s := []uint32{0x8980f29b, 0xeb549c7f, 0xb08726db, 0xd40cb5e6, 0xe8f559e4}
	ivIndex := int(ivV0)
	if ivIndex >= len(n1s) {
		ivIndex = len(n1s) - 1
	}
	n1 := n1s[ivIndex]
	countV1 := (n1 + khronos + 1) & 255
	countV2 := n1 + khronos
	shift := (countV2 + 5) & 7
	seed := []byte{0x84, 0x96, 0x77, 0x9d, 0xd4, 0x15, 0x0b, 0xf8}
	pad := make([]byte, len(seed))
	for i := range seed {
		combined := uint32(seed[i]) | uint32(seed[i])<<8
		pad[i] = byte(combined >> shift)
	}
	input := bdprim.Concat(querySM3, bodyMD5, ts, pad, []byte{0xa0, 0x01, 0x00, 0x00})
	all := branch2OrdersTable()
	begin := ivIndex << 6
	return md5SumV3(input, countV2, all[begin:begin+64], countV1)
}

// hashF13 combines the query hash, body hash and timestamp into the 20-byte
// value embedded in x-medusa (field 13).
func hashF13(querySM3, bodyMD5, ts []byte, khronos uint32) []byte {
	iv := bdprim.GetIV(0x20230928, querySM3)
	iv = bdprim.GetIV(iv, bodyMD5)
	iv = bdprim.GetIV(iv, ts)
	low := iv & 15
	ivV0 := (low * 171) >> 9
	branch := low - ivV0*3
	if branch == 2 {
		return branch2F13(iv, querySM3, bodyMD5, ts, khronos)
	}
	if branch != 0 {
		summed := bdprim.Concat(querySM3, bodyMD5)
		return bdprim.Concat(querySM3[:16], bodyMD5, bdprim.LE32(bdprim.SumMD5(summed)))
	}
	return branch0F13(querySM3, bodyMD5, ts, khronos, ivV0)
}
