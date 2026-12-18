package httpbody

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestRead(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		size       int64
		over       bool
	}{
		{"exact", "abcd", 4, false}, {"chunked", "abcd", -1, false}, {"chunked-over", "abcde", -1, true},
		{"understated", "abcdef", 3, true}, {"declared-over", "", 5, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := strings.NewReader(tt.body)
			b, err := Read(&http.Response{Body: io.NopCloser(r), ContentLength: tt.size}, 4)
			if tt.over {
				if !errors.Is(err, ErrTooLarge) || b != nil {
					t.Fatalf("got %q, %v", b, err)
				}
			} else if err != nil || string(b) != tt.body {
				t.Fatalf("got %q, %v", b, err)
			}
			if len(tt.body)-r.Len() > 5 {
				t.Fatal("read past probe byte")
			}
		})
	}
}
