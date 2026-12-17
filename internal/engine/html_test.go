package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/segment"
)

func htmlTestIndex(t *testing.T, spec segment.FieldSpec, stripAll bool) (*Engine, *Index) {
	t.Helper()
	cfg := config.Default()
	cfg.Data.Path = t.TempDir()
	cfg.Data.Sync = "never"
	cfg.Data.StripHTML = stripAll
	cfg.Suggest.Enabled = false
	cfg.Search.WarmupTerms = 0
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	ix, err := eng.CreateIndexWithSchema("html", Schema{
		Dynamic: true,
		Fields: []segment.FieldSpec{
			{ID: 1, Name: "title", Index: true, Store: true, Positions: true, Weight: 3, Analyzer: "zh"},
			spec,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return eng, ix
}

const htmlBody = `<h1>Go 泛型编程</h1>
<p>泛型的<strong>类型参数</strong>与约束。</p>
<script>window.tracker = "不该被搜到";</script>
<style>.x{color:red}</style>
<!-- 广告位 -->
<p>更多 &amp; 细节</p>`

// TestHTMLFieldStrippedOnWrite 字段标记 html 时：写入即清洗，倒排/stored/高亮都基于纯文本。
func TestHTMLFieldStrippedOnWrite(t *testing.T) {
	eng, ix := htmlTestIndex(t, segment.FieldSpec{
		ID: 2, Name: "content", Index: true, Store: true, Positions: true, Weight: 1,
		Analyzer: "zh", HTML: true,
	}, false)
	defer func() { _ = eng.Close() }()

	if _, err := ix.UpsertDocument(Document{
		Key: "html-1",
		Fields: map[string][]string{
			"title":   {"文档标题"},
			"content": {htmlBody},
		},
	}); err != nil {
		t.Fatalf("写入失败: %v", err)
	}

	// 1) stored 原文已是纯文本
	doc, err := ix.GetDoc("html-1")
	if err != nil {
		t.Fatal(err)
	}
	got := doc.Fields["content"][0]
	for _, bad := range []string{"<h1>", "</p>", "<strong>", "window.tracker", "color:red", "<!--"} {
		if strings.Contains(got, bad) {
			t.Fatalf("stored 仍含 HTML 痕迹 %q：%q", bad, got)
		}
	}
	for _, want := range []string{"Go 泛型编程", "类型参数", "更多 & 细节"} {
		if !strings.Contains(got, want) {
			t.Fatalf("stored 缺少正文 %q：%q", want, got)
		}
	}

	// 2) 正文词可搜到
	res, err := ix.Search(context.Background(), SearchRequest{Query: "类型参数", Page: 1, Size: 5})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 1 {
		t.Fatalf("「类型参数」应命中 1 条，实际 %d", res.Total)
	}

	// 3) 标签名/脚本内容不应被搜到
	for _, bad := range []string{"tracker", "window", "strong", "color"} {
		r, err := ix.Search(context.Background(), SearchRequest{Query: bad, Page: 1, Size: 5})
		if err != nil {
			t.Fatal(err)
		}
		if r.Total != 0 {
			t.Fatalf("清洗后不应搜到 %q，实际命中 %d", bad, r.Total)
		}
	}

	// 4) 位置也基于纯文本：B 端点能取到命中位置
	matches, err := ix.TermPositions("html-1", []string{"类型"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) == 0 {
		t.Fatalf("清洗后「类型」应有位置记录")
	}
	runeLen := uint32(len([]rune(got)))
	for _, m := range matches {
		if len(m.Positions) == 0 {
			t.Fatalf("位置为空: %+v", m)
		}
		if m.Positions[0] > runeLen+1 {
			t.Fatalf("位置越界（说明位置不是基于纯文本计算的）: %+v, runeLen=%d", m, runeLen)
		}
	}
}

// TestHTMLStripGlobalConfig 全局 data.strip_html 对所有非 keyword 可检索字段生效。
func TestHTMLStripGlobalConfig(t *testing.T) {
	eng, ix := htmlTestIndex(t, segment.FieldSpec{
		ID: 2, Name: "content", Index: true, Store: true, Positions: true, Weight: 1,
		Analyzer: "zh",
	}, true)
	defer func() { _ = eng.Close() }()

	if _, err := ix.UpsertDocument(Document{
		Key:    "global-1",
		Fields: map[string][]string{"content": {`<p>纯文本在<b>标签</b>之间</p>`}},
	}); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	doc, err := ix.GetDoc("global-1")
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Fields["content"][0]; strings.Contains(got, "<b>") {
		t.Fatalf("全局 strip_html 未生效：%q", got)
	}
}

// TestHTMLStripNotAppliedWithoutFlag 默认不改变行为（保持向后兼容）。
func TestHTMLStripNotAppliedWithoutFlag(t *testing.T) {
	eng, ix := htmlTestIndex(t, segment.FieldSpec{
		ID: 2, Name: "content", Index: true, Store: true, Positions: true, Weight: 1,
		Analyzer: "zh",
	}, false)
	defer func() { _ = eng.Close() }()

	if _, err := ix.UpsertDocument(Document{
		Key:    "plain-1",
		Fields: map[string][]string{"content": {`<p>未开启清洗</p>`}},
	}); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	doc, err := ix.GetDoc("plain-1")
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Fields["content"][0]; !strings.Contains(got, "<p>") {
		t.Fatalf("未开启 html 时不应清洗，实际 %q", got)
	}
}

// TestHTMLMultiValueStripped 多值 HTML 字段每个值都清洗。
func TestHTMLMultiValueStripped(t *testing.T) {
	eng, ix := htmlTestIndex(t, segment.FieldSpec{
		ID: 2, Name: "content", Index: true, Store: true, Positions: true, Weight: 1,
		Analyzer: "zh", HTML: true, MultiValue: true,
	}, false)
	defer func() { _ = eng.Close() }()

	if _, err := ix.UpsertDocument(Document{
		Key: "mv-html",
		Fields: map[string][]string{
			"content": {`<p>第一段<b>内容</b></p>`, `<div>第二段 &amp; 内容</div>`},
		},
	}); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	doc, err := ix.GetDoc("mv-html")
	if err != nil {
		t.Fatal(err)
	}
	vals := doc.Fields["content"]
	if len(vals) != 2 {
		t.Fatalf("多值数量不符: %v", vals)
	}
	if strings.Contains(vals[0], "<b>") || strings.Contains(vals[1], "<div>") {
		t.Fatalf("多值未清洗干净: %v", vals)
	}
	if !strings.Contains(vals[1], "&") {
		t.Fatalf("实体未解码: %v", vals[1])
	}
}

// TestHTMLRebuildKeepsCleanText 重建（基于 stored）后仍是纯文本，不出现二次变形。
func TestHTMLRebuildKeepsCleanText(t *testing.T) {
	eng, ix := htmlTestIndex(t, segment.FieldSpec{
		ID: 2, Name: "content", Index: true, Store: true, Positions: true, Weight: 1,
		Analyzer: "zh", HTML: true,
	}, false)
	defer func() { _ = eng.Close() }()

	if _, err := ix.UpsertDocument(Document{
		Key:    "rb-html",
		Fields: map[string][]string{"content": {htmlBody}},
	}); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	before, _ := ix.GetDoc("rb-html")
	if err := ix.Rebuild(); err != nil {
		t.Fatalf("重建失败: %v", err)
	}
	after, err := ix.GetDoc("rb-html")
	if err != nil {
		t.Fatal(err)
	}
	if before.Fields["content"][0] != after.Fields["content"][0] {
		t.Fatalf("重建后纯文本变化:\n before=%q\n after =%q",
			before.Fields["content"][0], after.Fields["content"][0])
	}
}
