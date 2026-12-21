package fq

import (
	"slices"
	"testing"
)

func TestLightweightHTMLSanitizerEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{
			name: "plain_text_entities_and_newlines",
			raw:  "第一行 &amp; &#39;引号&#39;\n\n  第二行 &#x4E2D;&#x6587; ",
			want: []string{"第一行 & '引号'", "第二行 中文"},
		},
		{
			name: "raw_script_and_style_ignore_inner_tags",
			raw:  `<SCRIPT type="text/javascript">const x = "<p>fake</p></div>";</SCRIPT><STYLE>div > p { color: red; }</STYLE><p>正文内容</p>`,
			want: []string{"正文内容"},
		},
		{
			name: "comments_doctype_and_stray_angle_brackets",
			raw:  `<!DOCTYPE html><!-- 注释 <p>隐藏</p> --><p>如果 a < b 且 1 < 2 则成立</p>`,
			want: []string{"如果 a < b 且 1 < 2 则成立"},
		},
		{
			name: "quoted_gt_in_attribute_and_ad_variants",
			raw: `<div title="a > b"><p>保留段落</p></div>` +
				`<section class='reader-ad box'><p>广告1</p></section>` +
				`<div id=sponsor_banner>广告2</div>` +
				`<div data-advert="1"><p>广告3</p></div>` +
				`<div class="download-app-tip">下载提示</div>` +
				`<p>结尾段落</p>`,
			want: []string{"保留段落", "结尾段落"},
		},
		{
			name: "nested_skip_and_void_tags",
			raw:  `<div class="ad-box"><img src="x"><br><p>跳过</div><p>恢复<br>分行<br />结束</p>`,
			want: []string{"恢复", "分行", "结束"},
		},
		{
			name: "unclosed_tag_and_script_at_eof",
			raw:  `<p>可见部分</p><script>unterminated()`,
			want: []string{"可见部分"},
		},
		{
			name: "cdata_and_zero_width_chars",
			raw:  "<p><![CDATA[纯文本]]>\u200b\ufeff  空格\u00a0折叠</p>",
			want: []string{"纯文本 空格 折叠"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SanitizeChapterHTML(tc.raw)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("SanitizeChapterHTML(%q):\ngot:  %#v\nwant: %#v", tc.raw, got, tc.want)
			}
		})
	}

	// StripHTMLText checks.
	if got := StripHTMLText(`<style>.x{}</style><p>标题 <b>加粗</b></p><script>bad()</script><div>副标题</div>`); got != "标题 加粗 副标题" {
		t.Fatalf("StripHTMLText = %q, want %q", got, "标题 加粗 副标题")
	}
	if got := StripHTMLText(`<!-- secret --><a title="x > y">文本 &amp; 值</a>`); got != "文本 & 值" {
		t.Fatalf("StripHTMLText(attr >) = %q, want %q", got, "文本 & 值")
	}
	if got := StripHTMLText(`3 < 5`); got != "3 < 5" {
		t.Fatalf("StripHTMLText(stray <) = %q, want %q", got, "3 < 5")
	}
}
