// Package httpbody bounds buffered upstream responses after decompression.
package httpbody

import (
	"errors"
	"io"
	"net/http"
)

var ErrTooLarge = errors.New("upstream response exceeds byte limit")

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
