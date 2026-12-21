// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDecodePUAAll362RunesAndAbsentSlots(t *testing.T) {
	wantAbsent := map[rune]bool{
		0xe3f6: true, 0xe3fe: true, 0xe3ff: true, 0xe419: true, 0xe45b: true,
		0xe4b6: true, 0xe4d4: true, 0xe4d8: true, 0xe51a: true, 0xe51f: true,
	}
	var mappedCount int
	var allMapped strings.Builder
	for r := puaTableStart; r <= puaTableEnd; r++ {
		if wantAbsent[r] {
			if dc027189e0ba4cdTable[r-puaTableStart] != 0 {
				t.Fatalf("expected absent slot 0x%04x to be 0, got %q", r, dc027189e0ba4cdTable[r-puaTableStart])
			}
			dec, unmapped := DecodePUA(string(r), DefaultFontID)
			if !unmapped || dec != string(r) {
				t.Fatalf("absent slot 0x%04x: got (%q, %v), want preserved + unmapped", r, dec, unmapped)
			}
			continue
		}
		mapped := dc027189e0ba4cdTable[r-puaTableStart]
		if mapped == 0 {
			t.Fatalf("unexpected absent slot at 0x%04x", r)
		}
		mappedCount++
		allMapped.WriteRune(r)
	}
	if mappedCount != 362 {
		t.Fatalf("mapped rune count = %d, want 362", mappedCount)
	}

	decoded, unmapped := DecodePUA(allMapped.String(), DefaultFontID)
	if unmapped {
		t.Fatalf("expected 0 unmapped across all 362 valid PUA runes")
	}
	if HasPUA(decoded) {
		t.Fatalf("decoded output still contains PUA runes")
	}
	if !strings.HasPrefix(decoded, "D在主特家军") || !strings.HasSuffix(decoded, "a海们任") {
		t.Fatalf("unexpected decoded endpoints: %q", decoded)
	}
}

func TestDecodePUAUnknownFontIDPreservesRaw(t *testing.T) {
	raw := "测试\uE3E8\uE3E9\uE3EA文本"
	got, unmapped := DecodePUA(raw, "deadbeef1234567")
	if !unmapped {
		t.Fatal("expected unmapped=true for unknown font ID")
	}
	if got != raw {
		t.Fatalf("raw PUA altered: got %q, want %q", got, raw)
	}

	plain := "普通中文没有任何PUA字符"
	gotPlain, unmappedPlain := DecodePUA(plain, "deadbeef1234567")
	if unmappedPlain || gotPlain != plain {
		t.Fatalf("plain text should return untouched with unmapped=false: got (%q, %v)", gotPlain, unmappedPlain)
	}
}

func TestExtractFontInfoPrefersWOFF(t *testing.T) {
	doc := `<html><head><style>
	@font-face {
		font-family: "fq";
		src: url("//lf6-awef.bytetos.com/obj/awesome-font/c/dc027189e0ba4cd.woff2") format("woff2"),
		     url("https://lf6-awef.bytetos.com/obj/awesome-font/c/dc027189e0ba4cd.woff") format("woff");
	}
	</style></head></html>`
	id, u := ExtractFontInfo(doc)
	if id != DefaultFontID {
		t.Fatalf("fontID = %q, want %q", id, DefaultFontID)
	}
	wantURL := "https://lf6-awef.bytetos.com/obj/awesome-font/c/dc027189e0ba4cd.woff"
	if u != wantURL {
		t.Fatalf("fontURL = %q, want %q", u, wantURL)
	}

	// Score all @font-face blocks: earlier non-awesome-font .woff must not shadow
	// later awesome-font .woff, and query parameters must be preserved.
	multi := `<style>
	@font-face {
		font-family: "other";
		src: url("https://cdn.example/fonts/11112222.woff?v=1") format("woff");
	}
	@font-face {
		font-family: "fq";
		src: url("//lf6-awef.bytetos.com/obj/awesome-font/c/dc027189e0ba4cd.woff?token=xyz&v=2") format("woff");
	}
	</style>`
	id2, u2 := ExtractFontInfo(multi)
	if id2 != DefaultFontID || u2 != "https://lf6-awef.bytetos.com/obj/awesome-font/c/dc027189e0ba4cd.woff?token=xyz&v=2" {
		t.Fatalf("multi block got (%q, %q)", id2, u2)
	}
}

