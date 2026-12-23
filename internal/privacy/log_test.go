package privacy

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestRedact(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain status message unchanged",
			in:   "bili: upstream returned status=502 retry=2",
			want: "bili: upstream returned status=502 retry=2",
		},
		{
			name: "strips http https ws wss urls with credentials and query",
			in:   "fetch https://user:pass@example.com/v1/play?token=abc&sig=123 failed; ws=WSS://live.example.com/chat?k=xyz",
			want: "fetch [链接已隐藏] failed; ws=[链接已隐藏]",
		},
		{
			name: "strips url stopping before quotes and angle brackets",
			in:   `<a href="http://example.com/a/b?id=99">err</a>`,
			want: `<a href="[链接已隐藏]">err</a>`,
		},
		{
			name: "strips auth and cookie headers across lines",
			in:   "Authorization: Bearer eyJhbGciOi\nProxy-Authorization: Basic abc==\r\nSet-Cookie: sid=secret; HttpOnly\ncookie=foo=bar\nstatus=401",
			want: "[已隐藏]\n[已隐藏]\r\n[已隐藏]\n[已隐藏]\nstatus=401",
		},
		{
			name: "strips bearer token standalone",
			in:   "reject: bearer supersecret.jwt.token",
			want: "reject: [已隐藏]",
		},
		{
			name: "strips sensitive json and query fields",
			in:   `{"access_token":"tok_123","api-key":'sk_abc',signature: "sig_val", "password":"pw", "client-secret":"sec"}`,
			want: `{"access_token":***,"api-key":***,signature: ***, "password":***, "client-secret":***}`,
		},
		{
			name: "strips platform signing and viewing identifier fields",
			in:   "req sign=aaa&sig=bbb&auth_key=ccc&w_rid=ddd&a_bogus=eee&x-bogus=fff&k=ggg&id=111&video_id=222&aweme-id=333&book_id=444&room_id=555&bvid=BV1xx&aid=666&cid=777&ep=888&ok=1",
			want: "req sign=***&sig=***&auth_key=***&w_rid=***&a_bogus=***&x-bogus=***&k=***&id=***&video_id=***&aweme-id=***&book_id=***&room_id=***&bvid=***&aid=***&cid=***&ep=***&ok=1",
		},
		{
			name: "strips legacy play identifier or title",
			in:   "hongguo: play 741234567890: upstream EOF",
			want: "hongguo: play ***: upstream EOF",
		},
		{
			name: "strips legacy play title containing spaces",
			in:   "tvbox: play Some Movie Title: decode failed\nnext line ok",
			want: "tvbox: play ***: decode failed\nnext line ok",
		},
		{
			name: "empty string",
			in:   "",
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Redact(tc.in); got != tc.want {
				t.Errorf("Redact(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestLogWriter(t *testing.T) {
	t.Run("redacts output and returns input byte length", func(t *testing.T) {
		var buf bytes.Buffer
		w := LogWriter{Out: &buf}
		in := []byte("GET https://example.com/secret?token=abcdef1234567890 bvid=BV1234567890\n")

		n, err := w.Write(in)
		if err != nil {
			t.Fatalf("Write returned unexpected error: %v", err)
		}
		if n != len(in) {
			t.Fatalf("Write returned n=%d, want len(in)=%d", n, len(in))
		}
		got := buf.String()
		if strings.Contains(got, "abcdef1234567890") || strings.Contains(got, "BV1234567890") {
			t.Fatalf("Write leaked sensitive values: %q", got)
		}
		if got != "GET [链接已隐藏] bvid=***\n" {
			t.Fatalf("Write output = %q, want %q", got, "GET [链接已隐藏] bvid=***\n")
		}
	})

	t.Run("propagates underlying write error", func(t *testing.T) {
		boom := errors.New("disk full")
		w := LogWriter{Out: errWriter{err: boom}}

		n, err := w.Write([]byte("hello token=secret\n"))
		if !errors.Is(err, boom) {
			t.Fatalf("Write err = %v, want %v", err, boom)
		}
		if n != 0 {
			t.Fatalf("Write n = %d, want 0 on error", n)
		}
	})
}

type errWriter struct{ err error }

func (w errWriter) Write([]byte) (int, error) { return 0, w.err }
