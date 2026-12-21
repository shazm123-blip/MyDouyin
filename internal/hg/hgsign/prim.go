package hgsign

import (
	"net/url"

	"douyin/internal/sign/bdprim"
)

const appID = "8662"

type Entropy = bdprim.Entropy

func sm3Sum(msg []byte) [32]byte                  { return bdprim.SM3Sum(msg) }
func rol32(value, count uint32) uint32            { return bdprim.Rol32(value, count) }
func ror32(value, count uint32) uint32            { return bdprim.Ror32(value, count) }
func le32(value uint32) []byte                    { return bdprim.LE32(value) }
func be32(value uint32) []byte                    { return bdprim.BE32(value) }
func md5Raw(value []byte) [16]byte                { return bdprim.MD5Raw(value) }
func getIV(iv uint32, data []byte) uint32         { return bdprim.GetIV(iv, data) }
func concat(parts ...[]byte) []byte               { return bdprim.Concat(parts...) }
func mustHex(s string) []byte                     { return bdprim.MustHex(s) }
func varint(value uint64) []byte                  { return bdprim.Varint(value) }
func protoKey(tag uint32, wire byte) []byte       { return bdprim.ProtoKey(tag, wire) }
func protoBytes(tag uint32, body []byte) []byte   { return bdprim.ProtoBytes(tag, body) }
func protoString(tag uint32, s string) []byte     { return bdprim.ProtoString(tag, s) }
func protoSInt(tag uint32, value int64) []byte    { return bdprim.ProtoSInt(tag, value) }
func protoFloat(tag uint32, value float32) []byte { return bdprim.ProtoFloat(tag, value) }
func xmxor(data, key []byte) []byte               { return bdprim.Xmxor(data, key) }
func keyHash(signKey []byte, random uint32) ([32]byte, [4]byte) {
	return bdprim.KeyHash(signKey, random)
}
func expandWords(data []byte) []uint32 { return bdprim.ExpandWords(data) }
func mixRounds(state []uint32, rounds [11]uint32, di, tt []uint32, ivV1 uint32) []uint32 {
	return bdprim.MixRounds(state, rounds, di, tt, ivV1)
}
func encodeQuery(pairs [][2]string) string { return bdprim.EncodeQuery(pairs) }
func drawEntropy(nowMillis int64) Entropy  { return bdprim.DrawEntropy(nowMillis) }

var (
	branch0TT   = bdprim.Branch0TT
	branch0Init = bdprim.Branch0Init
)

func xGorgon(query string, body []byte, hasBody bool, khronos, random uint32) string {
	return xGorgonFlags(query, body, hasBody, khronos, random, medusaEmulatorFlags)
}

func xGorgonFlags(query string, body []byte, hasBody bool, khronos, random uint32, flags []byte) string {
	return bdprim.XGorgonFlags(query, body, hasBody, khronos, random, medusaV5SDKCode, flags)
}

func heliosV5(ts, random uint32) string {
	return bdprim.Helios(ts, random, playbackV5License, appID)
}

func queryValue(query, name string) string {
	values, err := url.ParseQuery(query)
	if err != nil {
		return ""
	}
	return values.Get(name)
}
