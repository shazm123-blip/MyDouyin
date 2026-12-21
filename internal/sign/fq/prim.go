// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

// Package fq implements the request signing scheme of Fanqie Novel
// (com.dragon.read): X-Gorgon, X-Helios, X-Medusa and friends. Shared
// byte-level primitives live in internal/sign/bdprim.
package fq

import (
	"encoding/hex"

	"douyin/internal/sign/bdprim"
)

type entropy = bdprim.Entropy

func sm3(msg []byte) []byte {
	sum := bdprim.SM3Sum(msg)
	return sum[:]
}

func md5Raw(data []byte) []byte {
	sum := bdprim.MD5Raw(data)
	return sum[:]
}

func hexEncode(data []byte) string { return hex.EncodeToString(data) }

func xGorgon(query string, body []byte, hasBody bool, khronos, random uint32) string {
	return bdprim.XGorgonFlags(query, body, hasBody, khronos, random, gorgonSDKVersion, []byte{0x40, 0x01})
}

func assembleHelios(khronos, random uint32) string {
	return bdprim.Helios(khronos, random, channelID, appID)
}

func xmxor(data, key []byte) []byte { return bdprim.Xmxor(data, key) }

func keyHash(signKey []byte, random uint32) ([]byte, []byte) {
	h, s := bdprim.KeyHash(signKey, random)
	return h[:], s[:]
}

func medusaSignKey() []byte { return bdprim.MedusaSignKey() }

func encryptMedusa(data []byte, khronos uint32) []byte {
	return bdprim.NewAESV3(bdprim.MedusaAESKey(), khronos).Encrypt(data, bdprim.MedusaAESIV())
}
