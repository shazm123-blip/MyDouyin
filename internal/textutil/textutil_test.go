package textutil

import (
	"math"
	"testing"
)

func TestFirstNonEmpty(t *testing.T) {
	if got := FirstNonEmpty("", "  ", "\tfoo ", "bar"); got != "foo" {
		t.Fatalf("FirstNonEmpty = %q, want foo", got)
	}
	if got := FirstNonEmpty("", "  "); got != "" {
		t.Fatalf("FirstNonEmpty(blank) = %q, want empty", got)
	}
}

func TestTruncateRunes(t *testing.T) {
	if got := TruncateRunes("你好世界abc", 4); got != "你好世界" {
		t.Fatalf("TruncateRunes = %q, want 你好世界", got)
	}
	if got := TruncateRunes("你好", 5); got != "你好" {
		t.Fatalf("TruncateRunes(short) = %q, want 你好", got)
	}
	if got := TruncateRunes("abc", 0); got != "" {
		t.Fatalf("TruncateRunes(0) = %q, want empty", got)
	}
}

func TestNormalizeAndUpgradeImageURL(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"  //i0.hdslb.com/a.jpg ", "https://i0.hdslb.com/a.jpg"},
		{"http://i0.hdslb.com/a.jpg", "https://i0.hdslb.com/a.jpg"},
		{"https://i0.hdslb.com/a.jpg", "https://i0.hdslb.com/a.jpg"},
	}
	for _, tc := range cases {
		if got := NormalizeImageURL(tc.in); got != tc.want {
			t.Errorf("NormalizeImageURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if got := UpgradeHostHTTPS("http://fdfs.xmcdn.com/a.jpg", "xmcdn.com"); got != "https://fdfs.xmcdn.com/a.jpg" {
		t.Fatalf("UpgradeHostHTTPS subdomain = %q", got)
	}
	if got := UpgradeHostHTTPS("http://example.com/a.jpg", "xmcdn.com"); got != "http://example.com/a.jpg" {
		t.Fatalf("UpgradeHostHTTPS non-matching host mutated: %q", got)
	}
	if got := UpgradeHostHTTPS("//cdn.xmcdn.com/a.jpg", "xmcdn.com"); got != "https://cdn.xmcdn.com/a.jpg" {
		t.Fatalf("UpgradeHostHTTPS protocol-relative = %q", got)
	}
}

func TestIsLoopbackHostAndURL(t *testing.T) {
	for _, host := range []string{"localhost", "LOCALHOST", "sub.localhost", "127.0.0.1", "127.1.2.3", "::1", "[::1]", "::ffff:127.0.0.1"} {
		if !IsLoopbackHost(host) {
			t.Errorf("IsLoopbackHost(%q) = false, want true", host)
		}
	}
	for _, host := range []string{"", "example.com", "192.168.1.1", "localhost.example.com"} {
		if IsLoopbackHost(host) {
			t.Errorf("IsLoopbackHost(%q) = true, want false", host)
		}
	}
	if !IsLoopbackURL("http://127.0.0.1:8080/api") || !IsLoopbackURL("http://[::1]:9000/") {
		t.Fatal("expected loopback URLs to match")
	}
	if IsLoopbackURL("https://api.example.com/v1") || IsLoopbackURL("://bad") {
		t.Fatal("expected non-loopback / invalid URLs to return false")
	}
}

func TestJSONCoercionHelpers(t *testing.T) {
	m := map[string]any{"k": "v"}
	if AsMap(m)["k"] != "v" || AsMap("nope") != nil {
		t.Fatal("AsMap mismatch")
	}
	s := []any{1, 2}
	if len(AsSlice(s)) != 2 || AsSlice("nope") != nil {
		t.Fatal("AsSlice mismatch")
	}
	if AsString(" keep spaces ") != " keep spaces " {
		t.Fatal("AsString must preserve whitespace for YouTube runs")
	}
	if AsString(float64(42)) != "42" || AsString(math.NaN()) != "" {
		t.Fatal("AsString float64 handling mismatch")
	}
	if AsTrimmedString("  trim me  ") != "trim me" || AsTrimmedString(42) != "" {
		t.Fatal("AsTrimmedString mismatch")
	}
	if AsInt(float64(7)) != 7 || AsInt(int64(8)) != 8 || AsInt(" 9 ") != 9 || AsInt(math.Inf(1)) != 0 || AsInt("bad") != 0 {
		t.Fatal("AsInt mismatch")
	}
	if b, ok := AsBool(true); !ok || !b {
		t.Fatal("AsBool(true) mismatch")
	}
	if _, ok := AsBool("true"); ok {
		t.Fatal("AsBool(string) should return ok=false")
	}
	if !AsBoolValue(true) || AsBoolValue("true") {
		t.Fatal("AsBoolValue mismatch")
	}
}

func TestHTMLHelpers(t *testing.T) {
	if got := StripHTML("  <em>Hello</em> &amp; <b>World</b> "); got != "Hello & World" {
		t.Fatalf("StripHTML = %q", got)
	}
	if got := CleanHTMLText("<p>第一行</p><br /><div>第二行 &lt;ok&gt;</div><p>  </p>"); got != "第一行\n第二行 <ok>" {
		t.Fatalf("CleanHTMLText = %q", got)
	}
	if got := CleanHTMLParagraphs("A<br><br><br>B&nbsp;C</p><p>D</p>"); got != "A\n\nB C\nD" {
		t.Fatalf("CleanHTMLParagraphs = %q", got)
	}
}
