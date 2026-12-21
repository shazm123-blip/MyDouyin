// Package httpbody bounds buffered upstream responses after decompression.
package httpbody

import (
	"errors"
	"io"
	"net/http"
)

var ErrTooLarge = errors.New("upstream response exceeds byte limit")

const maxDrainBytes = 16 << 10

// Read rejects oversized bodies without exposing a truncated payload. The caller
// owns resp.Body. Only use this with small, positive application limits.
func Read(resp *http.Response, limit int64) ([]byte, error) {
	if resp.ContentLength > limit {
		return nil, ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if int64(len(data)) > limit {
		return nil, ErrTooLarge
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}

// DrainAndClose discards up to 16 KiB of unread response body before closing so
// Go's HTTP/1.1 transport can reuse keep-alive connections after short error,
// redirect, or control responses without stalling on oversized streams.
func DrainAndClose(resp *http.Response) {
	if resp == nil || resp.Body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrainBytes))
	_ = resp.Body.Close()
}
