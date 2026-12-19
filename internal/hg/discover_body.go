package hg

import (
	"bytes"
	"encoding/json/jsontext"
	"io"
	"strings"
)

const (
	mallTabPath    = "/reading/bookapi/bookmall/tab/v"
	mallChangePath = "/reading/bookapi/bookmall/cell/change/v"
)

// Discover only uses len(video_list) as a fallback episode count. Keep
// that length and every other byte (including large IDs, errors, and the
// continuation), so the SDK need not decode and copy every episode several
// times. Never apply this to detail, playback or other endpoints.
func compactDiscoverBody(path string, raw []byte) []byte {
	if (path != mallTabPath && path != mallChangePath) || len(raw) < 64<<10 || !bytes.Contains(raw, []byte(`"video_list"`)) {
		return raw
	}
	dec := jsontext.NewDecoder(bytes.NewBuffer(raw))
	var out []byte
	last := 0
	for {
		tok, err := dec.ReadToken()
		if err == io.EOF {
			if last == 0 {
				return raw
			}
			return append(out, raw[last:]...)
		}
		if err != nil {
			return raw
		}
		if tok.Kind() != jsontext.KindString {
			continue
		}
		k, n := dec.StackIndex(dec.StackDepth())
		if k != jsontext.KindBeginObject || n%2 != 1 || tok.String() != "video_list" || dec.PeekKind() != jsontext.KindBeginArray || !strings.HasSuffix(string(dec.StackPointer()), "/video_detail/video_list") {
			continue
		}
		if _, err := dec.ReadToken(); err != nil {
			return raw
		}
		begin := int(dec.InputOffset())
		count := 0
		for dec.PeekKind() != jsontext.KindEndArray {
			if dec.SkipValue() != nil {
				return raw
			}
			count++
		}
		end := int(dec.InputOffset())
		if count == 0 || end-begin < 4096+count*5 {
			continue
		}
		out = append(out, raw[last:begin]...)
		out = append(out, "null"...)
		for i := 1; i < count; i++ {
			out = append(out, ",null"...)
		}
		last = end
	}
}
