package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
)

func TestCatalogKeyBytesMatchesCatalogKeyAndJSONMarshal(t *testing.T) {
	cases := []struct {
		name         string
		prefix       []string
		tail         []byte
		checkMarshal bool
	}{
		{
			name:         "plain ascii",
			prefix:       []string{"cards-v1", "fanqie", "rank"},
			tail:         []byte(`{"id":"123","title":"book"}`),
			checkMarshal: true,
		},
		{
			name:         "html and escapes",
			prefix:       []string{"cards-v1", "bili", "feed"},
			tail:         []byte("a<b>c&d\"e\\f\bg\fh\ni\rj\tk\x00\x1f"),
			checkMarshal: true,
		},
		{
			name:         "unicode line separators and cjk",
			prefix:       []string{"cards-v1", "hongguo", "home"},
			tail:         []byte("短剧\u2028段落\u2029表情😀"),
			checkMarshal: true,
		},
		{
			name:         "invalid utf8 bytes",
			prefix:       []string{"cards-v1", "ximalaya", "hot"},
			tail:         []byte{0xff, 0xfe, 'a', 0x80, 'b'},
			checkMarshal: false,
		},
		{
			name:         "empty tail",
			prefix:       []string{"cards-v1", "youtube"},
			tail:         nil,
			checkMarshal: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parts := append(append([]string(nil), tc.prefix...), string(tc.tail))
			want := catalogKey(parts...)
			got := catalogKeyBytes(tc.prefix, tc.tail)
			if got != want {
				t.Fatalf("catalogKeyBytes(%v, %q) = %s, want %s", tc.prefix, tc.tail, got, want)
			}
			if tc.checkMarshal {
				raw, err := json.Marshal(parts)
				if err != nil {
					t.Fatalf("json.Marshal: %v", err)
				}
				sum := sha256.Sum256(raw)
				wantMarshal := hex.EncodeToString(sum[:])
				if got != wantMarshal {
					t.Fatalf("catalogKeyBytes(%v, %q) = %s, want json.Marshal sha256 %s", tc.prefix, tc.tail, got, wantMarshal)
				}
			}
		})
	}
}