func TestSanitizeChapterHTML(t *testing.T) {
	raw := `
	<style>.hidden{display:none}</style>
	<script>alert("<div>xss</div>")</script>
	<iframe src="https://evil.example/x"></iframe>
	<div class="chapter-header reader-pad">
		<p>　　第一段 &amp; &lt;安全&gt; <a href="javascript:alert(1)">保留文本</a>。</p>
	</div>
	<div class="ad-banner"><p>广告文本未闭合标签</div>
	<p data-ad-slot="123">推广内容</p>
	<p>   &nbsp;  </p>
	<div>第二段<br/>第三段 <a href="https://evil.example/out">外链文字</a></div>
	`
	got := SanitizeChapterHTML(raw)
	want := []string{
		"第一段 & <安全> 保留文本。",
		"第二段",
		"第三段 外链文字",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("SanitizeChapterHTML:\ngot:  %#v\nwant: %#v", got, want)
	}
	for _, p := range got {
		if strings.Contains(p, "javascript:") || strings.Contains(p, "evil.example") || strings.Contains(p, "alert") || strings.Contains(p, "广告") || strings.Contains(p, "推广") {
			t.Fatalf("unsafe content leaked into paragraph: %q", p)
		}
	}

	// StripHTMLText tag stack, self-closing <br/>, and repeated ASCII spaces.
	if s := StripHTMLText("<form><p>hidden</form>Visible Title"); s != "Visible Title" {
		t.Fatalf("StripHTMLText(unclosed inside form) = %q, want %q", s, "Visible Title")
	}
	if s := StripHTMLText("line1<br/>line2"); s != "line1 line2" {
		t.Fatalf("StripHTMLText(br/) = %q, want %q", s, "line1 line2")
	}
	if s := cleanParagraph("foo    bar   baz"); s != "foo bar baz" {
		t.Fatalf("cleanParagraph(spaces) = %q, want %q", s, "foo bar baz")
	}
}

func BenchmarkDecodePUA(b *testing.B) {
	// Realistic ~4000-rune chapter body mixing mapped PUA and normal CJK runes.
	var sb strings.Builder
	for i := 0; i < 40; i++ {
		sb.WriteString("这一天，\uE3E9\uE3EC\uE3EE的街道十分安静，")
		for r := puaTableStart; r < puaTableStart+80; r++ {
			if dc027189e0ba4cdTable[r-puaTableStart] != 0 {
				sb.WriteRune(r)
			}
		}
		sb.WriteByte('\n')
	}
	sample := sb.String()
	b.SetBytes(int64(len(sample)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, unmapped := DecodePUA(sample, DefaultFontID)
		if unmapped || len(out) == 0 {
			b.Fatal("unexpected decode failure")
		}
	}
}

func BenchmarkSanitizeChapter(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`<script>var x = 1;</script><style>p{color:#000}</style>`)
	for i := 0; i < 120; i++ {
		if i%20 == 0 {
			sb.WriteString(`<div class="reader-ad">扫码推广广告</div>`)
		}
		sb.WriteString(`<p>　　他站在城墙之上，望着远方翻涌的云海 &amp; 听见<a href="https://example.com/x">风声</a>呼啸而过。</p>`)
	}
	sample := sb.String()
	b.SetBytes(int64(len(sample)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		paras := SanitizeChapterHTML(sample)
		if len(paras) != 120 {
			b.Fatalf("got %d paragraphs, want 120", len(paras))
		}
	}
}

func BenchmarkParseDirectory1500(b *testing.B) {
	type ch struct {
		ItemID            string `json:"itemId"`
		Title             string `json:"title"`
		NeedPay           int    `json:"needPay"`
		IsChapterLock     bool   `json:"isChapterLock"`
		IsPaidPublication bool   `json:"isPaidPublication"`
		IsPaidStory       bool   `json:"isPaidStory"`
		VolumeName        string `json:"volume_name"`
		RealChapterOrder  int    `json:"realChapterOrder"`
		FirstPassTime     string `json:"firstPassTime"`
	}
	allIDs := make([]string, 1500)
	vols := make([][]ch, 10)
	volNames := make([]string, 10)
	for v := 0; v < 10; v++ {
		volNames[v] = fmt.Sprintf("第%d卷", v+1)
		vols[v] = make([]ch, 150)
		for j := 0; j < 150; j++ {
			idx := v*150 + j + 1
			id := fmt.Sprintf("7300000000000%04d", idx)
			allIDs[idx-1] = id
			vols[v][j] = ch{
				ItemID:           id,
				Title:            fmt.Sprintf("第%d章 风起云涌", idx),
				IsChapterLock:    idx > 50,
				VolumeName:       volNames[v],
				RealChapterOrder: idx,
				FirstPassTime:    "1700000000",
			}
		}
	}
	payload, err := json.Marshal(map[string]any{
		"code": 0,
		"data": map[string]any{
			"allItemIds":            allIDs,
			"volumeNameList":        volNames,
			"chapterListWithVolume": vols,
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	now := time.Unix(1700000000, 0)
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dir, err := ParseDirectoryJSON("7100000000000001", payload, now)
		if err != nil || len(dir.Chapters) != 1500 {
			b.Fatalf("parse failed: %v", err)
		}
	}
}
