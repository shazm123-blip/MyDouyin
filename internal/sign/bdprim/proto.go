package bdprim

import (
	"encoding/binary"
	"math"
)

func Varint(value uint64) []byte {
	var out []byte
	for value > 127 {
		out = append(out, byte(value&127)|128)
		value >>= 7
	}
	return append(out, byte(value))
}

func ProtoKey(tag uint32, wire byte) []byte {
	return Varint((uint64(tag) << 3) | uint64(wire))
}

func ProtoBytes(tag uint32, body []byte) []byte {
	if len(body) == 0 {
		return nil
	}
	out := ProtoKey(tag, 2)
	out = append(out, Varint(uint64(len(body)))...)
	return append(out, body...)
}

func ProtoString(tag uint32, s string) []byte {
	return ProtoBytes(tag, []byte(s))
}

func ProtoSInt(tag uint32, value int64) []byte {
	out := ProtoKey(tag, 0)
	return append(out, Varint(Zigzag(value))...)
}

func ProtoFloat(tag uint32, value float32) []byte {
	out := ProtoKey(tag, 5)
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], math.Float32bits(value))
	return append(out, b[:]...)
}
