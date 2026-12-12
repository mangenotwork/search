package suggest

import (
	"testing"
)

func testTerms() []Term {
	return []Term{
		{Text: "福彩", DF: 100, FieldMask: 1},
		{Text: "福利", DF: 80, FieldMask: 2},
		{Text: "福州", DF: 60, FieldMask: 1},
		{Text: "房产", DF: 70, FieldMask: 1},
		{Text: "中国", DF: 500, FieldMask: 1},
		{Text: "北京", DF: 400, FieldMask: 1},
		{Text: "新闻", DF: 300, FieldMask: 1},
	}
}

func buildTestSnapshot(t *testing.T, opts Options) *Snapshot {
	t.Helper()
	if opts.MaxVariants == 0 {
		opts.MaxVariants = 4
	}
	if opts.KeyMaxBytes == 0 {
		opts.KeyMaxBytes = 64
	}
	if opts.MemoryLimitBytes == 0 {
		opts.MemoryLimitBytes = 384 << 20
	}
	s, err := Build(testTerms(), opts)
	if err != nil {
		t.Fatalf("Build 失败: %v", err)
	}
	return s
}

func itemTexts(items []Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Text)
	}
	return out
}

func TestTermPrefix(t *testing.T) {
	s := buildTestSnapshot(t, Options{Pinyin: true})
	res := s.Suggest(Request{Query: "福", Size: 10, AllowEmpty: true})
	if res.Mode != "term" || len(res.Items) != 3 {
		t.Fatalf("结果不符: mode=%s items=%v", res.Mode, itemTexts(res.Items))
	}
	texts := itemTexts(res.Items)
	if texts[0] != "福彩" || texts[1] != "福利" || texts[2] != "福州" {
		t.Fatalf("按 df 排序不符: %v", texts)
	}
	if res.Items[0].Fields[0] != 1 {
		t.Fatalf("字段信息不符: %+v", res.Items[0])
	}

	res = s.Suggest(Request{Query: "不存在的词", Size: 10})
	if len(res.Items) != 0 {
		t.Fatalf("不存在前缀应为空: %v", itemTexts(res.Items))
	}
}

func TestEmptyHot(t *testing.T) {
	s := buildTestSnapshot(t, Options{Pinyin: true})
	res := s.Suggest(Request{Size: 3, AllowEmpty: true})
	if len(res.Items) != 3 {
		t.Fatalf("热门词数量不符: %v", itemTexts(res.Items))
	}
	texts := itemTexts(res.Items)
	if texts[0] != "中国" || texts[1] != "北京" || texts[2] != "新闻" {
		t.Fatalf("热门词排序不符: %v", texts)
	}

	res = s.Suggest(Request{Size: 3})
	if len(res.Items) != 0 {
		t.Fatalf("不允许空查询时应返回空: %v", itemTexts(res.Items))
	}
}

func TestFieldFilter(t *testing.T) {
	s := buildTestSnapshot(t, Options{Pinyin: true})
	res := s.Suggest(Request{Query: "福", Size: 10, FieldMask: 2, AllowEmpty: true})
	texts := itemTexts(res.Items)
	if len(texts) != 1 || texts[0] != "福利" {
		t.Fatalf("字段过滤不符: %v", texts)
	}
}

func TestFallbackMode(t *testing.T) {
	s := buildTestSnapshot(t, Options{Pinyin: false, MemoryLimitBytes: 100})
	if s.Mode() != "fallback" {
		t.Fatalf("内存超限应降级: %s", s.Mode())
	}
	res := s.Suggest(Request{Query: "福", Size: 10, AllowEmpty: true})
	texts := itemTexts(res.Items)
	if len(texts) != 3 || texts[0] != "福彩" {
		t.Fatalf("fallback 结果不符: %v", texts)
	}
	if res.Mode != "fallback" {
		t.Fatalf("mode 不符: %s", res.Mode)
	}
}

func TestPinyin(t *testing.T) {
	s := buildTestSnapshot(t, Options{Pinyin: true})
	res := s.Suggest(Request{Query: "fucai", Size: 10, AllowEmpty: true})
	if res.Mode != "pinyin" || len(res.Items) != 1 || res.Items[0].Text != "福彩" {
		t.Fatalf("全拼命中不符: %+v", res)
	}
	if res.Items[0].MatchedBy != "full_pinyin" {
		t.Fatalf("matched_by 不符: %+v", res.Items[0])
	}

	res = s.Suggest(Request{Query: "fc", Size: 10, AllowEmpty: true})
	if res.Mode != "pinyin" || len(res.Items) != 2 {
		t.Fatalf("首字母命中不符: %+v", res)
	}
	if res.Items[0].Text != "福彩" || res.Items[0].MatchedBy != "initials" {
		t.Fatalf("首字母结果不符: %+v", res.Items)
	}
	if res.Items[1].Text != "房产" {
		t.Fatalf("同首字母候选不符: %+v", res.Items)
	}

	res = s.Suggest(Request{Query: "fu", Size: 10, AllowEmpty: true})
	texts := itemTexts(res.Items)
	if len(texts) != 3 || texts[0] != "福彩" || texts[1] != "福利" || texts[2] != "福州" {
		t.Fatalf("拼音前缀结果不符: %v", texts)
	}
}

func TestPinyinDisabled(t *testing.T) {
	s := buildTestSnapshot(t, Options{Pinyin: false})
	res := s.Suggest(Request{Query: "fucai", Size: 10, Type: "pinyin", AllowEmpty: true})
	if res.Mode != "pinyin" || len(res.Items) != 0 {
		t.Fatalf("未启用拼音时应为空: %+v", res)
	}
}

func TestTruncated(t *testing.T) {
	s := buildTestSnapshot(t, Options{Pinyin: true, MaxVisitNodes: 2})
	res := s.Suggest(Request{Query: "福", Size: 10, AllowEmpty: true})
	if !res.Truncated {
		t.Fatalf("应触发截断: %+v", res)
	}
}

func TestTrieMatchesBruteForce(t *testing.T) {
	s := buildTestSnapshot(t, Options{Pinyin: false})
	for _, prefix := range []string{"福", "中", "新", "房"} {
		res := s.Suggest(Request{Query: prefix, Size: 10, AllowEmpty: true})
		// 暴力前缀过滤 + df 排序。
		var want []Item
		for _, term := range testTerms() {
			if len(term.Text) >= len(prefix) && term.Text[:len(prefix)] == prefix {
				want = append(want, Item{Text: term.Text, DF: term.DF, Fields: fieldsFromMask(term.FieldMask), MatchedBy: "term"})
			}
		}
		if len(want) != len(res.Items) {
			t.Fatalf("前缀 %q 数量不符: %d != %d", prefix, len(res.Items), len(want))
		}
		for i := range want {
			if want[i].Text != res.Items[i].Text {
				t.Fatalf("前缀 %q 第 %d 项不符: %s != %s", prefix, i, res.Items[i].Text, want[i].Text)
			}
		}
	}
}
