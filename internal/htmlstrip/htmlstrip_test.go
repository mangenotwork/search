package htmlstrip

import (
	"strings"
	"testing"
)

func TestStripBasicTags(t *testing.T) {
	cases := []struct{ in, want string }{
		{"<p>Hello</p>", "Hello"},
		{"<div>中文<strong>加粗</strong>文本</div>", "中文加粗文本"},
		{"<h1>标题</h1><p>正文</p>", "标题 正文"},
		{"<a href=\"https://x\">链接</a>文字", "链接文字"},
		{"<img src=\"a.png\" alt=\"图片\">说明", "说明"},
		{"<br>换行", "换行"},
		{"<br/>换行", "换行"},
		{"无标签文本", "无标签文本"},
		{"", ""},
		{"   ", ""},
	}
	for _, c := range cases {
		if got := Strip(c.in); got != c.want {
			t.Errorf("Strip(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestStripScriptAndStyle(t *testing.T) {
	cases := []struct{ in, want string }{
		{"<script>alert('xss')</script>正文", "正文"},
		{"<script type=\"text/javascript\">var a=1;</script>正文", "正文"},
		{"<SCRIPT>alert(1)</SCRIPT>正文", "正文"},
		{"<style>.a{color:red}</style>正文", "正文"},
		{"正文<script src=\"a.js\"></script>", "正文"},
		// 多个 script
		{"<script>a</script>中间<script>b</script>后", "中间 后"},
		// scriptx 不是 script，不能被整体删除
		{"<scriptx>不是脚本</scriptx>", "不是脚本"},
	}
	for _, c := range cases {
		if got := Strip(c.in); got != c.want {
			t.Errorf("Strip(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestStripComments(t *testing.T) {
	cases := []struct{ in, want string }{
		{"<!-- 注释 -->正文", "正文"},
		{"前<!--x-->后", "前 后"},
		{"<!-- 未闭合 正文", ""},
	}
	for _, c := range cases {
		if got := Strip(c.in); got != c.want {
			t.Errorf("Strip(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestStripEntities(t *testing.T) {
	cases := []struct{ in, want string }{
		{"a &amp; b", "a & b"},
		{"&lt;script&gt;", "<script>"},
		{"引号&quot;测试&quot;", "引号\"测试\""},
		{"不换行&nbsp;空格", "不换行 空格"},
		{"&#20320;&#22909;", "你好"},
		{"&#x4F60;&#x597D;", "你好"},
		{"&unknown;", "&unknown;"},
		{"a & b", "a & b"},
	}
	for _, c := range cases {
		if got := Strip(c.in); got != c.want {
			t.Errorf("Strip(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestStripWhitespace(t *testing.T) {
	cases := []struct{ in, want string }{
		{"a\n\n\nb", "a b"},
		{"a\t\tb", "a b"},
		{"  前后有空格  ", "前后有空格"},
		{"<p>段一</p>\n\n<p>段二</p>", "段一 段二"},
	}
	for _, c := range cases {
		if got := Strip(c.in); got != c.want {
			t.Errorf("Strip(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestStripNoCollapse(t *testing.T) {
	got := StripWith("<p>a</p>\n<p>b</p>", Options{CollapseSpace: false})
	if !strings.Contains(got, "\n") {
		t.Fatalf("不折叠空白时应保留换行，实际 %q", got)
	}
}

func TestStripUnclosedTag(t *testing.T) {
	// 未闭合的 '<' 应保留为文本（避免误吞后文）
	if got := Strip("a < b 且 c > d"); got != "a < b 且 c > d" {
		t.Fatalf("未闭合尖括号处理不符: %q", got)
	}
	// 未闭合的注释丢弃到结尾
	if got := Strip("正文<!-- 未闭合"); got != "正文" {
		t.Fatalf("未闭合注释处理不符: %q", got)
	}
}

func TestStripRealWorldHTML(t *testing.T) {
	html := `<!DOCTYPE html>
<html><head><title>Go 泛型</title>
<style>body{font:14px}</style>
<script>window.x=1;</script>
</head>
<body>
<h1>Go 泛型编程</h1>
<p>泛型的<strong>类型参数</strong>与约束。</p>
<ul><li>约束</li><li>推断</li></ul>
<!-- 广告位 -->
<p>更多 &amp; 细节</p>
</body></html>`
	got := Strip(html)
	for _, want := range []string{"Go 泛型", "类型参数", "约束", "推断", "更多 & 细节"} {
		if !strings.Contains(got, want) {
			t.Fatalf("清洗后缺少 %q：%q", want, got)
		}
	}
	for _, bad := range []string{"window.x", "font:14px", "DOCTYPE", "<!--"} {
		if strings.Contains(got, bad) {
			t.Fatalf("清洗后不应包含 %q：%q", bad, got)
		}
	}
}

func TestStripFastPathNoAlloc(t *testing.T) {
	// 无 '<' 时不应改变内容（快速路径）
	in := "纯文本没有标签，直接返回"
	if got := Strip(in); got != in {
		t.Fatalf("快速路径改变了内容: %q", got)
	}
}

func TestDecodeEntities(t *testing.T) {
	cases := []struct{ in, want string }{
		{"&amp;", "&"},
		{"&#39;", "'"},
		{"&apos;", "'"},
		{"&mdash;", "—"},
		{"&hellip;", "…"},
		{"没有实体", "没有实体"},
		{"&;", "&;"},
		{"&#xZZ;", "&#xZZ;"},
	}
	for _, c := range cases {
		if got := DecodeEntities(c.in); got != c.want {
			t.Errorf("DecodeEntities(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestStripPreservesCJK(t *testing.T) {
	in := "<p>中文正文，包含标点：！“”</p>"
	if got := Strip(in); got != "中文正文，包含标点：！“”" {
		t.Fatalf("中文标点被破坏: %q", got)
	}
}
