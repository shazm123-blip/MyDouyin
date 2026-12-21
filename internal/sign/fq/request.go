// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"encoding/base64"
	"fmt"
	"strings"

	"douyin/internal/sign/bdprim"
)

func copyEntropy(ent *entropy, nowMillis int64) entropy {
	if ent == nil {
		return bdprim.DrawEntropy(nowMillis)
	}
	return *ent
}

// signedRequest is one signed query string plus the headers to send.
type signedRequest struct {
	Query   string
	Headers map[string]string
}

func signRequest(path string, pairs [][2]string, nowMillis int64, deviceID, versionName string, body []byte, ent *entropy) signedRequest {
	return signRequestWithContentType(path, pairs, nowMillis, deviceID, versionName, body, "application/json; charset=UTF-8", ent)
}

func signRequestWithContentType(path string, pairs [][2]string, nowMillis int64, deviceID, versionName string, body []byte, contentType string, ent *entropy) signedRequest {
	e := copyEntropy(ent, nowMillis)
	hasBody := body != nil
	bodyMD5 := make([]byte, 16)
	if hasBody {
		bodyMD5 = md5Raw(body)
	}
	base := nowMillis
	var query string
	var ticket int64
	var khronos uint32
	for offset := int64(0); offset < 64; offset++ {
		ticket = base + offset
		khronos = uint32(uint64(ticket) / 1000)
		withTicket := make([][2]string, len(pairs), len(pairs)+2)
		copy(withTicket, pairs)
		withTicket = append(withTicket, [2]string{"ts", fmt.Sprint(khronos)})
		withTicket = append(withTicket, [2]string{"_rticket", fmt.Sprint(ticket)})
		query = bdprim.EncodeQuery(withTicket)
		sum := sm3([]byte(query))
		if branchOf(sum, bodyMD5, bdprim.LE32(khronos)) != 1 {
			break
		}
	}
	if e.NowSecs == 0 {
		e.NowSecs = int64(khronos)
	}
	rawURL := "https://reading.snssdk.com" + path + "?" + query
	headers := map[string]string{
		"Accept":                    "application/json; charset=utf-8,application/x-protobuf",
		"x-xs-from-web":             "0",
		"x-ss-req-ticket":           fmt.Sprint(ticket),
		"x-tt-request-tag":          "t=0;n=0",
		"sdk-version":               "2",
		"passport-sdk-version":      "50561",
		"x-vc-bdturing-sdk-version": "3.7.2.cn",
		"x-khronos":                 fmt.Sprint(khronos),
		"x-ladon":                   base64.StdEncoding.EncodeToString(bdprim.BE32(khronos)),
		"x-argus":                   base64.StdEncoding.EncodeToString(bdprim.LE32(khronos)),
		"x-gorgon":                  xGorgon(query, body, hasBody, khronos, e.GorgonRandom),
		"x-helios":                  assembleHelios(khronos, e.HeliosRandom),
		"x-medusa":                  assembleMedusa(rawURL, body, hasBody, khronos, deviceID, versionName, e),
		"x-tt-dt":                   "",
	}
	if hasBody {
		if contentType == "" {
			contentType = "application/json; charset=UTF-8"
		}
		headers["Content-Type"] = contentType
		headers["x-ss-stub"] = strings.ToUpper(hexEncode(md5Raw(body)))
	}
	return signedRequest{Query: query, Headers: headers}
}

// EncodeForm encodes ordered key/value pairs using the signer's percent-encoding
// rules (spaces as %20, '+' as %2B) for application/x-www-form-urlencoded bodies.
func EncodeForm(pairs [][2]string) string {
	return bdprim.EncodeQuery(pairs)
}

// SignGET signs a GET. The medusa x-medusa path is fixed to the search tab
// endpoint — this mirrors the app (and openfanqie), the server accepts it for
// every reading endpoint.
func SignGET(pairs [][2]string, nowMillis int64, deviceID, versionName string, ent *entropy) signedRequest {
	return signRequest("/reading/bookapi/search/tab/v", pairs, nowMillis, deviceID, versionName, nil, ent)
}

// SignPassportGET signs a GET request to a specific passport endpoint path.
func SignPassportGET(path string, pairs [][2]string, nowMillis int64, deviceID, versionName string, ent *entropy) signedRequest {
	return signRequestWithContentType(path, pairs, nowMillis, deviceID, versionName, nil, "", ent)
}

// SignPOST signs a POST JSON request body.
func SignPOST(path string, pairs [][2]string, nowMillis int64, deviceID, versionName string, body []byte, ent *entropy) signedRequest {
	return signRequest(path, pairs, nowMillis, deviceID, versionName, body, ent)
}

// SignFormPOST signs a POST application/x-www-form-urlencoded request body.
func SignFormPOST(path string, pairs [][2]string, nowMillis int64, deviceID, versionName string, formBody []byte, ent *entropy) signedRequest {
	return signRequestWithContentType(path, pairs, nowMillis, deviceID, versionName, formBody, "application/x-www-form-urlencoded", ent)
}

// SignedQuery exposes the query/headers pair for callers.
type SignedQuery = signedRequest
