// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"encoding/base64"
	"encoding/binary"
	"strings"

	"douyin/internal/sign/bdprim"
)

func deviceProto(deviceID string) []byte {
	return bdprim.Concat(
		bdprim.ProtoSInt(1, 1),
		bdprim.ProtoSInt(2, 2),
		bdprim.ProtoString(3, appID),
		bdprim.ProtoString(4, deviceID),
		bdprim.ProtoString(5, "Ai6svO3PyrwDOUSmO6ZcResxu"),
		bdprim.ProtoString(6, "!noperm!"),
		bdprim.ProtoSInt(7, -888888),
		bdprim.ProtoSInt(8, -888888),
		bdprim.ProtoSInt(9, 3),
		bdprim.ProtoSInt(10, -888888),
		bdprim.ProtoString(11, "!notset!"),
		bdprim.ProtoString(12, "Asia/Shanghai,8"),
		bdprim.ProtoString(13, "zh_CN"),
		bdprim.ProtoSInt(14, 4),
		bdprim.ProtoFloat(16, 255.24993896484375),
		bdprim.ProtoFloat(17, 35.58599090576172),
		bdprim.ProtoFloat(18, 3.467449188232422),
		bdprim.ProtoFloat(19, 3.467449188232422),
		bdprim.ProtoFloat(20, 255.1754913330078),
		bdprim.ProtoFloat(21, 42.17544174194336),
		bdprim.ProtoString(22, "16"),
		bdprim.ProtoSInt(23, 41),
		bdprim.ProtoSInt(24, 36),
		bdprim.ProtoSInt(25, 1728388016635),
		bdprim.ProtoSInt(26, 1728388016635),
		bdprim.ProtoSInt(27, 1728388016635),
		bdprim.ProtoSInt(28, 1728388016637),
		bdprim.ProtoSInt(29, -1),
		bdprim.ProtoString(30, "25053RT47C"),
		bdprim.ProtoString(31, "Redmi"),
		bdprim.ProtoString(32, "25053RT47C"),
		bdprim.ProtoString(33, "25053RT47C"),
		bdprim.ProtoString(34, "Xiaomi"),
		bdprim.ProtoString(35, "Redmi"),
		bdprim.ProtoString(36, "Redmi"),
		bdprim.ProtoSInt(38, 31),
	)
}

func assembleMedusa(rawURL string, body []byte, hasBody bool, khronos uint32, deviceID, versionName string, ent entropy) string {
	bodyMD5 := make([]byte, 16)
	if hasBody {
		bodyMD5 = md5Raw(body)
	}
	var queryRaw string
	if q := strings.IndexByte(rawURL, '?'); q >= 0 {
		queryRaw = rawURL[q+1:]
	}
	querySM3 := sm3([]byte(queryRaw))
	ts := bdprim.LE32(khronos)
	queryBodyTS := hashF13(querySM3, bodyMD5, ts, khronos)
	check := (uint32(querySM3[0]&63) << 14) | 0x18000001 | (uint32(queryBodyTS[0]&63) << 8)

	nested := bdprim.Concat(
		bdprim.ProtoSInt(1, 111),
		bdprim.ProtoSInt(2, 10),
		bdprim.ProtoSInt(3, 694367),
		bdprim.ProtoSInt(5, 586952199),
	)
	nested13 := bdprim.Concat(
		bdprim.ProtoSInt(1, ent.NowSecs),
		bdprim.ProtoSInt(2, -2),
		bdprim.ProtoSInt(4, 200),
	)
	env := bdprim.Concat(
		bdprim.ProtoSInt(1, ent.EnvLaunch),
		bdprim.ProtoSInt(2, 146331399),
		bdprim.ProtoSInt(3, 146331396),
		bdprim.ProtoSInt(5, 7),
		bdprim.ProtoString(6, "v04.06.04.03-bugfix"),
		bdprim.ProtoSInt(7, ent.EnvPID),
		bdprim.ProtoBytes(12, deviceProto(deviceID)),
		bdprim.ProtoBytes(13, nested13),
		bdprim.ProtoString(14, versionName),
	)
	queryHash := sm3(bdprim.Concat([]byte(queryRaw), bodyMD5, []byte("none")))
	fixed1 := bdprim.MustHex("f7e85ffad7d7dc3bd62ac87057cf6118")
	fixed2 := bdprim.MustHex("4001000000000000")
	message := bdprim.Concat(
		bdprim.ProtoBytes(1, fixed1),
		bdprim.ProtoSInt(2, 3),
		bdprim.ProtoSInt(3, int64(ent.MessageRandom)),
		bdprim.ProtoString(4, appID),
		bdprim.ProtoString(5, deviceID),
		bdprim.ProtoString(6, channelID),
		bdprim.ProtoString(7, versionName),
		bdprim.ProtoString(8, "v04.06.04-ml-android"),
		bdprim.ProtoSInt(9, 67503104),
		bdprim.ProtoBytes(10, fixed2),
		bdprim.ProtoSInt(12, int64(khronos)),
		bdprim.ProtoBytes(13, queryBodyTS),
		bdprim.ProtoBytes(14, querySM3[:6]),
		bdprim.ProtoBytes(15, nested),
		bdprim.ProtoString(16, "AXYQOS6n2m60x1fVZHIrH3iol"),
		bdprim.ProtoSInt(17, int64(khronos)),
		bdprim.ProtoBytes(19, queryHash),
		bdprim.ProtoString(20, "none"),
		bdprim.ProtoSInt(21, 312),
		bdprim.ProtoBytes(23, env),
		bdprim.ProtoString(24, `{"cmr":16777216,"cmr2":16777216,"un_h":1879194040,"vpn":0,"kd":0,"fkd":3672518972,"pd":-1872573247,"dyn":"","do":0,"tk":true}`),
	)
	hash, seed := keyHash(medusaSignKey(), ent.Random)
	transformed := bdprim.Concat(fixed2, xmxor(message, hash))
	for i, j := 0, len(transformed)-1; i < j; i, j = i+1, j-1 {
		transformed[i], transformed[j] = transformed[j], transformed[i]
	}
	for i := range transformed {
		transformed[i] ^= seed[(^i)&3]
	}
	packed := bdprim.Concat(
		[]byte{0x35},
		bdprim.LE32(ent.PackedRandom),
		bdprim.LE32(check),
		transformed,
		[]byte{byte(ent.Random >> 16), byte(ent.Random >> 24)},
	)
	encrypted := encryptMedusa(packed, khronos)
	version := bdprim.MustHex("03000000f7e85ffad7d7dc3bd62ac87057cf6118")
	prefix := make([]byte, 20)
	for i := 0; i < 5; i++ {
		v := binary.LittleEndian.Uint32(version[i*4:]) ^ khronos
		copy(prefix[i*4:], bdprim.LE32(v))
	}
	out := bdprim.Concat(
		prefix,
		[]byte{byte(ent.Random), byte(ent.Random >> 8), 0, 1},
		encrypted,
	)
	return base64.StdEncoding.EncodeToString(out)
}
