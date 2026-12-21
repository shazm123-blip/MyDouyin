package hgsign

import (
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SignGET builds the query string and portable signature headers for one GET.
// pairs are encoded in the given order. ts and _rticket are appended.
// A nil entropy draws fresh random fields. Header values are not logged here.
func SignGET(pairs [][2]string, nowMillis int64, deviceID, versionName string, entropy *Entropy) (string, map[string]string) {
	return signRequest("/reading/bookapi/search/tab/v", pairs, nowMillis, deviceID, versionName, nil, entropy)
}

// SignPOST signs one JSON body. The returned headers include the body stub.
// The caller must send the same body bytes that were signed.
func SignPOST(path string, pairs [][2]string, nowMillis int64, deviceID, versionName string, body []byte, entropy *Entropy) (string, map[string]string) {
	return signRequest(path, pairs, nowMillis, deviceID, versionName, body, entropy)
}

// EncodeForm encodes ordered key/value pairs using the signer's percent-encoding
// rules (spaces as %20, '+' as %2B) for application/x-www-form-urlencoded bodies.
func EncodeForm(pairs [][2]string) string {
	return encodeQuery(pairs)
}

// SignPassportGET signs a GET request targeting a specific passport endpoint path.
func SignPassportGET(path string, pairs [][2]string, nowMillis int64, deviceID, versionName string, entropy *Entropy) (string, map[string]string) {
	return signRequest(path, pairs, nowMillis, deviceID, versionName, nil, entropy)
}

// SignFormPOST signs a POST application/x-www-form-urlencoded request body.
func SignFormPOST(path string, pairs [][2]string, nowMillis int64, deviceID, versionName string, formBody []byte, entropy *Entropy) (string, map[string]string) {
	query, headers := signRequest(path, pairs, nowMillis, deviceID, versionName, formBody, entropy)
	if formBody != nil {
		headers["Content-Type"] = "application/x-www-form-urlencoded"
	}
	return query, headers
}

func signRequest(path string, pairs [][2]string, nowMillis int64, deviceID, versionName string, body []byte, entropy *Entropy) (string, map[string]string) {
	query, headers, _ := signRequestWithEnv(path, pairs, nowMillis, deviceID, versionName, body, entropy, func(query, devID string) (MedusaEnv, []byte) {
		env := requestMedusaEnv(query, devID)
		return env, env.flags()
	})
	return query, headers
}

func signRequestWithEnv(path string, pairs [][2]string, nowMillis int64, deviceID, versionName string, body []byte, entropy *Entropy, envFn func(query, deviceID string) (MedusaEnv, []byte)) (string, map[string]string, uint32) {
	ent := Entropy{}
	if entropy != nil {
		ent = *entropy
	} else {
		ent = drawEntropy(nowMillis)
	}
	hasBody := body != nil
	base := uint64(nowMillis)
	var query string
	var ticket uint64
	var khronos uint32
	var medusaIn medusaV5Input
	// x-medusa field 13 has 16 variants picked by a hash of the request; this
	// package implements some of them, so step _rticket by a millisecond
	// until the request picks one. A request finds one within a few tries.
	for offset := uint64(0); offset < 256; offset++ {
		ticket = base + offset
		khronos = uint32(ticket / 1000)
		withTicket := append([][2]string{}, pairs...)
		withTicket = append(withTicket,
			[2]string{"ts", strconv.FormatUint(uint64(khronos), 10)},
			[2]string{"_rticket", strconv.FormatUint(ticket, 10)},
		)
		query = encodeQuery(withTicket)
		var ok bool
		if medusaIn, ok = newMedusaV5Input(query, body, khronos); ok {
			break
		}
	}
	if ent.NowSecs == 0 {
		ent.NowSecs = int64(khronos)
	}
	env, flags := envFn(query, deviceID)
	headers := map[string]string{
		"Accept":                    "application/json; charset=utf-8,application/x-protobuf",
		"x-xs-from-web":             "0",
		"x-ss-req-ticket":           strconv.FormatUint(ticket, 10),
		"x-tt-request-tag":          "t=0;n=0",
		"sdk-version":               "2",
		"passport-sdk-version":      "50561",
		"x-vc-bdturing-sdk-version": "3.7.2.cn",
		"x-khronos":                 strconv.FormatUint(uint64(khronos), 10),
		"x-ladon":                   base64.StdEncoding.EncodeToString(be32(khronos)),
		"x-argus":                   base64.StdEncoding.EncodeToString(le32(khronos)),
		"x-gorgon":                  xGorgonFlags(query, body, hasBody, khronos, ent.GorgonRandom, flags),
		"x-helios":                  heliosV5(khronos, ent.HeliosRandom),
		"x-medusa":                  assembleMedusaV5WithFlags(medusaIn, deviceID, env, medusaRandom(ent), flags),
		"x-tt-dt":                   "",
	}
	if hasBody {
		headers["Content-Type"] = "application/json; charset=UTF-8"
		sum := md5Raw(body)
		headers["x-ss-stub"] = strings.ToUpper(hex.EncodeToString(sum[:]))
	}
	return query, headers, khronos
}

// medusaRandom maps the drawn entropy onto the three rand() values the SDK
// uses. rand() returns 31-bit values.
func medusaRandom(e Entropy) MedusaRandom {
	return MedusaRandom{Message: e.MessageRandom & 0x7fffffff, Key: e.Random & 0x7fffffff, Packed: e.PackedRandom & 0x7fffffff}
}

var (
	medusaEnvOnce sync.Once
	medusaEnv     MedusaEnv
)

// processMedusaEnv is the environment this process reports, fixed at first use.
func processMedusaEnv() MedusaEnv {
	medusaEnvOnce.Do(func() {
		now := time.Now()
		medusaEnv = DefaultMedusaEnv(now.UnixMilli())
		// An app process and the zygote that forked it, not the emulator's
		// fixed pair.
		medusaEnv.PID = 3000 + now.UnixNano()%25000
		medusaEnv.PPID = 500 + (now.UnixNano()/25000)%700
	})
	return medusaEnv
}

// requestMedusaEnv is the process environment shaped as the device the
// signed query describes.
func requestMedusaEnv(query, deviceID string) MedusaEnv {
	env := processMedusaEnv()
	env.Device = medusaDeviceOf(query, deviceID)
	return env
}
